package bridge

// ada:acp.invoke 的内部测试:会话绑定、参数校验与阻塞期心跳。
// 这里直接调用 hostAcpInvoke,避免为了心跳去等 20 秒。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	acp "github.com/issueye/ada_go_v2/plugins/seam/acp"
	tools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type blockingACP struct {
	delay  time.Duration
	method string
	params map[string]any
}

func (b *blockingACP) Capabilities() acp.Capabilities {
	return acp.Capabilities{Extensions: []string{"bot"}}
}
func (b *blockingACP) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (b *blockingACP) WriteTextFile(context.Context, string, string, string) error { return nil }
func (b *blockingACP) CreateTerminal(context.Context, string, acp.TerminalRequest) (string, error) {
	return "", nil
}
func (b *blockingACP) TerminalOutput(context.Context, string, string) (acp.TerminalOutput, error) {
	return acp.TerminalOutput{}, nil
}
func (b *blockingACP) WaitForExit(context.Context, string, string) (acp.ExitStatus, error) {
	return acp.ExitStatus{}, nil
}
func (b *blockingACP) KillTerminal(context.Context, string, string) error    { return nil }
func (b *blockingACP) ReleaseTerminal(context.Context, string, string) error { return nil }
func (b *blockingACP) Invoke(ctx context.Context, sessionID, method string, params map[string]any, out any) error {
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

func TestHostAcpInvokeBindsSessionAndHeartbeats(t *testing.T) {
	old := acpInvokeHeartbeat
	acpInvokeHeartbeat = 5 * time.Millisecond
	defer func() { acpInvokeHeartbeat = old }()

	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	reg := acp.NewRegistry()
	fake := &blockingACP{delay: 30 * time.Millisecond}
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	toolsReg := tools.NewRegistry(app.Root())
	progress := make(chan tools.Progress, 8)
	dispose := app.Root().On(tools.EventProgress, func(_ context.Context, _ *kernel.Context, args []any) (any, error) {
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
	out, err := hostAcpInvoke(context.Background(), reg, toolsReg, call, true,
		"bot/list", `{"x":1}`, "等待 小张 完成…")
	if err != nil {
		t.Fatalf("invoke 失败: %v", err)
	}
	if fake.method != "bot/list" || fake.params["x"] != float64(1) {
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
	if _, err := hostAcpInvoke(context.Background(), reg, toolsReg, call, true,
		"bot/list", `{"sessionId":"fake"}`, ""); err == nil {
		t.Fatal("自带 sessionId 应被拒绝")
	}
	// 没有当前工具调用:拒绝,不能凭空发扩展请求。
	if _, err := hostAcpInvoke(context.Background(), reg, toolsReg, tools.CallInfo{}, false,
		"bot/list", "{}", ""); err == nil || !strings.Contains(err.Error(), "缺少会话") {
		t.Fatalf("无会话应拒绝: %v", err)
	}
	// 结果必须是 JSON 对象,不是字符串数组。
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil || parsed["bots"] == nil {
		t.Fatalf("返回值不是 JSON 对象: %v %s", err, out)
	}
}
