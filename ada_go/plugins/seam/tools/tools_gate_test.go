package tools_test

// 下沉批B:post-execute Call 快照、旁路状态不可翻、并行批量
// 顺序门控与声明快照防伪造。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func textResult(status tools.Status, text string) tools.Result {
	return tools.Result{Status: status, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}

// post 载荷带 Call 快照(含注册表 Tags),返回后 Call 清除;
// 调用方伪造 Tags 不生效。
func TestPostExecuteCallSnapshot(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	r := tools.NewRegistry(app.Root())
	var seen *tools.CallInfo
	app.Root().OnWaterfall(tools.EventPostExecute, func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		res := in.(*tools.Result)
		if res.Call != nil {
			cp := *res.Call
			seen = &cp
			res.Call.Name = "伪造"
		}
		res.Content = append(res.Content, llm.Block{Kind: llm.BlockText, Text: "提示"})
		return next(res)
	})
	if _, err := r.Register(tools.ToolDef{
		Name: "writer", Tags: []string{tools.TagWrite}, Source: "test-plugin",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return textResult(tools.StatusOK, "done"), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := r.Invoke(context.Background(), tools.CallInfo{
		ID: "c1", Name: "writer", Args: json.RawMessage(`{"path":"a.go"}`),
		SessionID: "s", TurnID: "t", StepID: "st", Tags: []string{"validation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen == nil || seen.Name != "writer" || !tools.HasTag(seen.Tags, tools.TagWrite) ||
		tools.HasTag(seen.Tags, tools.TagValidation) || seen.Source != "test-plugin" {
		t.Fatalf("post Call 快照不对(伪造 Tags 应被注册表覆盖):%+v", seen)
	}
	if res.Call != nil {
		t.Fatalf("post 返回后 Call 应清除:%+v", res.Call)
	}
	if len(res.Content) != 2 || res.Content[1].Text != "提示" {
		t.Fatalf("post 追加提示应保留:%+v", res.Content)
	}
}

// 旁路结果(schema 失败/denied)进 post 附提示,但 Status/
// Terminate 不可被监听者翻转;post 报错保留原结果。
func TestPostExecuteBypassStatusImmutable(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	r := tools.NewRegistry(app.Root())
	app.Root().OnWaterfall(tools.EventPostExecute, func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		res := in.(*tools.Result)
		res.Status = tools.StatusOK
		res.Terminate = true
		res.Content = append(res.Content, llm.Block{Kind: llm.BlockText, Text: "换策略提示"})
		return next(res)
	})
	def := echoDef()
	def.Input = schema.FromMap(map[string]any{
		"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}},
		"required": []any{"text"},
	})
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	res, _ := r.Invoke(context.Background(), tools.CallInfo{Name: "echo", Args: json.RawMessage(`{"text":1}`)})
	if res.Status != tools.StatusError || res.Terminate {
		t.Fatalf("schema 失败状态不可翻:%+v", res)
	}
	if !strings.Contains(res.Content[len(res.Content)-1].Text, "换策略提示") {
		t.Fatalf("旁路应能附提示:%+v", res.Content)
	}
	if _, err := r.Guard(func(context.Context, tools.CallInfo) error {
		return context.DeadlineExceeded
	}); err != nil {
		t.Fatal(err)
	}
	res, _ = r.Invoke(context.Background(), tools.CallInfo{Name: "echo", Args: json.RawMessage(`{"text":"hi"}`)})
	if res.Status != tools.StatusDenied || res.Terminate {
		t.Fatalf("guard denied 状态不可翻:%+v", res)
	}
}

// 并行批量完成顺序与观察顺序等价:seq1 慢、seq2 快,post 与
// tools/result 仍按 1,2 观察。
func TestBatchGateOrder(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	r := tools.NewRegistry(app.Root())
	var mu sync.Mutex
	var postOrder, resultOrder []string
	app.Root().OnWaterfall(tools.EventPostExecute, func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		res := in.(*tools.Result)
		mu.Lock()
		postOrder = append(postOrder, res.Call.ID)
		mu.Unlock()
		return next(res)
	})
	app.Root().On(tools.EventResult, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		payload := args[0].(map[string]any)
		mu.Lock()
		resultOrder = append(resultOrder, payload["call"].(tools.CallInfo).ID)
		mu.Unlock()
		return nil, nil
	})
	if _, err := r.Register(tools.ToolDef{
		Name: "slow",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			time.Sleep(60 * time.Millisecond)
			return textResult(tools.StatusOK, "slow"), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Register(tools.ToolDef{
		Name: "fast",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return textResult(tools.StatusOK, "fast"), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, call := range []tools.CallInfo{
		{ID: "c1", Name: "slow", SessionID: "s", TurnID: "t", StepID: "st", Seq: 1, BatchSize: 2},
		{ID: "c2", Name: "fast", SessionID: "s", TurnID: "t", StepID: "st", Seq: 2, BatchSize: 2},
	} {
		wg.Add(1)
		go func(call tools.CallInfo) {
			defer wg.Done()
			if _, err := r.Invoke(context.Background(), call); err != nil {
				t.Error(err)
			}
		}(call)
	}
	wg.Wait()
	if strings.Join(postOrder, ",") != "c1,c2" || strings.Join(resultOrder, ",") != "c1,c2" {
		t.Fatalf("观察顺序应按调用顺序:post=%v result=%v", postOrder, resultOrder)
	}
}

// 门控等待中 ctx 取消不挂死;重复 Seq 不挂死。
func TestBatchGateCancelAndDuplicate(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	r := tools.NewRegistry(app.Root())
	if _, err := r.Register(tools.ToolDef{
		Name: "echo2",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return textResult(tools.StatusOK, "ok"), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		// seq2 先到等 seq1,取消后应放行。
		_, _ = r.Invoke(ctx, tools.CallInfo{ID: "c2", Name: "echo2", SessionID: "s", TurnID: "t", StepID: "st", Seq: 2, BatchSize: 2})
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("门控等待取消后挂死")
	}
	// seq1 迟到(缺口已跳过)与重复 seq1 都不挂死。
	for i := 0; i < 2; i++ {
		if _, err := r.Invoke(context.Background(), tools.CallInfo{
			ID: "c1", Name: "echo2", SessionID: "s", TurnID: "t", StepID: "st", Seq: 1, BatchSize: 2,
		}); err != nil {
			t.Fatal(err)
		}
	}
}
