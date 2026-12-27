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
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
)

func mountContextInject(t *testing.T, cfg map[string]any, withFS bool, dir string) *kernaltest.App {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	if withFS {
		mountBuiltinReadyOK(t, app, "seam-fs", nil)
		mountBuiltinReadyOK(t, app, "fs-local", map[string]any{"workspace": dir})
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
	mountReadyOK(t, app, p, cfg)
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

// TestJSContextInjectFreezesHeadPerSession 守住头部冻结:会话中途改
// AGENTS.md 不再改 system 头部(否则整段历史前缀缓存全废),变化只在
// 尾部以 user 角色短提示;新会话读最新版。
func TestJSContextInjectFreezesHeadPerSession(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte("# 规则 v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := mountContextInject(t, map[string]any{"files": []string{"AGENTS.md"}}, true, dir)
	mkReq := func(sess string) *seamllm.Request {
		return &seamllm.Request{SessionID: sess, Messages: []seamllm.Message{
			{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
		}}
	}
	first := runRequestWaterfall(t, app, mkReq("sess-a"))
	if got := systemText(&first.Messages[0]); !strings.Contains(got, "规则 v1") {
		t.Fatalf("首调应注入 v1:\n%s", got)
	}
	if err := os.WriteFile(path, []byte("# 规则 v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := runRequestWaterfall(t, app, mkReq("sess-a"))
	if got := systemText(&second.Messages[0]); !strings.Contains(got, "规则 v1") || strings.Contains(got, "规则 v2") {
		t.Fatalf("同会话头部必须冻结 v1,改文件不能废缓存:\n%s", got)
	}
	last := second.Messages[len(second.Messages)-1]
	if last.Role != seamllm.RoleUser || !strings.Contains(last.Text(), "【工作区上下文已变更】") {
		t.Fatalf("变化应在尾部以 user 短提示: %+v", second.Messages)
	}
	fresh := runRequestWaterfall(t, app, mkReq("sess-b"))
	if got := systemText(&fresh.Messages[0]); !strings.Contains(got, "规则 v2") {
		t.Fatalf("新会话应读最新版 v2:\n%s", got)
	}
}

// TestJSContextInjectDiscoversNestedAgents 守住 AGENTS.md 识别:根 + 一层
// 子目录自动发现(不靠 preset 逐个列),优先级明示,深层在根之后;
// discoverAgents=false 时只读配置 files。
func TestJSContextInjectDiscoversNestedAgents(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("根约定"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "ada_go")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "AGENTS.md"), []byte("子目录约定"), 0o644); err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(dir, ".hidden")
	if err := os.MkdirAll(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "AGENTS.md"), []byte("隐藏约定"), 0o644); err != nil {
		t.Fatal(err)
	}
	mkReq := func() *seamllm.Request {
		return &seamllm.Request{Messages: []seamllm.Message{
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
		}}
	}
	app := mountContextInject(t, map[string]any{"files": []string{"README.md"}}, true, dir)
	text := systemText(&runRequestWaterfall(t, app, mkReq()).Messages[0])
	for _, want := range []string{"### AGENTS.md", "根约定", "### ada_go/AGENTS.md", "子目录约定", "深层优先", "不覆盖安全"} {
		if !strings.Contains(text, want) {
			t.Fatalf("层级发现注入缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "隐藏约定") {
		t.Fatalf("隐藏目录不应被发现:\n%s", text)
	}
	if strings.Index(text, "根约定") > strings.Index(text, "子目录约定") {
		t.Fatalf("根 AGENTS.md 应排在深层之前:\n%s", text)
	}

	off := mountContextInject(t, map[string]any{"files": []string{"AGENTS.md"}, "discoverAgents": false}, true, dir)
	text = systemText(&runRequestWaterfall(t, off, mkReq()).Messages[0])
	if !strings.Contains(text, "根约定") || strings.Contains(text, "子目录约定") {
		t.Fatalf("discoverAgents=false 应只读配置 files:\n%s", text)
	}
}
