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

// 横跳失败(缺 new/缺 old 全文不同、类别相同)必须累计连击并在计数 2 注入纠正。
func TestGuardCategoryStreakAcrossWording(t *testing.T) {
	g := newTurnGuard(3)
	call := tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a","old":"x"}`)}
	g.observe(call, failResult(`ESCHEMA: 缺少必填字段 "new"`))
	if g.hint != "" {
		t.Fatal("计数 1 不应注入")
	}
	g.observe(call, failResult(`ESCHEMA: 缺少必填字段 "old"`))
	if !strings.Contains(g.hint, "监听纠正") || !strings.Contains(g.hint, "tool_find") {
		t.Fatalf("计数 2 应注入参数纠正: %q", g.hint)
	}
	if g.tripped != nil {
		t.Fatal("计数 2 不应熔断")
	}
	g.observe(call, failResult(`ESCHEMA: 缺少必填字段 "new"`))
	if g.tripped == nil || g.tripped.category != "ESCHEMA" {
		t.Fatalf("横跳 3 次应熔断: %+v", g.tripped)
	}
}

// 成功清连击不清累计:relapse 模式靠累计预算熔断。
func TestGuardCumulativeBudget(t *testing.T) {
	g := newTurnGuard(3)
	call := tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a"}`)}
	ok := tools.Result{Status: tools.StatusOK}
	for i := 0; i < 11; i++ {
		g.observe(call, failResult("EINVALID: 未命中"))
		g.observe(call, ok)
	}
	if g.tripped != nil {
		t.Fatalf("累计 11 不应熔断: %+v", g.tripped)
	}
	g.observe(call, failResult("EINVALID: 未命中"))
	if g.tripped == nil || g.tripped.reason != "budget" {
		t.Fatalf("累计 12 应按预算熔断: %+v", g.tripped)
	}
}

// 相同确定性失败调用短路;成功写入后放行;瞬时错误不短路。
func TestGuardShortCircuit(t *testing.T) {
	g := newTurnGuard(3)
	call := tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a","old":"x","new":"y"}`)}
	g.observe(call, failResult("EINVALID: 未命中"))
	if _, blocked := g.shortCircuit(call); !blocked {
		t.Fatal("相同确定性失败应短路")
	}
	other := tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a","old":"z","new":"y"}`)}
	if _, blocked := g.shortCircuit(other); blocked {
		t.Fatal("不同参数不应短路")
	}
	g.observe(tools.CallInfo{Name: "write_file", Args: json.RawMessage(`{"path":"a"}`)}, tools.Result{Status: tools.StatusOK})
	if _, blocked := g.shortCircuit(call); blocked {
		t.Fatal("成功写入后应放行重试")
	}
	flaky := tools.CallInfo{Name: "run_shell", Args: json.RawMessage(`{"command":"x"}`)}
	g.observe(flaky, failResult("exit 1"))
	if _, blocked := g.shortCircuit(flaky); blocked {
		t.Fatal("瞬时错误不应短路")
	}
}

// 快照含已改文件与未验证提示;只探索计数不被失败 edit 清零。
func TestGuardSnapshotAndIdle(t *testing.T) {
	g := newTurnGuard(3)
	g.observe(tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a.go"}`)}, failResult("EINVALID: 未命中"))
	g.progress(false)
	if g.idle != 1 || g.stepsSinceWrite != 1 {
		t.Fatalf("失败 edit 不算推进: idle=%d since=%d", g.idle, g.stepsSinceWrite)
	}
	g.observe(tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a.go"}`)}, tools.Result{Status: tools.StatusOK})
	snap := g.snapshot(nil)
	if !strings.Contains(snap, "a.go") || !strings.Contains(snap, "尚未验证") {
		t.Fatalf("快照缺已改/未验证: %s", snap)
	}
	g.observe(tools.CallInfo{Name: "run_shell", Args: json.RawMessage(`{"command":"go test"}`)}, tools.Result{Status: tools.StatusOK})
	if !g.verifiedAfterWrite {
		t.Fatal("写后 shell 成功应记为已验证")
	}
}

// 批 Q:policy 拒绝(探索预算硬闸/审批)不是工具失败,连拒不熔断不停轮。
func TestGuardDeniedNeverTrips(t *testing.T) {
	g := newTurnGuard(3)
	call := tools.CallInfo{Name: "read_file", Args: json.RawMessage(`{"path":"a"}`)}
	denied := tools.Result{Status: tools.StatusDenied, Content: []llm.Block{{Kind: llm.BlockText, Text: "【探索预算硬闸】工具面已收窄"}}}
	for i := 0; i < 10; i++ {
		g.observe(call, denied)
	}
	if g.tripped != nil || g.hint != "" || g.toolErrors != 0 {
		t.Fatalf("policy 拒绝不应计失败连击: tripped=%+v hint=%q errors=%d", g.tripped, g.hint, g.toolErrors)
	}
	if _, hit := g.shortCircuit(call); hit {
		t.Fatal("policy 拒绝不应进相同调用短路")
	}
}
