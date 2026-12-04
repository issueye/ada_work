package bridge_test

// acp-helper 已迁到 TS:ada:acp 提供 ACP client 的读/写/终端能力,
// 能力声明与宿主校验都保留,终端用完即释放、超时补 kill。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	acp "github.com/issueye/ada_go_v2/plugins/seam/acp"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeACP struct {
	caps      acp.Capabilities
	readFn    func(ctx context.Context, sessionID, path string, line, limit int) (string, error)
	written   map[string]string
	output    acp.TerminalOutput
	exit      acp.ExitStatus
	waitBlock bool
	killed    bool
	released  bool
}

func (f *fakeACP) Capabilities() acp.Capabilities { return f.caps }

func (f *fakeACP) ReadTextFile(ctx context.Context, sessionID, path string, line, limit int) (string, error) {
	if f.readFn != nil {
		return f.readFn(ctx, sessionID, path, line, limit)
	}
	return "file:" + path, nil
}

func (f *fakeACP) WriteTextFile(_ context.Context, sessionID, path, content string) error {
	if f.written == nil {
		f.written = map[string]string{}
	}
	f.written[path] = content
	return nil
}

func (f *fakeACP) CreateTerminal(_ context.Context, _ string, _ acp.TerminalRequest) (string, error) {
	return "term-1", nil
}

func (f *fakeACP) TerminalOutput(_ context.Context, _, _ string) (acp.TerminalOutput, error) {
	return f.output, nil
}

func (f *fakeACP) WaitForExit(ctx context.Context, _, _ string) (acp.ExitStatus, error) {
	if f.waitBlock {
		<-ctx.Done()
		return acp.ExitStatus{}, ctx.Err()
	}
	return f.exit, nil
}

func (f *fakeACP) KillTerminal(_ context.Context, _, _ string) error {
	f.killed = true
	return nil
}

func (f *fakeACP) ReleaseTerminal(_ context.Context, _, _ string) error {
	f.released = true
	return nil
}

func mountACPTools(t *testing.T, fake *fakeACP) (*seamtools.Registry, *acp.Registry) {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p kernel.Plugin) {
		t.Helper()
		if _, err := app.Plugin(p, kernel.NewConfig(nil)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
	}
	mount(seamtools.Plugin())
	mount(acp.Plugin())
	reg, err := kernel.Service[*acp.Registry](app.Root(), acp.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load("../../plugins/tool/acp-helper")
	if err != nil {
		t.Fatalf("读取 acp-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 acp-helper 失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 acp-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("acp-helper 未就绪: %v", err)
	}
	tools, err := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return tools, reg
}

func TestJSACPTools(t *testing.T) {
	fake := &fakeACP{caps: acp.Capabilities{ReadTextFile: true, WriteTextFile: true, Terminal: true}}
	reg, _ := mountACPTools(t, fake)

	call := func(name, sessionID, args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(context.Background(), seamtools.CallInfo{
			Name: name, SessionID: sessionID, Args: json.RawMessage(args),
		})
		if err != nil {
			t.Fatalf("调用 %s 失败: %v", name, err)
		}
		return res
	}
	text := func(res seamtools.Result) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].Text
	}

	// 读:内容原样返回;能力/会话缺失时是 denied。
	res := call("acp_read_file", "sess-1", `{"path":"/x"}`)
	if res.Status != seamtools.StatusOK || text(res) != "file:/x" {
		t.Fatalf("读取结果不对: %+v", res)
	}
	res = call("acp_read_file", "sess-1", `{"path":"  "}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "path 不能为空") {
		t.Fatalf("空 path 应报错: %+v", res)
	}
	res = call("acp_read_file", "", `{"path":"/x"}`)
	if res.Status != seamtools.StatusDenied || !strings.Contains(text(res), "缺少会话") {
		t.Fatalf("缺少会话应 denied: %+v", res)
	}

	// 写:写入客户端并回报字节数。
	res = call("acp_write_file", "sess-1", `{"path":"/x","content":"abc"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "已写入 /x(3 字节)") {
		t.Fatalf("写入结果不对: %+v", res)
	}
	if fake.written["/x"] != "abc" {
		t.Fatalf("写入内容不对: %+v", fake.written)
	}

	// 终端:正常退出返回输出。
	fake.output = acp.TerminalOutput{Output: "hello\n"}
	zero := 0
	fake.exit = acp.ExitStatus{ExitCode: &zero}
	res = call("acp_run", "sess-1", `{"command":"echo","args":["hello"]}`)
	if res.Status != seamtools.StatusOK || text(res) != "hello\n" {
		t.Fatalf("终端结果不对: %+v", res)
	}
	if !fake.released {
		t.Fatal("终端没有释放")
	}

	// 非零退出与信号都按 error 返回。
	one := 1
	fake.exit = acp.ExitStatus{ExitCode: &one}
	res = call("acp_run", "sess-1", `{"command":"false"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "退出码 1") {
		t.Fatalf("非零退出应报错: %+v", res)
	}
	sig := "SIGTERM"
	fake.exit = acp.ExitStatus{Signal: &sig}
	res = call("acp_run", "sess-1", `{"command":"kill"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "被信号终止: SIGTERM") {
		t.Fatalf("信号终止应报错: %+v", res)
	}

	// 客户端截断输出时补提示。
	fake.exit = acp.ExitStatus{ExitCode: &zero}
	fake.output = acp.TerminalOutput{Output: "partial", Truncated: true}
	res = call("acp_run", "sess-1", `{"command":"cat"}`)
	if !strings.Contains(text(res), "partial") || !strings.Contains(text(res), "(客户端已截断输出)") {
		t.Fatalf("截断提示缺失: %+v", res)
	}

	// 超时:kill + 释放,状态为 timeout。
	fake.waitBlock = true
	fake.killed = false
	fake.released = false
	res = call("acp_run", "sess-1", `{"command":"sleep","timeoutSeconds":1}`)
	if res.Status != seamtools.StatusTimeout || !strings.Contains(text(res), "等待终端超时(1s)") {
		t.Fatalf("超时结果不对: %+v", res)
	}
	if !fake.killed || !fake.released {
		t.Fatalf("超时后应 kill 并释放终端: killed=%v released=%v", fake.killed, fake.released)
	}
}

func TestJSACPToolsDeniedByCaps(t *testing.T) {
	fake := &fakeACP{caps: acp.Capabilities{}}
	reg, _ := mountACPTools(t, fake)
	cases := []struct {
		tool string
		args string
		want string
	}{
		{"acp_read_file", `{"path":"/x"}`, "未声明 fs.readTextFile"},
		{"acp_write_file", `{"path":"/x","content":"a"}`, "未声明 fs.writeTextFile"},
		{"acp_run", `{"command":"echo"}`, "未声明 terminal"},
	}
	for _, tc := range cases {
		res, err := reg.Invoke(context.Background(), seamtools.CallInfo{
			Name: tc.tool, SessionID: "sess-1", Args: json.RawMessage(tc.args),
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != seamtools.StatusDenied || !strings.Contains(res.Content[0].Text, tc.want) {
			t.Fatalf("%s 应 denied(%s): %+v", tc.tool, tc.want, res)
		}
	}
}
