package completionaudit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeSession struct {
	events []session.Event
	meta   session.Meta
}

func (f *fakeSession) ID() string         { return "s1" }
func (f *fakeSession) Meta() session.Meta { return f.meta }
func (f *fakeSession) Append(evs ...session.Event) ([]uint64, error) {
	f.events = append(f.events, evs...)
	return []uint64{uint64(len(f.events))}, nil
}
func (f *fakeSession) Events(uint64, int) ([]session.Event, error) { return f.events, nil }
func (f *fakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	return nil, func(context.Context) error { return nil }
}
func (f *fakeSession) Turn() session.TurnInfo { return session.TurnInfo{ID: "turn-1"} }
func (f *fakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return f, nil, nil
}
func (f *fakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (f *fakeSession) Project(string) (any, error)                          { return nil, nil }

func TestIsStrictValidationCmd(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{"go test ./...", true},
		{"go vet ./... && go test ./...", true},
		{"FOO=1 BAR=x go test -run TestA ./internal/...", true},
		{"npm run test -- --runInBand", true},
		{"python -m pytest -q", true},
		{"ls", false},
		{"dir", false},
		{"echo go test ./...", false},
		{"go testing", false},
		{"go test ./... || true", false},
		{"go test ./... ; echo ok", false},
		{"go test ./... | tail -n 5", false},
		{"go test ./... > out.txt", false},
		{"go test ./... && ls", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isStrictValidationCmd(c.cmd); got != c.want {
			t.Errorf("isStrictValidationCmd(%q)=%v,期望 %v", c.cmd, got, c.want)
		}
	}
}

func TestTrackerStrictVerifyAndWrites(t *testing.T) {
	tr := newTracker()
	call := func(id, name, args string, tags ...string) tools.CallInfo {
		return tools.CallInfo{ID: id, SessionID: "s1", Name: name, Tags: tags, Args: json.RawMessage(args)}
	}
	// write tag 工具与内置写工具都认。
	tr.observe(call("w1", "my_patch", `{"path":"a.go"}`, tools.TagWrite), tools.Result{Status: tools.StatusOK})
	f := tr.takeSnapshot("s1", "")
	if f.writes != 1 || f.verified {
		t.Fatalf("写后未验证: %+v", f)
	}
	// ls / 失败测试 / 自报 validation 都不算验证通过。
	tr.observe(call("r1", "run_shell", `{"command":"ls"}`), tools.Result{Status: tools.StatusOK})
	tr.observe(call("r2", "run_shell", `{"command":"go test ./..."}`), tools.Result{Status: tools.StatusError})
	tr.observe(call("r3", "plugin_verify", ``, tools.TagValidation), tools.Result{Status: tools.StatusOK})
	if f := tr.takeSnapshot("s1", ""); f.verified {
		t.Fatalf("非验证命令/失败验证/自报标签不应判已验证: %+v", f)
	}
	// 真实已知验证通过。
	tr.observe(call("r4", "run_shell", `{"command":"go test ./..."}`), tools.Result{Status: tools.StatusOK})
	if f := tr.takeSnapshot("s1", ""); !f.verified {
		t.Fatalf("go test 成功应判已验证: %+v", f)
	}
	// 再次写入后验证失效。
	tr.observe(call("w2", "edit_file", `{"file":"b.go"}`), tools.Result{Status: tools.StatusOK})
	f = tr.takeSnapshot("s1", "")
	if f.verified || f.writes != 2 {
		t.Fatalf("后写文件应重置 verified: %+v", f)
	}
	// denied 不计写入。
	tr.observe(call("w3", "write_file", `{}`), tools.Result{Status: tools.StatusDenied})
	if f := tr.takeSnapshot("s1", ""); f.writes != 2 {
		t.Fatalf("审批拒绝的写入不应计入改动: %+v", f)
	}
}

func TestAuditSummaryPlanBriefAndPureQA(t *testing.T) {
	// 纯问答未动 plan 且有旧未完成 plan:不翻历史旧账。
	sess := &fakeSession{
		events: []session.Event{{
			Type: planseam.EventUpdated, Source: planseam.EventSource,
			Data: planseam.Encode(planseam.Plan{Steps: []planseam.Step{{Content: "历史未竟事项", Status: planseam.StatusInProgress}}}),
		}},
	}
	qa := newTurnFacts()
	qa.toolCalls = 2
	if s := auditSummary(sess, qa, "你好"); s != "" {
		t.Fatalf("纯问答不应生成小结或翻旧 plan: %s", s)
	}

	// 本轮改过 plan + 契约引用悬空/已取代。
	sess.meta.Brief = &session.BriefInfo{
		Deliverables: []session.BriefItem{{ID: "D1", Text: "交付"}},
		Acceptance: []session.BriefItem{
			{ID: "A1", Text: "旧验收", SupersededBy: "A2"},
			{ID: "A2", Text: "新验收"},
		},
	}
	f := newTurnFacts()
	f.toolCalls, f.planTouched = 3, true
	sess.events = append(sess.events, session.Event{
		Type: planseam.EventUpdated, Source: planseam.EventSource,
		Data: planseam.Encode(planseam.Plan{Steps: []planseam.Step{
			{Content: "第一步", Status: planseam.StatusCompleted, Acceptance: "测试通过"},
			{Content: "第二步", Status: planseam.StatusBlocked, BriefRefs: []string{"A1", "A9", "D1"}},
		}}),
	})
	s := auditSummary(sess, f, "做完了")
	for _, want := range []string{"【完成核对】", "缺证据", "阻塞未完成", "A1", "A9", "plan:1/2 步完成"} {
		if !strings.Contains(s, want) {
			t.Fatalf("小结缺 %q: %s", want, s)
		}
	}
	if strings.Contains(s, "条目 D1") {
		t.Fatalf("有效条目 D1 不应报悬空: %s", s)
	}
}
