package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	MaxTeamCopyFiles = 20000
	MaxTeamCopyBytes = 500 << 20
)

var teamCopySkipDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true, "build": true, "bin": true,
	"target": true, ".venv": true, "__pycache__": true,
	// 新版临时目录只使用 .ada_tmp；旧目录继续排除，避免升级前留下的任务副本噪声。
	WorkspaceTempDirName: true, ".ada-tmp": true,
}

type teamCopyEntry struct {
	Size int64  `json:"size"`
	Hash string `json:"hash"`
}

type teamCopyManifest struct {
	Source string                   `json:"source"`
	Files  map[string]teamCopyEntry `json:"files"`
}

func teamCopyExcluded(name string) bool {
	return teamCopySkipDirs[name]
}

// createTeamTaskCopy 把团队基准工作区复制成任务副本，并记录基线 manifest。
//
// 排除 .ada/（个人记忆/技能单独处理）、.git/ 与常见构建目录；超过文件/字节
// 上限时拒绝，不静默截断。
func (a *App) createTeamTaskCopy(t *Team, task *TeamTask) error {
	if t == nil || task == nil {
		return fmt.Errorf("项目组或任务不存在")
	}
	src := t.Workspace
	dst := a.TeamCopyDir(t.ID, task.ID)
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("清理旧任务副本失败: %w", err)
	}
	manifest := teamCopyManifest{Source: src, Files: map[string]teamCopyEntry{}}
	var files int
	var bytes int64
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
		name := d.Name()
		if d.IsDir() {
			if path == src {
				return nil
			}
			if name == ".ada" || teamCopyExcluded(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		files++
		bytes += info.Size()
		if files > MaxTeamCopyFiles {
			return fmt.Errorf("任务副本文件数超过上限 %d", MaxTeamCopyFiles)
		}
		if bytes > MaxTeamCopyBytes {
			return fmt.Errorf("任务副本超过上限 %d MiB", MaxTeamCopyBytes>>20)
		}
		if err := copyFile(filepath.Join(src, filepath.FromSlash(rel)), filepath.Join(dst, filepath.FromSlash(rel))); err != nil {
			return err
		}
		hash, herr := hashFile(filepath.Join(src, filepath.FromSlash(rel)))
		if herr != nil {
			return herr
		}
		manifest.Files[rel] = teamCopyEntry{Size: info.Size(), Hash: hash}
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(dst)
		return err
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
	if err := writeFileAtomic(filepath.Join(a.TeamTaskDir(t.ID, task.ID), "base.json"), body); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	task.CopyPath = dst
	task.Isolation = TeamIsolationCopy
	return nil
}

// snapshotSharedTaskBase 为 shared 任务记录基线；任务结束用同一份 manifest 做变化检测。
func (a *App) snapshotSharedTaskBase(t *Team, task *TeamTask) error {
	files, err := collectTeamWorkspaceManifest(t.Workspace)
	if err != nil {
		return err
	}
	manifest := teamCopyManifest{Source: t.Workspace, Files: files}
	body, _ := json.MarshalIndent(manifest, "", "  ")
	return writeFileAtomic(filepath.Join(a.TeamTaskDir(t.ID, task.ID), "base.json"), body)
}

func (a *App) checkSharedTaskChanges(t *Team, task *TeamTask) {
	if t == nil || task == nil {
		return
	}
	base := teamCopyManifest{Files: map[string]teamCopyEntry{}}
	if raw, err := os.ReadFile(filepath.Join(a.TeamTaskDir(t.ID, task.ID), "base.json")); err == nil {
		_ = json.Unmarshal(raw, &base)
	}
	if base.Files == nil {
		base.Files = map[string]teamCopyEntry{}
	}
	now, err := collectTeamWorkspaceManifest(t.Workspace)
	if err != nil {
		task.Error = appendError(task.Error, "共享任务变化检测失败: "+err.Error())
		return
	}
	all := map[string]bool{}
	for p := range base.Files {
		all[p] = true
	}
	for p := range now {
		all[p] = true
	}
	var changed []string
	for p := range all {
		if base.Files[p] == now[p] {
			continue
		}
		changed = append(changed, p)
	}
	task.ChangedFiles = dedupeStrings(changed)
	if len(task.ChangedFiles) == 0 {
		task.MergeStatus = TeamMergeNoChange
		return
	}
	for _, p := range task.ChangedFiles {
		if task.ReadOnly || (len(task.WriteSet) > 0 && !matchTeamWriteSet(p, task.WriteSet)) {
			task.OutOfScope = append(task.OutOfScope, p)
		}
	}
	task.OutOfScope = dedupeStrings(task.OutOfScope)
	task.MergeStatus = TeamMergeApplied
}

func appendError(old, add string) string {
	if strings.TrimSpace(old) == "" {
		return add
	}
	return old + "\n" + add
}

func collectTeamWorkspaceManifest(root string) (map[string]teamCopyEntry, error) {
	files := map[string]teamCopyEntry{}
	var count int
	var bytes int64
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
			if rel == ".ada" || strings.HasPrefix(rel, ".ada/") || teamCopyExcluded(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		count++
		bytes += info.Size()
		if count > MaxTeamCopyFiles {
			return fmt.Errorf("工作区文件数超过上限 %d", MaxTeamCopyFiles)
		}
		if bytes > MaxTeamCopyBytes {
			return fmt.Errorf("工作区超过上限 %d MiB", MaxTeamCopyBytes>>20)
		}
		hash, herr := hashFile(path)
		if herr != nil {
			return herr
		}
		files[rel] = teamCopyEntry{Size: info.Size(), Hash: hash}
		return nil
	})
	return files, err
}

// applyTeamTaskCopy 把任务副本的改动应用回团队基准工作区。
//
// 文件级三方判定：源仍是基线原样 → 应用；源也被改 → 冲突，源文件不动；
// 任何一侧读不出来（被占用、权限不足、文件被换成了目录）→ 同样按冲突处理。
// 只有「确实不存在」才算删除或新增：读不出来的路径当成不存在，应用逻辑就会去
// 删除或覆盖源目录里的文件。
//
// 应用是幂等的：源与副本已经一致的路径直接跳过，所以同一份副本可以重新应用。
func (a *App) applyTeamTaskCopy(t *Team, task *TeamTask) {
	if t == nil || task == nil || task.CopyPath == "" {
		return
	}
	if info, err := os.Lstat(task.CopyPath); err != nil || !info.IsDir() {
		// 副本目录已经不在了(被清理,或上次应用成功后自动删除):绝不能把「副本里
		// 什么都没有」当成「成员删光了所有文件」去删源。
		if task.MergeStatus != TeamMergeApplied {
			task.MergeStatus = TeamMergeConflict
			task.Error = appendError(task.Error, "任务副本已不存在，无法应用")
		}
		return
	}
	defer func() {
		if task.MergeStatus == TeamMergeApplied && len(task.OutOfScope) == 0 {
			_ = os.RemoveAll(task.CopyPath)
		}
	}()
	manifest := teamCopyManifest{Files: map[string]teamCopyEntry{}}
	if raw, err := os.ReadFile(filepath.Join(a.TeamTaskDir(t.ID, task.ID), "base.json")); err == nil {
		_ = json.Unmarshal(raw, &manifest)
	}
	if manifest.Files == nil {
		manifest.Files = map[string]teamCopyEntry{}
	}
	changed := map[string]bool{}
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
			if strings.HasPrefix(rel, ".ada") || teamCopyExcluded(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		changed[rel] = true
		return nil
	})
	for rel := range manifest.Files {
		changed[rel] = true
	}
	var conflicts, outOfScope []string
	unreadable := 0
	for rel := range changed {
		base, hasBase := manifest.Files[rel]
		copyPath := filepath.Join(task.CopyPath, filepath.FromSlash(rel))
		srcPath := filepath.Join(t.Workspace, filepath.FromSlash(rel))
		copyState, copyHash := fileStateOf(copyPath)
		// 副本读不出来就不知道成员做了什么：不能当成「成员删了文件」去删源。
		if copyState == fileUnreadable {
			conflicts = append(conflicts, rel)
			unreadable++
			continue
		}
		// 副本没改的文件不算本次改动，也不应因为写集被报成越界。
		if hasBase && copyState == fileOK && copyHash == base.Hash {
			continue
		}
		// 基线里没有、副本里也没有：与本次无关。
		if !hasBase && copyState == fileMissing {
			continue
		}
		if !teamTaskCanApply(rel) {
			outOfScope = append(outOfScope, rel)
			continue
		}
		if task.ReadOnly {
			outOfScope = append(outOfScope, rel)
			continue
		}
		if len(task.WriteSet) > 0 && !matchTeamWriteSet(rel, task.WriteSet) {
			outOfScope = append(outOfScope, rel)
			continue
		}
		srcState, srcHash := fileStateOf(srcPath)
		// 源读不出来就不知道用户有没有改过它：不能覆盖，也不能删。
		if srcState == fileUnreadable {
			conflicts = append(conflicts, rel)
			unreadable++
			continue
		}
		// 源与副本一致：这一处已经应用过（重新应用时会走到这里），无事可做。
		if copyState == fileOK && srcState == fileOK && copyHash == srcHash {
			continue
		}
		// 源还是基线原样才敢跟着改；源被别人动过（改过、换成了别的东西）就交给 leader 决定。
		sourceUntouched := hasBase && srcState == fileOK && srcHash == base.Hash
		switch {
		case copyState == fileMissing && hasBase:
			// 成员删除了文件。源也已经不在，说明两边都删了，结果一致。
			if srcState == fileMissing {
				continue
			}
			if !sourceUntouched {
				conflicts = append(conflicts, rel)
			} else if err := os.Remove(srcPath); err != nil {
				conflicts = append(conflicts, rel)
			}
		case copyState == fileOK && !hasBase:
			// 成员新增文件；源已经有一份就是冲突。
			if srcState != fileMissing {
				conflicts = append(conflicts, rel)
			} else if err := copyFile(copyPath, srcPath); err != nil {
				conflicts = append(conflicts, rel)
			}
		case copyState == fileOK && hasBase:
			// 成员修改了文件；源仍是基线原样才覆盖，被用户删掉的不替它恢复。
			if !sourceUntouched {
				conflicts = append(conflicts, rel)
			} else if err := copyFile(copyPath, srcPath); err != nil {
				conflicts = append(conflicts, rel)
			}
		}
	}
	task.Conflicts = dedupeStrings(conflicts)
	task.OutOfScope = dedupeStrings(outOfScope)
	if len(task.Conflicts) > 0 {
		task.MergeStatus = TeamMergeConflict
	} else {
		task.MergeStatus = TeamMergeApplied
	}
	if unreadable > 0 {
		task.Error = appendError(task.Error, fmt.Sprintf(
			"%d 个文件读不出来或不是普通文件，无法判断改动，已按冲突处理，源文件未动", unreadable))
	}
	// 个人记忆不再从副本读回:任务进程直接写家目录里的那一份。
}

func teamTaskCanApply(rel string) bool {
	rel = filepath.ToSlash(rel)
	// .ada/ 是宿主管辖（记忆/技能/插件/MCP）；任务副本的改动不回写这里，
	// 否则成员任务可以悄悄改掉别人的技能和插件。
	if strings.HasPrefix(rel, ".ada/") || rel == ".ada" {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if teamCopyExcluded(part) {
			return false
		}
	}
	return true
}

func matchTeamWriteSet(rel string, patterns []string) bool {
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

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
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
		return copyFile(path, target)
	})
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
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

// fileStateOf 判断路径的状态并算出内容哈希。
//
// 只有「确实不存在」才算缺失。存在但读不出（被别的进程占着、权限不足）或者类型变了
// （文件被换成了目录）一律算读不出：把它们当成「不存在」，应用逻辑就会去删除或覆盖
// 源目录里的文件。
func fileStateOf(path string) (fileState, string) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fileMissing, ""
		}
		return fileUnreadable, ""
	}
	if !info.Mode().IsRegular() {
		return fileUnreadable, ""
	}
	hash, err := hashFile(path)
	if err != nil {
		return fileUnreadable, ""
	}
	return fileOK, hash
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
