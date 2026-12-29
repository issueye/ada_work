package turnbudget

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

type fakeSession struct {
	id   string
	meta session.Meta
}

func (f *fakeSession) ID() string         { return f.id }
func (f *fakeSession) Meta() session.Meta { return f.meta }
func (f *fakeSession) Append(...session.Event) ([]uint64, error) {
	return []uint64{1}, nil
}
func (f *fakeSession) Events(uint64, int) ([]session.Event, error) { return nil, nil }
func (f *fakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	return nil, func(context.Context) error { return nil }
}
func (f *fakeSession) Turn() session.TurnInfo { return session.TurnInfo{ID: "turn-1"} }
func (f *fakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return f, nil, nil
}
func (f *fakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (f *fakeSession) Project(string) (any, error)                          { return nil, nil }

// 分档与文案与原宿主逐字等价:80 软提醒、100 收敛、200 强收敛,
// 一跳跨多档只登记最高档,同档不重复。
func TestTierHintsEquivalent(t *testing.T) {
	clock := time.Now()
	tr := newTracker(config{}, 0, func() time.Time { return clock })
	var reported []string
	tr.onInject = func(_, _, text string) { reported = append(reported, text) }

	tr.observeUsage("s1", "turn-1", 1000, 700)
	if text, pending := tr.prepareRequest("s1", "turn-1", 1000); len(pending) != 0 ||
		!strings.Contains(text, "【单轮预算】本轮 token 预算 1000") ||
		!strings.Contains(text, "80%/100%/200%") || strings.Contains(text, "上一轮") {
		t.Fatalf("未达档只带口径段: %q pending=%v", text, pending)
	}
	tr.observeUsage("s1", "turn-1", 1000, 850)
	tr.observeUsage("s1", "turn-1", 1000, 900)
	text, pending := tr.prepareRequest("s1", "turn-1", 1000)
	if len(pending) != 1 || !strings.Contains(text, "【预算80%】本轮已用 850 token,单轮预算 1000,已达 85%。") ||
		!strings.Contains(text, "软提醒,不停轮") {
		t.Fatalf("80 档提示不对: %q", text)
	}
	tr.commitInjected("s1", "turn-1", pending)
	// 已注入档后续请求仍带上(原注入进历史等价),不重复上报。
	text, pending = tr.prepareRequest("s1", "turn-1", 1000)
	if len(pending) != 0 || !strings.Contains(text, "【预算80%】") || len(reported) != 1 {
		t.Fatalf("已注入档应常带不重报: %q reported=%v", text, reported)
	}
	tr.observeUsage("s1", "turn-1", 1000, 1200)
	text, pending = tr.prepareRequest("s1", "turn-1", 1000)
	if len(pending) != 1 || !strings.Contains(text, "【预算100%】") ||
		!strings.Contains(text, "立即收敛") {
		t.Fatalf("100 档提示不对: %q", text)
	}
	tr.commitInjected("s1", "turn-1", pending)
	tr.observeUsage("s1", "turn-1", 1000, 2500)
	text, pending = tr.prepareRequest("s1", "turn-1", 1000)
	if len(pending) != 1 || !strings.Contains(text, "【预算200%】") ||
		!strings.Contains(text, "强收敛") || len(reported) != 2 {
		t.Fatalf("200 档提示不对: %q reported=%v", text, reported)
	}
	tr.commitInjected("s1", "turn-1", pending)
	if len(reported) != 3 {
		t.Fatalf("三档各上报一次: %v", reported)
	}
	// 一跳跨多档只登记最高档一条。
	tr2 := newTracker(config{}, 0, nil)
	tr2.observeUsage("s2", "turn-1", 1000, 2600)
	text, pending = tr2.prepareRequest("s2", "turn-1", 1000)
	if len(pending) != 1 || strings.Contains(text, "【预算80%】") ||
		!strings.Contains(text, "【预算200%】") {
		t.Fatalf("一跳跨档只报最高档: %q", text)
	}
	// 上一轮占比:turn-end 记用量,下一轮口径段明示;未达档不提。
	tr.forgetTurn("s1", "turn-1", 1200)
	if text, _ := tr.prepareRequest("s1", "turn-2", 1000); !strings.Contains(text, "上一轮已用 1200 token(预算 120%)") {
		t.Fatalf("下一轮应明示上一轮占比: %q", text)
	}
	tr.forgetTurn("s1", "turn-2", 100)
	if text, _ := tr.prepareRequest("s1", "turn-3", 1000); strings.Contains(text, "上一轮") {
		t.Fatalf("上一轮未达档不应提: %q", text)
	}
}

// 退避重试迁入:注入失败后 5s/15s/45s 窗口内跳过不计数,
// 窗口后重试,封顶 4 次不再尝试(原宿主口径)。
func TestInjectBackoffAndCap(t *testing.T) {
	clock := time.Now()
	tr := newTracker(config{}, 0, func() time.Time { return clock })
	tr.observeUsage("s1", "turn-1", 1000, 1100)
	_, pending := tr.prepareRequest("s1", "turn-1", 1000)
	if len(pending) != 1 {
		t.Fatal("应有待注入档")
	}
	tr.failInjected(pending)
	if text, p := tr.prepareRequest("s1", "turn-1", 1000); len(p) != 0 ||
		strings.Contains(text, "【预算100%】") {
		t.Fatalf("退避窗口内应跳过该档: %q", text)
	}
	clock = clock.Add(6 * time.Second)
	_, pending = tr.prepareRequest("s1", "turn-1", 1000)
	if len(pending) != 1 {
		t.Fatal("退避后应重试")
	}
	tr.failInjected(pending)
	clock = clock.Add(10 * time.Second)
	if _, p := tr.prepareRequest("s1", "turn-1", 1000); len(p) != 0 {
		t.Fatal("第二次退避 15s 窗口内应跳过")
	}
	clock = clock.Add(6 * time.Second)
	_, pending = tr.prepareRequest("s1", "turn-1", 1000)
	tr.failInjected(pending)
	clock = clock.Add(46 * time.Second)
	_, pending = tr.prepareRequest("s1", "turn-1", 1000)
	if len(pending) != 1 {
		t.Fatal("第三次退避后应最后重试")
	}
	tr.failInjected(pending) // 第 4 次失败封顶
	clock = clock.Add(time.Hour)
	if text, p := tr.prepareRequest("s1", "turn-1", 1000); len(p) != 0 ||
		strings.Contains(text, "【预算100%】") {
		t.Fatalf("封顶后不应再尝试: %q", text)
	}
}

// 预算三路折算:Meta 正数优先,其次 env,其次 preset;preset
// 负数显式关闭压 env 不压 Meta;env 非法明示报错。
func TestResolveBudgetAndEnv(t *testing.T) {
	cases := []struct{ meta, env, preset, want int }{
		{500, 1000, 2000, 500},
		{0, 1000, 2000, 1000},
		{0, 0, 2000, 2000},
		{0, 0, 0, 0},
		{0, 1000, -1, 0},
		{500, 1000, -1, 500},
	}
	for _, c := range cases {
		if got := resolveBudget(c.meta, c.env, c.preset); got != c.want {
			t.Fatalf("resolveBudget(%d,%d,%d)=%d want %d", c.meta, c.env, c.preset, got, c.want)
		}
	}
	if n, err := envBudget(" 1000 "); err != nil || n != 1000 {
		t.Fatalf("env 解析: %d %v", n, err)
	}
	if n, err := envBudget(""); err != nil || n != 0 {
		t.Fatalf("env 空=不限: %d %v", n, err)
	}
	if _, err := envBudget("abc"); err == nil {
		t.Fatal("env 非法应报错不静默不限")
	}
	if _, err := envBudget("-5"); err == nil {
		t.Fatal("env 负数应报错")
	}
}

func mountBudget(t *testing.T, cfg map[string]any) (*kernaltest.App, *[]control.Update) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	var updates []control.Update
	app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := args[0].(control.Update); ok {
				updates = append(updates, u)
			}
		}
		return nil, nil
	})
	kernaltest.MountReady(t, context.Background(), app, Plugin(), cfg)
	return app, &updates
}

func budgetRequest(t *testing.T, app *kernaltest.App, ctx context.Context, sessionID string) string {
	t.Helper()
	req := &llm.Request{Model: "m", SessionID: sessionID, TurnID: "turn-1", Messages: []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "问题"}}},
	}}
	v, err := app.Root().Waterfall(ctx, llm.EventRequest, req)
	if err != nil {
		t.Fatalf("waterfall: %v", err)
	}
	var parts []string
	for _, m := range v.(*llm.Request).Messages {
		parts = append(parts, m.Text())
	}
	return strings.Join(parts, "\n---\n")
}

// 端到端:env 预算计量分档注入+上报;Meta 正数覆盖 env;子代理
// 会话不适用;未配预算不注入;inject=false 整插件关闭。
func TestPluginEndToEnd(t *testing.T) {
	t.Setenv(control.BotEnvTurnTokenBudget, "1000")
	app, updates := mountBudget(t, nil)
	ctx := context.Background()
	if text := budgetRequest(t, app, ctx, "s1"); !strings.Contains(text, "【单轮预算】本轮 token 预算 1000") {
		t.Fatalf("配预算应注入预算口径段: %s", text)
	}
	app.Root().EmitContext(ctx, seamagent.EventUsage, seamagent.UsageEvent{
		SessionID: "s1", TurnID: "turn-1", Usage: llm.Usage{InputTokens: 900, OutputTokens: 300},
	})
	text := budgetRequest(t, app, ctx, "s1")
	if !strings.Contains(text, "【预算100%】") || !strings.Contains(text, "立即收敛") {
		t.Fatalf("跨档应尾注入收敛提示: %s", text)
	}
	if len(*updates) != 1 || (*updates)[0].Kind != control.UpdateContext ||
		!strings.Contains(string((*updates)[0].Data), `"source":"预算"`) {
		t.Fatalf("首次注入应上报 context/injected 来源预算: %+v", *updates)
	}
	_ = budgetRequest(t, app, ctx, "s1")
	if len(*updates) != 1 {
		t.Fatalf("重复请求不重复上报: %+v", *updates)
	}
	// Meta 正数覆盖 env。
	metaCtx := session.WithSession(ctx, &fakeSession{id: "s2", meta: session.Meta{TurnTokenBudget: 500}})
	if text := budgetRequest(t, app, metaCtx, "s2"); !strings.Contains(text, "预算 500") {
		t.Fatalf("Meta 预算应优先 env: %s", text)
	}
	// 子代理会话不适用(父轮总量口径,不重复催收敛)。
	subCtx := session.WithSession(ctx, &fakeSession{id: "c1", meta: session.Meta{
		Agent: "execute", Parent: "s1", Depth: 1, TurnTokenBudget: 500,
	}})
	if text := budgetRequest(t, app, subCtx, "c1"); strings.Contains(text, "【单轮预算】") {
		t.Fatalf("子代理不应注入预算段: %s", text)
	}
	// 未配预算:不注入。
	t.Setenv(control.BotEnvTurnTokenBudget, "")
	app2, _ := mountBudget(t, nil)
	if text := budgetRequest(t, app2, ctx, "s1"); strings.Contains(text, "预算") {
		t.Fatalf("未配预算不应注入: %s", text)
	}
	// preset 配置预算兜底。
	app3, _ := mountBudget(t, map[string]any{"turnTokenBudget": 800})
	if text := budgetRequest(t, app3, ctx, "s1"); !strings.Contains(text, "预算 800") {
		t.Fatalf("preset 预算应兜底: %s", text)
	}
	// inject=false 关闭。
	t.Setenv(control.BotEnvTurnTokenBudget, "1000")
	app4, _ := mountBudget(t, map[string]any{"inject": false})
	if text := budgetRequest(t, app4, ctx, "s1"); strings.Contains(text, "【单轮预算】") {
		t.Fatalf("inject=false 不应注入: %s", text)
	}
}
