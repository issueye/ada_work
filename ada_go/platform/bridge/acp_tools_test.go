package bridge_test

// host-helper 已迁到 TS:ada:host(历史模块名,背后是 seam/host)提供宿主的读/写能力,
// 能力声明与宿主校验都保留;terminal/run 已按 ADR 0026 删除。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	acp "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeACP struct {
	caps    acp.Capabilities
	readFn  func(ctx context.Context, sessionID, path string, line, limit int) (string, error)
	written map[string]string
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
	manifest, err := plugin.Load("../../plugins/tool/host-helper")
	if err != nil {
		t.Fatalf("读取 host-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 host-helper 失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 host-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("host-helper 未就绪: %v", err)
	}
	tools, err := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return tools, reg
}

func TestJSACPTools(t *testing.T) {
	fake := &fakeACP{caps: acp.Capabilities{ReadTextFile: true, WriteTextFile: true}}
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
	res := call("host_read_file", "sess-1", `{"path":"/x"}`)
	if res.Status != seamtools.StatusOK || text(res) != "file:/x" {
		t.Fatalf("读取结果不对: %+v", res)
	}
	res = call("host_read_file", "sess-1", `{"path":"  "}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "path 不能为空") {
		t.Fatalf("空 path 应报错: %+v", res)
	}
	res = call("host_read_file", "", `{"path":"/x"}`)
	if res.Status != seamtools.StatusDenied || !strings.Contains(text(res), "缺少会话") {
		t.Fatalf("缺少会话应 denied: %+v", res)
	}

	// 写:写入宿主并回报字节数。
	res = call("host_write_file", "sess-1", `{"path":"/x","content":"abc"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "已写入 /x(3 字节)") {
		t.Fatalf("写入结果不对: %+v", res)
	}
	if fake.written["/x"] != "abc" {
		t.Fatalf("写入内容不对: %+v", fake.written)
	}

	// terminal 已删除:旧工具名不再注册。
	if _, err := reg.Invoke(context.Background(), seamtools.CallInfo{
		Name: "acp_run", SessionID: "sess-1", Args: json.RawMessage(`{"command":"echo"}`),
	}); err == nil {
		t.Fatal("acp_run 应不再注册")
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
		{"host_read_file", `{"path":"/x"}`, "宿主未声明 fs.read"},
		{"host_write_file", `{"path":"/x","content":"a"}`, "宿主未声明 fs.write"},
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
