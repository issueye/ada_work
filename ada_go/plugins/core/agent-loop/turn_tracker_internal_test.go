package agentloop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func failResult(text string) tools.Result {
	return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}

// 横跳失败(缺 new/缺 old 全文不同、类别相同)累计连击,第 2 次起
// 错误结果附换策略提示;再多失败也不停轮(无熔断状态)。
func TestTrackerCategoryStreakHint(t *testing.T) {
	g := newTurnTracker()
	call := tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a","old":"x"}`)}
	if hint := g.observe(call, failResult(`ESCHEMA: 缺少必填字段 "new"`)); hint != "" {
		t.Fatalf("计数 1 不应附提示: %q", hint)
	}
	hint := g.observe(call, failResult(`ESCHEMA: 缺少必填字段 "old"`))
	if !strings.Contains(hint, "【换策略】") || !strings.Contains(hint, "tool_find") || !strings.Contains(hint, "不中断") {
		t.Fatalf("计数 2 应附参数换策略提示: %q", hint)
	}
	for i := 0; i < 10; i++ {
		if hint := g.observe(call, failResult(`ESCHEMA: 缺少必填字段 "new"`)); hint == "" {
			t.Fatal("持续连败应持续附提示")
		}
	}
	// 成功清连击。
	g.observe(call, tools.Result{Status: tools.StatusOK})
	if hint := g.observe(call, failResult(`ESCHEMA: 缺少必填字段 "new"`)); hint != "" {
		t.Fatalf("成功后连击应清零: %q", hint)
	}
}

// 快照含已改文件与未验证提示;失败 edit 不算写入。
func TestTrackerSnapshot(t *testing.T) {
	g := newTurnTracker()
	g.observe(tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a.go"}`)}, failResult("EINVALID: 未命中"))
	if g.writes != 0 {
		t.Fatal("失败 edit 不算写入")
	}
	g.observe(tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a.go"}`)}, tools.Result{Status: tools.StatusOK})
	snap := g.snapshot(nil)
	if !strings.Contains(snap, "a.go") || !strings.Contains(snap, "尚未验证") {
		t.Fatalf("快照缺已改/未验证: %s", snap)
	}
	g.observe(tools.CallInfo{Name: "run_shell", Args: json.RawMessage(`{"command":"go test"}`)}, tools.Result{Status: tools.StatusOK})
	if !g.verified {
		t.Fatal("写后 shell 成功应记为已验证")
	}
}

// policy 拒绝(审批等)不是工具失败,不计连击不附提示。
func TestTrackerDeniedNotFailure(t *testing.T) {
	g := newTurnTracker()
	call := tools.CallInfo{Name: "read_file", Args: json.RawMessage(`{"path":"a"}`)}
	denied := tools.Result{Status: tools.StatusDenied, Content: []llm.Block{{Kind: llm.BlockText, Text: "审批拒绝"}}}
	for i := 0; i < 10; i++ {
		if hint := g.observe(call, denied); hint != "" {
			t.Fatalf("policy 拒绝不应附提示: %q", hint)
		}
	}
	if g.toolErrors != 0 {
		t.Fatalf("policy 拒绝不应计失败: errors=%d", g.toolErrors)
	}
}

// subagent 步数/超时到限回阶段结论不是失败:附收敛提示,不计连击。
func TestTrackerSubagentLimitHint(t *testing.T) {
	g := newTurnTracker()
	call := tools.CallInfo{Name: "subagent", Args: json.RawMessage(`{"agent":"explore"}`)}
	limit := failResult("[error] explore · 120 步\n【阶段结论】子代理步数到限\n(ELIMIT: agent-loop: 步数到限)")
	for i := 0; i < 5; i++ {
		if hint := g.observe(call, limit); !strings.Contains(hint, "收敛汇报") {
			t.Fatalf("到限应附收敛提示: %q", hint)
		}
	}
	timeout := tools.Result{Status: tools.StatusTimeout, Content: []llm.Block{{Kind: llm.BlockText, Text: "【阶段结论】子代理超时"}}}
	if hint := g.observe(call, timeout); !strings.Contains(hint, "收敛汇报") {
		t.Fatalf("超时应附收敛提示: %q", hint)
	}
	if g.toolErrors != 0 {
		t.Fatalf("subagent 到限不应计失败: errors=%d", g.toolErrors)
	}
}
