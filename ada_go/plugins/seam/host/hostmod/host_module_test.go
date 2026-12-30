package hostmod

// ada:host.invoke 的内部测试:会话绑定、参数校验与阻塞期心跳。
// 这里直接调用 hostRPCInvoke,避免为了心跳去等 20 秒。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	tools "github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_jsrt/pluginhost"
)

type blockingRPC struct {
	delay  time.Duration
	method string
	params map[string]any
}

func (b *blockingRPC) Capabilities() rpc.Capabilities {
	return rpc.Capabilities{}
}
func (b *blockingRPC) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (b *blockingRPC) WriteTextFile(context.Context, string, string, string) error { return nil }
func (b *blockingRPC) Invoke(ctx context.Context, sessionID, method string, params map[string]any, out any) error {
	b.method, b.params = method, params
	select {
	case <-time.After(b.delay):
	case <-ctx.Done():
		return ctx.Err()
	}
	p, ok := out.(*any)
	if !ok {
		return nil
	}
	*p = map[string]any{
		"bots":      []map[string]any{{"id": 1, "name": "小张"}},
		"sessionId": sessionID,
	}
	return nil
}

func TestHostRPCInvokeBindsSessionAndHeartbeats(t *testing.T) {
	old := rpcInvokeHeartbeat
	rpcInvokeHeartbeat = 5 * time.Millisecond
	defer func() { rpcInvokeHeartbeat = old }()

	app := kernaltest.NewApp(t, kernaltest.Options{})
	reg := rpc.NewRegistry()
	fake := &blockingRPC{delay: 30 * time.Millisecond}
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	toolsReg := tools.NewRegistry(app.Root())
	progress := make(chan tools.Progress, 8)
	dispose := app.Root().On(tools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 1 {
			if p, ok := args[0].(tools.Progress); ok {
				select {
				case progress <- p:
				default:
				}
			}
		}
		return nil, nil
	})
	defer func() { _ = dispose(context.Background()) }()

	call := tools.CallInfo{ID: "call-1", SessionID: "sess-1"}
	out, err := hostRPCInvoke(context.Background(), reg, toolsReg, call, true, "sess-1",
		"bot.list", `{"x":1}`, "等待 小张 完成…")
	if err != nil {
		t.Fatalf("invoke 失败: %v", err)
	}
	if fake.method != "bot.list" || fake.params["x"] != float64(1) {
		t.Fatalf("方法/参数未透传: %s %+v", fake.method, fake.params)
	}
	if !strings.Contains(out, "小张") || !strings.Contains(out, "sess-1") {
		t.Fatalf("结果未原样返回: %s", out)
	}
	select {
	case p := <-progress:
		if p.Text != "等待 小张 完成…" || p.Call.SessionID != "sess-1" {
			t.Fatalf("心跳内容不对: %+v", p)
		}
	case <-time.After(time.Second):
		t.Fatal("阻塞期间没有发出 tools/progress 心跳")
	}

	// 参数自带 sessionId:拒绝;由端点统一注入。
	if _, err := hostRPCInvoke(context.Background(), reg, toolsReg, call, true, "sess-1",
		"bot.list", `{"sessionId":"fake"}`, ""); err == nil {
		t.Fatal("自带 sessionId 应被拒绝")
	}
	// 没有当前工具调用且 ctx 上没有会话:拒绝,不能凭空发扩展请求。
	if _, err := hostRPCInvoke(context.Background(), reg, toolsReg, tools.CallInfo{}, false, "",
		"bot.list", "{}", ""); err == nil || !strings.Contains(err.Error(), "缺少会话") {
		t.Fatalf("无会话应拒绝: %v", err)
	}
	// 结果必须是 JSON 对象,不是字符串数组。
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil || parsed["bots"] == nil {
		t.Fatalf("返回值不是 JSON 对象: %v %s", err, out)
	}
}

// TestInvokeRequiresHostMethodsDeclaration 守住方法级授权:
// 声明 host:["host"] 只开放入口,invoke 的方法必须在清单
// hostMethods 声明;未声明(含零声明)一律 EDENIED,内置不例外。
func TestInvokeRequiresHostMethodsDeclaration(t *testing.T) {
	reg := rpc.NewRegistry()
	fake := &blockingRPC{delay: 0}
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	services := func(name string) (any, bool) {
		if name == rpc.ServiceName {
			return reg, true
		}
		return nil, false
	}
	invoke := func(declared []string, method string) error {
		info := pluginhost.CallInfo{PluginID: "demo", SessionID: "sess-1",
			Services: services, HostMethods: declared}
		_, err := call(context.Background(), info, "invoke",
			[]byte(`{"method":"`+method+`","params":{}}`))
		return err
	}
	if err := invoke([]string{"memory.*"}, "memory.search"); err != nil {
		t.Fatalf("已声明前缀下的方法应放行: %v", err)
	}
	if err := invoke([]string{"bot.send"}, "bot.send"); err != nil {
		t.Fatalf("已声明的精确方法应放行: %v", err)
	}
	for _, tc := range []struct {
		declared []string
		method   string
	}{
		{[]string{"memory.*"}, "bot.send"},
		{[]string{"bot.send"}, "bot.task.create"},
		{nil, "memory.search"},
		{[]string{}, "notify"},
	} {
		err := invoke(tc.declared, tc.method)
		if err == nil || !strings.Contains(err.Error(), "EDENIED") ||
			!strings.Contains(err.Error(), "hostMethods") {
			t.Fatalf("未声明方法 %q(声明 %v)应 EDENIED 拒绝,实际: %v", tc.method, tc.declared, err)
		}
	}
}

// fakeSession 是 identitySessionID 测试用的最小会话。
type fakeSession struct {
	id   string
	meta session.Meta
}

func (f *fakeSession) ID() string         { return f.id }
func (f *fakeSession) Meta() session.Meta { return f.meta }
func (f *fakeSession) Append(...session.Event) ([]uint64, error) {
	return nil, nil
}
func (f *fakeSession) Events(uint64, int) ([]session.Event, error) { return nil, nil }
func (f *fakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	return nil, func(context.Context) error { return nil }
}
func (f *fakeSession) Turn() session.TurnInfo { return session.TurnInfo{} }
func (f *fakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return f, func(context.Context) error { return nil }, nil
}
func (f *fakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (f *fakeSession) Project(string) (any, error)                          { return nil, nil }

// TestInvokeChildSessionInheritsRootIdentity 守住子代理会话调
// 反向方法(search_code 的 index.search)时以根会话作身份继承
// 父机器人绑定;旧子会话无 RootSessionID 回退父会话。
func TestInvokeChildSessionInheritsRootIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta session.Meta
		want string
	}{
		{"根会话坐标", session.Meta{Parent: "parent-1", RootSessionID: "root-1", Agent: "execute", Depth: 1}, "root-1"},
		{"旧子会话回退父", session.Meta{Parent: "parent-1", Agent: "execute", Depth: 1}, "parent-1"},
		{"主会话用自身", session.Meta{}, "child-1"},
		{"fork 不冒充父", session.Meta{Parent: "parent-1"}, "child-1"},
	} {
		ctx := session.WithSession(context.Background(), &fakeSession{id: "child-1", meta: tc.meta})
		if got := identitySessionID(ctx, "child-1"); got != tc.want {
			t.Fatalf("%s: identity=%q want %q", tc.name, got, tc.want)
		}
	}
	// ctx 会话与调用会话不一致时不借身份。
	ctx := session.WithSession(context.Background(), &fakeSession{
		id: "other", meta: session.Meta{RootSessionID: "root-1", Depth: 1},
	})
	if got := identitySessionID(ctx, "child-1"); got != "child-1" {
		t.Fatalf("不一致会话不应借身份: %q", got)
	}
}
