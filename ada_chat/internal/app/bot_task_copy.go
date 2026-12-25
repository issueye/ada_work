package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MaxBotTaskCopyFiles = 20000
	MaxBotTaskCopyBytes = 500 << 20
)

// botTaskCopyMaxWorkers 是复制/哈希并行的上限。文件少时 botTaskCopyParallel 会
// 退回串行，不为几个文件起一堆 goroutine。
const botTaskCopyMaxWorkers = 8

// botTaskCopyHashCalls 记录实际读文件算哈希的次数（hashFile 与边复制边哈希）。
// 测试用它断言 stat 预筛真的跳过了哈希；生产里只是个原子计数。
var botTaskCopyHashCalls atomic.Int64

type botTaskCopyEntry struct {
	Size int64  `json:"size"`
	Hash string `json:"hash"`
	// ModTimeNs/Mode 是 stat 预筛与权限保留用的基线信息。旧 base.json 没有
	// 这两个字段（零值），判定时一律退回全哈希，不能误判未改。
	ModTimeNs int64  `json:"modTimeNs,omitempty"`
	Mode      uint32 `json:"mode,omitempty"`
}

type botTaskCopyManifest struct {
	Source string `json:"source"`
	// CreatedAtNs 是复制（或 shared 基线快照）开始的时刻。基线 mtime 不早于
	// 它的文件是 racy 的：任务期间的改动可能落在同一个 mtime 刻度上，
	// stat 相同也证明不了没改，必须哈希确认（git 的 racily-clean 同理）。
	// 旧 base.json 没有这个字段时同样退回全哈希。
	CreatedAtNs int64                       `json:"createdAtNs,omitempty"`
	Files       map[string]botTaskCopyEntry `json:"files"`
}

// botTaskCopyLimitHint 是副本超限时的出路提示：排除入口在这批补齐了
// （项目组对话框的副本排除规则与 .gitignore 开关），提示不能再指向不存在的入口。
const botTaskCopyLimitHint = "可在编排设置里添加副本排除规则，或开启按 .gitignore 排除后重试"

// botTaskCopyParallel 有界并行执行 fn(0..n-1)，聚合全部错误。
// 每个下标只写自己的结果槽位，调用方不需要额外加锁。
func botTaskCopyParallel(n int, fn func(i int) error) error {
	if n <= 0 {
		return nil
	}
	workers := botTaskCopyMaxWorkers
	if n < workers {
		workers = n
	}
	if n <= 4 {
		workers = 1
	}
	errs := make([]error, n)
	if workers == 1 {
		for i := 0; i < n; i++ {
			errs[i] = fn(i)
		}
	} else {
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					errs[i] = fn(i)
				}
			}()
		}
		for i := 0; i < n; i++ {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}
	var joined []error
	for _, err := range errs {
		if err != nil {
			joined = append(joined, err)
		}
	}
	return errors.Join(joined...)
}

// statMatchesBase 判断当前 stat 能否证明文件相对基线未改：
// size 与 mtime 都和基线一致、基线信息完整、且基线 mtime 早于 manifest
// 创建时刻（非 racy）。任何一条不满足都返回 false，调用方去哈希确认——
// 预筛只能证明「没改」，证明不了「改了」。
func statMatchesBase(size, modTimeNs int64, base botTaskCopyEntry, createdAtNs int64) bool {
	if base.ModTimeNs == 0 || createdAtNs == 0 {
		return false
	}
	if base.ModTimeNs >= createdAtNs {
		return false
	}
	return size == base.Size && modTimeNs == base.ModTimeNs
}

// createBotTaskCopy 把任务基准工作区复制成任务副本，并记录基线 manifest。
//
// 排除按分层规则（见 bot_task_copy_exclude.go）：硬排除、CopyExclude、
// .gitignore、根层默认；.ada/ 整体排除后单独注入 skills/plugins。
// 超过文件/字节上限时拒绝，不静默截断。复制保留源文件 mtime 与权限位、
// 边复制边哈希（源只读一遍），walk 收集清单后有界并行复制。
func (a *App) createBotTaskCopy(o *Orchestration, task *BotTask) error {
	if o == nil || task == nil {
		return fmt.Errorf("编排或任务不存在")
	}
	start := time.Now()
	src := task.Workspace
	matcher := newCopyExcludeMatcher(o, task.Workspace)
	dst := a.BotTaskCopyDir(task.LeaderID, task.ID)
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("清理旧任务副本失败: %w", err)
	}
	type copyItem struct {
		rel     string
		srcPath string
		dstPath string
	}
	var items []copyItem
	var totalBytes int64
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return rerr
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if path == src {
				return nil
			}
			if d.Name() == ".ada" {
				return filepath.SkipDir
			}
			if matcher.dirAction(rel) == dirWalkPrune {
				return filepath.SkipDir
			}
			// dirWalkShadow 也下探：被排除的目录里可能藏着取反捞回、
			// 已跟踪或 .env 文件，文件逐个按最终判定决定去留。
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if matcher.excluded(rel, false) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if !info.Mode().IsRegular() {
			// FIFO/设备等非普通文件不进副本：读它可能阻塞，也不是任务产物。
			return nil
		}
		totalBytes += info.Size()
		if len(items)+1 > MaxBotTaskCopyFiles {
			return fmt.Errorf("任务副本文件数超过上限 %d，%s", MaxBotTaskCopyFiles, botTaskCopyLimitHint)
		}
		if totalBytes > MaxBotTaskCopyBytes {
			return fmt.Errorf("任务副本超过上限 %d MiB，%s", MaxBotTaskCopyBytes>>20, botTaskCopyLimitHint)
		}
		items = append(items, copyItem{
			rel:     rel,
			srcPath: filepath.Join(src, filepath.FromSlash(rel)),
			dstPath: filepath.Join(dst, filepath.FromSlash(rel)),
		})
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	entries := make([]botTaskCopyEntry, len(items))
	if err := botTaskCopyParallel(len(items), func(i int) error {
		entry, cerr := copyFileHashed(items[i].srcPath, items[i].dstPath)
		if cerr != nil {
			return cerr
		}
		entries[i] = entry
		return nil
	}); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	manifest := botTaskCopyManifest{
		Source:      src,
		CreatedAtNs: start.UnixNano(),
		Files:       make(map[string]botTaskCopyEntry, len(items)),
	}
	for i, item := range items {
		manifest.Files[item.rel] = entries[i]
	}
	// 组与机器人的技能在家目录,副本里的进程按绝对路径直接读同一份,不用复制;
	// 但**项目自带技能**(<项目>/.ada/skills)必须进副本,否则任务里 skill_list 会少东西。
	if srcSkills := filepath.Join(src, ".ada", "skills"); dirExists(srcSkills) {
		if err := copyTree(srcSkills, filepath.Join(dst, ".ada", "skills")); err != nil {
			_ = os.RemoveAll(dst)
			return err
		}
	}
	// 项目自带的插件也要进副本，否则任务进程看不到 .ada/plugins 里的工具。
	if srcPlugins := filepath.Join(src, ".ada", "plugins"); dirExists(srcPlugins) {
		if err := copyTree(srcPlugins, filepath.Join(dst, ".ada", "plugins")); err != nil {
			_ = os.RemoveAll(dst)
			return err
		}
	}
	// 记忆与 MCP 也不再物化:任务进程直接读写家目录里的那一份
	// (见 supervisor 注入的 ADA_RPC_MCP_FILE)。
	body, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeFileAtomic(filepath.Join(a.BotTaskDir(task.LeaderID, task.ID), "base.json"), body); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	// 新任务不带旧 diff：任务目录若被复用，残留的 diff.patch 会被应用时
	// 「空 diff 不覆盖」的规则误当成本任务的留档。
	if dir := a.BotTaskDir(task.LeaderID, task.ID); dir != "" {
		_ = os.Remove(filepath.Join(dir, "diff.patch"))
	}
	task.CopyPath = dst
	task.Isolation = IsolationCopy
	task.CopyFiles = len(items)
	task.CopyBytes = totalBytes
	task.CopyElapsed = time.Since(start)
	return nil
}

// snapshotSharedTaskBase 为 shared 任务记录基线；任务结束用同一份 manifest 做变化检测。
func (a *App) snapshotSharedTaskBase(o *Orchestration, task *BotTask) error {
	start := time.Now()
	files, hashed, err := collectWorkspaceManifest(task.Workspace, nil, newCopyExcludeMatcher(o, task.Workspace))
	if err != nil {
		return err
	}
	task.HashedFiles = hashed
	manifest := botTaskCopyManifest{
		Source:      task.Workspace,
		CreatedAtNs: start.UnixNano(),
		Files:       files,
	}
	body, _ := json.MarshalIndent(manifest, "", "  ")
	return writeFileAtomic(filepath.Join(a.BotTaskDir(task.LeaderID, task.ID), "base.json"), body)
}

func (a *App) checkSharedTaskChanges(o *Orchestration, task *BotTask) {
	if o == nil || task == nil {
		return
	}
	base := botTaskCopyManifest{Files: map[string]botTaskCopyEntry{}}
	if raw, err := os.ReadFile(filepath.Join(a.BotTaskDir(task.LeaderID, task.ID), "base.json")); err == nil {
		_ = json.Unmarshal(raw, &base)
	}
	if base.Files == nil {
		base.Files = map[string]botTaskCopyEntry{}
	}
	now, hashed, err := collectWorkspaceManifest(task.Workspace, &base, newCopyExcludeMatcher(o, task.Workspace))
	if err != nil {
		task.Error = appendError(task.Error, "共享任务变化检测失败: "+err.Error())
		return
	}
	task.HashedFiles = hashed
	all := map[string]bool{}
	for p := range base.Files {
		all[p] = true
	}
	for p := range now {
		all[p] = true
	}
	var changed []string
	for p := range all {
		// 只比内容哈希：touch 改 mtime 不算变化，stat 预筛复用基线哈希时
		// 条目的 mtime 已是新值，整条目比较会误报。
		if base.Files[p].Hash == now[p].Hash {
			continue
		}
		changed = append(changed, p)
	}
	task.ChangedFiles = sortedDedupeStrings(changed)
	if len(task.ChangedFiles) == 0 {
		task.MergeStatus = BotTaskMergeNoChange
		return
	}
	for _, p := range task.ChangedFiles {
		if task.ReadOnly || (len(task.WriteSet) > 0 && !matchWriteSet(p, task.WriteSet)) {
			task.OutOfScope = append(task.OutOfScope, p)
		}
	}
	task.OutOfScope = sortedDedupeStrings(task.OutOfScope)
	task.MergeStatus = BotTaskMergeApplied
}

func appendError(old, add string) string {
	if strings.TrimSpace(old) == "" {
		return add
	}
	return old + "\n" + add
}

// collectWorkspaceManifest 收集工作区清单。base 非空时（shared 变化
// 检测）stat 与基线一致且非 racy 的文件直接复用基线哈希，不再读文件；
// 其余文件并行哈希。返回实际哈希的文件数。
func collectWorkspaceManifest(root string, base *botTaskCopyManifest, matcher *copyExcludeMatcher) (map[string]botTaskCopyEntry, int, error) {
	if matcher == nil {
		matcher = &copyExcludeMatcher{}
	}
	type manifestItem struct {
		rel  string
		path string
		info os.FileInfo
	}
	var items []manifestItem
	var totalBytes int64
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return err
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".ada" || matcher.dirAction(rel) == dirWalkPrune {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if matcher.excluded(rel, false) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		totalBytes += info.Size()
		if len(items)+1 > MaxBotTaskCopyFiles {
			return fmt.Errorf("工作区文件数超过上限 %d", MaxBotTaskCopyFiles)
		}
		if totalBytes > MaxBotTaskCopyBytes {
			return fmt.Errorf("工作区超过上限 %d MiB", MaxBotTaskCopyBytes>>20)
		}
		items = append(items, manifestItem{rel: rel, path: path, info: info})
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	entries := make([]botTaskCopyEntry, len(items))
	hashedFlags := make([]bool, len(items))
	if err := botTaskCopyParallel(len(items), func(i int) error {
		item := items[i]
		entry := botTaskCopyEntry{
			Size:      item.info.Size(),
			ModTimeNs: item.info.ModTime().UnixNano(),
			Mode:      uint32(item.info.Mode().Perm()),
		}
		if base != nil {
			if baseEntry, ok := base.Files[item.rel]; ok &&
				statMatchesBase(entry.Size, entry.ModTimeNs, baseEntry, base.CreatedAtNs) {
				entry.Hash = baseEntry.Hash
				entries[i] = entry
				return nil
			}
		}
		hash, herr := hashFile(item.path)
		if herr != nil {
			return herr
		}
		entry.Hash = hash
		entries[i] = entry
		hashedFlags[i] = true
		return nil
	}); err != nil {
		return nil, 0, err
	}
	files := make(map[string]botTaskCopyEntry, len(items))
	hashed := 0
	for i, item := range items {
		files[item.rel] = entries[i]
		if hashedFlags[i] {
			hashed++
		}
	}
	return files, hashed, nil
}

// copyApplyItem 是应用判定时一个路径的全部现场。判定与写回串行，
// stat/哈希阶段并行填充 copyProbe/srcProbe。
type copyApplyItem struct {
	rel     string
	base    botTaskCopyEntry
	hasBase bool

	copyProbe copyFileProbe
	srcProbe  copyFileProbe
	srcProbed bool

	// changed 表示副本相对基线有变化（新增/修改/删除/读不出来）。
	changed bool
	// status 是 diff 文件头标注：applied/conflict/out-of-scope；
	// 未改与已应用的路径不进 diff，status 为空。
	status string
	// action 是待执行的写回动作：""、"add"、"modify"、"delete"。
	action string
	// renameFrom 非空表示这是重命名的新路径，旧路径的删除条目已被合并进来。
	renameFrom string
	// renameNote 记录重命名两半状态不一致的情况（如删除旧路径冲突、
	// 新增新路径已应用），diff 里明示，避免只看新路径状态误判整条已应用。
	renameNote string
	// mergedIntoRename 表示这条删除已并入重命名条目，不再单独出现在
	// ChangedFiles 与 diff 里；写回动作仍按本条目执行。
	mergedIntoRename bool
}

// applyBotTaskCopy 把任务副本的改动应用回团队基准工作区。
//
// 文件级三方判定：源仍是基线原样 → 应用；源也被改 → 冲突，源文件不动；
// 任何一侧读不出来（被占用、权限不足、文件被换成了目录）→ 同样按冲突处理。
// 只有「确实不存在」才算删除或新增：读不出来的路径当成不存在，应用逻辑就会去
// 删除或覆盖源目录里的文件。
//
// 对比先 stat 预筛（size+mtime 与基线一致且非 racy 就不哈希），不一致才
// 哈希确认，touch 过但内容没变不会误报。应用是幂等的：源与副本已经一致的
// 路径直接跳过，所以同一份副本可以重新应用；重跑时新 diff 为空不覆盖
// 已有的非空 diff.patch。
func (a *App) applyBotTaskCopy(o *Orchestration, task *BotTask) {
	// 与逐文件裁决同一把锁串行写回基准工作区。
	a.copyApplyMu.Lock()
	defer a.copyApplyMu.Unlock()
	a.applyBotTaskCopyLocked(o, task)
}

func (a *App) applyBotTaskCopyLocked(o *Orchestration, task *BotTask) {
	if o == nil || task == nil || task.CopyPath == "" {
		return
	}
	start := time.Now()
	defer func() { task.ApplyElapsed = time.Since(start) }()
	if info, err := os.Lstat(task.CopyPath); err != nil || !info.IsDir() {
		// 副本目录已经不在了(被清理,或上次应用成功后自动删除):绝不能把「副本里
		// 什么都没有」当成「成员删光了所有文件」去删源。
		if task.MergeStatus != BotTaskMergeApplied {
			task.MergeStatus = BotTaskMergeConflict
			task.Error = appendError(task.Error, "任务副本已不存在，无法应用")
		}
		return
	}
	defer func() {
		if task.MergeStatus == BotTaskMergeApplied && len(task.OutOfScope) == 0 {
			_ = os.RemoveAll(task.CopyPath)
		}
	}()
	manifest := botTaskCopyManifest{Files: map[string]botTaskCopyEntry{}}
	if raw, err := os.ReadFile(filepath.Join(a.BotTaskDir(task.LeaderID, task.ID), "base.json")); err == nil {
		_ = json.Unmarshal(raw, &manifest)
	}
	if manifest.Files == nil {
		manifest.Files = map[string]botTaskCopyEntry{}
	}
	// 排除规则以应用时刻为准重新加载：CopyExclude 从项目组读，
	// .gitignore 与跟踪集合重新取（源在任务期间可能变了）。
	matcher := newCopyExcludeMatcher(o, task.Workspace)
	paths := map[string]bool{}
	// ignored 是「忽略」类别计数：落在排除路径上的变化不应用、不计越界、
	// 不进 ChangedFiles、不阻止清理，只报个数。被排除的目录在边界记 1
	// 且不深入计数（node_modules 里几万文件只记 1），文件逐个记。
	ignored := 0
	var ignoredBoundaries []string
	underIgnored := func(rel string) bool {
		for _, b := range ignoredBoundaries {
			if rel == b || strings.HasPrefix(rel, b+"/") {
				return true
			}
		}
		return false
	}
	_ = filepath.WalkDir(task.CopyPath, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		rel, rerr := filepath.Rel(task.CopyPath, path)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".ada" {
				// 宿主管辖目录（含注入的 skills/plugins）：不应用也不计数。
				return filepath.SkipDir
			}
			switch matcher.dirAction(rel) {
			case dirWalkPrune:
				if !underIgnored(rel) {
					ignored++
					ignoredBoundaries = append(ignoredBoundaries, rel)
				}
				return filepath.SkipDir
			case dirWalkShadow:
				if !underIgnored(rel) {
					ignored++
					ignoredBoundaries = append(ignoredBoundaries, rel)
				}
				// 影子下探找取反/跟踪/.env 捞回的文件；界内被排除的
				// 文件不再逐个计数。
				return nil
			}
			return nil
		}
		if matcher.excluded(rel, false) {
			if !underIgnored(rel) {
				ignored++
			}
			return nil
		}
		paths[rel] = true
		return nil
	})
	for rel := range manifest.Files {
		if matcher.excluded(rel, false) {
			// 基线文件现在落在排除路径上（规则在任务期间变了，或成员
			// 把它删了）：按忽略处理，不当删除应用。walk 已在边界
			// 计过的不重复计。
			if !paths[rel] && !underIgnored(rel) {
				if _, err := os.Lstat(filepath.Join(task.CopyPath, filepath.FromSlash(rel))); os.IsNotExist(err) {
					ignored++
				}
			}
			continue
		}
		paths[rel] = true
	}
	task.IgnoredFiles = ignored
	rels := make([]string, 0, len(paths))
	for rel := range paths {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	items := make([]*copyApplyItem, len(rels))
	for i, rel := range rels {
		base, hasBase := manifest.Files[rel]
		items[i] = &copyApplyItem{rel: rel, base: base, hasBase: hasBase}
	}

	// 阶段一（并行）：探副本侧。stat 与基线一致且非 racy 时直接复用基线
	// 哈希；新增文件没有基线，必须哈希（重命名配对/已应用判定要用）。
	_ = botTaskCopyParallel(len(items), func(i int) error {
		item := items[i]
		var basePtr *botTaskCopyEntry
		if item.hasBase {
			basePtr = &item.base
		}
		item.copyProbe = probeCopyFile(
			filepath.Join(task.CopyPath, filepath.FromSlash(item.rel)),
			basePtr, manifest.CreatedAtNs)
		return nil
	})
	hashed := 0
	for _, item := range items {
		if item.copyProbe.hashed {
			hashed++
		}
		switch {
		case item.copyProbe.state == fileUnreadable:
			// 读不出来就不知道成员做了什么：按变化+冲突处理，不能当删除。
			item.changed = true
		case item.hasBase && item.copyProbe.state == fileMissing:
			item.changed = true
		case item.hasBase && item.copyProbe.hash != item.base.Hash:
			item.changed = true
		case !item.hasBase && item.copyProbe.state == fileOK:
			item.changed = true
		}
	}

	// 阶段二（并行）：只探判定真正需要的源文件。写集外/只读/不可应用的
	// 路径不探源（diff 生成时按需读内容），和旧逻辑的判定顺序一致。
	var needSrc []*copyApplyItem
	for _, item := range items {
		if !item.changed || item.copyProbe.state == fileUnreadable {
			continue
		}
		if task.ResolvedFiles[item.rel] == ResolveSource {
			continue
		}
		if !copyTaskCanApply(item.rel, matcher) || task.ReadOnly ||
			(len(task.WriteSet) > 0 && !matchWriteSet(item.rel, task.WriteSet)) {
			continue
		}
		needSrc = append(needSrc, item)
	}
	_ = botTaskCopyParallel(len(needSrc), func(i int) error {
		item := needSrc[i]
		var basePtr *botTaskCopyEntry
		if item.hasBase {
			basePtr = &item.base
		}
		item.srcProbe = probeCopyFile(
			filepath.Join(task.Workspace, filepath.FromSlash(item.rel)),
			basePtr, manifest.CreatedAtNs)
		item.srcProbed = true
		return nil
	})
	for _, item := range needSrc {
		if item.srcProbe.hashed {
			hashed++
		}
	}
	task.HashedFiles = hashed

	// 阶段三（串行）：逐路径判定，只定动作不写回——diff 要在写回前生成，
	// 文件头标注的就是这里定下的状态。
	var conflicts, outOfScope []string
	unreadable := 0
	for _, item := range items {
		if !item.changed {
			continue
		}
		// 已裁决取源：丢弃副本改动，重新应用不再复报冲突/越界
		// （ChangedFiles 仍保留这条历史变化）。
		if task.ResolvedFiles[item.rel] == ResolveSource {
			continue
		}
		if item.copyProbe.state == fileUnreadable {
			item.status = copyDiffStatusConflict
			conflicts = append(conflicts, item.rel)
			unreadable++
			continue
		}
		if !copyTaskCanApply(item.rel, matcher) || task.ReadOnly ||
			(len(task.WriteSet) > 0 && !matchWriteSet(item.rel, task.WriteSet)) {
			item.status = copyDiffStatusOutOfScope
			outOfScope = append(outOfScope, item.rel)
			continue
		}
		src := item.srcProbe
		// 源读不出来就不知道用户有没有改过它：不能覆盖，也不能删。
		if src.state == fileUnreadable {
			item.status = copyDiffStatusConflict
			conflicts = append(conflicts, item.rel)
			unreadable++
			continue
		}
		// 源与副本一致：这一处已经应用过（重新应用时会走到这里），无事可做。
		if item.copyProbe.state == fileOK && src.state == fileOK &&
			item.copyProbe.hash == src.hash {
			continue
		}
		// 源还是基线原样才敢跟着改；源被别人动过（改过、换成了别的东西）就交给 leader 决定。
		sourceUntouched := item.hasBase && src.state == fileOK && src.hash == item.base.Hash
		switch {
		case item.copyProbe.state == fileMissing && item.hasBase:
			// 成员删除了文件。源也已经不在，说明两边都删了，结果一致。
			if src.state == fileMissing {
				continue
			}
			if !sourceUntouched {
				item.status = copyDiffStatusConflict
				conflicts = append(conflicts, item.rel)
			} else {
				item.status = copyDiffStatusApplied
				item.action = "delete"
			}
		case item.copyProbe.state == fileOK && !item.hasBase:
			// 成员新增文件；源已经有一份就是冲突。
			if src.state != fileMissing {
				item.status = copyDiffStatusConflict
				conflicts = append(conflicts, item.rel)
			} else {
				item.status = copyDiffStatusApplied
				item.action = "add"
			}
		case item.copyProbe.state == fileOK && item.hasBase:
			// 成员修改了文件；源仍是基线原样才覆盖，被用户删掉的不替它恢复。
			if !sourceUntouched {
				item.status = copyDiffStatusConflict
				conflicts = append(conflicts, item.rel)
			} else {
				item.status = copyDiffStatusApplied
				item.action = "modify"
			}
		}
	}

	// 重命名识别：删除与新增哈希相同配对。只影响 ChangedFiles 与 diff 的
	// 呈现，写回仍按删除+新增两条动作执行，判定语义不变。
	pairCopyRenames(items)
	task.ChangedFiles = copyChangedFileList(items)

	// 阶段四：写回前生成 diff.patch（源当前内容 -> 副本内容；已应用文件
	// 源==基线所以准确，冲突文件即源 vs 副本两方对比）。
	diffText, diffStats, diffStat := buildBotTaskCopyDiff(task.Workspace, task.CopyPath, items)
	diffPath := ""
	if dir := a.BotTaskDir(task.LeaderID, task.ID); dir != "" {
		diffPath = filepath.Join(dir, "diff.patch")
	}
	if diffText != "" {
		if diffPath != "" {
			_ = writeFileAtomic(diffPath, []byte(diffText))
		}
		task.DiffStat = diffStat
		task.DiffFileStats = diffStats
	} else if existing, err := os.ReadFile(diffPath); diffPath == "" || err != nil || len(existing) == 0 {
		// 本次没有待应用的差异且没有旧 diff 留档：统计一并清空。
		// 旧 diff 非空时保留它和它的统计，重跑不能把留档冲掉。
		task.DiffStat = ""
		task.DiffFileStats = nil
	}

	// 阶段五（串行）：执行写回。写失败按冲突处理，源文件尽量不动
	// （copyFile 先写临时文件再改名）。
	for _, item := range items {
		if item.action == "" {
			continue
		}
		srcPath := filepath.Join(task.Workspace, filepath.FromSlash(item.rel))
		var err error
		if item.action == "delete" {
			err = os.Remove(srcPath)
		} else {
			err = copyFile(filepath.Join(task.CopyPath, filepath.FromSlash(item.rel)), srcPath)
		}
		if err != nil {
			item.status = copyDiffStatusConflict
			conflicts = append(conflicts, item.rel)
		}
	}

	// 已裁决取副本的路径若再次冲突/越界（源在裁决后又被改），旧裁决
	// 不再覆盖新分歧：清掉记录，让它重新回到待裁决清单。
	for _, p := range append(append([]string(nil), conflicts...), outOfScope...) {
		if task.ResolvedFiles[p] == ResolveCopy {
			delete(task.ResolvedFiles, p)
		}
	}
	task.Conflicts = sortedDedupeStrings(conflicts)
	task.OutOfScope = sortedDedupeStrings(outOfScope)
	if len(task.Conflicts) > 0 {
		task.MergeStatus = BotTaskMergeConflict
	} else {
		task.MergeStatus = BotTaskMergeApplied
	}
	if unreadable > 0 {
		task.Error = appendError(task.Error, fmt.Sprintf(
			"%d 个文件读不出来或不是普通文件，无法判断改动，已按冲突处理，源文件未动", unreadable))
	}
	// 个人记忆不再从副本读回:任务进程直接写家目录里的那一份。
}

// pairCopyRenames 把「删除+新增且哈希相同」配对成重命名。items 已按路径
// 排序，配对结果确定；同哈希多个候选时按路径顺序一对一配。
func pairCopyRenames(items []*copyApplyItem) {
	var deleted, added []*copyApplyItem
	for _, item := range items {
		if !item.changed {
			continue
		}
		switch {
		case item.hasBase && item.copyProbe.state == fileMissing:
			deleted = append(deleted, item)
		case !item.hasBase && item.copyProbe.state == fileOK:
			added = append(added, item)
		}
	}
	used := make(map[*copyApplyItem]bool)
	for _, del := range deleted {
		for _, add := range added {
			if used[add] || add.copyProbe.hash != del.base.Hash {
				continue
			}
			used[add] = true
			add.renameFrom = del.rel
			del.mergedIntoRename = true
			if del.status != add.status {
				delStatus := del.status
				if delStatus == "" {
					delStatus = "already-applied"
				}
				addStatus := add.status
				if addStatus == "" {
					addStatus = "already-applied"
				}
				add.renameNote = fmt.Sprintf(
					"rename 两半状态不一致：删除 %s 为 %s，新增 %s 为 %s",
					del.rel, delStatus, add.rel, addStatus)
			}
			break
		}
	}
}

// copyChangedFileList 生成改动清单：副本相对基线的全部变化（含冲突与
// 越界），重命名记为 "old -> new" 一条，排序去重。
func copyChangedFileList(items []*copyApplyItem) []string {
	var out []string
	for _, item := range items {
		if !item.changed || item.mergedIntoRename {
			continue
		}
		if item.renameFrom != "" {
			out = append(out, item.renameFrom+" -> "+item.rel)
		} else {
			out = append(out, item.rel)
		}
	}
	return sortedDedupeStrings(out)
}

// copyTaskCanApply 判断副本路径的改动能不能应用回源。.ada/ 是宿主管辖
// （记忆/技能/插件/MCP），永远不回写，否则成员任务可以悄悄改掉别人的
// 技能和插件；排除路径上的变化在收集阶段已归入「忽略」，这里再挡一层
// 是防判定口径漂移。
func copyTaskCanApply(rel string, matcher *copyExcludeMatcher) bool {
	rel = filepath.ToSlash(rel)
	if strings.HasPrefix(rel, ".ada/") || rel == ".ada" {
		return false
	}
	if matcher != nil && matcher.excluded(rel, false) {
		return false
	}
	return true
}

func matchWriteSet(rel string, patterns []string) bool {
	rel = filepath.ToSlash(rel)
	for _, raw := range patterns {
		p := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
		if p == "" {
			continue
		}
		if strings.HasSuffix(p, "/**") {
			if strings.HasPrefix(rel, strings.TrimSuffix(p, "**")) {
				return true
			}
			continue
		}
		if strings.ContainsAny(p, "*?[") {
			if ok, _ := filepath.Match(filepath.FromSlash(p), filepath.FromSlash(rel)); ok {
				return true
			}
			continue
		}
		if rel == p || strings.HasPrefix(rel, strings.TrimSuffix(p, "/")+"/") {
			return true
		}
	}
	return false
}

// mergeMemoryJSON 按 records[].id/updatedAt 合并两份 memory-helper 文件。
func mergeMemoryJSON(base, extra []byte) []byte {
	var b, e map[string]any
	_ = json.Unmarshal(base, &b)
	_ = json.Unmarshal(extra, &e)
	if e == nil {
		return base
	}
	if b == nil {
		return extra
	}
	records := map[string]map[string]any{}
	order := []string{}
	add := func(doc map[string]any) {
		list, _ := doc["records"].([]any)
		for _, item := range list {
			rec, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := rec["id"].(string)
			if id == "" {
				continue
			}
			old, exists := records[id]
			if !exists {
				records[id] = rec
				order = append(order, id)
				continue
			}
			if strOf(rec["updatedAt"]) > strOf(old["updatedAt"]) {
				records[id] = rec
			}
		}
	}
	add(b)
	add(e)
	out := make([]any, 0, len(order))
	for _, id := range order {
		out = append(out, records[id])
	}
	result := map[string]any{"version": 1, "records": out}
	if ts := strOf(e["updatedAt"]); ts != "" {
		result["updatedAt"] = ts
	} else {
		result["updatedAt"] = strOf(b["updatedAt"])
	}
	body, _ := json.MarshalIndent(result, "", "  ")
	return body
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func sortedDedupeStrings(in []string) []string {
	out := dedupeStrings(in)
	sort.Strings(out)
	return out
}

// copyFile 复制文件并保留源文件的权限位与 mtime（先写临时文件再改名，
// 写一半失败不会留下截断的目标文件）。
func copyFile(src, dst string) error {
	_, err := copyFileInternal(src, dst, false)
	return err
}

// copyFileHashed 边复制边哈希，源只读一遍；返回的条目即基线 manifest 条目。
func copyFileHashed(src, dst string) (botTaskCopyEntry, error) {
	return copyFileInternal(src, dst, true)
}

func copyFileInternal(src, dst string, hash bool) (botTaskCopyEntry, error) {
	var entry botTaskCopyEntry
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return entry, err
	}
	in, err := os.Open(src)
	if err != nil {
		return entry, err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return entry, err
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return entry, err
	}
	var w io.Writer = out
	h := sha256.New()
	if hash {
		botTaskCopyHashCalls.Add(1)
		w = io.MultiWriter(out, h)
	}
	written, copyErr := io.Copy(w, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return entry, copyErr
		}
		return entry, closeErr
	}
	// 权限位与 mtime 在改名之前落到临时文件上，目标文件一出现就是对的。
	// Windows 上 Chmod 只影响只读位，执行位本就不存在。
	if err := os.Chmod(tmp, info.Mode().Perm()); err != nil {
		_ = os.Remove(tmp)
		return entry, err
	}
	if err := os.Chtimes(tmp, info.ModTime(), info.ModTime()); err != nil {
		_ = os.Remove(tmp)
		return entry, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return entry, err
	}
	entry = botTaskCopyEntry{
		Size:      written,
		ModTimeNs: info.ModTime().UnixNano(),
		Mode:      uint32(info.Mode().Perm()),
	}
	if hash {
		entry.Hash = hex.EncodeToString(h.Sum(nil))
	}
	return entry, nil
}

// copyTree 并行复制整棵树，保留每个文件的权限位与 mtime；符号链接与
// 非普通文件跳过，空目录保留。
func copyTree(src, dst string) error {
	type treeItem struct{ srcPath, dstPath string }
	var items []treeItem
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return err
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil || rel == "." {
			return rerr
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		items = append(items, treeItem{srcPath: path, dstPath: target})
		return nil
	})
	if err != nil {
		return err
	}
	return botTaskCopyParallel(len(items), func(i int) error {
		return copyFile(items[i].srcPath, items[i].dstPath)
	})
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	botTaskCopyHashCalls.Add(1)
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// fileState 是应用判定时某个路径的状态。
type fileState int

const (
	// fileMissing：路径确实不存在。
	fileMissing fileState = iota
	// fileOK：是普通文件，读得出内容哈希。
	fileOK
	// fileUnreadable：路径存在但读不了，或者不是普通文件（目录、符号链接）。
	fileUnreadable
)

// copyFileProbe 是一次文件探测的结果。hashed 表示这次真的读文件算了哈希
// （stat 预筛命中时为 false，hash 直接复用基线哈希）。
type copyFileProbe struct {
	state  fileState
	hash   string
	size   int64
	hashed bool
}

// probeCopyFile 探测一个路径的状态与内容哈希。base 非空且 stat 与基线
// 一致、非 racy 时不读文件；否则哈希确认。
//
// 只有「确实不存在」才算缺失。存在但读不出（被别的进程占着、权限不足）或者类型变了
// （文件被换成了目录）一律算读不出：把它们当成「不存在」，应用逻辑就会去删除或覆盖
// 源目录里的文件。
func probeCopyFile(path string, base *botTaskCopyEntry, createdAtNs int64) copyFileProbe {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return copyFileProbe{state: fileMissing}
		}
		return copyFileProbe{state: fileUnreadable}
	}
	if !info.Mode().IsRegular() {
		return copyFileProbe{state: fileUnreadable, size: info.Size()}
	}
	probe := copyFileProbe{state: fileOK, size: info.Size()}
	if base != nil && statMatchesBase(info.Size(), info.ModTime().UnixNano(), *base, createdAtNs) {
		probe.hash = base.Hash
		return probe
	}
	hash, herr := hashFile(path)
	if herr != nil {
		return copyFileProbe{state: fileUnreadable, size: info.Size()}
	}
	probe.hash = hash
	probe.hashed = true
	return probe
}

// fileStateOf 判断路径的状态并算出内容哈希（无基线，总是哈希）。
func fileStateOf(path string) (fileState, string) {
	probe := probeCopyFile(path, nil, 0)
	return probe.state, probe.hash
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// formatCopyBytes 把字节数格式化成 result.md 里的一行统计。
func formatCopyBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
