package completionaudit

// 下沉批B：原 turnTracker 连击提示/续跑快照迁入后的等价测试，
// 工具类别认 Tags 不认硬编码名。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func factsCall(id, name string, tags ...string) tools.CallInfo {
	return tools.CallInfo{ID: id, SessionID: "s1", TurnID: "turn-1", Name: name, Tags: tags}
}

func errResult(text string) tools.Result {
	return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}

// 同类失败第 2 次起附提示，成功清连击，denied 不计不清。
func TestFailureStreakHint(t *testing.T) {
	tr := newTracker()
	c := factsCall("c1", "edit_file", tools.TagWrite)
	if hint := tr.observe(c, errResult("EINVALID: 未命中")); hint != "" {
		t.Fatalf("首次失败不应附提示:%s", hint)
	}
	c.ID = "c2"
	hint := tr.observe(c, errResult("EINVALID: 未命中"))
	if !strings.Contains(hint, "【换策略】工具 edit_file 已连续 2 次同类失败(EINVALID)") ||
		!strings.Contains(hint, "先 read_file 核对") {
		t.Fatalf("第 2 次同类失败应附提示:%s", hint)
	}
	// denied 不计失败、不清连击、不附提示。
	c.ID = "c3"
	if hint := tr.observe(c, tools.Result{Status: tools.StatusDenied}); hint != "" {
		t.Fatalf("denied 不应附提示:%s", hint)
	}
	c.ID = "c4"
	if hint := tr.observe(c, errResult("EINVALID: 未命中")); !strings.Contains(hint, "连续 3 次") {
		t.Fatalf("denied 后连击应延续:%s", hint)
	}
	// 成功清连击。
	c.ID = "c5"
	c.Args = json.RawMessage(`{"path":"a.go"}`)
	_ = tr.observe(c, tools.Result{Status: tools.StatusOK})
	c.ID = "c6"
	if hint := tr.observe(c, errResult("EINVALID: 未命中")); hint != "" {
		t.Fatalf("成功后连击应清零:%s", hint)
	}
	// ESCHEMA 类别文案。
	s := factsCall("s1", "write_file", tools.TagWrite)
	_ = tr.observe(s, errResult("ESCHEMA: 参数不对"))
	s.ID = "s2"
	if hint := tr.observe(s, errResult("ESCHEMA: 参数不对")); !strings.Contains(hint, "这是参数问题") {
		t.Fatalf("ESCHEMA 提示文案不对:%s", hint)
	}
}

// subagent 到限/超时认 TagSubagent 附收敛提示且不计连击；
// 无 tag 的同名工具不享受。
func TestSubagentLimitHintByTag(t *testing.T) {
	tr := newTracker()
	c := factsCall("c1", "delegate", tools.TagSubagent)
	hint := tr.observe(c, errResult("ELIMIT: 步数到限"))
	if !strings.Contains(hint, "子代理已达防失控上限") {
		t.Fatalf("subagent tag 到限应附收敛提示:%s", hint)
	}
	c.ID = "c2"
	if hint := tr.observe(c, tools.Result{Status: tools.StatusTimeout}); !strings.Contains(hint, "子代理已达防失控上限") {
		t.Fatalf("subagent tag 超时应附收敛提示:%s", hint)
	}
	f := tr.takeSnapshot("s1", "turn-1")
	if f.toolErrors != 0 || len(f.failures) != 0 {
		t.Fatalf("subagent 到限不计失败连击:%+v", f)
	}
	plain := factsCall("c3", "subagent")
	if hint := tr.observe(plain, errResult("ELIMIT: 步数到限")); hint != "" {
		t.Fatalf("无 tag 同名工具不应按名享受收敛提示:%s", hint)
	}
}

// 无 Tags 的 write_file/run_shell/plan_set 不再按名记账。
func TestNoTagNoNameFallback(t *testing.T) {
	tr := newTracker()
	for _, name := range []string{"write_file", "run_shell", "plan_set"} {
		c := factsCall("c-"+name, name)
		c.Args = json.RawMessage(`{"path":"a.go","command":"go test ./..."}`)
		_ = tr.observe(c, tools.Result{Status: tools.StatusOK})
	}
	f := tr.takeSnapshot("s1", "turn-1")
	if f.writes != 0 || f.planTouched || len(f.changedFiles) != 0 {
		t.Fatalf("无 tag 不应按名记账:%+v", f)
	}
	if f.toolCalls != 3 {
		t.Fatalf("工具调用数仍应记:%+v", f)
	}
}

// 续跑快照：已改文件、严格未验证口径。
func TestResumeSnapshot(t *testing.T) {
	tr := newTracker()
	w := factsCall("w1", "write_file", tools.TagWrite)
	w.Args = json.RawMessage(`{"path":"b.go"}`)
	_ = tr.observe(w, tools.Result{Status: tools.StatusOK})
	snap := resumeSnapshot(&fakeSession{}, tr.takeSnapshot("s1", "turn-1"))
	if !strings.Contains(snap, "【续跑快照】") || !strings.Contains(snap, "本轮已改文件:b.go") ||
		!strings.Contains(snap, "写入后尚未验证") {
		t.Fatalf("快照不对:%s", snap)
	}
	// 任意 shell 成功不再算已验证（严格口径）：跑 ls 后仍未验证。
	s := factsCall("s1", "run_shell", tools.TagShell)
	s.Args = json.RawMessage(`{"command":"ls"}`)
	_ = tr.observe(s, tools.Result{Status: tools.StatusOK})
	snap = resumeSnapshot(&fakeSession{}, tr.takeSnapshot("s1", "turn-1"))
	if !strings.Contains(snap, "写入后尚未验证") {
		t.Fatalf("ls 不应清未验证:%s", snap)
	}
	s.ID = "s2"
	s.Args = json.RawMessage(`{"command":"go test ./..."}`)
	_ = tr.observe(s, tools.Result{Status: tools.StatusOK})
	snap = resumeSnapshot(&fakeSession{}, tr.takeSnapshot("s1", "turn-1"))
	if strings.Contains(snap, "写入后尚未验证") {
		t.Fatalf("严格验证覆盖后不应报未验证:%s", snap)
	}
}
