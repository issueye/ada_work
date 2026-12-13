package bridge_test

// policy/tool-result-cap 的接线:注册到 tools/post-execute 之后,工具结果
// 在**回到 agent 之前**就被截断——进会话的是截断版,后续每轮请求都更小。

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestToolResultCapPolicy(t *testing.T) {
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "tool-result-cap", map[string]any{"maxBytes": 2048})

	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*tools.Registry)
	big := strings.Repeat("结果正文。", 4096) // 约 20 KiB
	if _, err := reg.Register(tools.ToolDef{
		Name: "big_tool",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Content: []llm.Block{{Kind: llm.BlockText, Text: big}}}, nil
		},
	}); err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: "big_tool"})
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("内容块数量不对: %+v", res.Content)
	}
	got := res.Content[0].Text
	if len(got) > 2048 {
		t.Fatalf("结果 %d 字节,超过配置上限 2048", len(got))
	}
	if !strings.Contains(got, "结果已截断") {
		head := got
		if len(head) > 120 {
			head = head[:120]
		}
		t.Fatalf("缺少截断标记: %q", head)
	}
}
