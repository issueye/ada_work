package bridge_test

// 前缀缓存的可执行约束:把所有「上下文注入」放在同一条请求里,验证
//
//	[system + 工作区上下文 + 工具索引 + 历史对话 …][记忆]
//
// 换一个问法时,最后一条 user 之前的头段必须逐字节相同(缓存前缀不被动),
// 易变块必须全部排在历史对话之后。
//
// 单独的注入者各有自己的位置用例(TestVolatileInjectionsSitAtTail /
// TestPlanInjectedAtTail);这条用例守的是
// 「组合在一起仍然成立」——新增一个头部易变注入时,它会先红。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

const (
	markMemory    = "【长期记忆】"
	markToolIndex = "【工具索引】"
	markWorkspace = "## 工作区上下文"
)

// mountAllCachedInjectors 把稳定注入(工作区上下文 / 工具索引)与易变注入
// (记忆召回)装进同一个 app,供组合位置用例使用。
func mountAllCachedInjectors(t *testing.T) *kernaltest.App {
	t.Helper()
	dir := t.TempDir()
	app := kernaltest.NewApp(t, kernaltest.Options{})

	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	mountBuiltinReadyOK(t, app, "seam-fs", nil)
	mountBuiltinReadyOK(t, app, "fs-local", map[string]any{"workspace": dir})
	mountBuiltinReadyOK(t, app, "seam-llm", nil)

	mountStubMemory(t, app)
	mountInto(t, app, "../../plugins/tool/tool-helper", map[string]any{
		"autoInject": true,
	})
	// 一个没直接暴露的假工具:工具索引的隐藏集从请求 tools 派生
	// (注册表减已暴露),没有隐藏工具就不会注入,本用例会空转。
	reg := kernaltest.Service[*seamtools.Registry](t, app, "tools")
	if _, err := reg.Register(seamtools.ToolDef{
		Name: "http_request", Summary: "发一次 HTTP 请求",
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			return seamtools.Result{Status: seamtools.StatusOK}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	mountInto(t, app, "../../plugins/policy/context-inject", map[string]any{
		"title": "工作区上下文", "files": []string{"AGENTS.md"},
	})
	// 工作区文件:context-inject 的稳定输入。
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"),
		[]byte("# 工作区约定\n- 代码注释使用中文。\n"), 0o644); err != nil {
		t.Fatalf("写 AGENTS.md 失败: %v", err)
	}

	return app
}

// requestForQuestion 造一条带同一段历史的请求,只换当前问题。
func requestForQuestion(question string) *seamllm.Request {
	return &seamllm.Request{
		Model: "model", SessionID: "sess-cache", TurnID: "turn-1",
		// 裁剪后的暴露面:只有 find/exec 入口,http_request 走工具索引。
		Tools: []seamllm.ToolSchema{{Name: "tool_find"}, {Name: "tool_exec"}},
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
//	记忆召回排在历史对话之后。
func TestCachePrefixStableAcrossQuestions(t *testing.T) {
	app := mountAllCachedInjectors(t)

	questions := []string{"请用中文回答这个问题", "中文的回答再详细一点"}
	runs := make([][]seamllm.Message, 0, len(questions))
	for _, q := range questions {
		out := runRequestWaterfall(t, app, requestForQuestion(q))
		runs = append(runs, out.Messages)
	}

	for i, msgs := range runs {
		// 尾部注入也是 user 角色,问题消息按原文定位。
		lastUser := -1
		for j := range msgs {
			if msgs[j].Role == seamllm.RoleUser && strings.Contains(msgs[j].Text(), questions[i]) {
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

		// 易变注入一律排在历史对话之后。
		mem := indexOfMarker(msgs, markMemory)
		if mem < 0 {
			t.Fatalf("第 %d 条请求缺少记忆召回: %+v", i+1, msgs)
		}
		if mem <= lastUser {
			t.Fatalf("第 %d 条请求的记忆召回跑进了历史(最后一条 user=%d,记忆=%d): %+v",
				i+1, lastUser, mem, msgs)
		}
		if mem != len(msgs)-1 {
			t.Fatalf("记忆召回应是最后一块(实际 %d / 共 %d): %+v", mem, len(msgs), msgs)
		}
	}

	// 两个问法的头段必须逐字节相同:这是缓存能命中的前提。
	prefix := func(msgs []seamllm.Message, question string) []seamllm.Message {
		for j := len(msgs) - 1; j >= 0; j-- {
			if msgs[j].Role == seamllm.RoleUser && strings.Contains(msgs[j].Text(), question) {
				return msgs[:j]
			}
		}
		return msgs
	}
	a, b := prefix(runs[0], questions[0]), prefix(runs[1], questions[1])
	if len(a) != len(b) {
		t.Fatalf("两个问法的头段长度不同: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].Text() != b[i].Text() {
			t.Fatalf("头段第 %d 条随问法变化(缓存会从这里失效): %q vs %q", i, a[i].Text(), b[i].Text())
		}
	}
}
