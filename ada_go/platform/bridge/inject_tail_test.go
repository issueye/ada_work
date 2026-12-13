package bridge_test

// 注入位置决定缓存命中:容易变的那几块(记忆召回等)必须排在历史对话之后。
// 这里把记忆召回放进一条带历史的请求,钉住「易变块只能在历史之后」这条约定。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// mountVolatileInjectors 挂上 memory-helper(autoRecall),并写一条记忆。
func mountVolatileInjectors(t *testing.T) *kernel.App {
	t.Helper()
	dir := t.TempDir()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})

	manifest, err := plugin.Load("../../plugins/tool/memory-helper")
	if err != nil {
		t.Fatalf("读取 memory-helper 清单失败: %v", err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造 memory-helper 失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(map[string]any{
		"autoRecall": true, "recallLimit": 3, "recallMaxChars": 400,
	}))
	if err != nil {
		t.Fatalf("挂载 memory-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("memory-helper 未就绪: %v", err)
	}

	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*seamtools.Registry)
	args, _ := json.Marshal(map[string]any{
		"text": "用户偏好中文回答,代码注释也使用中文。", "tags": []string{"preference"},
		"scope": "user", "importance": 4,
	})
	if _, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: "memory_write", Args: args}); err != nil {
		t.Fatalf("写入记忆失败: %v", err)
	}
	return app
}

// TestVolatileInjectionsSitAtTail 守住缓存前提:
//
//	[system, 稳定注入块…, 历史对话…, 记忆召回]
//
// 记忆召回每次可能变,它排在对话之后 → 变动只让自身重算;
// 前面的 system / 技能 / 工具索引 / 整段历史对话仍在缓存前缀里。
func TestVolatileInjectionsSitAtTail(t *testing.T) {
	app := mountVolatileInjectors(t)

	req := &seamllm.Request{SessionID: "sess-tail", TurnID: "turn-1", Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "你是助手"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "历史第一轮"}}},
		{Role: seamllm.RoleAssistant, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "历史回复"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "请用中文回答这个问题"}}},
	}}
	out, err := app.Root().Waterfall(context.Background(), seamllm.EventRequest, req)
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	msgs := out.(*seamllm.Request).Messages

	memAt, lastUserAt := -1, -1
	for i, m := range msgs {
		text := m.Text()
		if strings.Contains(text, "【长期记忆】") {
			memAt = i
		}
		if m.Role == seamllm.RoleUser {
			lastUserAt = i
		}
	}
	if memAt < 0 || lastUserAt < 0 {
		t.Fatalf("两块都要存在(mem=%d user=%d): %+v", memAt, lastUserAt, msgs)
	}
	if memAt <= lastUserAt {
		t.Fatalf("记忆召回(%d)必须排在最后一条用户消息(%d)之后: %+v", memAt, lastUserAt, msgs)
	}
	if memAt != len(msgs)-1 {
		t.Fatalf("记忆召回应是最后一块(实际 %d / 共 %d 条): %+v", memAt, len(msgs), msgs)
	}
}
