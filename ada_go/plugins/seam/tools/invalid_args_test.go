package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// 包装参数必须直接作为工具错误结果返回给模型：不执行 handler、不触发审批/守卫 guard，
// 也不向上返回 Go error（否则 agent-loop 会把整轮 abort 掉）。
func TestInvalidToolArgsSkipsGuardAndExecution(t *testing.T) {
	r := tools.NewRegistry(nil)
	var handlerRuns, guardRuns atomic.Int32
	def := tools.ToolDef{
		Name: "edit_file",
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"path", "new_string"},
			"properties": map[string]any{
				"path":       map[string]any{"type": "string"},
				"new_string": map[string]any{"type": "string"},
			},
		}),
		Handler: func(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
			handlerRuns.Add(1)
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "edited"}}}, nil
		},
	}
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	g, err := r.Guard(func(ctx context.Context, call tools.CallInfo) error {
		guardRuns.Add(1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = g(context.Background()) }()

	reason := "参数因达到单次输出长度上限被截断，请拆成小编辑重试"
	res, err := r.Invoke(context.Background(), tools.CallInfo{
		ID: "tc1", Name: "edit_file", Args: llm.WrapInvalidToolArgs(reason),
	})
	if err != nil {
		t.Fatalf("包装参数不应产生 Go error: %v", err)
	}
	if res.Status != tools.StatusError {
		t.Fatalf("应为 StatusError 供模型自我修正，实际 %+v", res)
	}
	if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "参数因达到单次输出长度上限被截断") {
		t.Fatalf("工具结果应包含原因说明给模型，实际 %+v", res.Content)
	}
	if handlerRuns.Load() != 0 || guardRuns.Load() != 0 {
		t.Fatalf("残缺参数绝不能执行工具或触发审批：handler=%d guard=%d", handlerRuns.Load(), guardRuns.Load())
	}

	// 正常合法参数仍照常经过 guard 与 handler 执行
	res2, err := r.Invoke(context.Background(), tools.CallInfo{
		ID: "tc2", Name: "edit_file", Args: json.RawMessage(`{"path":"a.go","new_string":"ok"}`),
	})
	if err != nil || res2.Status != tools.StatusOK {
		t.Fatalf("正常参数应执行成功: %+v %v", res2, err)
	}
	if handlerRuns.Load() != 1 || guardRuns.Load() != 1 {
		t.Fatalf("正常参数应各执行一次: handler=%d guard=%d", handlerRuns.Load(), guardRuns.Load())
	}
}
