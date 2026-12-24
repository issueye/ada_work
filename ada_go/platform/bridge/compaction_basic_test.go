package bridge_test

// core/compaction-basic(TS)的行为与 Go 版对齐:
//   - 早期事件折叠成一条 compact/summary(upTo/events/tokens 载荷);
//   - useModel=true 时摘要来自模型,失败回退确定性摘要;
//   - 会话太短或已压缩过时不追加事件。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// compactionService 是 agent-loop 对压缩服务的形状要求。
type compactionService interface {
	Compact(ctx context.Context, sess session.Session, _ any) error
}

func userMessageEvent(t *testing.T, text string) session.Event {
	t.Helper()
	data, err := json.Marshal(llm.Message{
		Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: text}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return session.Event{Type: session.TypeUserMessage, Data: data}
}

func openMemorySession(t *testing.T, app *kernaltest.App) session.Session {
	t.Helper()
	reg, err := contract.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	s, err := reg.Open(context.Background(), "", session.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCompactionBasicTSAppendsSummary(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	mountInto(t, app, "../../plugins/core/compaction-basic", map[string]any{
		"keepRecent": 4, "maxSummaryRune": 1024,
	})
	s := openMemorySession(t, app)
	for i := 0; i < 12; i++ {
		if _, err := s.Append(userMessageEvent(t, "message number "+string(rune('0'+i%10)))); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}

	raw, err := app.Root().Service("compaction")
	if err != nil {
		t.Fatal(err)
	}
	c, ok := raw.(compactionService)
	if !ok {
		t.Fatalf("compaction 服务形状不对: %T", raw)
	}
	if err := c.Compact(context.Background(), s, nil); err != nil {
		t.Fatalf("压缩失败: %v", err)
	}
	events, err := s.Events(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 13 {
		t.Fatalf("应追加 1 条摘要,实际 %d 条", len(events))
	}
	last := events[len(events)-1]
	if last.Type != session.TypeCompactSummary {
		t.Fatalf("最后一条应为摘要,实际 %s", last.Type)
	}
	if last.Source == "" {
		t.Fatalf("摘要应带 source")
	}
	var payload struct {
		UpTo    uint64 `json:"upTo"`
		Summary string `json:"summary"`
		Events  int    `json:"events"`
		Tokens  int    `json:"tokens"`
	}
	if err := json.Unmarshal(last.Data, &payload); err != nil {
		t.Fatalf("摘要载荷不合法: %v", err)
	}
	if payload.UpTo == 0 || payload.Summary == "" {
		t.Fatalf("摘要内容不完整: %+v", payload)
	}
	if payload.Events != 8 {
		t.Fatalf("应压缩前 8 条事件,实际 %d", payload.Events)
	}
	if payload.Tokens <= 0 {
		t.Fatalf("token 估算应大于 0: %+v", payload)
	}
	if !strings.Contains(payload.Summary, "user: message number") {
		t.Fatalf("确定性摘要应包含 user 行: %q", payload.Summary)
	}
}

func TestCompactionBasicTSWithModelSummary(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	mountBuiltin(t, app, "seam-llm", nil)
	mountInto(t, app, "../../plugins/provider/llm-replay", map[string]any{
		"steps": []replay.Step{{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "MODEL SUMMARY"}}},
			Finish:  llm.FinishStop,
		}}},
		"models":       []llm.ModelInfo{{ID: "summary"}},
		"defaultModel": "summary",
	})
	mountInto(t, app, "../../plugins/core/compaction-basic", map[string]any{
		"keepRecent": 4, "useModel": true, "model": "summary",
	})

	s := openMemorySession(t, app)
	for i := 0; i < 12; i++ {
		if _, err := s.Append(userMessageEvent(t, "history")); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := app.Root().Service("compaction")
	if err != nil {
		t.Fatal(err)
	}
	c, ok := raw.(compactionService)
	if !ok {
		t.Fatalf("compaction 服务形状不对: %T", raw)
	}
	if err := c.Compact(ctx, s, nil); err != nil {
		t.Fatalf("模型摘要压缩失败: %v", err)
	}
	events, _ := s.Events(0, 0)
	last := events[len(events)-1]
	var payload struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(last.Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Summary != "MODEL SUMMARY" {
		t.Fatalf("摘要应来自模型,实际 %q", payload.Summary)
	}
}

func TestCompactionBasicTSNoopWhenShort(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	mountInto(t, app, "../../plugins/core/compaction-basic", map[string]any{"keepRecent": 8})

	s := openMemorySession(t, app)
	if _, err := s.Append(userMessageEvent(t, "only one")); err != nil {
		t.Fatal(err)
	}
	raw, err := app.Root().Service("compaction")
	if err != nil {
		t.Fatal(err)
	}
	c := raw.(compactionService)
	if err := c.Compact(context.Background(), s, nil); err != nil {
		t.Fatalf("短会话不应报错: %v", err)
	}
	if events, _ := s.Events(0, 0); len(events) != 1 {
		t.Fatalf("短会话不应追加摘要,实际 %d 条", len(events))
	}
}

// TestCompactionBasicTSEmptySummaryFallback 守住没有可摘要文本时的占位摘要,
// 以及 maxSummaryRune 对摘要长度的截断。
func TestCompactionBasicTSEmptySummaryFallback(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	mountInto(t, app, "../../plugins/core/compaction-basic", map[string]any{
		"keepRecent": 2, "maxSummaryRune": 12,
	})

	s := openMemorySession(t, app)
	// 只有 turn/start 之类非消息事件:summary 为空,应落占位文案并被截断到 12 字。
	for i := 0; i < 4; i++ {
		if _, err := s.Append(session.Event{Type: session.TypeTurnStart}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := app.Root().Service("compaction")
	if err != nil {
		t.Fatal(err)
	}
	c := raw.(compactionService)
	if err := c.Compact(context.Background(), s, nil); err != nil {
		t.Fatalf("压缩失败: %v", err)
	}
	events, _ := s.Events(0, 0)
	last := events[len(events)-1]
	var payload struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(last.Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Summary == "" {
		t.Fatalf("应写入占位摘要")
	}
	if got := len([]rune(payload.Summary)); got > 12 {
		t.Fatalf("摘要应被截断到 12 字,实际 %d: %q", got, payload.Summary)
	}
}
