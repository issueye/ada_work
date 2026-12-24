package hostmod

// hostToolsInvoke 的图片剥离:ada:tools 的结果要整份 JSON 化交给脚本,
// image 块必须换成文字占位,否则几百 KB 的 base64 会过 JSON 边界(AGENTS §5.6)。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// TestHostToolsInvokeKeepsOuterCallID 守住嵌套调用的实时进度归属:内层工具只能
// 通过外层工具卡片展示,上报进度时必须沿用外层调用 id,否则会被控制层丢弃。
func TestHostToolsInvokeKeepsOuterCallID(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })

	fiber, err := app.Plugin(tools.Plugin(), contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 seam-tools 失败: %v", err)
	}
	if err := fiber.Ready(ctx); err != nil {
		t.Fatalf("seam-tools 未就绪: %v", err)
	}
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(tools.ToolDef{
		Name: "progressing", ReadOnly: true,
		Handler: func(hctx context.Context, call tools.CallInfo) (tools.Result, error) {
			if call.ID != "call-outer" {
				t.Errorf("内层调用 id = %q, 应沿用外层 call-outer", call.ID)
			}
			if call.Origin != "tool_exec" {
				t.Errorf("内层 Origin = %q, 应保留 tool_exec 归因", call.Origin)
			}
			reg.ReportProgress(hctx, call, "运行中 · 1 步", json.RawMessage(`{"progress":1}`))
			return tools.Result{
				Status:  tools.StatusOK,
				Content: []llm.Block{{Kind: llm.BlockText, Text: "完成"}},
				Details: json.RawMessage(`{"progress":2}`),
			}, nil
		},
	}); err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	var progress []tools.Progress
	app.Root().On(tools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if p, ok := args[0].(tools.Progress); ok {
				progress = append(progress, p)
			}
		}
		return nil, nil
	})

	outer := tools.CallInfo{ID: "call-outer", SessionID: "sess-1", TurnID: "turn-1", StepID: "step-1"}
	out, err := hostToolsInvoke(reg, ctx, outer, true, "progressing", "{}", 0)
	if err != nil {
		t.Fatalf("hostToolsInvoke 失败: %v", err)
	}
	if len(progress) != 1 {
		t.Fatalf("应收到内层 1 条运行期进度,实际 %d 条", len(progress))
	}
	p := progress[0]
	if p.Call.ID != outer.ID || p.Call.SessionID != outer.SessionID ||
		p.Call.TurnID != outer.TurnID || p.Call.StepID != outer.StepID {
		t.Fatalf("进度应沿用外层调用坐标,实际 %+v", p.Call)
	}
	if p.Call.Name != "progressing" || p.Call.Origin != "tool_exec" {
		t.Fatalf("内层工具名/来源不对: %+v", p.Call)
	}
	if p.Text != "运行中 · 1 步" || string(p.Details) != `{"progress":1}` {
		t.Fatalf("进度摘要或 details 丢失: %+v", p)
	}
	var payload struct {
		Status  string          `json:"status"`
		Details json.RawMessage `json:"details"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("解析返回结果失败: %v\n%s", err, out)
	}
	if payload.Status != string(tools.StatusOK) || string(payload.Details) != `{"progress":2}` {
		t.Fatalf("最终结果应继续透传状态与 details: %s", out)
	}
}

func TestHostToolsInvokeStripsImages(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })

	fiber, err := app.Plugin(tools.Plugin(), contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 seam-tools 失败: %v", err)
	}
	if err := fiber.Ready(ctx); err != nil {
		t.Fatalf("seam-tools 未就绪: %v", err)
	}
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(tools.ToolDef{
		Name: "shot", ReadOnly: true,
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{
				{Kind: llm.BlockText, Text: "已截屏"},
				{Kind: llm.BlockImage, MimeType: "image/png", Resource: "aGVsbG8="},
			}}, nil
		},
	}); err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	out, err := hostToolsInvoke(reg, ctx, tools.CallInfo{}, false, "shot", "{}", 0)
	if err != nil {
		t.Fatalf("hostToolsInvoke 失败: %v", err)
	}
	var payload struct {
		Status  string      `json:"status"`
		Content []llm.Block `json:"content"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("解析结果失败: %v\n%s", err, out)
	}
	if payload.Status != string(tools.StatusOK) {
		t.Fatalf("状态 = %q", payload.Status)
	}
	if len(payload.Content) != 2 {
		t.Fatalf("应有文字+占位两块,实际 %+v", payload.Content)
	}
	if payload.Content[0].Kind != llm.BlockText || payload.Content[0].Text != "已截屏" {
		t.Fatalf("文字块被改动: %+v", payload.Content[0])
	}
	placeholder := payload.Content[1]
	if placeholder.Kind != llm.BlockText || placeholder.Resource != "" {
		t.Fatalf("image 块应换成纯文字占位: %+v", placeholder)
	}
	if !strings.Contains(placeholder.Text, "已省略") || !strings.Contains(placeholder.Text, "computer_screenshot") {
		t.Fatalf("占位文案应说明原因与替代做法: %q", placeholder.Text)
	}
	if strings.Contains(out, "aGVsbG8=") {
		t.Fatalf("图片 base64 不应出现在脚本结果里: %s", out)
	}
}
