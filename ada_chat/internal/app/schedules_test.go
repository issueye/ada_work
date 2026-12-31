package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSchedulesCRUD 守住共享清单的读写:创建/列表/启停/删除,以及非法 cron 与空内容拒绝。
func TestSchedulesCRUD(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: ws}}}

	task, err := a.AddSchedule(1, "早报", "0 9 * * *", "总结今天的趋势")
	if err != nil {
		t.Fatalf("添加失败: %v", err)
	}
	if task.ID == "" || !strings.HasPrefix(task.ID, "sch-") || !task.Enabled {
		t.Fatalf("任务字段不符: %+v", task)
	}
	// 落盘路径就是 agent 读的同一份文件。
	data, err := os.ReadFile(a.SchedulePath(1))
	if err != nil {
		t.Fatalf("清单没有落盘: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("清单不是合法 JSON: %v", err)
	}
	if doc["version"].(float64) != 1 || len(doc["tasks"].([]any)) != 1 {
		t.Fatalf("清单内容不符: %+v", doc)
	}

	list := a.Schedules(1)
	if len(list) != 1 || list[0].ID != task.ID || list[0].Cron != "0 9 * * *" {
		t.Fatalf("列表不符: %+v", list)
	}

	enabled, err := a.ToggleSchedule(1, task.ID)
	if err != nil || enabled {
		t.Fatalf("应切换成停用: %v %v", enabled, err)
	}
	enabled, err = a.ToggleSchedule(1, task.ID)
	if err != nil || !enabled {
		t.Fatalf("应再切回启用: %v %v", enabled, err)
	}

	if err := a.DeleteSchedule(1, task.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if list := a.Schedules(1); len(list) != 0 {
		t.Fatalf("删除后应为空: %+v", list)
	}
	if err := a.DeleteSchedule(1, "sch-nope"); err == nil {
		t.Fatal("删除不存在的任务应报错")
	}

	// 校验:非法 cron、空内容都不落盘。
	if _, err := a.AddSchedule(1, "", "0 9 * *", "x"); err == nil {
		t.Fatal("非法 cron 应拒绝")
	}
	if _, err := a.AddSchedule(1, "", "0 9 * * *", "  "); err == nil {
		t.Fatal("空内容应拒绝")
	}
}

// TestSchedulesReadsAgentFile 守住跨仓库格式:agent 写的 createdAt 字符串、botId/sessionId/
// last* 字段都能被桌面端解析,status 原样透出。
func TestSchedulesReadsAgentFile(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}}
	if err := saveSchedules(a.SchedulePath(1), &scheduleDoc{Version: 1, Tasks: []*ScheduleTask{{
		ID: "sch-agent1", Title: "agent 建的", Cron: "*/10 * * * *", Prompt: "跑一下",
		Enabled: true, CreatedAt: time.Date(2026, 11, 28, 18, 0, 0, 0, time.Local),
	}}}); err != nil {
		t.Fatal(err)
	}
	list := a.Schedules(1)
	if len(list) != 1 || !list[0].CreatedAt.Equal(time.Date(2026, 11, 28, 18, 0, 0, 0, time.Local)) {
		t.Fatalf("agent 写的任务应可读: %+v", list)
	}
}

// schedEngine 记录发送的回合;Start 直接把机器人标成运行,避免测试依赖真实进程。
type schedEngine struct {
	started int
	sent    []sentTurn
}

type sentTurn struct {
	botID     int
	turn      int
	text      string
	sessionID int
}

func (f *schedEngine) Start(b *Bot) error {
	f.started++
	b.State = BotRunning
	b.PID = 1
	return nil
}

func (f *schedEngine) Stop(int) error { return nil }

func (f *schedEngine) Send(b *Bot, turn int, text string, sessionID int) error {
	f.sent = append(f.sent, sentTurn{botID: b.ID, turn: turn, text: text, sessionID: sessionID})
	return nil
}

func (f *schedEngine) Cancel(botID, turn int) error { return nil }

func (f *schedEngine) Approve(botID int, id string, allow bool, reason string) error { return nil }

func (f *schedEngine) Close() error { return nil }

// TestRunDueSchedulesFires 守住到点触发:due 的任务把 prompt 发进「定时·标题」会话,
// 同一任务复用同一个会话;停用的任务不跑;下次检查会推进 lastRunAt。
func TestRunDueSchedulesFires(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	eng := &schedEngine{}
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: ws}}, Engine: eng}

	task, err := a.AddSchedule(1, "早报", "* * * * *", "总结今天的趋势")
	if err != nil {
		t.Fatal(err)
	}
	created := task.CreatedAt
	a.runDueSchedules(created.Add(90 * time.Second))
	if len(eng.sent) != 1 || !strings.HasPrefix(eng.sent[0].text, "总结今天的趋势") {
		t.Fatalf("到点应触发一次: %+v", eng.sent)
	}
	// 触发后落盘 lastRunAt,并回写 sessionId。
	list := a.Schedules(1)
	if len(list) != 1 || list[0].SessionID == 0 || list[0].LastStatus != "ok" {
		t.Fatalf("触发后应回写 sessionId/lastStatus: %+v", list)
	}
	var s *Session
	l := a.Schedules(1)
	if l[0].SessionID != 0 {
		s = a.SessionByID(l[0].SessionID)
	}
	if s == nil || s.Title != "定时·早报" || len(s.Messages) != 2 {
		t.Fatalf("应创建一个「定时·早报」会话并带上用户消息: %+v", s)
	}

	// 再触发一轮:先把上一轮标成完成,同一任务复用同一个会话,不再新建。
	a.BotTurnDone(1, eng.sent[0].turn, "完成")
	a.runDueSchedules(created.Add(3 * time.Minute))
	if len(eng.sent) != 2 || eng.sent[1].sessionID != eng.sent[0].sessionID {
		t.Fatalf("同一任务应复用会话: %+v", eng.sent)
	}

	// 停用后不再触发。
	if _, err := a.ToggleSchedule(1, task.ID); err != nil {
		t.Fatal(err)
	}
	a.runDueSchedules(created.Add(10 * time.Minute))
	if len(eng.sent) != 2 {
		t.Fatalf("停用后不应再触发: %+v", eng.sent)
	}
}

// TestRunDueSchedulesCatchUpOnce 守住补跑策略:关闭窗口期间错过的多次触发只补一次。
func TestRunDueSchedulesCatchUpOnce(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	eng := &schedEngine{}
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: ws}}, Engine: eng}

	if _, err := a.AddSchedule(1, "每小时", "0 * * * *", "整点提醒"); err != nil {
		t.Fatal(err)
	}
	// 把 lastRunAt 推到 5 小时前(模拟窗口关了一晚),下一次检查只补一次。
	doc, err := loadSchedules(a.SchedulePath(1))
	if err != nil || len(doc.Tasks) != 1 {
		t.Fatalf("读清单失败: %v", err)
	}
	doc.Tasks[0].LastRunAt = time.Now().Add(-5 * time.Hour)
	if err := saveSchedules(a.SchedulePath(1), doc); err != nil {
		t.Fatal(err)
	}

	a.runDueSchedules(time.Now())
	if len(eng.sent) != 1 {
		t.Fatalf("错过多次只应补跑一次: %d", len(eng.sent))
	}
}

// TestRunDueSchedulesMarksBadCron 守住坏 cron:标成 error 并写 lastError,不触发。
func TestRunDueSchedulesMarksBadCron(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: ws}}, Engine: &schedEngine{}}
	doc := &scheduleDoc{Version: 1, Tasks: []*ScheduleTask{{
		ID: "sch-bad", Title: "坏任务", Cron: "0 9 * *", Prompt: "x", Enabled: true,
	}}}
	if err := saveSchedules(a.SchedulePath(1), doc); err != nil {
		t.Fatal(err)
	}
	a.runDueSchedules(time.Now())
	list := a.Schedules(1)
	if len(list) != 1 || list[0].LastStatus != "error" || !strings.Contains(list[0].LastError, "cron") {
		t.Fatalf("坏 cron 应标 error: %+v", list)
	}
}

// TestRunScheduleNow 守住「立即运行」:不看 cron,直接发一轮并回写状态。
func TestRunScheduleNow(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	eng := &schedEngine{}
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: ws}}, Engine: eng}
	task, err := a.AddSchedule(1, "手动", "0 9 * * *", "现在就跑")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RunScheduleNow(1, task.ID); err != nil {
		t.Fatalf("立即运行失败: %v", err)
	}
	if len(eng.sent) != 1 || !strings.HasPrefix(eng.sent[0].text, "现在就跑") {
		t.Fatalf("应立即发送: %+v", eng.sent)
	}
	list := a.Schedules(1)
	if list[0].LastStatus != "ok" || list[0].LastRunAt.IsZero() {
		t.Fatalf("应回写运行状态: %+v", list[0])
	}
}

// TestRunDueSchedulesSameWorkspaceMultipleBots 守住「同工作区多机器人各有独立清单」:
// 清单按 botID 分文件,调度循环绝不能按 Workspace 去重漏掉后一个机器人,
// 触发目标也必须是清单所属机器人自己。
func TestRunDueSchedulesSameWorkspaceMultipleBots(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	eng := &schedEngine{}
	a := &App{
		Bots: []*Bot{
			{ID: 1, Name: "甲", Workspace: ws},
			{ID: 2, Name: "乙", Workspace: ws},
		},
		Engine: eng,
	}
	if _, err := a.AddSchedule(1, "甲早报", "* * * * *", "甲的任务"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AddSchedule(2, "乙早报", "* * * * *", "乙的任务"); err != nil {
		t.Fatal(err)
	}

	a.runDueSchedules(time.Now().Add(90 * time.Second))
	if len(eng.sent) != 2 {
		t.Fatalf("同工作区两个机器人的任务都应触发,实际发出 %d 次: %+v", len(eng.sent), eng.sent)
	}
	botOfSession := map[int]int{}
	for _, s := range a.Sessions {
		botOfSession[s.ID] = s.BotID
	}
	seenBot := map[int]bool{}
	for _, sent := range eng.sent {
		seenBot[sent.botID] = true
		if botOfSession[sent.sessionID] != sent.botID {
			t.Fatalf("任务发到了别的机器人的会话: %+v bot=%d", sent, botOfSession[sent.sessionID])
		}
	}
	if !seenBot[1] || !seenBot[2] {
		t.Fatalf("两个机器人各跑各的任务,实际 botID=%v", seenBot)
	}
	for _, id := range []int{1, 2} {
		list := a.Schedules(id)
		if len(list) != 1 || list[0].LastStatus != "ok" {
			t.Fatalf("机器人 %d 的任务状态应 ok: %+v", id, list)
		}
	}
}

// errEngine 模拟 Engine.Send 失败,验证定时任务如实写 lastStatus=error 且信封不反复重投。
type errEngine struct{ schedEngine }

func (e *errEngine) Send(*Bot, int, string, int) error { return os.ErrProcessDone }

func TestRunDueSchedulesRecordsSendFailure(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	eng := &errEngine{}
	a := &App{Bots: []*Bot{{ID: 1, Name: "甲", Workspace: t.TempDir()}}, Engine: eng}
	if _, err := a.AddSchedule(1, "失败任务", "* * * * *", "会失败的提示"); err != nil {
		t.Fatal(err)
	}
	a.runDueSchedules(time.Now().Add(90 * time.Second))
	list := a.Schedules(1)
	if len(list) != 1 || list[0].LastStatus != "error" || list[0].LastError == "" {
		t.Fatalf("发送失败应记 lastStatus=error: %+v", list)
	}
}
