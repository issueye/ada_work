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
// 恢复：上下文压缩后模型按每轮 preamble 的路径重读四文件，宿主同时清
// 记忆注入哈希下一轮重注入三块（记忆批 A）；新会话/宿主重启后宿主把
// 最近任务摘要（目标、
// 已完成步与证据、未完成步、目录）随记忆块一起注入，先恢复状态再继续，
// 已完成证据明示不要重做。
//
// 所有权定版（重构 2）：workbench 是可丢弃重建的工作记忆，不是真相。
// plan.md（契约+plan 快照）与 deliverable.md 的宿主核对段可按
// state 投影 + run 日志汇报快照重建（rebuildWorkbench）；notes/errors
// 是模型过程笔记，真相只在文件本身，整目录被删后只能重建空壳并在
// 对账结果里明示笔记已丢，不假装恢复。已有文件一律不覆盖模型内容。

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
	dir, _ := a.ensureWorkbenchFiles(s, brief)
	if dir == "" {
		return ""
	}
	// task 记忆块同步当前任务摘要：新会话先从块里知道在干什么、去哪读。
	goal := Clip(brief.Goal, 120)
	_, _ = a.AppendMemoryBlock(s.BotID, BlockTask,
		"当前任务："+goal+"；工作台 data/tasks/session-"+itoa(s.ID)+"（plan/notes/errors/deliverable）",
		"宿主", 4, "current-task")
	return dir
}

// ensureWorkbenchFiles 只建/补四文件与 plan 快照，不动记忆块
// （对账重建走这条：重建旧会话工作台不能把 current-task 指针
// 改指到旧任务）。返回目录与本次新建的文件名（对账明示用）。
func (a *App) ensureWorkbenchFiles(s *Session, brief *TaskBrief) (string, []string) {
	if s == nil || brief == nil || brief.Kind == "answer" {
		return "", nil
	}
	dir := a.TaskWorkbenchDir(s.BotID, s.ID)
	if dir == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil
	}
	seed := map[string]string{
		"notes.md":       "# 过程笔记\n\n<!-- 临时过程、发现与决定记这里，不进长期记忆。压缩/重启后先读本文件恢复上下文。 -->\n",
		"errors.md":      "# 错误与绕法\n\n<!-- 一次性错误、失败尝试与绕法记这里；可复用的教训由回顾沉淀进记忆/技能。 -->\n",
		"deliverable.md": "# 交付物与已完成证据\n\n<!-- 产物路径、验证命令与结果记这里；已完成项不要重做。宿主在轮次结束时追加契约核对。 -->\n",
	}
	var created []string
	for _, name := range TaskWorkbenchFiles {
		body, ok := seed[name]
		if !ok {
			continue // plan.md 由 syncWorkbenchPlan 写
		}
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if writeFileAtomic(path, []byte(body)) == nil {
				created = append(created, name)
			}
		}
	}
	planPath := filepath.Join(dir, "plan.md")
	_, planErr := os.Stat(planPath)
	a.syncWorkbenchPlan(s, brief)
	if os.IsNotExist(planErr) {
		if _, err := os.Stat(planPath); err == nil {
			created = append(created, "plan.md")
		}
	}
	return dir, created
}

// rebuildWorkbench 按投影+汇报重建一个会话的 workbench 宿主段：
// 补四文件空壳、重写 plan 快照、把每轮汇报的契约核对回填进
// deliverable.md（按消息 id 标记去重，已有模型内容不覆盖）。
// 返回新建文件名与目录重建前是否存在；目录/契约不适用时返回空。
// 目录在而 notes/errors 是新建空壳，说明原笔记已丢；目录本不存在
// 则是新建工作台，笔记无所谓丢失——调用方（对账）据此明示。
func (a *App) rebuildWorkbench(s *Session) ([]string, bool) {
	if s == nil {
		return nil, false
	}
	var brief *TaskBrief
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i] != nil && s.Messages[i].Brief != nil {
			brief = s.Messages[i].Brief
			break
		}
	}
	if brief == nil {
		return nil, false
	}
	_, statErr := os.Stat(a.TaskWorkbenchDir(s.BotID, s.ID))
	dirExisted := statErr == nil
	dir, created := a.ensureWorkbenchFiles(s, brief)
	if dir == "" {
		return nil, dirExisted
	}
	for _, m := range s.Messages {
		if m != nil && m.Report != nil {
			a.appendWorkbenchDeliverableMode(s, m, false)
		}
	}
	a.syncWorkbenchPlan(s, brief)
	return created, dirExisted
}

// syncWorkbenchPlan 重写 plan.md 快照：契约 + 当前 plan 步骤/证据。
// 目录不存在（纯答复/未建工作台）时什么都不做。
func (a *App) syncWorkbenchPlan(s *Session, brief *TaskBrief) {
	dir, text, gen, ok := a.workbenchPlanSnapshot(s, brief)
	if !ok {
		return
	}
	a.writeWorkbenchPlan(dir, text, gen)
}

// workbenchPlanSnapshot 在调用方线程(UI)拼 plan.md 全文
// 并领代际号;写盘可异步,代际防旧快照覆盖新快照。
func (a *App) workbenchPlanSnapshot(s *Session, brief *TaskBrief) (string, string, int64, bool) {
	if s == nil {
		return "", "", 0, false
	}
	dir := a.TaskWorkbenchDir(s.BotID, s.ID)
	if dir == "" {
		return "", "", 0, false
	}
	if _, err := os.Stat(dir); err != nil {
		return "", "", 0, false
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
			b.WriteString("- 交付 " + it.ID + "：" + it.Text + briefSupersededNote(it) + "\n")
		}
		for _, it := range brief.Acceptance {
			b.WriteString("- 验收 " + it.ID + "：" + it.Text + briefSupersededNote(it) + "\n")
		}
		for _, a := range brief.Amendments {
			if a.Rejected != "" {
				b.WriteString("- 修订被拒（口径未变）：" + a.Rejected + "\n")
			} else if a.Supersedes != "" {
				b.WriteString("- 修订 " + a.ID + " 取代 " + a.Supersedes + "（原因：" + a.Reason + "）\n")
			} else {
				b.WriteString("- 修订新增 " + a.ID + "（原因：" + a.Reason + "）\n")
			}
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
			b.WriteString("- [" + box + "] ")
			if step.ID != "" {
				b.WriteString(step.ID + " ")
			}
			b.WriteString(step.Content)
			if step.Status != "" && step.Status != "completed" {
				b.WriteString("（" + step.Status + "）")
			}
			if len(step.BriefRefs) > 0 {
				b.WriteString("（契约 " + strings.Join(step.BriefRefs, ",") + "）")
			}
			if step.Acceptance != "" {
				b.WriteString(" — 验收：" + Clip(step.Acceptance, 200))
			}
			if step.Evidence != "" {
				b.WriteString(" — 证据：" + Clip(step.Evidence, 200))
			}
			b.WriteString("\n")
		}
	} else {
		b.WriteString("## 计划进度 0/0\n\n（尚未 plan_set）\n")
	}
	a.workbenchMu.Lock()
	if a.workbenchPlanGen == nil {
		a.workbenchPlanGen = map[string]int64{}
	}
	a.workbenchPlanGen[dir]++
	gen := a.workbenchPlanGen[dir]
	a.workbenchMu.Unlock()
	return dir, b.String(), gen, true
}

// writeWorkbenchPlan 写一份 plan 快照(workbenchMu 串行化,
// 代际不比已写新的丢弃)。
func (a *App) writeWorkbenchPlan(dir, text string, gen int64) {
	a.workbenchMu.Lock()
	defer a.workbenchMu.Unlock()
	if gen < a.workbenchPlanWritten[dir] {
		return
	}
	if writeFileAtomic(filepath.Join(dir, "plan.md"), []byte(text)) == nil {
		if a.workbenchPlanWritten == nil {
			a.workbenchPlanWritten = map[string]int64{}
		}
		a.workbenchPlanWritten[dir] = gen
	}
}

// appendWorkbenchDeliverable 轮次结束时把契约核对追加进 deliverable.md，
// 按消息 id 标记去重（finalize 可能被多条路径调用）。同时刷新 task 块进度。
//
// 主轮阻塞审计:deliverable.md 是全文件读+重写+fsync,
// 随轮次累积变大,旧口径在 TurnFinalizer 同步跑、卡在
// 排队新消息发出之前。真实窗口(dispatch 已设)时 UI 线程
// 只拼快照文本,文件写丢 goroutine(workbenchMu 串行化、
// marker 去重在锁内);task 记忆块更新仍同步(小文件、
// 无锁的记忆存储不进 goroutine)。崩溃在异步写前:
// 汇报已在 state 投影/run 日志,对账回填 deliverable。
// 无 dispatch(测试/对账)保持同步,行为确定。
func (a *App) appendWorkbenchDeliverable(s *Session, m *Message) {
	a.appendWorkbenchDeliverableMode(s, m, true)
}

// appendWorkbenchDeliverableMode 同 appendWorkbenchDeliverable；
// updateTaskBlock=false 时只回填 deliverable，不改 current-task
// 记忆指针（对账重建旧会话时用,恒同步）。
func (a *App) appendWorkbenchDeliverableMode(s *Session, m *Message, updateTaskBlock bool) {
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
	marker := "<!-- turn:" + itoa(m.ID) + " -->"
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
		if chk.Acceptance != "" && chk.Acceptance != chk.Text {
			b.WriteString(" — 验收：" + Clip(chk.Acceptance, 200))
		}
		if chk.Evidence != "" {
			b.WriteString(" — 证据：" + Clip(chk.Evidence, 200))
		}
		b.WriteString("\n")
	}
	for _, f := range m.Report.Changes {
		b.WriteString("- 改动：" + f + "\n")
	}
	for _, v := range m.Report.Validation {
		b.WriteString("- 验证：" + Clip(v, 200) + "\n")
	}
	section := b.String()
	// task 块进度刷新：已完成证据在 deliverable.md，块里只留指针与进度。
	if updateTaskBlock && m.Brief != nil {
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
	planDir, planText, planGen, planOK := a.workbenchPlanSnapshot(s, m.Brief)
	write := func() {
		a.workbenchMu.Lock()
		path := filepath.Join(dir, "deliverable.md")
		raw, _ := os.ReadFile(path)
		if !strings.Contains(string(raw), marker) {
			_ = writeFileAtomic(path, append(raw, []byte(section)...))
		}
		a.workbenchMu.Unlock()
		if planOK {
			a.writeWorkbenchPlan(planDir, planText, planGen)
		}
	}
	if updateTaskBlock && a.dispatch != nil {
		go write()
		return
	}
	write()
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

// WorkbenchFile 是工作台一个文件的只读视图（界面查看用）。
type WorkbenchFile struct {
	Name    string
	Content string
	Exists  bool
}

// workbenchReadLimit 是只读查看单文件上限：防超大笔记拖慢渲染，
// 超出截断明示，完整内容仍在文件里。
const workbenchReadLimit = 64 << 10

// HasTaskWorkbench 报告某会话是否已建工作台目录（界面入口显隐）。
func (a *App) HasTaskWorkbench(botID, sessionID int) bool {
	dir := a.TaskWorkbenchDir(botID, sessionID)
	if dir == "" {
		return false
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

// ReadTaskWorkbench 只读返回四文件内容（缺失明示 Exists=false）。
// 界面「工作台」入口用：用户能看见模型的过程笔记落在哪、写了什么，
// 不必去家目录翻文件；只读不提供编辑（plan 是宿主快照、notes 是
// 模型工作记忆，改动走对话）。
func (a *App) ReadTaskWorkbench(botID, sessionID int) []WorkbenchFile {
	dir := a.TaskWorkbenchDir(botID, sessionID)
	out := make([]WorkbenchFile, 0, len(TaskWorkbenchFiles))
	for _, name := range TaskWorkbenchFiles {
		f := WorkbenchFile{Name: name}
		if dir != "" {
			if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
				f.Exists = true
				f.Content = string(raw)
				if len(f.Content) > workbenchReadLimit {
					f.Content = f.Content[:workbenchReadLimit] + "\n…(文件过长,只读视图已截断,全文在工作台文件里)"
				}
			}
		}
		out = append(out, f)
	}
	return out
}
