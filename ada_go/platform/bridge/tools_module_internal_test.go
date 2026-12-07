package bridge

// hostToolsInvoke 的图片剥离:ada:tools 的结果要整份 JSON 化交给脚本,
// image 块必须换成文字占位,否则几百 KB 的 base64 会过 JSON 边界(AGENTS §5.6)。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestHostToolsInvokeStripsImages(t *testing.T) {
	ctx := context.Background()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })

	fiber, err := app.Plugin(tools.Plugin(), kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 seam-tools 失败: %v", err)
	}
	if err := fiber.Ready(ctx); err != nil {
		t.Fatalf("seam-tools 未就绪: %v", err)
	}
	reg, err := kernel.Service[*tools.Registry](app.Root(), "tools")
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
