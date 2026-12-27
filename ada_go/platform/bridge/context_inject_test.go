package bridge_test

// context-inject 已迁到 TS(plugins/policy/context-inject/plugin.ts):
// 走 llm/request waterfall,把工作区文件并入第一条 system 消息;
// 读文件必须经 fs 策略链,失败只跳过。

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if !strings.Contains(text, "本文件已截断") || !strings.Contains(text, "截断:AGENTS.md") {
		t.Fatalf("超预算时应明示哪个文件被截断:\n%s", text)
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

// TestJSContextInjectDiscoverModes 守住 AGENTS.md 发现档位:默认只识别
// 根目录(子目录须显式开启),nested/旧 true/nestedAgents 别名扫一层
// 子目录,优先级明示、深层在根之后;false 只读配置 files。
func TestJSContextInjectDiscoverModes(t *testing.T) {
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
	inject := func(cfg map[string]any) string {
		app := mountContextInject(t, cfg, true, dir)
		return systemText(&runRequestWaterfall(t, app, mkReq()).Messages[0])
	}

	// 默认(root):只注入根 AGENTS.md,子目录不自动发现,但明示进子目录先读。
	text := inject(map[string]any{"files": []string{"README.md"}})
	if !strings.Contains(text, "根约定") || strings.Contains(text, "子目录约定") {
		t.Fatalf("默认应只识别根 AGENTS.md:\n%s", text)
	}
	if !strings.Contains(text, "子目录的 AGENTS.md 未自动注入") || !strings.Contains(text, "不覆盖安全") {
		t.Fatalf("root 档应明示子目录未自动注入与优先级:\n%s", text)
	}
	// 显式 "root" 与默认同口径。
	if text := inject(map[string]any{"discoverAgents": "root"}); strings.Contains(text, "子目录约定") {
		t.Fatalf("discoverAgents=root 不应扫子目录:\n%s", text)
	}
	// nested / 旧 true / nestedAgents 别名:根 + 一层子目录,隐藏目录跳过。
	for name, cfg := range map[string]map[string]any{
		"nested":       {"files": []string{"README.md"}, "discoverAgents": "nested"},
		"legacy true":  {"files": []string{"README.md"}, "discoverAgents": true},
		"nestedAgents": {"files": []string{"README.md"}, "nestedAgents": true},
	} {
		text := inject(cfg)
		for _, want := range []string{"### AGENTS.md", "根约定", "### ada_go/AGENTS.md", "子目录约定", "深层优先", "不覆盖安全"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 层级发现注入缺少 %q:\n%s", name, want, text)
			}
		}
		if strings.Contains(text, "隐藏约定") {
			t.Fatalf("%s 隐藏目录不应被发现:\n%s", name, text)
		}
		if strings.Index(text, "根约定") > strings.Index(text, "子目录约定") {
			t.Fatalf("%s 根 AGENTS.md 应排在深层之前:\n%s", name, text)
		}
	}
	// false:关发现,只读配置 files(连根也不自动识别)。
	text = inject(map[string]any{"files": []string{"README.md"}, "discoverAgents": false})
	if strings.Contains(text, "根约定") || strings.Contains(text, "子目录约定") {
		t.Fatalf("discoverAgents=false 应只读配置 files:\n%s", text)
	}
}

// TestJSContextInjectBudgetPriorityAndReport 守住预算分配与清单一致:
// AGENTS.md 先占预算、静态 text 其次、其余文件最后;截断/未注入在文本
// 尾部点名,上报清单只含实际进入文本的文件并附注截断/未注入。
func TestJSContextInjectBudgetPriorityAndReport(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("AGENTS.md", "根约定标记。"+strings.Repeat("约", 200))
	write("README.md", "说明标记。"+strings.Repeat("说", 800))
	write("NOTES.md", "笔记标记。"+strings.Repeat("记", 800))
	app := mountContextInject(t, map[string]any{
		"text":     "静态标记。" + strings.Repeat("静", 30),
		"files":    []string{"README.md", "NOTES.md"},
		"maxBytes": 2048,
	}, true, dir)
	reports := make(chan string, 4)
	dispose := app.Root().On("control/update", func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if m, ok := args[0].(map[string]any); ok {
				if data, ok := m["data"].(map[string]any); ok {
					if s, ok := data["text"].(string); ok {
						reports <- s
					}
				}
			}
		}
		return nil, nil
	})
	t.Cleanup(func() { _ = dispose(context.Background()) })

	req := runRequestWaterfall(t, app, &seamllm.Request{SessionID: "sess-budget", Messages: []seamllm.Message{
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	text := systemText(&req.Messages[0])
	if len(text) > 2048 {
		t.Fatalf("注入文本超过 maxBytes: %d\n%s", len(text), text)
	}
	for _, want := range []string{"根约定标记", "静态标记", "说明标记", "截断:README.md", "未注入:NOTES.md"} {
		if !strings.Contains(text, want) {
			t.Fatalf("预算分配注入缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "笔记标记") {
		t.Fatalf("未注入文件的内容不应出现在文本里:\n%s", text)
	}
	if strings.Index(text, "根约定标记") > strings.Index(text, "静态标记") ||
		strings.Index(text, "静态标记") > strings.Index(text, "说明标记") {
		t.Fatalf("分配顺序应为 AGENTS.md > 静态 text > 其余文件:\n%s", text)
	}
	select {
	case report := <-reports:
		// 清单主体只报实际进入文本的;NOTES.md 只能出现在未注入附注里。
		if !strings.HasPrefix(report, "AGENTS.md、README.md") ||
			!strings.Contains(report, "截断:README.md") ||
			!strings.Contains(report, "未注入:NOTES.md") {
			t.Fatalf("上报清单与实际注入不一致: %q", report)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有上报 context/injected")
	}
}

// TestJSContextInjectDiscoveryOverflow 守住发现上限明示:nested 发现超过
// 8 份时,超出的逐个点名进注入文本,不静默丢弃。
func TestJSContextInjectDiscoveryOverflow(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("根约定"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 9; i++ {
		sub := filepath.Join(dir, fmt.Sprintf("sub%d", i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "AGENTS.md"), []byte(fmt.Sprintf("约定%d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := mountContextInject(t, map[string]any{"discoverAgents": "nested"}, true, dir)
	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	text := systemText(&req.Messages[0])
	// 根 + sub0..sub6 共 8 份注入,sub7/sub8 超上限点名未注入。
	for _, want := range []string{"约定6", "超过发现上限 8 份未注入:sub7/AGENTS.md、sub8/AGENTS.md"} {
		if !strings.Contains(text, want) {
			t.Fatalf("发现上限明示缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "约定7") || strings.Contains(text, "约定8") {
		t.Fatalf("超上限文件内容不应注入:\n%s", text)
	}
}

// TestJSContextInjectCachesByListingSignature 守住清单签名缓存:文件
// size+mtime 不变时不重读(同尺寸改内容并恢复 mtime 仍用旧文本),
// mtime 或 size 变了才重读,变更提示照常触发。
func TestJSContextInjectCachesByListingSignature(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte("# 规则 AAAA\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	app := mountContextInject(t, map[string]any{"files": []string{"AGENTS.md"}}, true, dir)
	mkReq := func(sess string) *seamllm.Request {
		return &seamllm.Request{SessionID: sess, Messages: []seamllm.Message{
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
		}}
	}
	if got := systemText(&runRequestWaterfall(t, app, mkReq("sess-1")).Messages[0]); !strings.Contains(got, "AAAA") {
		t.Fatalf("首调应注入 AAAA:\n%s", got)
	}
	// 同尺寸改内容 + 恢复 mtime:签名不变,走缓存不重读。
	if err := os.WriteFile(path, []byte("# 规则 BBBB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := systemText(&runRequestWaterfall(t, app, mkReq("sess-2")).Messages[0]); !strings.Contains(got, "AAAA") {
		t.Fatalf("签名不变应复用缓存文本:\n%s", got)
	}
	// mtime 前进:签名变化,重读新版。
	later := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if got := systemText(&runRequestWaterfall(t, app, mkReq("sess-3")).Messages[0]); !strings.Contains(got, "BBBB") {
		t.Fatalf("mtime 变化应重读:\n%s", got)
	}
	// size 变化:同样重读。
	if err := os.WriteFile(path, []byte("# 规则 CCCCCCCC\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := systemText(&runRequestWaterfall(t, app, mkReq("sess-4")).Messages[0]); !strings.Contains(got, "CCCCCCCC") {
		t.Fatalf("size 变化应重读:\n%s", got)
	}
}
