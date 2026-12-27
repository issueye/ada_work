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
	kernaltest.NoErr(t, err)
	return session.Event{Type: session.TypeUserMessage, Data: data}
}

func openMemorySession(t *testing.T, app *kernaltest.App) session.Session {
	t.Helper()
	reg := kernaltest.Service[*session.Registry](t, app, "session")
	s, err := reg.Open(context.Background(), "", session.Meta{})
	kernaltest.NoErr(t, err)
	return s
}

func TestCompactionBasicTSAppendsSummary(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-session", nil)
	mountBuiltinReadyOK(t, app, "session-memory", nil)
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
	kernaltest.NoErr(t, err)
	c, ok := raw.(compactionService)
	if !ok {
		t.Fatalf("compaction 服务形状不对: %T", raw)
	}
	if err := c.Compact(context.Background(), s, nil); err != nil {
		t.Fatalf("压缩失败: %v", err)
	}
	events, err := s.Events(0, 0)
	kernaltest.NoErr(t, err)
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
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-session", nil)
	mountBuiltinReadyOK(t, app, "session-memory", nil)
	mountBuiltinReadyOK(t, app, "seam-llm", nil)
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
	kernaltest.NoErr(t, err)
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
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-session", nil)
	mountBuiltinReadyOK(t, app, "session-memory", nil)
	mountInto(t, app, "../../plugins/core/compaction-basic", map[string]any{"keepRecent": 8})

	s := openMemorySession(t, app)
	if _, err := s.Append(userMessageEvent(t, "only one")); err != nil {
		t.Fatal(err)
	}
	c := kernaltest.Service[compactionService](t, app, "compaction")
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
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-session", nil)
	mountBuiltinReadyOK(t, app, "session-memory", nil)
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
	c := kernaltest.Service[compactionService](t, app, "compaction")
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

// runCompactionForTest 装 compaction-basic、灌事件、压缩一次,返回摘要正文。
func runCompactionForTest(t *testing.T, cfg map[string]any, events []session.Event) string {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-session", nil)
	mountBuiltinReadyOK(t, app, "session-memory", nil)
	mountInto(t, app, "../../plugins/core/compaction-basic", cfg)
	s := openMemorySession(t, app)
	for _, ev := range events {
		if _, err := s.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	c := kernaltest.Service[compactionService](t, app, "compaction")
	if err := c.Compact(context.Background(), s, nil); err != nil {
		t.Fatalf("压缩失败: %v", err)
	}
	evs, _ := s.Events(0, 0)
	last := evs[len(evs)-1]
	if last.Type != session.TypeCompactSummary {
		t.Fatalf("应追加摘要事件,实际 %s", last.Type)
	}
	var payload struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(last.Data, &payload); err != nil {
		t.Fatal(err)
	}
	return payload.Summary
}

func userEvents(t *testing.T, texts ...string) []session.Event {
	t.Helper()
	out := make([]session.Event, 0, len(texts))
	for _, text := range texts {
		out = append(out, userMessageEvent(t, text))
	}
	return out
}

// 记忆批 B:容量按 rune 计——中文摘要不再被字节口径压到约 1/3;
// 对话行留尾部丢中间并明示省略条数。
func TestCompactionSummaryChineseCapacityKeepsTail(t *testing.T) {
	var texts []string
	for i := 0; i < 20; i++ {
		texts = append(texts, strings.Repeat("中文进展记录", 10)+string(rune('a'+i)))
	}
	summary := runCompactionForTest(t,
		map[string]any{"keepRecent": 2, "maxSummaryRune": 600},
		userEvents(t, texts...))
	if got := len([]rune(summary)); got > 600 {
		t.Fatalf("摘要应 ≤600 rune,实际 %d", got)
	}
	// 旧口径字节混算只能装约 200 rune;新口径应接近装满。
	if got := len([]rune(summary)); got < 450 {
		t.Fatalf("中文容量被压低:摘要只有 %d rune,应接近 600 上限:%q", got, summary)
	}
	// 留尾部:折叠段最后一条(第 18 条,下标 r)在,最旧一条不在。
	if !strings.Contains(summary, "中文进展记录r") && !strings.Contains(summary, "r\n") {
		t.Fatalf("应保留折叠段尾部进展:%q", summary)
	}
	if strings.Contains(summary, "记录a\n") || strings.HasPrefix(summary, "user: 中文进展记录中文进展记录中文进展记录中文进展记录中文进展记录中文进展记录中文进展记录中文进展记录中文进展记录中文进展记录a") {
		t.Fatalf("不应留最旧开场白丢中间:%q", summary)
	}
	if !strings.Contains(summary, "中间省略") {
		t.Fatalf("省略应明示条数:%q", summary)
	}
}

// 记忆批 B:user 行剥宿主 preamble,只留原话;整条注入不占行。
func TestCompactionSummaryStripsPreamble(t *testing.T) {
	preamble := "【常驻记忆】以下是你的分层记忆块。\n- 用户偏好简体中文\n\n" +
		"【机器人模式】像同事接活一样先确认。\n\n【任务契约】目标:改压缩\n\n"
	texts := []string{
		preamble + "真正的用户问题一:为什么摘要丢了尾部",
		"【常驻记忆】只有注入没有原话",
		"普通问题二",
		"普通问题三",
		"保留段一", "保留段二",
	}
	summary := runCompactionForTest(t,
		map[string]any{"keepRecent": 2, "maxSummaryRune": 1024},
		userEvents(t, texts...))
	if !strings.Contains(summary, "真正的用户问题一") {
		t.Fatalf("应保留用户原话:%q", summary)
	}
	for _, bad := range []string{"常驻记忆", "机器人模式", "任务契约", "只有注入没有原话"} {
		if strings.Contains(summary, bad) {
			t.Fatalf("preamble 不应进摘要(%q):%q", bad, summary)
		}
	}
}

// 记忆批 B:旧摘要只留最新一份并入,不叠加;plan 状态快照优先保留。
func TestCompactionSummaryLatestOldSummaryAndPlanSnapshot(t *testing.T) {
	planData, _ := json.Marshal(map[string]any{"steps": []map[string]any{
		{"id": "s1", "content": "修压缩容量口径", "status": "completed", "evidence": "go test 绿"},
		{"id": "s2", "content": "真机验证", "status": "in_progress"},
	}})
	// 真实形态:摘要事件 seq 大于它折叠的 upTo;两份旧摘要都在
	// 上次边界之后,新摘要只应并入最新一份。
	old1, _ := json.Marshal(map[string]any{"upTo": 1, "summary": "最旧摘要标记甲"})
	old2, _ := json.Marshal(map[string]any{"upTo": 1, "summary": "最新旧摘要标记乙"})
	events := []session.Event{
		userMessageEvent(t, "已被旧摘要折叠的问题"),
		{Type: session.TypeCompactSummary, Data: old1},
		{Type: session.TypeCompactSummary, Data: old2},
		{Type: "plugin:plan/updated", Data: planData},
	}
	events = append(events, userEvents(t, "问题一", "问题二", "问题三", "保留一", "保留二")...)
	summary := runCompactionForTest(t,
		map[string]any{"keepRecent": 2, "maxSummaryRune": 1024}, events)
	if strings.Contains(summary, "最旧摘要标记甲") {
		t.Fatalf("旧摘要不应叠加,只留最新:%q", summary)
	}
	if !strings.Contains(summary, "最新旧摘要标记乙") {
		t.Fatalf("最新旧摘要应并入:%q", summary)
	}
	for _, want := range []string{"状态快照", "修压缩容量口径", "真机验证", "go test 绿"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("状态快照应含 %q:%q", want, summary)
		}
	}
}
