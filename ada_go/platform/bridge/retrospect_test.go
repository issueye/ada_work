package bridge_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// fakeLLM 是只回一句固定文本的 provider:回顾插件的判定与写入由脚本负责,
// 这里只验证「脚本→ada:llm→provider」这条链路与结果解析。
type fakeLLM struct{ text string }

func (f fakeLLM) Name() string { return "fake" }
func (f fakeLLM) Version() int { return 1 }
func (f fakeLLM) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "fake", ContextWindow: 8192}}, nil
}

func (f fakeLLM) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	return llm.Response{Message: llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: f.text}},
	}}, nil
}

func (f fakeLLM) Stream(ctx context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	return f.Complete(ctx, req)
}

type methodCaller interface {
	Call(ctx context.Context, method string, args ...any) (any, error)
}

// asInt 读跨 JS 边界的数字:jsrt 的 JSON 往返可能给 int64,也可能给 float64。
func asInt(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return -1
}

// TestJSSessionRetrospectViaTurnEnd 验证迁移后的触发链:agent/turn-end 事件
// 经后台监听进入回顾(不再需要 Go 驱动),事件立即返回、记忆随后写出。
func TestJSSessionRetrospectViaTurnEnd(t *testing.T) {
	dir := t.TempDir()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-llm", nil)
	raw, err := app.Root().Service("llm")
	if err != nil {
		t.Fatalf("取 llm 服务失败: %v", err)
	}
	reg := raw.(*llm.Registry)
	if _, err := reg.Register(fakeLLM{text: `{"action":"remember","reason":"用户要求中文","kinds":["总结"],"memories":[{"text":"用户要求始终用中文回答。","tags":["preference"],"importance":4}]}`}); err != nil {
		t.Fatalf("注册假 provider 失败: %v", err)
	}
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})

	manifest, err := plugin.Load("../../plugins/core/retrospect")
	if err != nil {
		t.Fatalf("读取清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造插件失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(map[string]any{"minChars": 40}))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}

	start := time.Now()
	app.Root().Emit("agent/turn-end", seamagent.TurnEndEvent{
		SessionID: "s1", TurnID: "turn-1", State: "done",
		UserText:      "以后回答都用中文,代码注释也用中文,不要再写英文注释了。",
		AssistantText: "好的,记住了:以后一律用中文回答,代码注释也用中文。",
		ToolCalls:     1,
	})
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("turn-end 派发被回顾阻塞了 %s", elapsed)
	}

	path := filepath.Join(dir, ".ada", "retrospect.json")
	deadline := time.Now().Add(3 * time.Second)
	for {
		if body, err := os.ReadFile(path); err == nil && strings.Contains(string(body), "中文") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("后台回顾没有写出记忆文件")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// 一轮回顾:模型判定值得记 → 脚本写入记忆文件 → 下一次请求里能召回。
func TestJSSessionRetrospect(t *testing.T) {
	dir := t.TempDir()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-llm", nil)
	raw, err := app.Root().Service("llm")
	if err != nil {
		t.Fatalf("取 llm 服务失败: %v", err)
	}
	reg, ok := raw.(*llm.Registry)
	if !ok {
		t.Fatalf("llm 服务类型不对: %T", raw)
	}
	if _, err := reg.Register(fakeLLM{text: `{"action":"remember","reason":"用户要求中文","kinds":["总结"],"memories":[{"text":"用户要求始终用中文回答,代码注释也用中文。","tags":["preference","中文"],"importance":4}]}`}); err != nil {
		t.Fatalf("注册假 provider 失败: %v", err)
	}
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})

	manifest, err := plugin.Load("../../plugins/core/retrospect")
	if err != nil {
		t.Fatalf("读取清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造插件失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(map[string]any{"minChars": 40}))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}

	raw, err = app.Root().Service("retrospect")
	if err != nil {
		t.Fatalf("取 retrospect 服务失败: %v", err)
	}
	svc, ok := raw.(methodCaller)
	if !ok {
		t.Fatalf("retrospect 服务没有 Call 方法: %T", raw)
	}

	out, err := svc.Call(context.Background(), "review", map[string]any{
		"sessionId": "s1", "turnId": "turn-1", "state": "done",
		"userText":      "以后回答都用中文,代码注释也用中文,不要再写英文注释了。",
		"assistantText": "好的,记住了:以后一律用中文回答,代码注释也用中文。",
	})
	if err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	reviewed, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("回顾结果形状不对: %T %+v", out, out)
	}
	if reviewed["action"] != "remember" || asInt(reviewed["written"]) != 1 {
		t.Fatalf("回顾结果不正确: %+v", reviewed)
	}

	body, err := os.ReadFile(filepath.Join(dir, ".ada", "retrospect.json"))
	if err != nil {
		t.Fatalf("记忆文件没有写出: %v", err)
	}
	var doc struct {
		Records []struct {
			Text       string   `json:"text"`
			Tags       []string `json:"tags"`
			Kinds      []string `json:"kinds"`
			TurnID     string   `json:"turnId"`
			Importance int      `json:"importance"`
		} `json:"records"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("记忆文件不是合法 JSON: %v", err)
	}
	if len(doc.Records) != 1 {
		t.Fatalf("应有 1 条记忆,实际 %d", len(doc.Records))
	}
	if !strings.Contains(doc.Records[0].Text, "中文") || doc.Records[0].TurnID != "turn-1" {
		t.Fatalf("记忆内容不正确: %+v", doc.Records[0])
	}

	// 与「中文」相关的请求:回忆被注入到系统消息里。
	got, err := app.Root().Waterfall(context.Background(), llm.EventRequest, &llm.Request{
		Model: "fake",
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: "你是助手"}}},
			{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "请用中文回答这个问题"}}},
		},
	})
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	req := got.(*llm.Request)
	injected := ""
	for _, m := range req.Messages {
		if m.Role == llm.RoleSystem && strings.Contains(m.Text(), "【会话回顾】") {
			injected = m.Text()
		}
	}
	if injected == "" || !strings.Contains(injected, "中文") {
		t.Fatalf("没有注入回顾: %+v", req.Messages)
	}
}

// 太短的一轮不值得回顾:脚本直接跳过,不调用模型、不写文件。
func TestJSSessionRetrospectSkipsShortTurn(t *testing.T) {
	dir := t.TempDir()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-llm", nil)
	raw, err := app.Root().Service("llm")
	if err != nil {
		t.Fatalf("取 llm 服务失败: %v", err)
	}
	reg := raw.(*llm.Registry)
	if _, err := reg.Register(fakeLLM{text: `{"action":"skip","reason":"寒暄","kinds":[],"memories":[]}`}); err != nil {
		t.Fatalf("注册假 provider 失败: %v", err)
	}
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})

	manifest, err := plugin.Load("../../plugins/core/retrospect")
	if err != nil {
		t.Fatalf("读取清单失败: %v", err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造插件失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(map[string]any{"minChars": 200}))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}
	raw, err = app.Root().Service("retrospect")
	if err != nil {
		t.Fatalf("取 retrospect 服务失败: %v", err)
	}
	out, err := raw.(methodCaller).Call(context.Background(), "review", map[string]any{
		"sessionId": "s1", "turnId": "turn-2", "state": "done",
		"userText": "你好", "assistantText": "你好,有什么可以帮你?",
	})
	if err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	reviewed := out.(map[string]any)
	if reviewed["action"] != "skip" || asInt(reviewed["written"]) != 0 {
		t.Fatalf("短对话应跳过,实际 %+v", reviewed)
	}
	if _, err := os.Stat(filepath.Join(dir, ".ada", "retrospect.json")); !os.IsNotExist(err) {
		t.Fatalf("跳过时不应写文件: %v", err)
	}
}

// mountRetrospectRecall 挂只做召回的最小装配:seam-llm / seam-fs / fs-local / retrospect。
// 记忆文件直接写盘(不经过 review),把模型调用从这条用例里拿掉——要验证的是注入位置,
// 不是判定链(判定链由上面两个用例覆盖)。
func mountRetrospectRecall(t *testing.T, dir string) *kernel.App {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-llm", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})

	manifest, err := plugin.Load("../../plugins/core/retrospect")
	if err != nil {
		t.Fatalf("读取清单失败: %v", err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造插件失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(map[string]any{}))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, ".ada"), 0o755); err != nil {
		t.Fatalf("建记忆目录失败: %v", err)
	}
	doc := `{"version":1,"updatedAt":"2026-12-11T00:00:00Z","records":[` +
		`{"id":"r1","text":"用户要求始终用中文回答,代码注释也用中文。","tags":["preference","中文"],"importance":4}]}`
	if err := os.WriteFile(filepath.Join(dir, ".ada", "retrospect.json"), []byte(doc), 0o644); err != nil {
		t.Fatalf("写记忆文件失败: %v", err)
	}
	return app
}

// requestWithQuestion 用同一段历史 + 不同的当前问题跑一次 llm/request 改写。
func requestWithQuestion(t *testing.T, app *kernel.App, question string) []llm.Message {
	t.Helper()
	req := &llm.Request{
		Model: "fake",
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: "你是助手"}}},
			{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "历史第一轮"}}},
			{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "历史回复"}}},
			{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: question}}},
		},
	}
	out, err := app.Root().Waterfall(context.Background(), llm.EventRequest, req)
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	got, ok := out.(*llm.Request)
	if !ok || got == nil {
		t.Fatalf("waterfall 返回形状不对: %T", out)
	}
	return got.Messages
}

// lastUserIndex 返回最后一条用户消息的下标(没有则 -1)。
func lastUserIndex(msgs []llm.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == llm.RoleUser {
			return i
		}
	}
	return -1
}

// TestRetrospectRecallSitsAtTail 守住缓存前提:召回按当前问题变化,必须追加在历史对话之后。
//
// 两个不同问法的请求共用同一段历史,最后一条 user 之前的消息必须逐字节相同:
// 一旦召回被插回头部(旧实现),第 1 条 system 之后的内容都会随问法变化,
// 前缀缓存在每轮第一个 token 处就失配。
func TestRetrospectRecallSitsAtTail(t *testing.T) {
	dir := t.TempDir()
	app := mountRetrospectRecall(t, dir)

	cases := map[string][]llm.Message{
		"请用中文回答这个问题": requestWithQuestion(t, app, "请用中文回答这个问题"),
		"中文的回答再详细一点": requestWithQuestion(t, app, "中文的回答再详细一点"),
	}
	for question, msgs := range cases {
		lastUser := lastUserIndex(msgs)
		if lastUser < 0 {
			t.Fatalf("%s: 请求里没有用户消息: %+v", question, msgs)
		}
		recallAt := -1
		for i, m := range msgs {
			if strings.Contains(m.Text(), "【会话回顾】") {
				recallAt = i
			}
		}
		if recallAt < 0 {
			t.Fatalf("%s: 没有注入回顾: %+v", question, msgs)
		}
		if recallAt <= lastUser {
			t.Fatalf("%s: 回顾(%d)必须排在最后一条用户消息(%d)之后: %+v", question, recallAt, lastUser, msgs)
		}
		for i := 0; i < lastUser; i++ {
			if strings.Contains(msgs[i].Text(), "【会话回顾】") {
				t.Fatalf("%s: 回顾出现在历史对话里(下标 %d),每个新问题都会让缓存前缀失效: %+v",
					question, i, msgs)
			}
		}
	}

	first, second := cases["请用中文回答这个问题"], cases["中文的回答再详细一点"]
	a, b := first[:lastUserIndex(first)], second[:lastUserIndex(second)]
	if len(a) != len(b) {
		t.Fatalf("两个问法的前缀长度不同: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].Text() != b[i].Text() {
			t.Fatalf("前缀第 %d 条随问法变化(缓存会从这里失效): %q vs %q", i, a[i].Text(), b[i].Text())
		}
	}
}
