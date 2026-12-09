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
	"target": true, ".venv": true, "__pycache__": true, ".ada-tmp": true,
}

type teamCopyEntry struct {
	Size int64  `json:"size"`
	Hash string `json:"hash"`
}

type teamCopyManifest struct {
	Source string                   `json:"source"`
	Files  map[string]teamCopyEntry `json:"files"`
}

func teamTaskDir(t *Team, taskID int) string {
	return filepath.Join(teamMemoryDir(t), "tasks", fmt.Sprintf("%d", taskID))
}

func teamTaskCopyDir(t *Team, taskID int) string {
	return filepath.Join(teamMemoryDir(t), "copies", fmt.Sprintf("task-%d", taskID))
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
	dst := teamTaskCopyDir(t, task.ID)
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
	// skills 单独复制：.ada 被整体排除，但技能要能在任务里被发现。
	if srcSkills := filepath.Join(src, ".ada", "skills"); dirExists(srcSkills) {
		if err := copyTree(srcSkills, filepath.Join(dst, ".ada", "skills")); err != nil {
			_ = os.RemoveAll(dst)
			return err
		}
	}
	// 机器人私有技能同理：副本里看不到自己的私有技能，任务中的 skill_list 会少东西。
	// 整棵复制（含其它机器人的子目录）：副本不该因为「我是谁」而看不到已装载的技能。
	if srcBotSkills := BotSkillRoot(src); dirExists(srcBotSkills) {
		if err := copyTree(srcBotSkills, BotSkillRoot(dst)); err != nil {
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
	// 个人记忆物化到任务工作区；任务结束后再合并回权威文件。
	private := teamPersonalMemoryPath(t, task.BotID)
	if data, rerr := os.ReadFile(private); rerr == nil {
		if err := writeFileAtomic(filepath.Join(dst, ".ada", "memory.json"), data); err != nil {
			_ = os.RemoveAll(dst)
			return err
		}
	}
	// MCP 配置物化到副本；任务里的 mcp-client 不能去读团队基准目录。
	if data, rerr := os.ReadFile(filepath.Join(src, ".ada", "mcp.json")); rerr == nil {
		if err := writeFileAtomic(filepath.Join(dst, ".ada", "mcp.json"), data); err != nil {
			_ = os.RemoveAll(dst)
			return err
		}
	}
	body, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeFileAtomic(filepath.Join(teamTaskDir(t, task.ID), "base.json"), body); err != nil {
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
	return writeFileAtomic(filepath.Join(teamTaskDir(t, task.ID), "base.json"), body)
}

func (a *App) checkSharedTaskChanges(t *Team, task *TeamTask) {
	if t == nil || task == nil {
		return
	}
	base := teamCopyManifest{Files: map[string]teamCopyEntry{}}
	if raw, err := os.ReadFile(filepath.Join(teamTaskDir(t, task.ID), "base.json")); err == nil {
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
// 文件级三方判定：基线未变 → 应用；源也被改 → 冲突，源文件不动。
func (a *App) applyTeamTaskCopy(t *Team, task *TeamTask) {
	if t == nil || task == nil || task.CopyPath == "" {
		return
	}
	defer func() {
		if task.MergeStatus == TeamMergeApplied && len(task.OutOfScope) == 0 {
			_ = os.RemoveAll(task.CopyPath)
		}
	}()
	manifest := teamCopyManifest{Files: map[string]teamCopyEntry{}}
	if raw, err := os.ReadFile(filepath.Join(teamTaskDir(t, task.ID), "base.json")); err == nil {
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
	for rel := range changed {
		base, hasBase := manifest.Files[rel]
		copyPath := filepath.Join(task.CopyPath, filepath.FromSlash(rel))
		srcPath := filepath.Join(t.Workspace, filepath.FromSlash(rel))
		copyHash, copyExists := hashFileIfExists(copyPath)
		srcHash, srcExists := hashFileIfExists(srcPath)
		// 副本没改的文件不算本次改动，也不应因为写集被报成越界。
		if hasBase && copyExists && copyHash == base.Hash {
			continue
		}
		if !hasBase && !copyExists {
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
		switch {
		case !copyExists && hasBase:
			// 成员删除了文件。
			if !srcExists || srcHash == base.Hash {
				if srcExists {
					_ = os.Remove(srcPath)
				}
			} else {
				conflicts = append(conflicts, rel)
			}
		case copyExists && !hasBase:
			// 成员新增文件。
			if srcExists {
				conflicts = append(conflicts, rel)
			} else {
				if err := copyFile(copyPath, srcPath); err != nil {
					conflicts = append(conflicts, rel)
				}
			}
		case copyExists && hasBase:
			if !srcExists || srcHash == base.Hash {
				if err := copyFile(copyPath, srcPath); err != nil {
					conflicts = append(conflicts, rel)
				}
			} else {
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
	a.syncPersonalMemoryFromCopy(t, task)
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

func (a *App) syncPersonalMemoryFromCopy(t *Team, task *TeamTask) {
	copyPath := filepath.Join(task.CopyPath, ".ada", "memory.json")
	copyRaw, err := os.ReadFile(copyPath)
	if err != nil {
		return
	}
	privatePath := teamPersonalMemoryPath(t, task.BotID)
	privateRaw, _ := os.ReadFile(privatePath)
	merged := mergeMemoryJSON(privateRaw, copyRaw)
	if len(merged) > 0 {
		_ = writeFileAtomic(privatePath, merged)
	}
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

func hashFileIfExists(path string) (string, bool) {
	hash, err := hashFile(path)
	if err != nil {
		return "", false
	}
	return hash, true
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
