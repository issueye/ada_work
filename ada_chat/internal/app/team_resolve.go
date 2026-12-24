package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 逐文件裁决动作。copy=取副本（强制写回源，绕过写集）、source=取源
// （丢弃副本改动）、skip=暂不处理（不记录，仍留在待裁决清单里）。
const (
	TeamResolveCopy   = "copy"
	TeamResolveSource = "source"
	TeamResolveSkip   = "skip"
)

// TeamResolveResult 是逐文件裁决后的剩余现场，leader 通道与界面共用。
type TeamResolveResult struct {
	TaskID      int               `json:"taskId"`
	MergeStatus string            `json:"mergeStatus"`
	Conflicts   []string          `json:"conflicts,omitempty"`
	OutOfScope  []string          `json:"outOfScope,omitempty"`
	Resolved    map[string]string `json:"resolved,omitempty"`
}

// TeamTaskResolveFiles 对任务副本的冲突/写集外文件逐个裁决。
//
// 校验先于执行：动作非法、路径不在当前 Conflicts ∪ OutOfScope 里、
// .ada/** 或硬排除路径，整批报错列明且不执行任何一条。执行阶段逐文件
// 错误聚合返回，成功的照常生效并记进 task.ResolvedFiles；之后重新应用
// 尊重已裁决（source 不再复报，copy 已应用幂等跳过）。
//
// 与自动应用同一把 teamApplyMu 串行：任务/项目组状态归 UI 线程所有，
// 界面与 leader RPC 都经 OnUI 进来，这把锁防的是应用与裁决在任何
// goroutine 上交叉写源文件。
func (a *App) TeamTaskResolveFiles(teamID, taskID int, decisions map[string]string) (*TeamResolveResult, error) {
	a.teamApplyMu.Lock()
	defer a.teamApplyMu.Unlock()

	team := a.TeamByID(teamID)
	if team == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	task := a.TeamTaskByID(taskID)
	if task == nil || task.TeamID != teamID {
		return nil, fmt.Errorf("任务不存在或不属于这个项目组")
	}
	if task.Status == TeamTaskQueued || task.Status == TeamTaskRunning {
		return nil, fmt.Errorf("任务还在执行，结束后再裁决冲突文件")
	}
	if task.ReadOnly {
		return nil, fmt.Errorf("只读任务不保留副本，没有可裁决的文件")
	}
	if task.CopyPath == "" {
		return nil, fmt.Errorf("这个任务没有副本现场（shared 模式或副本已清理）")
	}
	if info, err := os.Lstat(task.CopyPath); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("任务副本已不存在，无法裁决")
	}
	if len(decisions) == 0 {
		return nil, fmt.Errorf("没有要裁决的文件")
	}

	pending := make(map[string]bool, len(task.Conflicts)+len(task.OutOfScope))
	for _, p := range task.Conflicts {
		pending[p] = true
	}
	for _, p := range task.OutOfScope {
		pending[p] = true
	}
	matcher := newTeamExcludeMatcher(team)

	// 阶段一：整批校验，任一不合法就不执行任何一条。
	paths := make([]string, 0, len(decisions))
	for p := range decisions {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var invalid []string
	for _, p := range paths {
		action := decisions[p]
		rel := filepath.ToSlash(strings.TrimSpace(p))
		switch {
		case action != TeamResolveCopy && action != TeamResolveSource && action != TeamResolveSkip:
			invalid = append(invalid, fmt.Sprintf("%s：动作 %q 不合法（copy/source/skip）", p, action))
		case rel == "" || rel == "." || filepath.IsAbs(p) || strings.HasPrefix(rel, "/") ||
			rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../"):
			invalid = append(invalid, fmt.Sprintf("%s：路径不合法", p))
		case rel == ".ada" || strings.HasPrefix(rel, ".ada/"):
			invalid = append(invalid, fmt.Sprintf("%s：.ada/ 是宿主管辖目录，永远不回写", p))
		case func() bool { _, layer := matcher.decide(rel, false); return layer == excludeLayerHard }():
			invalid = append(invalid, fmt.Sprintf("%s：落在硬排除路径上，不能应用", p))
		case !pending[rel]:
			invalid = append(invalid, fmt.Sprintf("%s：不在当前冲突/写集外清单里", p))
		}
	}
	if len(invalid) > 0 {
		return nil, fmt.Errorf("裁决未执行：%s", strings.Join(invalid, "；"))
	}

	// 阶段二：逐文件执行（路径排序，结果确定）。skip 不记录、不动清单。
	if task.ResolvedFiles == nil {
		task.ResolvedFiles = map[string]string{}
	}
	var errs []error
	var record []string
	for _, p := range paths {
		rel := filepath.ToSlash(strings.TrimSpace(p))
		switch decisions[p] {
		case TeamResolveSkip:
			continue
		case TeamResolveSource:
			task.ResolvedFiles[rel] = TeamResolveSource
			record = append(record, rel+"：取源（丢弃副本改动）")
		case TeamResolveCopy:
			if err := applyResolvedCopyFile(team, task, rel); err != nil {
				errs = append(errs, fmt.Errorf("%s：%w", rel, err))
				continue
			}
			task.ResolvedFiles[rel] = TeamResolveCopy
			record = append(record, rel+"：取副本（已写回基准工作区）")
		}
	}
	if len(record) > 0 {
		remaining := func(list []string) []string {
			var out []string
			for _, p := range list {
				if _, done := task.ResolvedFiles[p]; !done {
					out = append(out, p)
				}
			}
			return out
		}
		task.Conflicts = remaining(task.Conflicts)
		task.OutOfScope = remaining(task.OutOfScope)
		if len(task.Conflicts) > 0 {
			task.MergeStatus = TeamMergeConflict
		} else {
			// 沿用自动应用语义：无冲突即 applied；仅剩写集外时副本保留。
			task.MergeStatus = TeamMergeApplied
		}
		if len(task.Conflicts) == 0 && len(task.OutOfScope) == 0 {
			_ = os.RemoveAll(task.CopyPath)
		}
		a.appendTeamResolveRecord(team, task, record)
		a.persist()
		a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
	}
	result := &TeamResolveResult{
		TaskID:      task.ID,
		MergeStatus: task.MergeStatus,
		Conflicts:   append([]string(nil), task.Conflicts...),
		OutOfScope:  append([]string(nil), task.OutOfScope...),
		Resolved:    map[string]string{},
	}
	for p, action := range task.ResolvedFiles {
		result.Resolved[p] = action
	}
	if len(errs) > 0 {
		return result, errors.Join(errs...)
	}
	return result, nil
}

// applyResolvedCopyFile 把副本里一个文件的当前状态强制写回源：副本有
// 文件则覆盖/新建（保留权限/mtime），副本已删则删源文件。副本读不出/
// 非普通文件时报错且绝不删源；源是目录等非普通文件时也不动它。
func applyResolvedCopyFile(team *Team, task *TeamTask, rel string) error {
	copyPath := filepath.Join(task.CopyPath, filepath.FromSlash(rel))
	srcPath := filepath.Join(team.Workspace, filepath.FromSlash(rel))
	probe := probeTeamFile(copyPath, nil, 0)
	switch probe.state {
	case fileUnreadable:
		return fmt.Errorf("副本文件读不出来或不是普通文件，未动源文件")
	case fileMissing:
		srcProbe := probeTeamFile(srcPath, nil, 0)
		if srcProbe.state == fileUnreadable {
			return fmt.Errorf("源路径不是普通文件，未删除")
		}
		if srcProbe.state == fileMissing {
			return nil
		}
		return os.Remove(srcPath)
	default:
		return copyFile(copyPath, srcPath)
	}
}

// appendTeamResolveRecord 把裁决记录追加到任务 result.md，不覆盖原结果。
func (a *App) appendTeamResolveRecord(team *Team, task *TeamTask, record []string) {
	dir := a.TeamTaskDir(team.ID, task.ID)
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "result.md")
	existing, _ := os.ReadFile(path)
	body := strings.TrimRight(string(existing), "\n")
	if body != "" {
		body += "\n"
	}
	body += fmt.Sprintf("\n逐文件裁决（%s）：\n- %s\n",
		a.now().Format(time.RFC3339), strings.Join(record, "\n- "))
	_ = writeFileAtomic(path, []byte(body))
}
