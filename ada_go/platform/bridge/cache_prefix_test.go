package bridge_test

// 前缀缓存的可执行约束:把所有「上下文注入」放在同一条请求里,验证
//
//	[system + 工作区上下文 + 工具索引 + 历史对话 …][回顾 → 记忆 → 时间]
//
// 换一个问法时,最后一条 user 之前的头段必须逐字节相同(缓存前缀不被动),
// 易变块必须全部排在历史对话之后,且时间在最外层(最容易变的最小块放最后)。
//
// 单独的注入者各有自己的位置用例(TestVolatileInjectionsSitAtTail /
// TestRetrospectRecallSitsAtTail / TestPlanInjectedAtTail);这条用例守的是
// 「组合在一起仍然成立」——新增一个头部易变注入时,它会先红。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

const (
	markRetrospect = "【会话回顾】"
	markMemory     = "【长期记忆】"
	markToolIndex  = "【工具索引】"
	markWorkspace  = "## 工作区上下文"
	markTime       = "## 当前时间"
)

// mountAllCachedInjectors 把稳定注入(工作区上下文 / 工具索引)与易变注入
// (回顾 / 记忆 / 时间)装进同一个 app,供组合位置用例使用。
func mountAllCachedInjectors(t *testing.T) *kernel.App {
	t.Helper()
	dir := t.TempDir()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})
	mountBuiltin(t, app, "seam-llm", nil)

	mountInto(t, app, "../../plugins/tool/memory-helper", map[string]any{
		"autoRecall": true, "recallLimit": 3, "recallMaxChars": 400,
	})
	mountInto(t, app, "../../plugins/core/retrospect", map[string]any{
		"recallLimit": 2, "recallMaxChars": 200,
	})
	mountInto(t, app, "../../plugins/tool/tool-helper", map[string]any{
		"autoInject": true, "exposeAll": false, "expose": []string{},
	})
	mountInto(t, app, "../../plugins/policy/context-inject", map[string]any{
		"title": "工作区上下文", "files": []string{"AGENTS.md"},
	})
	mountInto(t, app, "../../plugins/policy/time-inject", map[string]any{"utcOffsetMinutes": 480})

	// 工作区文件:context-inject 的稳定输入。
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"),
		[]byte("# 工作区约定\n- 代码注释使用中文。\n"), 0o644); err != nil {
		t.Fatalf("写 AGENTS.md 失败: %v", err)
	}

	// 长期记忆:走 memory_write(与真实路径一致)。
	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*seamtools.Registry)
	args, _ := json.Marshal(map[string]any{
		"text": "用户要求始终用中文回答,代码注释也用中文。",
		"tags": []string{"preference", "中文"}, "scope": "user", "importance": 4,
	})
	if _, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: "memory_write", Args: args}); err != nil {
		t.Fatalf("写入记忆失败: %v", err)
	}

	// 会话回顾记忆:直接写盘,把模型调用从这条用例里拿掉。
	if err := os.MkdirAll(filepath.Join(dir, ".ada"), 0o755); err != nil {
		t.Fatalf("建 .ada 失败: %v", err)
	}
	doc := `{"version":1,"updatedAt":"2026-12-11T00:00:00Z","records":[` +
		`{"id":"r1","text":"用户明确要求用中文写注释。","tags":["中文"],"importance":4}]}`
	if err := os.WriteFile(filepath.Join(dir, ".ada", "retrospect.json"), []byte(doc), 0o644); err != nil {
		t.Fatalf("写回顾记忆失败: %v", err)
	}
	return app
}

// requestForQuestion 造一条带同一段历史的请求,只换当前问题。
func requestForQuestion(question string) *seamllm.Request {
	return &seamllm.Request{
		Model: "model", SessionID: "sess-cache", TurnID: "turn-1",
		Messages: []seamllm.Message{
			{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "你是助手"}}},
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "历史第一轮"}}},
			{Role: seamllm.RoleAssistant, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "历史回复"}}},
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: question}}},
		},
	}
}

// indexOfMarker 返回第一条包含 marker 的消息下标;没有则 -1。
func indexOfMarker(msgs []seamllm.Message, marker string) int {
	for i := range msgs {
		if strings.Contains(msgs[i].Text(), marker) {
			return i
		}
	}
	return -1
}

// TestCachePrefixStableAcrossQuestions 守住组合后的位置约定:
//
//	头段(最后一条 user 之前)不随问法变化 → 缓存前缀命中;
//	回顾、记忆、时间全部排在历史对话之后;时间在最末尾。
func TestCachePrefixStableAcrossQuestions(t *testing.T) {
	app := mountAllCachedInjectors(t)

	questions := []string{"请用中文回答这个问题", "中文的回答再详细一点"}
	runs := make([][]seamllm.Message, 0, len(questions))
	for _, q := range questions {
		out := runRequestWaterfall(t, app, requestForQuestion(q))
		runs = append(runs, out.Messages)
	}

	for i, msgs := range runs {
		lastUser := -1
		for j := range msgs {
			if msgs[j].Role == seamllm.RoleUser {
				lastUser = j
			}
		}
		if lastUser < 0 {
			t.Fatalf("第 %d 条请求没有用户消息: %+v", i+1, msgs)
		}

		// 稳定注入必须在头段里,用例才不是空转。
		if indexOfMarker(msgs[:lastUser], markWorkspace) < 0 {
			t.Fatalf("第 %d 条请求缺少工作区上下文: %+v", i+1, msgs)
		}
		if indexOfMarker(msgs[:lastUser], markToolIndex) < 0 {
			t.Fatalf("第 %d 条请求缺少工具索引: %+v", i+1, msgs)
		}

		// 易变注入一律排在历史对话之后,并且时间在最末尾。
		retro, mem, tm := indexOfMarker(msgs, markRetrospect), indexOfMarker(msgs, markMemory), indexOfMarker(msgs, markTime)
		if retro < 0 || mem < 0 || tm < 0 {
			t.Fatalf("第 %d 条请求缺少易变注入(回顾=%d 记忆=%d 时间=%d): %+v", i+1, retro, mem, tm, msgs)
		}
		if retro <= lastUser || mem <= lastUser || tm <= lastUser {
			t.Fatalf("第 %d 条请求的易变注入跑进了历史(最后一条 user=%d,回顾=%d 记忆=%d 时间=%d): %+v",
				i+1, lastUser, retro, mem, tm, msgs)
		}
		if !(retro < mem && mem < tm) {
			t.Fatalf("第 %d 条请求的尾部顺序应为 回顾→记忆→时间(实际 %d/%d/%d): %+v",
				i+1, retro, mem, tm, msgs)
		}
		if tm != len(msgs)-1 {
			t.Fatalf("时间必须是最后一条消息(最容易变的最小块放最深): 时间=%d 共=%d", tm, len(msgs))
		}
	}

	// 两个问法的头段必须逐字节相同:这是缓存能命中的前提。
	prefix := func(msgs []seamllm.Message) []seamllm.Message {
		for j := len(msgs) - 1; j >= 0; j-- {
			if msgs[j].Role == seamllm.RoleUser {
				return msgs[:j]
			}
		}
		return msgs
	}
	a, b := prefix(runs[0]), prefix(runs[1])
	if len(a) != len(b) {
		t.Fatalf("两个问法的头段长度不同: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].Text() != b[i].Text() {
			t.Fatalf("头段第 %d 条随问法变化(缓存会从这里失效): %q vs %q", i, a[i].Text(), b[i].Text())
		}
	}
}
