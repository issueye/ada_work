package ui

// 详情弹窗设计稿批3守卫:步进器切换+状态条、元信息四格、
// 改动文件行(+N −N/新建/已不存在)、用量四格不截断、
// 窄窗单栏。纯折算另测 usageCellsOf/changeSnapsOf。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestUsageCellsOf(t *testing.T) {
	msg := &app.Message{Usage: &app.Usage{
		Model: "deepseek-flash", InputTokens: 128400,
		OutputTokens: 3100, CacheRead: 79608,
	}}
	cells := usageCellsOf(nil, msg)
	want := []bgStatCell{
		{Label: "模型", Value: "deepseek-flash"},
		{Label: "输入", Value: "128.4k"},
		{Label: "输出", Value: "3.1k"},
		{Label: "缓存命中", Value: "62%"},
	}
	if fmt.Sprintf("%+v", cells) != fmt.Sprintf("%+v", want) {
		t.Fatalf("用量四格: %+v want %+v", cells, want)
	}
	// 旧轮次退回 Models 解析,多模型名全列不截断、数字求和。
	r := &app.ExecReport{Models: []string{
		"model-a-very-long-name：输入 1000 · 输出 200 · 缓存读 500",
		"model-b：输入 1000 · 输出 300 · 缓存读 500",
	}}
	cells = usageCellsOf(r, &app.Message{})
	if cells[0].Value != "model-a-very-long-name · model-b" ||
		cells[1].Value != "2k" || cells[2].Value != "500" ||
		cells[3].Value != "50%" {
		t.Fatalf("多模型用量四格: %+v", cells)
	}
	if usageCellsOf(&app.ExecReport{}, &app.Message{}) != nil {
		t.Fatal("无用量数据不应编造四格")
	}
}

func TestChangeSnapsOf(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "摘要.md"),
		[]byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("行\n", 86)
	msg := &app.Message{Tools: []*app.ToolCall{
		{ID: "t1", Name: "create_file", State: app.ToolDone,
			Args: fmt.Sprintf(`{"path":"摘要.md","content":%q}`, content)},
		{ID: "t2", Name: "edit_file", State: app.ToolDone,
			Args: `{"path":"main.go","old":"a\nb","new":"a\nc\nd"}`},
		{ID: "t3", Name: "write_file", State: app.ToolFailed,
			Args: `{"path":"摘要.md","content":"不应计入"}`},
	}}
	r := &app.ExecReport{Changes: []string{"摘要.md", "main.go", "gone.md"}}
	changes := changeSnapsOf(msg, r, ws, "")
	if len(changes) != 3 {
		t.Fatalf("改动行应 3: %+v", changes)
	}
	if !changes[0].DiffKnown || changes[0].Added != 86 ||
		changes[0].Removed != 0 || !changes[0].IsNew ||
		!changes[0].File.Exists {
		t.Fatalf("新建文件行: %+v", changes[0])
	}
	if changes[1].Added != 2 || changes[1].Removed != 1 ||
		changes[1].IsNew {
		t.Fatalf("编辑文件行: %+v", changes[1])
	}
	if changes[2].DiffKnown || changes[2].File.Exists {
		t.Fatalf("无工具记录/已删文件不编数字: %+v", changes[2])
	}
}

func TestBgExecDetailStepperAndCells(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "工作会话摘要.md"),
		[]byte("# 摘要\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	content := strings.Repeat("行\n", 86)
	mkTurn := func(id int, conclusion string) *app.Message {
		return &app.Message{
			ID: id, Role: app.RoleAssistant, At: now,
			ExecMode: app.ExecModeRobot,
			Report:   &app.ExecReport{Conclusion: conclusion},
		}
	}
	turn8 := mkTurn(16, "已把本轮工作整理成工作会话摘要.md，含已完成事项。")
	turn8.Elapsed = 161 * time.Second
	turn8.ReasoningElapsed = 61 * time.Second
	turn8.Usage = &app.Usage{
		Model: "deepseek-flash", InputTokens: 128400,
		OutputTokens: 3100, CacheRead: 79608,
	}
	turn8.Report.Changes = []string{"工作会话摘要.md"}
	turn8.Report.Todos = []string{"确认摘要口径"}
	turn8.Tools = []*app.ToolCall{
		{ID: "t1", Name: "read_file", State: app.ToolDone,
			Args: `{"path":"notes/会话记录.md"}`, Took: time.Second},
		{ID: "t2", Name: "create_file", State: app.ToolDone,
			Args: fmt.Sprintf(`{"path":"工作会话摘要.md","content":%q}`, content)},
		{ID: "t3", Name: "run_shell", State: app.ToolFailed,
			Args: `{"command":"go test ./..."}`},
	}
	var msgs []*app.Message
	for i := 1; i <= 12; i++ {
		msgs = append(msgs, &app.Message{
			ID: i*2 - 1, Role: app.RoleUser, Text: "做事", At: now,
		})
		if i == 8 {
			msgs = append(msgs, turn8)
		} else {
			m := mkTurn(i*2, fmt.Sprintf("第 %d 轮结论。", i))
			if i == 4 {
				m.Failed = true
			}
			msgs = append(msgs, m)
		}
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: ws, Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now, Messages: msgs,
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openBgExec(a.Sessions[0], turn8)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	dialogFrame(tt)
	snap := u.bgExecRetained.snap()
	if snap.TurnIndex != 8 || snap.TurnTotal != 12 ||
		snap.PrevMsgID != 14 || snap.NextMsgID != 18 ||
		len(snap.StripTurns) != 12 {
		t.Fatalf("步进器口径: idx=%d total=%d prev=%d next=%d strip=%d",
			snap.TurnIndex, snap.TurnTotal, snap.PrevMsgID,
			snap.NextMsgID, len(snap.StripTurns))
	}
	for _, want := range []string{
		"第 8 轮/共 12 轮",
		"状态", "已完成", "用时", "2 分 41 秒", "思考 38%",
		"工具", "失败 1", "产出", "1 个文件",
		"结论", "工作会话摘要.md", "待办", "改动",
		"+86", "−0", "新建 · 右键定位",
		"用量", "模型", "deepseek-flash", "输入", "128.4k",
		"输出", "3.1k", "缓存命中", "62%",
	} {
		if !tt.HasText(want) {
			t.Fatalf("详情应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "bg-exec-detail-wide.png")
	// 步进下一轮/上一轮。
	if err := tt.Click("下一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 18 {
		t.Fatalf("下一轮应切到 msg 18,实际 %d", u.bgTurn)
	}
	if err := tt.Click("上一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 16 {
		t.Fatalf("上一轮应切回 msg 16,实际 %d", u.bgTurn)
	}
	// 下拉选轮。
	if err := tt.Click("选择轮次"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("第 4 轮 · 失败"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 8 {
		t.Fatalf("下拉选轮应切到 msg 8,实际 %d", u.bgTurn)
	}
	// 窄窗单栏:四格 2×2 仍全显,不挤叠。
	u.openBgExec(a.Sessions[0], turn8)
	tt.Resize(700, 900)
	tt.Frame()
	dialogFrame(tt)
	for _, want := range []string{
		"第 8 轮/共 12 轮", "deepseek-flash", "128.4k", "62%",
		"工作会话摘要.md",
	} {
		if !tt.HasText(want) {
			t.Fatalf("窄窗详情应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "bg-exec-detail-narrow.png")
}
