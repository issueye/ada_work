package agentloop_test

// 单工具超时只终止该工具:结构化超时结果回模型,轮次继续下一步
// (模型换路执行后续工具并收尾),不因工具超时整轮 aborted。
// 整轮取消只来自用户停止(父 ctx 取消),与工具自身超时分开。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestToolTimeoutDoesNotBlockTurn(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "hang_tool", 10, 1),
		toolStep("c2", "ok_tool", 20, 1),
		finalStep("continued-after-timeout", 1, 1),
	}
	ag, app := mountLoop(t, nil, steps)
	okTool(t, app)
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	if _, err := reg.Register(tools.ToolDef{
		Name:    "hang_tool",
		Timeout: 50 * time.Millisecond,
		Handler: func(ctx context.Context, _ tools.CallInfo) (tools.Result, error) {
			// 挂死:只等工具 ctx 到期,不自己返回结果。
			<-ctx.Done()
			return tools.Result{}, ctx.Err()
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "tool-timeout-continue"})
	kernaltest.NoErr(t, err)
	start := time.Now()
	res, err := ag.Run(ctx, sess, "go")
	if err != nil {
		t.Fatalf("单工具超时不应整轮终止: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("超时后后续被阻断: %s", elapsed)
	}
	if !strings.HasPrefix(res.Text, "continued-after-timeout") || res.Steps != 3 || res.ToolCalls != 2 {
		t.Fatalf("超时后应继续下一步并收尾: %+v", res)
	}
	// 超时结果落盘且回模型:status=timeout、正文带换路提示,
	// 后续 ok_tool 结果也在同一轮落盘。
	evs, err := sess.Events(0, 0)
	kernaltest.NoErr(t, err)
	var sawTimeout, sawOK bool
	for _, e := range evs {
		if e.Type != session.TypeToolResult {
			continue
		}
		var p struct {
			Call   tools.CallInfo `json:"call"`
			Result tools.Result   `json:"result"`
		}
		if json.Unmarshal(e.Data, &p) != nil {
			continue
		}
		text := ""
		for _, b := range p.Result.Content {
			text += b.Text
		}
		switch p.Call.Name {
		case "hang_tool":
			sawTimeout = p.Result.Status == tools.StatusTimeout &&
				strings.Contains(text, "工具超时") && strings.Contains(text, "不要原样重试")
		case "ok_tool":
			sawOK = p.Result.Status == tools.StatusOK
		}
		if e.Type == session.TypeTurnEnd {
			t.Fatal("不应提前 turn/end")
		}
	}
	if !sawTimeout || !sawOK {
		t.Fatalf("超时结果与后续工具结果都应落盘: timeout=%v ok=%v", sawTimeout, sawOK)
	}
}
