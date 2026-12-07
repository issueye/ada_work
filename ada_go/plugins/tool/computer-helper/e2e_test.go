package computerhelper_test

// 端到端:假 OpenAI 端点 + 假 computer provider + 真实 agent-loop。
//
// 守住三件事:
//  1. 第二跳请求里 role=tool 消息只有文字,没有 image_url(OpenAI 兼容端点会 400);
//  2. 图片落在紧接这组 tool 消息之后的一条 role=user 消息里,是 data URL;
//  3. 会话的 tool/result 事件仍保留 image 块(UI/恢复历史不丢图)。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func TestEndToEndScreenshotWire(t *testing.T) {
	ctx := context.Background()

	// 假端点:第一跳让模型调用 computer_screenshot,第二跳回复文字。
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		bodies = append(bodies, body)
		turn := len(bodies)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		if turn == 1 {
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"type\":\"function\",\"function\":{\"name\":\"computer_screenshot\",\"arguments\":\"{}\"}}]}}]}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"看到了\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	app := kernel.New(kernel.Options{})
	defer func() { _ = app.Stop(ctx) }()
	mount := func(id string, cfg map[string]any) {
		t.Helper()
		mk, ok := builtins.Plugins()[id]
		if !ok {
			t.Fatalf("内置插件缺失: %s", id)
		}
		f, err := app.Plugin(mk(), kernel.NewConfig(cfg))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", id, err)
		}
		if err := f.Ready(ctx); err != nil {
			t.Fatalf("等待 %s 就绪失败: %v", id, err)
		}
	}
	mount("seam-session", nil)
	mount("session-memory", nil)
	mount("seam-prompts", nil)
	mount("seam-llm", nil)
	mount("llm-openai", map[string]any{"endpoint": srv.URL, "model": "fake-model"})
	mount("seam-tools", nil)
	mount("seam-computer", nil)

	fake := newFakeScreen()
	fiber, err := app.Plugin(kernel.Func("fake-computer", func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		chain, cerr := kernel.Service[*seamcomputer.Chain](ctx, "computer")
		if cerr != nil {
			return nil, cerr
		}
		return chain.Install(fake)
	}).WithInject("computer"), kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载假 provider 失败: %v", err)
	}
	if err := fiber.Ready(ctx); err != nil {
		t.Fatalf("假 provider 未就绪: %v", err)
	}

	mount("computer-helper", nil)
	mount("agent-loop", map[string]any{"model": "fake-model"})

	raw, err := app.Root().Service("agent")
	if err != nil {
		t.Fatal(err)
	}
	ag := raw.(*agentloop.Agent)
	sess, err := ag.Open(ctx, session.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(ctx, sess, "看一下我屏幕上现在是什么")
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if res.Text != "看到了" {
		t.Fatalf("最终回复 = %q", res.Text)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("应截屏一次,实际 %d 次", len(fake.requests))
	}

	// 1/2. 第二跳 wire:tool 消息不带图;紧随其后的 user 消息带 data URL。
	mu.Lock()
	got := append([]map[string]any(nil), bodies...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("应有两次模型请求,实际 %d 次", len(got))
	}
	msgs, ok := got[1]["messages"].([]any)
	if !ok || len(msgs) == 0 {
		t.Fatalf("第二跳请求没有 messages: %v", got[1])
	}
	lastTool := -1
	for i, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("消息 %d 不是对象: %T", i, raw)
		}
		if m["role"] != "tool" {
			continue
		}
		lastTool = i
		if _, ok := m["content"].(string); !ok {
			t.Fatalf("tool 消息的 content 应是字符串(不能带图): %#v", m["content"])
		}
		if body, _ := json.Marshal(m); strings.Contains(string(body), "image_url") {
			t.Fatalf("tool 消息里出现了 image_url: %s", body)
		}
	}
	if lastTool < 0 {
		t.Fatalf("第二跳请求里没有 tool 消息: %v", msgs)
	}
	if lastTool+1 >= len(msgs) {
		t.Fatalf("tool 消息之后应补一条带图的 user 消息: %v", msgs)
	}
	imageMsg, ok := msgs[lastTool+1].(map[string]any)
	if !ok || imageMsg["role"] != "user" {
		t.Fatalf("tool 之后应为 user 消息,实际 %v", msgs[lastTool+1])
	}
	parts, ok := imageMsg["content"].([]any)
	if !ok {
		t.Fatalf("带图 user 消息的 content 应是数组: %#v", imageMsg["content"])
	}
	var dataURL string
	for _, raw := range parts {
		part, _ := raw.(map[string]any)
		if part["type"] != "image_url" {
			continue
		}
		if u, ok := part["image_url"].(map[string]any); ok {
			dataURL, _ = u["url"].(string)
		}
	}
	want := "data:image/png;base64,UE5HLUJZVEVT" // []byte("PNG-BYTES")
	if dataURL != want {
		t.Fatalf("图片 data URL = %q,期望 %q", dataURL, want)
	}

	// 3. 会话 tool/result 事件保留 image 块。
	events, err := sess.Events(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events {
		if ev.Type != session.TypeToolResult {
			continue
		}
		var payload struct {
			Call struct {
				Name string `json:"name"`
			} `json:"call"`
			Result struct {
				Content []llm.Block `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("解析 tool/result 失败: %v", err)
		}
		if payload.Call.Name != "computer_screenshot" {
			continue
		}
		found = true
		for _, block := range payload.Result.Content {
			if block.Kind == llm.BlockImage && block.MimeType == "image/png" && block.Resource != "" {
				return
			}
		}
		t.Fatalf("tool/result 里没有 image 块: %+v", payload.Result.Content)
	}
	if !found {
		t.Fatal("会话里没有 computer_screenshot 的 tool/result 事件")
	}
}
