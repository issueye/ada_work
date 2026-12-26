package bridge_test

// retrospect 的存储已并入宿主统一记忆(host.memory.*):脚本只做「判定 + 写记忆」,
// 不再写工作区文件、也不再自己召回。这里用一个假的宿主记忆服务覆盖两条链:
//   - agent/turn-end → 后台监听 → 判定 → memory.write(会话由事件上下文带过去);
//   - 服务方法 review 直接调用(测试与调试入口)。
// 召回与注入位置归 memory-helper,见 stub_memory_test.go / cache_prefix_test.go。

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// fakeLLM 是只回一句固定文本的 provider:回顾插件的判定与写入由脚本负责,
// 这里只验证「脚本→ada:llm→provider」这条链路与结果解析。
type fakeLLM struct {
	text         string
	finish       llm.FinishReason
	outputTokens int
}

func (f fakeLLM) Name() string { return "fake" }
func (f fakeLLM) Version() int { return 1 }
func (f fakeLLM) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "fake", ContextWindow: 8192}}, nil
}

func (f fakeLLM) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	return llm.Response{Message: llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: f.text}},
	}, Finish: f.finish, Usage: llm.Usage{OutputTokens: f.outputTokens}}, nil
}

func (f fakeLLM) Stream(ctx context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	return f.Complete(ctx, req)
}

// fakeMemoryHost 是 host.memory.* 的替身:只实现 memory.write,并按正文去重,
// 与宿主真实实现的行为一致(同作用域同正文 → deduped=true)。
type fakeMemoryHost struct {
	mu       sync.Mutex
	caps     rpc.Capabilities
	writes   []map[string]any
	session  string
	known    map[string]bool
	skills   []map[string]any
	sklKnown map[string]bool
	// skillAttempts 记录 skill.write 被调用的次数:没有 skill 扩展时插件不该调用。
	skillAttempts int
}

func (f *fakeMemoryHost) Capabilities() rpc.Capabilities { return f.caps }

func (f *fakeMemoryHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}

func (f *fakeMemoryHost) WriteTextFile(context.Context, string, string, string) error { return nil }

func (f *fakeMemoryHost) Invoke(_ context.Context, sessionID, method string, params map[string]any,
	out any) error {
	switch method {
	case "memory.write":
		f.mu.Lock()
		f.session = sessionID
		text, _ := params["text"].(string)
		if f.known == nil {
			f.known = map[string]bool{}
		}
		deduped := f.known[text]
		if !deduped {
			f.known[text] = true
			f.writes = append(f.writes, params)
		}
		f.mu.Unlock()
		body, _ := json.Marshal(map[string]any{
			"record": map[string]any{"id": "mem-1", "text": text}, "deduped": deduped,
		})
		return json.Unmarshal(body, out)
	case "skill.write":
		f.mu.Lock()
		f.skillAttempts++
		f.session = sessionID
		id, _ := params["id"].(string)
		if f.sklKnown == nil {
			f.sklKnown = map[string]bool{}
		}
		existing := f.sklKnown[id]
		if !existing {
			f.sklKnown[id] = true
			f.skills = append(f.skills, params)
		}
		f.mu.Unlock()
		written, exists := 0, 0
		if existing {
			exists = 1
		} else {
			written = 1
		}
		body, _ := json.Marshal(map[string]any{"id": id, "written": written, "existing": exists})
		return json.Unmarshal(body, out)
	default:
		return fmt.Errorf("未实现的扩展方法: %s", method)
	}
}

// snapshot 返回已写入的记录与会话 id 的副本:后台回顾在别的协程里写。
func (f *fakeMemoryHost) snapshot() ([]map[string]any, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.writes...), f.session
}

// skillSnapshot 返回已写入的技能参数副本。
func (f *fakeMemoryHost) skillSnapshot() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.skills...)
}

// memoryHost 造一个带 memory 扩展的假宿主。
func memoryHost() *fakeMemoryHost {
	return &fakeMemoryHost{caps: rpc.Capabilities{Extensions: []string{"memory"}}}
}

// skillHost 造一个同时声明 memory 与 skill 扩展的假宿主。
func skillHost() *fakeMemoryHost {
	return &fakeMemoryHost{caps: rpc.Capabilities{Extensions: []string{"memory", "skill"}}}
}

// methodCaller 是 TS 服务(提供方是脚本)的调用入口。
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

// mountRetrospect 挂回顾需要的全部服务:llm / host / session + 记忆 provider,
// 再挂 retrospect 本身;返回 app、会话注册表与上报收集器。
func mountRetrospect(t *testing.T, host *fakeMemoryHost, cfg map[string]any) (*kernaltest.App, *session.Registry, *reviewUpdates) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})

	mountBuiltinReadyOK(t, app, "seam-llm", nil)
	mountBuiltinReadyOK(t, app, "seam-host", nil)
	mountBuiltinReadyOK(t, app, "seam-session", nil)
	mountBuiltinReadyOK(t, app, "session-memory", nil)

	reg := kernaltest.Service[*rpc.Registry](t, app, rpc.ServiceName)
	if _, err := reg.Set(host); err != nil {
		t.Fatalf("设置宿主失败: %v", err)
	}
	mountInto(t, app, "../../plugins/core/retrospect", cfg)

	sessions := kernaltest.Service[*session.Registry](t, app, "session")
	updates := &reviewUpdates{}
	app.Root().On(seamcontrol.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 1 {
			if u, coerceOK := seamcontrol.CoerceUpdate(args[0]); coerceOK && u.Kind == "retrospect/result" {
				updates.add(u)
			}
		}
		return nil, nil
	})
	return app, sessions, updates
}

// reviewUpdates 收集 retrospect 上报到 control/update 的判定结果。
type reviewUpdates struct {
	mu   sync.Mutex
	list []seamcontrol.Update
}

func (r *reviewUpdates) add(u seamcontrol.Update) {
	r.mu.Lock()
	r.list = append(r.list, u)
	r.mu.Unlock()
}

func (r *reviewUpdates) snapshot() []seamcontrol.Update {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]seamcontrol.Update(nil), r.list...)
}

// reviewData 是上报载荷的形状。
type reviewData struct {
	Action        string   `json:"action"`
	Written       int      `json:"written"`
	SkillsWritten int      `json:"skillsWritten"`
	Reason        string   `json:"reason"`
	Kinds         []string `json:"kinds"`
}

// registerReviewLLM 把 fake provider 注册进 llm 服务。
func registerReviewLLM(t *testing.T, app *kernaltest.App, text string) {
	t.Helper()
	raw, err := app.Root().Service("llm")
	if err != nil {
		t.Fatalf("取 llm 服务失败: %v", err)
	}
	if _, err := raw.(*llm.Registry).Register(fakeLLM{text: text}); err != nil {
		t.Fatalf("注册假 provider 失败: %v", err)
	}
}

const rememberJSON = `{"action":"remember","reason":"用户要求中文","kinds":["总结"],"memories":[` +
	`{"text":"用户要求始终用中文回答,代码注释也用中文。","tags":["preference"],"importance":4,"block":"user"}]}`

// reviewPayload 是一轮足够长的对话,能过 minChars。
func reviewPayload() map[string]any {
	return map[string]any{
		"sessionId": "s1", "turnId": "turn-1", "state": "done",
		"userText":      "以后回答都用中文,代码注释也用中文,不要再写英文注释了。",
		"assistantText": "好的,记住了:以后一律用中文回答,代码注释也用中文。",
		"toolCalls":     1,
	}
}

// TestJSSessionRetrospectViaTurnEnd 验证触发链:agent/turn-end 经后台监听进入回顾,
// 事件立即返回,记忆随后写进宿主(bot 作用域由宿主解析,插件不传作用域)。
func TestJSSessionRetrospectViaTurnEnd(t *testing.T) {
	host := memoryHost()
	app, sessions, updates := mountRetrospect(t, host, map[string]any{"minChars": 40})
	registerReviewLLM(t, app, rememberJSON)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "turn-end"})
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	ctx := session.WithSession(context.Background(), sess)

	start := time.Now()
	app.Root().EmitContext(ctx, seamagent.EventTurnEnd, seamagent.TurnEndEvent{
		SessionID: sess.ID(), TurnID: "turn-1", State: "done",
		UserText:      "以后回答都用中文,代码注释也用中文,不要再写英文注释了。",
		AssistantText: "好的,记住了:以后一律用中文回答,代码注释也用中文。",
		ToolCalls:     1,
	})
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("turn-end 派发被回顾阻塞了 %s", elapsed)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		if writes, _ := host.snapshot(); len(writes) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("后台回顾没有写入宿主记忆")
		}
		time.Sleep(20 * time.Millisecond)
	}
	writes, gotSession := host.snapshot()
	if gotSession != sess.ID() {
		t.Fatalf("写记忆时的会话应是当前会话(%s),实际 %q", sess.ID(), gotSession)
	}
	params := writes[0]
	if text, _ := params["text"].(string); !strings.Contains(text, "中文") {
		t.Fatalf("写入的正文不对: %+v", params)
	}
	// 判定结果要上报给宿主:桌面靠它显示这一轮的「回顾」行。
	got := updates.snapshot()
	if len(got) != 1 || got[0].TurnID != "turn-1" || got[0].SessionID != sess.ID() {
		t.Fatalf("回顾结果没有上报: %+v", got)
	}
	var data reviewData
	if err := json.Unmarshal(got[0].Data, &data); err != nil || data.Action != "remember" || data.Written != 1 {
		t.Fatalf("上报载荷不对: %s", got[0].Data)
	}
}

// TestJSSessionRetrospect 走服务方法 review:判定 remember → 写入宿主记忆,
// 类型(总结)并进标签,正文与重要度按模型输出落库。
func TestJSSessionRetrospect(t *testing.T) {
	host := memoryHost()
	app, sessions, updates := mountRetrospect(t, host, map[string]any{"minChars": 40})
	registerReviewLLM(t, app, rememberJSON)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "review"})
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	raw, err := app.Root().Service("retrospect")
	if err != nil {
		t.Fatalf("取 retrospect 服务失败: %v", err)
	}
	out, err := raw.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", reviewPayload())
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
	writes, _ := host.snapshot()
	if len(writes) != 1 {
		t.Fatalf("应写入 1 条记忆,实际 %d", len(writes))
	}
	params := writes[0]
	if text, _ := params["text"].(string); !strings.Contains(text, "中文") {
		t.Fatalf("记忆正文不正确: %+v", params)
	}
	if imp, _ := params["importance"].(float64); int(imp) != 4 {
		t.Fatalf("重要度应透传 4: %+v", params)
	}
	tags, _ := params["tags"].([]any)
	if !hasTag(tags, "总结") || !hasTag(tags, "preference") {
		t.Fatalf("回顾类型应并进标签: %+v", tags)
	}
	if _, bad := params["scope"]; bad {
		t.Fatalf("插件不该自己声明作用域: %+v", params)
	}
	// 分层落块（批 D）：block 透传给宿主写常驻记忆块，origin 记回顾来源；
	// 临时过程不进长期记忆靠提示词口径（见 plugin.ts SYSTEM_PROMPT）。
	if block, _ := params["block"].(string); block != "user" {
		t.Fatalf("回顾应把记忆归入 user 块: %+v", params)
	}
	if origin, _ := params["origin"].(string); origin != "retrospect" {
		t.Fatalf("回顾写入应带 origin=retrospect: %+v", params)
	}
	// 服务入口也要上报,桌面在使用「直接 review」的调试路径时同样看得到。
	if got := updates.snapshot(); len(got) != 1 {
		t.Fatalf("服务入口没有上报: %+v", got)
	}
}

// budgetReviewLLM 记录回顾调用实际拿到的 maxTokens；默认预算必须给推理模型的
// 思考 token 留空间，否则真实对话会在返回 JSON 前就把预算耗尽。
type budgetReviewLLM struct {
	fakeLLM
	maxTokens int
}

func (b *budgetReviewLLM) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	b.maxTokens = req.MaxTokens
	return b.fakeLLM.Complete(ctx, req)
}

func (b *budgetReviewLLM) Stream(ctx context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	return b.Complete(ctx, req)
}

// TestJSSessionRetrospectDefaultBudget 守住回顾默认预算 4096：用真实推理模型复现时，
// 320（甚至 1024）会被思考 token 吃光，出现空 content/截断 JSON 的解析失败。
func TestJSSessionRetrospectDefaultBudget(t *testing.T) {
	host := memoryHost()
	app, sessions, _ := mountRetrospect(t, host, map[string]any{"minChars": 40})
	raw, err := app.Root().Service("llm")
	if err != nil {
		t.Fatalf("取 llm 服务失败: %v", err)
	}
	model := &budgetReviewLLM{fakeLLM: fakeLLM{text: rememberJSON}}
	if _, err := raw.(*llm.Registry).Register(model); err != nil {
		t.Fatalf("注册预算探针模型失败: %v", err)
	}
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "budget"})
	kernaltest.NoErr(t, err)
	svc, _ := app.Root().Service("retrospect")
	out, err := svc.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", reviewPayload())
	if err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	reviewed := out.(map[string]any)
	if reviewed["action"] != "remember" {
		t.Fatalf("应能解析并写入: %+v", reviewed)
	}
	if model.maxTokens != 4096 {
		t.Fatalf("回顾默认 maxTokens=%d, want 4096", model.maxTokens)
	}
}

// TestJSSessionRetrospectTruncatedReason 守住失败归因：占满输出预算时返回可读的
// 「被截断」原因，而不是笼统地归咎于“模型没有给出可解析的判定”。
func TestJSSessionRetrospectTruncatedReason(t *testing.T) {
	host := memoryHost()
	app, sessions, updates := mountRetrospect(t, host, map[string]any{"minChars": 40})
	raw, err := app.Root().Service("llm")
	if err != nil {
		t.Fatalf("取 llm 服务失败: %v", err)
	}
	// 模拟兼容端点：已经截断到预算，但 finish 仍回报 stop。
	model := fakeLLM{text: `{"action":"remember","reason":"x","kinds":["总结"],"memories":[{"text":"截断`, finish: llm.FinishStop, outputTokens: 4096}
	if _, err := raw.(*llm.Registry).Register(model); err != nil {
		t.Fatalf("注册截断模型失败: %v", err)
	}
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "truncated"})
	kernaltest.NoErr(t, err)
	svc, _ := app.Root().Service("retrospect")
	out, err := svc.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", reviewPayload())
	if err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	reviewed := out.(map[string]any)
	reason, _ := reviewed["reason"].(string)
	if reviewed["action"] != "skip" || !strings.Contains(reason, "模型输出被截断") {
		t.Fatalf("应明确报告截断: %+v", reviewed)
	}
	if got := updates.snapshot(); len(got) != 1 {
		t.Fatalf("截断也应上报原因: %+v", got)
	}
}

// hasTag 判断标签数组里有没有某个值。
func hasTag(tags []any, want string) bool {
	for _, t := range tags {
		if s, _ := t.(string); s == want {
			return true
		}
	}
	return false
}

// TestJSSessionRetrospectSkipsShortTurn 守住「太短的一轮不值得回顾」:
// 脚本直接跳过,不调用模型、不写记忆。
func TestJSSessionRetrospectSkipsShortTurn(t *testing.T) {
	host := memoryHost()
	app, sessions, updates := mountRetrospect(t, host, map[string]any{"minChars": 200})
	registerReviewLLM(t, app, `{"action":"skip","reason":"寒暄","kinds":[],"memories":[]}`)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "short"})
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	raw, err := app.Root().Service("retrospect")
	if err != nil {
		t.Fatalf("取 retrospect 服务失败: %v", err)
	}
	out, err := raw.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", map[string]any{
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
	if writes, _ := host.snapshot(); len(writes) != 0 {
		t.Fatalf("跳过时不应写记忆: %+v", writes)
	}
	// 跳过也要上报:界面上「回顾 · 未记录」是用户判断功能是否生效的依据。
	got := updates.snapshot()
	if len(got) != 1 {
		t.Fatalf("跳过也应上报: %+v", got)
	}
	var data reviewData
	if err := json.Unmarshal(got[0].Data, &data); err != nil || data.Action != "skip" || data.Reason == "" {
		t.Fatalf("跳过的上报载荷不对: %s", got[0].Data)
	}
}

// TestJSSessionRetrospectWithoutHostMemory 守住「没有宿主记忆就不跑」:
// 纯 CLI 没有 memory 扩展,第一次触发就跳过并给出原因,而不是报错或白调一次模型。
func TestJSSessionRetrospectWithoutHostMemory(t *testing.T) {
	host := &fakeMemoryHost{caps: rpc.Capabilities{}}
	app, sessions, updates := mountRetrospect(t, host, map[string]any{"minChars": 40})
	registerReviewLLM(t, app, rememberJSON)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "headless"})
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	raw, err := app.Root().Service("retrospect")
	if err != nil {
		t.Fatalf("取 retrospect 服务失败: %v", err)
	}
	out, err := raw.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", reviewPayload())
	if err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	reviewed := out.(map[string]any)
	if reviewed["action"] != "skip" || reviewed["reason"] != "当前宿主没有统一记忆" {
		t.Fatalf("没有宿主记忆时应跳过并说明原因: %+v", reviewed)
	}
	if writes, _ := host.snapshot(); len(writes) != 0 {
		t.Fatalf("禁用时不应写记忆: %+v", writes)
	}
	if got := updates.snapshot(); len(got) != 1 {
		t.Fatalf("没有宿主记忆也要上报: %+v", got)
	}
}

// skillJSON 是「这一轮形成了可复用做法」的判定:不写记忆,只生成一个技能。
const skillJSON = `{"action":"remember","reason":"形成了可复用的排障步骤","kinds":["归纳"],"memories":[],"skills":[` +
	`{"name":"登录错误码排查","id":"login-error-check",` +
	`"description":"遇到登录错误码不一致时按这套步骤排查",` +
	`"body":"## 步骤\n1. 先区分 4xx 与 5xx：4xx 多为参数或权限，5xx 看服务端日志与依赖。\n2. 在网关、应用、认证三处各取一条同一请求的日志，确认错误码在哪一层被改写。\n3. 对照接口契约检查默认分支与异常分支是否都返回同一套错误码。\n4. 补一个覆盖 4xxx 与 5xxx 的回归测试，再改文档里的错误码表。"}]}`

// TestJSSessionRetrospectWritesSkill 守住「回顾也能生成技能」:有 skill 扩展时
// 技能写进宿主(机器人私有作用域),结果里区分记忆与技能条数。
func TestJSSessionRetrospectWritesSkill(t *testing.T) {
	host := skillHost()
	app, sessions, updates := mountRetrospect(t, host, map[string]any{"minChars": 40})
	registerReviewLLM(t, app, skillJSON)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "skill"})
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	raw, err := app.Root().Service("retrospect")
	if err != nil {
		t.Fatalf("取 retrospect 服务失败: %v", err)
	}
	out, err := raw.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", reviewPayload())
	if err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	reviewed := out.(map[string]any)
	if reviewed["action"] != "remember" || asInt(reviewed["skillsWritten"]) != 1 {
		t.Fatalf("应生成 1 个技能: %+v", reviewed)
	}
	if asInt(reviewed["written"]) != 0 {
		t.Fatalf("没有记忆时 written 应为 0: %+v", reviewed)
	}
	skills := host.skillSnapshot()
	if len(skills) != 1 {
		t.Fatalf("应写入 1 个技能,实际 %d", len(skills))
	}
	params := skills[0]
	if id, _ := params["id"].(string); id != "login-error-check" {
		t.Fatalf("技能 id 不对: %+v", params)
	}
	if body, _ := params["body"].(string); !strings.Contains(body, "步骤") {
		t.Fatalf("技能正文应透传步骤: %+v", params)
	}
	if _, bad := params["botId"]; bad {
		t.Fatalf("插件不该自己声明机器人: %+v", params)
	}
	// 上报里也要区分技能条数,否则桌面只会看到「记住 0 条」。
	got := updates.snapshot()
	if len(got) != 1 {
		t.Fatalf("技能结果也应上报: %+v", got)
	}
	var data reviewData
	if err := json.Unmarshal(got[0].Data, &data); err != nil || data.SkillsWritten != 1 {
		t.Fatalf("上报载荷缺少技能条数: %s", got[0].Data)
	}
}

// TestJSSessionRetrospectSkipsSkillWithoutHostExtension 守住降级:宿主没有 skill 扩展
// 时不调用 skill.write,也不把「没地方写」误报成失败。
func TestJSSessionRetrospectSkipsSkillWithoutHostExtension(t *testing.T) {
	host := memoryHost()
	app, sessions, updates := mountRetrospect(t, host, map[string]any{"minChars": 40})
	registerReviewLLM(t, app, skillJSON)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "skill-off"})
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	raw, err := app.Root().Service("retrospect")
	if err != nil {
		t.Fatalf("取 retrospect 服务失败: %v", err)
	}
	out, err := raw.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", reviewPayload())
	if err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	reviewed := out.(map[string]any)
	reason, _ := reviewed["reason"].(string)
	if reviewed["action"] != "skip" || !strings.Contains(reason, "不支持技能写入") {
		t.Fatalf("没有 skill 扩展时应跳过并说明: %+v", reviewed)
	}
	if host.skillAttempts != 0 {
		t.Fatalf("没有 skill 扩展时不该调用 skill.write: %d", host.skillAttempts)
	}
	if got := updates.snapshot(); len(got) != 1 {
		t.Fatalf("跳过也要上报: %+v", got)
	}
}

// promptCaptureLLM 记录回顾提示词,守住字数上限明示给模型。
type promptCaptureLLM struct {
	fakeLLM
	system string
}

func (p *promptCaptureLLM) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	for _, m := range req.Messages {
		p.system += m.Text() + "\n"
	}
	return p.fakeLLM.Complete(ctx, req)
}

func (p *promptCaptureLLM) Stream(ctx context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	return p.Complete(ctx, req)
}

// 回顾字数对齐:单条记忆上限与宿主记忆块条目上限同为 300 字,
// 提示词明示,模型写超也在插件侧收口到 300(不带省略号溢出),
// 不等宿主拒写才发现。
func TestJSSessionRetrospectMemoryCharsAligned(t *testing.T) {
	host := memoryHost()
	app, sessions, _ := mountRetrospect(t, host, map[string]any{"minChars": 40})
	long := strings.Repeat("偏", 500)
	model := &promptCaptureLLM{fakeLLM: fakeLLM{text: `{"action":"remember","reason":"长记忆","kinds":["总结"],"memories":[` +
		`{"text":"` + long + `","tags":[],"importance":4,"block":"user"}]}`}}
	raw, err := app.Root().Service("llm")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.(*llm.Registry).Register(model); err != nil {
		t.Fatal(err)
	}
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "review-chars"})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := app.Root().Service("retrospect")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.(methodCaller).Call(session.WithSession(context.Background(), sess), "review", reviewPayload()); err != nil {
		t.Fatalf("回顾失败: %v", err)
	}
	if !strings.Contains(model.system, "每条不超过 300 字") {
		t.Fatalf("提示词应明示记忆字数上限: %s", model.system)
	}
	writes, _ := host.snapshot()
	if len(writes) != 1 {
		t.Fatalf("应写入 1 条: %d", len(writes))
	}
	text, _ := writes[0]["text"].(string)
	if n := len([]rune(text)); n > 300 {
		t.Fatalf("记忆应收口到宿主上限 300 字,实际 %d", n)
	}
}
