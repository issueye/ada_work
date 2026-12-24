package bridge_test

// tool/session-stats(TS)的行为与 Go 版对齐:
//   - turn/message/tool/compact 事件折叠成 turn-stats 状态;
//   - 视图暴露 TokenCount()/CompactedToSeq(),agent-loop 的预算与压缩边界依赖它;
//   - 注册表缓存增量重放,控制面事件不改变统计。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func mountSessionStatsTS(t *testing.T) (session.Session, *kernaltest.App) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	mountInto(t, app, "../../plugins/tool/session-stats", nil)
	reg, err := contract.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	s, err := reg.Open(context.Background(), "", session.Meta{Title: "stats"})
	if err != nil {
		t.Fatal(err)
	}
	return s, app
}

type statsView interface {
	TokenCount() int
	CompactedToSeq() uint64
	State() any
}

// TestSessionStatsTSProjection 守住各类事件对统计的贡献与视图方法。
func TestSessionStatsTSProjection(t *testing.T) {
	s, _ := mountSessionStatsTS(t)
	if _, err := s.Append(
		session.Event{Type: session.TypeTurnStart, Data: []byte(`{"id":"t1","index":1}`)},
		session.Event{Type: session.TypeUserMessage, Data: []byte(`{"role":"user","content":[{"kind":"text","text":"hello world"}]}`)},
		session.Event{Type: session.TypeAssistantMessage, Data: []byte(`{"message":{"role":"assistant","content":[{"kind":"text","text":"hi"}]},"usage":{"inputTokens":10,"outputTokens":2}}`)},
		session.Event{Type: session.TypeToolCall, Data: []byte(`{"id":"c1","name":"read_file"}`)},
		session.Event{Type: session.TypeToolResult, Data: []byte(`{"call":{"id":"c1"},"result":{"status":"ok","content":[{"kind":"text","text":"data"}]}}`)},
		session.Event{Type: session.TypeCompactSummary, Data: []byte(`{"upTo":2,"summary":"old summary","tokens":5}`)},
		session.Event{Type: session.TypeStepStart, Data: []byte(`{"index":1}`)},
	); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	v, err := s.Project("turn-stats")
	if err != nil {
		t.Fatalf("投影失败: %v", err)
	}
	sv, ok := v.(statsView)
	if !ok {
		t.Fatalf("投影视图形状不对: %T", v)
	}
	// 模型真实用量校准上下文: assistant usage(10+2)=12，随后 tool(data 4 字→1) 加到 13；
	// compact/summary 把上下文重置为摘要 "old summary"(11 字→3)，已压缩 token 仅作历史统计。
	if got := sv.TokenCount(); got != 3 {
		t.Fatalf("TokenCount 不符: got=%d want=3", got)
	}
	if got := sv.CompactedToSeq(); got != 2 {
		t.Fatalf("CompactedToSeq 不符: got=%d want=2", got)
	}
	state := sv.State()
	body, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]float64
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{
		"turns": 1, "messages": 2, "toolCalls": 1, "tokens": 3,
		"compactedTokens": 5, "lastSeq": 6, "compactedTo": 2,
	}
	for k, w := range want {
		if fields[k] != w {
			t.Fatalf("状态字段 %s 不符: got=%v want=%v(fields=%v)", k, fields[k], w, fields)
		}
	}
	// 第二次模型调用的真实用量覆盖估算而非累加：上下文从 30+5=35 起算。
	if _, err := s.Append(session.Event{
		Type: session.TypeAssistantMessage,
		Data: []byte(`{"message":{"role":"assistant","content":[{"kind":"text","text":"next"}]},"usage":{"inputTokens":30,"outputTokens":5}}`),
	}); err != nil {
		t.Fatal(err)
	}
	v, err = s.Project("turn-stats")
	if err != nil {
		t.Fatal(err)
	}
	if got := v.(statsView).TokenCount(); got != 35 {
		t.Fatalf("第二次真实用量应校准为 35（不累加历史调用），实际 %d", got)
	}
}

// TestSessionStatsTSIncremental 守住追加事件后缓存只重放新事件。
func TestSessionStatsTSIncremental(t *testing.T) {
	s, _ := mountSessionStatsTS(t)
	if _, err := s.Append(
		session.Event{Type: session.TypeTurnStart, Data: []byte(`{"id":"t1","index":1}`)},
		session.Event{Type: session.TypeUserMessage, Data: []byte(`{"role":"user","content":[{"kind":"text","text":"hello"}]}`)},
	); err != nil {
		t.Fatal(err)
	}
	v, err := s.Project("turn-stats")
	if err != nil {
		t.Fatalf("投影失败: %v", err)
	}
	sv := v.(statsView)
	if got := sv.State().(map[string]any)["messages"]; got != float64(1) {
		t.Fatalf("首次投影 messages 应为 1: %v", got)
	}
	if _, err := s.Append(session.Event{
		Type: session.TypeAssistantMessage,
		Data: []byte(`{"message":{"role":"assistant","content":[{"kind":"text","text":"ok"}]}}`),
	}); err != nil {
		t.Fatal(err)
	}
	v, err = s.Project("turn-stats")
	if err != nil {
		t.Fatalf("二次投影失败: %v", err)
	}
	sv = v.(statsView)
	fields := sv.State().(map[string]any)
	if fields["messages"] != float64(2) {
		t.Fatalf("增量投影 messages 应为 2: %v", fields)
	}
	if sv.TokenCount() <= 0 {
		t.Fatalf("TokenCount 应大于 0: %d", sv.TokenCount())
	}
}

// TestSessionStatsTSUnregistered 守住未注册投影返回错误。
func TestSessionStatsTSUnregistered(t *testing.T) {
	s, _ := mountSessionStatsTS(t)
	if _, err := s.Project("missing"); err == nil {
		t.Fatalf("未注册投影应返回错误")
	}
}
