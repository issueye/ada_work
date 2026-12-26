package app

// 文件化任务工作台（批 D）：长任务的四文件 plan/notes/errors/deliverable。
//
// 借鉴 Manus 三文件的「文件即工作记忆」，思路自研：机器人模式接下改动/
// 分析类长任务时，宿主在机器人家目录 data/tasks/session-<会话 id>/ 建
// 任务目录（不进用户仓库，不污染项目；data/ 已在 fs 可写白名单，模型可
// 直接读写）。四文件分工：
//   - plan.md：宿主维护的快照——任务契约 + plan 步骤/证据，勿手改；
//   - notes.md：模型的过程笔记（发现、决定、待确认），临时过程只进这里；
//   - errors.md：模型记的错误与绕法（同类错误不要重犯）；
//   - deliverable.md：交付物与已完成证据，宿主在轮次结束时追加核对结果，
//     模型也可补产物路径。
//
// 与长期记忆的边界：回顾只沉淀稳定事实与可复用做法进记忆块/Store/技能；
// 临时过程、进度、一次性错误进任务文件，不进长期记忆（回顾提示词与
// memory_write 说明同口径，宿主容量规则兜底）。
//
// 恢复：上下文压缩后模型按每轮 preamble 的路径重读四文件（宿主感知不到
// 压缩事件，这是明示边界）；新会话/宿主重启后宿主把最近任务摘要（目标、
// 已完成步与证据、未完成步、目录）随记忆块一起注入，先恢复状态再继续，
// 已完成证据明示不要重做。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TaskWorkbenchFiles 是四文件名（顺序即阅读顺序）。
var TaskWorkbenchFiles = []string{"plan.md", "notes.md", "errors.md", "deliverable.md"}

// BotTasksDir 返回机器人任务工作台根（data/tasks/）。
func (a *App) BotTasksDir(botID int) string {
	return homePath(a.BotDataDir(botID), "tasks")
}

// TaskWorkbenchDir 返回某会话的任务目录。
func (a *App) TaskWorkbenchDir(botID, sessionID int) string {
	if sessionID <= 0 {
		return ""
	}
	return homePath(a.BotTasksDir(botID), "session-"+itoa(sessionID))
}

// ensureTaskWorkbench 为机器人模式长任务建四文件（已存在不覆盖模型内容，
// plan.md 快照除外）。纯答复类不建——一问一答不需要工作台。
// 返回目录；不建时返回空串。失败只返回空串不阻断任务（与 Run 日志同口径）。
func (a *App) ensureTaskWorkbench(s *Session, brief *TaskBrief) string {
	if s == nil || brief == nil || brief.Kind == "answer" {
		return ""
	}
	dir := a.TaskWorkbenchDir(s.BotID, s.ID)
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	seed := map[string]string{
		"notes.md":       "# 过程笔记\n\n<!-- 临时过程、发现与决定记这里，不进长期记忆。压缩/重启后先读本文件恢复上下文。 -->\n",
		"errors.md":      "# 错误与绕法\n\n<!-- 一次性错误、失败尝试与绕法记这里；可复用的教训由回顾沉淀进记忆/技能。 -->\n",
		"deliverable.md": "# 交付物与已完成证据\n\n<!-- 产物路径、验证命令与结果记这里；已完成项不要重做。宿主在轮次结束时追加契约核对。 -->\n",
	}
	for name, body := range seed {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			_ = writeFileAtomic(path, []byte(body))
		}
	}
	a.syncWorkbenchPlan(s, brief)
	// task 记忆块同步当前任务摘要：新会话先从块里知道在干什么、去哪读。
	goal := Clip(brief.Goal, 120)
	_, _ = a.AppendMemoryBlock(s.BotID, BlockTask,
		"当前任务："+goal+"；工作台 data/tasks/session-"+itoa(s.ID)+"（plan/notes/errors/deliverable）",
		"宿主", 4, "current-task")
	return dir
}

// syncWorkbenchPlan 重写 plan.md 快照：契约 + 当前 plan 步骤/证据。
// 目录不存在（纯答复/未建工作台）时什么都不做。
func (a *App) syncWorkbenchPlan(s *Session, brief *TaskBrief) {
	if s == nil {
		return
	}
	dir := a.TaskWorkbenchDir(s.BotID, s.ID)
	if dir == "" {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	if brief == nil {
		// 从会话最近一条契约取（plan 更新时本轮契约在消息上）。
		for i := len(s.Messages) - 1; i >= 0; i-- {
			if s.Messages[i] != nil && s.Messages[i].Brief != nil {
				brief = s.Messages[i].Brief
				break
			}
		}
	}
	var b strings.Builder
	b.WriteString("# 任务计划\n\n<!-- 宿主维护的快照（契约+plan），勿手改，改动会被覆盖；过程记 notes.md。 -->\n\n")
	if brief != nil {
		b.WriteString("目标：" + brief.Goal + "\n\n")
		for _, it := range brief.Deliverables {
			b.WriteString("- 交付 " + it.ID + "：" + it.Text + "\n")
		}
		for _, it := range brief.Acceptance {
			b.WriteString("- 验收 " + it.ID + "：" + it.Text + "\n")
		}
		for _, x := range brief.Boundaries {
			b.WriteString("- 边界：" + x + "\n")
		}
		b.WriteString("\n")
	}
	if s.Todo != nil && len(s.Todo.Steps) > 0 {
		done, total := s.Todo.Counts()
		b.WriteString(fmt.Sprintf("## 计划进度 %d/%d\n\n", done, total))
		for _, step := range s.Todo.Steps {
			box := " "
			if step.Status == "completed" {
				box = "x"
			}
			b.WriteString("- [" + box + "] " + step.Content)
			if step.Status != "" && step.Status != "completed" {
				b.WriteString("（" + step.Status + "）")
			}
			if step.Evidence != "" {
				b.WriteString(" — 证据：" + Clip(step.Evidence, 200))
			}
			b.WriteString("\n")
		}
	} else {
		b.WriteString("## 计划进度 0/0\n\n（尚未 plan_set）\n")
	}
	_ = writeFileAtomic(filepath.Join(dir, "plan.md"), []byte(b.String()))
}

// appendWorkbenchDeliverable 轮次结束时把契约核对追加进 deliverable.md，
// 按消息 id 标记去重（finalize 可能被多条路径调用）。同时刷新 task 块进度。
func (a *App) appendWorkbenchDeliverable(s *Session, m *Message) {
	if s == nil || m == nil || m.Report == nil {
		return
	}
	dir := a.TaskWorkbenchDir(s.BotID, s.ID)
	if dir == "" {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	path := filepath.Join(dir, "deliverable.md")
	raw, _ := os.ReadFile(path)
	marker := "<!-- turn:" + itoa(m.ID) + " -->"
	if strings.Contains(string(raw), marker) {
		return
	}
	var b strings.Builder
	b.WriteString("\n" + marker + "\n## " + a.now().Format("2006-01-02 15:04") + " 轮次核对\n\n")
	if m.Report.Conclusion != "" {
		b.WriteString("结论：" + Clip(m.Report.Conclusion, 300) + "\n\n")
	}
	for _, chk := range m.Report.Checks {
		state := chk.State
		if state == "" && chk.Done {
			state = "done"
		}
		b.WriteString("- " + chk.ID + " " + chk.Text + "：" + state)
		if chk.Evidence != "" {
			b.WriteString(" — " + Clip(chk.Evidence, 200))
		}
		b.WriteString("\n")
	}
	for _, f := range m.Report.Changes {
		b.WriteString("- 改动：" + f + "\n")
	}
	for _, v := range m.Report.Validation {
		b.WriteString("- 验证：" + Clip(v, 200) + "\n")
	}
	_ = writeFileAtomic(path, append(raw, []byte(b.String())...))
	// task 块进度刷新：已完成证据在 deliverable.md，块里只留指针与进度。
	if m.Brief != nil {
		progress := ""
		if s.Todo != nil {
			done, total := s.Todo.Counts()
			progress = fmt.Sprintf("；计划 %d/%d", done, total)
		}
		_, _ = a.AppendMemoryBlock(s.BotID, BlockTask,
			"当前任务："+Clip(m.Brief.Goal, 120)+progress+
				"；工作台 data/tasks/session-"+itoa(s.ID)+"，已完成证据见 deliverable.md",
			"宿主", 4, "current-task")
	}
	a.syncWorkbenchPlan(s, m.Brief)
}

// workbenchPreamble 每轮机器人模式注入的工作台说明：路径是绝对的，
// 压缩后模型靠它重读四文件恢复（宿主感知不到压缩，靠这条指令兜底）。
func workbenchPreamble(dir string) string {
	if dir == "" {
		return ""
	}
	return "【任务工作台】本任务目录：" + dir + "（在家目录，不在用户仓库）。" +
		"plan.md 是宿主维护的契约+计划快照（勿手改）；过程笔记写 notes.md，" +
		"错误与绕法写 errors.md，产物路径与验证证据写 deliverable.md——" +
		"临时过程只进任务文件，不写长期记忆。上下文压缩后、重启后或不确定" +
		"进度时，先读这四个文件恢复目标与已完成证据再继续，已完成不要重做。"
}

// latestTaskSummary 找最近更新的任务目录，拼恢复摘要（目标/已完成步与
// 证据/未完成步/目录）。没有任务目录返回空串。只读 plan.md 快照，
// 限长，避免把整个工作台塞进上下文——细节让模型按路径自己读。
func (a *App) latestTaskSummary(botID int) string {
	root := a.BotTasksDir(botID)
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	type cand struct {
		dir string
		at  time.Time
	}
	var cands []cand
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "session-") {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "session-")); err != nil {
			continue
		}
		plan := filepath.Join(root, e.Name(), "plan.md")
		st, err := os.Stat(plan)
		if err != nil {
			continue
		}
		cands = append(cands, cand{filepath.Join(root, e.Name()), st.ModTime()})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].at.After(cands[j].at) })
	dir := cands[0].dir
	raw, err := os.ReadFile(filepath.Join(dir, "plan.md"))
	if err != nil {
		return ""
	}
	var goal string
	var done, pending []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "目标："):
			goal = strings.TrimPrefix(line, "目标：")
		case strings.HasPrefix(line, "- [x] "):
			done = append(done, strings.TrimPrefix(line, "- [x] "))
		case strings.HasPrefix(line, "- [ ] "):
			pending = append(pending, strings.TrimPrefix(line, "- [ ] "))
		}
	}
	if goal == "" && len(done) == 0 && len(pending) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("【任务恢复】最近任务工作台：" + dir + "\n")
	if goal != "" {
		b.WriteString("目标：" + Clip(goal, 160) + "\n")
	}
	for _, d := range done {
		b.WriteString("- 已完成：" + Clip(d, 220) + "\n")
	}
	for _, p := range pending {
		b.WriteString("- 未完成：" + Clip(p, 160) + "\n")
	}
	b.WriteString("继续前先读该目录 plan/notes/errors/deliverable 四文件；已完成证据不要重做，未完成从断点继续。")
	return b.String()
}
