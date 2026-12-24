package bridge_test

// policy/tool-result-cap(TS)的接线与对等行为:注册到 tools/post-execute 之后,
// 工具结果在**回到 agent 之前**就被截断——进会话的是截断版,后续每轮请求都更小。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func mountToolResultCap(t *testing.T, cfg map[string]any) *tools.Registry {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountInto(t, app, "../../plugins/policy/tool-result-cap", cfg)
	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	return raw.(*tools.Registry)
}

func registerResultTool(t *testing.T, reg *tools.Registry, name string, res tools.Result) {
	t.Helper()
	if _, err := reg.Register(tools.ToolDef{
		Name: name,
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return res, nil
		},
	}); err != nil {
		t.Fatalf("注册工具 %s 失败: %v", name, err)
	}
}

func invokeResultTool(t *testing.T, reg *tools.Registry, name string) tools.Result {
	t.Helper()
	res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: name})
	if err != nil {
		t.Fatalf("调用工具 %s 失败: %v", name, err)
	}
	return res
}

// TestToolResultCapPolicy 守住接线本身:配置的 maxBytes 生效、带省略标记。
func TestToolResultCapPolicy(t *testing.T) {
	reg := mountToolResultCap(t, map[string]any{"maxBytes": 2048})
	big := strings.Repeat("结果正文。", 4096) // 约 20 KiB
	registerResultTool(t, reg, "big_tool", tools.Result{
		Content: []llm.Block{{Kind: llm.BlockText, Text: big}},
	})

	res := invokeResultTool(t, reg, "big_tool")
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

// TestToolResultCapTruncatesLongText 守住「不超过上限、头尾都保留」。
func TestToolResultCapTruncatesLongText(t *testing.T) {
	reg := mountToolResultCap(t, map[string]any{"maxBytes": 4096})
	body := "HEAD-" + strings.Repeat("中文测试。", 10000) + "-TAIL"
	registerResultTool(t, reg, "long", tools.Result{
		Content: []llm.Block{{Kind: llm.BlockText, Text: body}},
	})

	got := invokeResultTool(t, reg, "long").Content[0].Text
	if len(got) > 4096 {
		t.Fatalf("截断后 %d 字节,超过上限 4096", len(got))
	}
	if !strings.Contains(got, "结果已截断") {
		t.Fatalf("缺少省略标记: %q", got[:120])
	}
	if !strings.HasPrefix(got, "HEAD-") {
		t.Fatalf("头部丢失: %q", got[:40])
	}
	if !strings.HasSuffix(got, "-TAIL") {
		t.Fatalf("尾部丢失: %q", got[len(got)-40:])
	}
	if !utf8.ValidString(got) {
		t.Fatal("截断结果不是合法 UTF-8")
	}
}

// TestToolResultCapKeepsSmallText 守住「小结果不动」。
func TestToolResultCapKeepsSmallText(t *testing.T) {
	reg := mountToolResultCap(t, map[string]any{"maxBytes": 4096})
	registerResultTool(t, reg, "small", tools.Result{
		Content: []llm.Block{{Kind: llm.BlockText, Text: "短结果"}},
	})
	got := invokeResultTool(t, reg, "small").Content[0].Text
	if got != "短结果" {
		t.Fatalf("小结果被改写: %q", got)
	}
}

// TestToolResultCapSkipsNonText 守住图片/结构化块不被按字节切坏。
func TestToolResultCapSkipsNonText(t *testing.T) {
	reg := mountToolResultCap(t, map[string]any{"maxBytes": 1024})
	resource := strings.Repeat("x", 8192)
	registerResultTool(t, reg, "image", tools.Result{
		Content: []llm.Block{{Kind: llm.BlockImage, MimeType: "image/png", Resource: resource}},
	})
	got := invokeResultTool(t, reg, "image").Content[0]
	if got.Kind != llm.BlockImage || got.Resource != resource {
		t.Fatalf("图片块被改写: kind=%v len=%d", got.Kind, len(got.Resource))
	}
}

// TestToolResultCapKeepsDetailsAndStatus 守住「只改模型可见正文」。
func TestToolResultCapKeepsDetailsAndStatus(t *testing.T) {
	reg := mountToolResultCap(t, map[string]any{"maxBytes": 2048})
	details := json.RawMessage(`{"full":"` + strings.Repeat("x", 1024) + `"}`)
	registerResultTool(t, reg, "meta", tools.Result{
		Content:   []llm.Block{{Kind: llm.BlockText, Text: strings.Repeat("正文。", 3000)}},
		Details:   details,
		Status:    tools.StatusError,
		Terminate: true,
		Usage:     &llm.Usage{InputTokens: 7, OutputTokens: 3},
	})

	res := invokeResultTool(t, reg, "meta")
	if res.Status != tools.StatusError {
		t.Fatalf("状态被改写: %v", res.Status)
	}
	if string(res.Details) != string(details) {
		t.Fatalf("details 被改写: %s", res.Details)
	}
	if !res.Terminate {
		t.Fatal("Terminate 被改写")
	}
	if res.Usage == nil || res.Usage.InputTokens != 7 || res.Usage.OutputTokens != 3 {
		t.Fatalf("Usage 被改写: %+v", res.Usage)
	}
}

// TestToolResultCapNormalizesConfig 守住配置夹取:缺省/0 用 32768,过小抬到 512。
func TestToolResultCapNormalizesConfig(t *testing.T) {
	t.Run("缺省 32768", func(t *testing.T) {
		reg := mountToolResultCap(t, map[string]any{})
		registerResultTool(t, reg, "big", tools.Result{
			Content: []llm.Block{{Kind: llm.BlockText, Text: strings.Repeat("a", 40000)}},
		})
		got := invokeResultTool(t, reg, "big").Content[0].Text
		if len(got) > 32768 {
			t.Fatalf("缺省上限应为 32768,实际 %d 字节", len(got))
		}
		if !strings.Contains(got, "结果已截断") {
			t.Fatalf("缺少省略标记")
		}
	})

	t.Run("过小抬到 512", func(t *testing.T) {
		reg := mountToolResultCap(t, map[string]any{"maxBytes": 10})
		registerResultTool(t, reg, "big", tools.Result{
			Content: []llm.Block{{Kind: llm.BlockText, Text: strings.Repeat("a", 2000)}},
		})
		got := invokeResultTool(t, reg, "big").Content[0].Text
		if len(got) > 512 {
			t.Fatalf("下限应为 512,实际 %d 字节", len(got))
		}
		if !strings.Contains(got, "结果已截断") {
			t.Fatalf("缺少省略标记")
		}
	})
}

// TestToolResultCapKeepsUTF8Boundary 守住按字节截断不会切出半个字符。
func TestToolResultCapKeepsUTF8Boundary(t *testing.T) {
	reg := mountToolResultCap(t, map[string]any{"maxBytes": 1024})
	registerResultTool(t, reg, "cn", tools.Result{
		Content: []llm.Block{{Kind: llm.BlockText, Text: strings.Repeat("中文内容", 5000)}},
	})
	got := invokeResultTool(t, reg, "cn").Content[0].Text
	if !utf8.ValidString(got) || strings.Contains(got, "\uFFFD") {
		t.Fatalf("截断把字符切坏了: %q", got)
	}
}

// TestToolResultCapConcurrentLargeResults 守住并发收尾的大结果:
// 每个结果都要经过单 worker 的 JS 截断策略,多路同时到达时排队可能超过默认
// 2s 的监听预算。策略必须拿到足够预算,不能把工具调用误报成 post-execute 超时,
// 且每份返回都要真的落到 32 KiB 上限以内。
func TestToolResultCapConcurrentLargeResults(t *testing.T) {
	reg := mountToolResultCap(t, map[string]any{})
	body := strings.Repeat("结果abcXYZ。", (1<<20)/12)
	registerResultTool(t, reg, "large", tools.Result{
		Status:  tools.StatusOK,
		Content: []llm.Block{{Kind: llm.BlockText, Text: body}},
	})

	const workers = 8
	errs := make(chan string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: "large"})
			if err != nil {
				errs <- err.Error()
				return
			}
			if res.Status != tools.StatusOK || len(res.Content) != 1 {
				errs <- "工具结果状态或内容块异常"
				return
			}
			got := res.Content[0].Text
			if len(got) > 32768 || !strings.Contains(got, "结果已截断") {
				errs <- "并发结果未按默认上限截断"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatalf("并发大结果触发后置处理失败: %s", msg)
	}
}
