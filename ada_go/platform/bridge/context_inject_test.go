package bridge_test

// context-inject 已迁到 TS(plugins/policy/context-inject/plugin.ts):
// 走 llm/request waterfall,把工作区文件并入第一条 system 消息;
// 读文件必须经 fs 策略链,失败只跳过。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
)

func mountContextInject(t *testing.T, cfg map[string]any, withFS bool, dir string) *kernaltest.App {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if withFS {
		mountBuiltin(t, app, "seam-fs", nil)
		mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})
	}
	manifest, err := plugin.Load("../../plugins/policy/context-inject")
	if err != nil {
		t.Fatalf("读取 context-inject 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 context-inject 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(cfg))
	if err != nil {
		t.Fatalf("挂载 context-inject 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("context-inject 未就绪: %v", err)
	}
	return app
}

func runRequestWaterfall(t *testing.T, app *kernaltest.App, req *seamllm.Request) *seamllm.Request {
	t.Helper()
	v, err := app.Root().Waterfall(context.Background(), seamllm.EventRequest, req)
	if err != nil {
		t.Fatalf("llm/request waterfall 失败: %v", err)
	}
	out, ok := v.(*seamllm.Request)
	if !ok || out == nil {
		t.Fatalf("waterfall 返回类型不对: %T", v)
	}
	return out
}

func systemText(m *seamllm.Message) string {
	var b strings.Builder
	for _, block := range m.Content {
		if block.Kind == seamllm.BlockText {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

func TestJSContextInjectFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# 规则\n始终用中文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := mountContextInject(t, map[string]any{"title": "项目约定", "files": []string{"AGENTS.md"}}, true, dir)

	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	if len(req.Messages) != 2 {
		t.Fatalf("应并进已有 system 消息而不是新增: %+v", req.Messages)
	}
	text := systemText(&req.Messages[0])
	for _, want := range []string{"base", "## 项目约定", "### AGENTS.md", "# 规则", "始终用中文"} {
		if !strings.Contains(text, want) {
			t.Fatalf("注入内容缺少 %q:\n%s", want, text)
		}
	}
}

func TestJSContextInjectTruncates(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("中文规则。", 400)
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	app := mountContextInject(t, map[string]any{"files": []string{"AGENTS.md"}, "maxBytes": 300}, true, dir)

	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	if len(req.Messages) < 1 || req.Messages[0].Role != seamllm.RoleSystem {
		t.Fatalf("没有 system 时应新建一条: %+v", req.Messages)
	}
	text := systemText(&req.Messages[0])
	if !strings.Contains(text, "上下文已截断") {
		t.Fatalf("超预算时应带截断说明:\n%s", text)
	}
	if len(text) > 300 {
		t.Fatalf("截断后仍超过 maxBytes: %d", len(text))
	}
}

func TestJSContextInjectStaticTextWithoutFS(t *testing.T) {
	// 没有 fs 服务时,插件仍应能注入静态 text(不能因为 import 失败而装配不了)。
	app := mountContextInject(t, map[string]any{"text": "静态上下文"}, false, "")
	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	if len(req.Messages) < 1 || req.Messages[0].Role != seamllm.RoleSystem {
		t.Fatalf("没有 system 时应新建一条: %+v", req.Messages)
	}
	if got := systemText(&req.Messages[0]); !strings.Contains(got, "## 工作区上下文") || !strings.Contains(got, "静态上下文") {
		t.Fatalf("静态文本没有注入:\n%s", got)
	}
}

func TestJSContextInjectMissingFileSkipped(t *testing.T) {
	dir := t.TempDir()
	app := mountContextInject(t, map[string]any{"files": []string{"NOPE.md"}}, true, dir)
	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	if len(req.Messages) != 2 || systemText(&req.Messages[0]) != "base" {
		t.Fatalf("文件缺失时不应改动请求: %+v", req.Messages)
	}
}
