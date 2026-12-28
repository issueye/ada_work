package main

// 批 F 汇报投影移动端：历史 Reports 按轮次序号挂回助手消息、
// 实时 report/projection 挂本轮、序号漂移兜底不丢；渲染出
// 定性/待办/折叠行/用量，点开折叠行展开证据。

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func reportFixture() control.ReportProjection {
	return control.ReportProjection{
		Turn: 1, ExecMode: control.ExecModeRobot, Qualifier: "改动 2 个文件",
		Todos: []string{"真机复测"}, Usage: "model-x · 输入 12k / 输出 3k",
		ElapsedMs: 65000,
		Folds: []control.ReportFold{
			{Title: "契约核对", Summary: "1/2 已核对 · 1 项未核对", Tone: control.ReportToneAmber,
				Lines: []string{"完成 D1 修登录｜证据：go test 通过", "未核对 D2 补文档"}},
			{Title: "验证", Summary: "go test ./... 通过", Tone: control.ReportToneMuted,
				Lines: []string{"run_shell go test ./...（通过）：ok"}},
		},
	}
}

func TestAttachReportsByTurnOrdinal(t *testing.T) {
	st := newChatState("1:7", "主线")
	st.applyHistory([]control.Update{
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"text":"第一问"}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"第一答"}`)},
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"text":"第二问"}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"第二答"}`)},
	}, []control.ReportProjection{reportFixture()})
	msgs := st.messages.Peek()
	var assistants []*chatMessage
	for _, m := range msgs {
		if !m.mine {
			assistants = append(assistants, m)
		}
	}
	if len(assistants) != 2 || assistants[0].report.Peek() != nil ||
		assistants[1].report.Peek() == nil ||
		assistants[1].report.Peek().Qualifier != "改动 2 个文件" {
		t.Fatalf("投影应挂第二轮助手消息: %+v", assistants)
	}
	// 序号漂移（超出范围）兜底挂最近一条无投影的，不丢。
	drift := reportFixture()
	drift.Turn = 9
	drift.Qualifier = "未改文件"
	st.attachReports([]control.ReportProjection{drift})
	if assistants[0].report.Peek() == nil || assistants[0].report.Peek().Qualifier != "未改文件" {
		t.Fatal("序号漂移应兜底挂最近无投影消息")
	}
	// 实时投影更新同序号覆盖（重拉/补发幂等）。
	live := reportFixture()
	live.Qualifier = "改动 3 个文件"
	data, _ := json.Marshal(live)
	st.applyUpdate(control.Update{Kind: control.UpdateReportProjection, Data: data})
	if assistants[1].report.Peek().Qualifier != "改动 3 个文件" {
		t.Fatal("实时投影应覆盖同轮旧投影")
	}
}

func TestReportBlockRendersFolds(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "1:7", Title: "主线", BotID: 1, Kind: "main", ExecMode: "robot"})
	fake.loads["1:7"] = control.LoadReply{
		Session: control.SessionInfo{ID: "1:7", Title: "主线", BotID: 1},
		Updates: []control.Update{
			{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"修登录"}]}`)},
			{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"message":{"role":"assistant","content":[{"kind":"text","text":"已修复登录问题。"}]}}`)},
		},
		Reports: []control.ReportProjection{func() control.ReportProjection {
			p := reportFixture()
			p.Turn = 0
			return p
		}()},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	waitTextUI(t, tt, "主线")
	if err := tt.Click("打开会话 主线"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "汇报")
	waitTextUI(t, tt, "用时 1 分 5 秒 · 改动 2 个文件")
	waitTextUI(t, tt, "真机复测")
	waitTextUI(t, tt, "1/2 已核对 · 1 项未核对")
	waitTextUI(t, tt, "go test ./... 通过")
	waitTextUI(t, tt, "model-x · 输入 12k / 输出 3k")
	// 点开契约核对展开证据行。
	if err := tt.Click("展开契约核对"); err != nil {
		t.Fatalf("展开契约核对失败: %v", err)
	}
	waitTextUI(t, tt, "– 未核对 D2 补文档")
}

// 低13:历史末轮进行中时,已完成轮次的汇报投影不整批丢失。
func TestHistoryReportsSurviveOpenLastTurn(t *testing.T) {
	st := newChatState("1:7", "主线")
	rep := reportFixture()
	rep.Turn = 0
	st.applyHistory([]control.Update{
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"text":"第一问"}`)},
		{Kind: session.TypeTurnStart, Data: json.RawMessage(`{}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"第一答"}`)},
		{Kind: session.TypeTurnEnd, Data: json.RawMessage(`{}`)},
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"text":"第二问"}`)},
		{Kind: session.TypeTurnStart, Data: json.RawMessage(`{}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"第二答进行中"}`)},
	}, []control.ReportProjection{rep})
	var assistants []*chatMessage
	for _, m := range st.messages.Peek() {
		if !m.mine {
			assistants = append(assistants, m)
		}
	}
	if len(assistants) != 2 {
		t.Fatalf("应有两条助手消息: %d", len(assistants))
	}
	if assistants[0].report.Peek() == nil {
		t.Fatal("末轮进行中不应丢已完成轮次汇报")
	}
	if assistants[1].report.Peek() != nil {
		t.Fatal("进行中轮次不应被误挂汇报")
	}
	if !st.streaming.Peek() {
		t.Fatal("末轮进行中应保持 streaming")
	}
}

// 批5:序号直挂落点恰是进行中轮时不误挂,兜底挂已完成轮。
func TestAttachReportsDirectOrdinalExcludesStreaming(t *testing.T) {
	st := newChatState("1:7", "主线")
	rep := reportFixture()
	rep.Turn = 1 // 漂移后直挂落点是进行中的第二轮
	st.applyHistory([]control.Update{
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"text":"第一问"}`)},
		{Kind: session.TypeTurnStart, Data: json.RawMessage(`{}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"第一答"}`)},
		{Kind: session.TypeTurnEnd, Data: json.RawMessage(`{}`)},
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"text":"第二问"}`)},
		{Kind: session.TypeTurnStart, Data: json.RawMessage(`{}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"第二答进行中"}`)},
	}, []control.ReportProjection{rep})
	var assistants []*chatMessage
	for _, m := range st.messages.Peek() {
		if !m.mine {
			assistants = append(assistants, m)
		}
	}
	if len(assistants) != 2 || assistants[1].report.Peek() != nil {
		t.Fatal("序号直挂不应误挂进行中轮")
	}
	if assistants[0].report.Peek() == nil {
		t.Fatal("应兜底挂最近已完成轮,不丢汇报")
	}
}
