package bridge_test

// 注入位置决定缓存命中:容易变的那几块(记忆召回、时间)必须排在历史对话之后。
// 这里把「记忆 + 时间」放在同一条请求里,钉住它们的相对位置。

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

// mountVolatileInjectors 挂上 memory-helper(autoRecall)+ time-inject,并写一条记忆。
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

	mountInto(t, app, "../../plugins/policy/time-inject", map[string]any{"utcOffsetMinutes": 480})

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
//	[system, 稳定注入块…, 历史对话…, 记忆召回, 时间]
//
// 记忆召回想会变、时间每分钟变,它们排在对话之后 → 变动只让「自身之后」重算;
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

	memAt, timeAt, lastUserAt := -1, -1, -1
	for i, m := range msgs {
		text := m.Text()
		if strings.Contains(text, "【长期记忆】") {
			memAt = i
		}
		if strings.Contains(text, "## 当前时间") {
			timeAt = i
		}
		if m.Role == seamllm.RoleUser {
			lastUserAt = i
		}
	}
	if memAt < 0 || timeAt < 0 || lastUserAt < 0 {
		t.Fatalf("三块都要存在(mem=%d time=%d user=%d): %+v", memAt, timeAt, lastUserAt, msgs)
	}
	if memAt <= lastUserAt {
		t.Fatalf("记忆召回(%d)必须排在最后一条用户消息(%d)之后: %+v", memAt, lastUserAt, msgs)
	}
	if timeAt <= memAt {
		t.Fatalf("时间(%d)应排在记忆召回(%d)之后(最容易变的最小块放最后): %+v", timeAt, memAt, msgs)
	}
}
