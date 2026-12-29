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
		// 评审骗过样本：后台 &、换行、非执行参数一律不算验证。
		{"go test ./... & echo ok", false},
		{"go test ./... &", false},
		{"go test ./...\necho ok", false},
		{"go test -list '.*' ./...", false},
		{"go test -run '^$' ./...", false},
		{"go test -run='^$' ./...", false},
		{"go test -skip '.*' ./...", false},
		{"go test -exec echo ./...", false},
		{"go test -exec=echo ./...", false},
		{"go test -n ./...", false},
		{"go vet --help", false},
		{"pytest --collect-only", false},
		{"python -m pytest --collect-only -q", false},
		{"pytest --setup-only", false},
		{"cargo test --no-run", false},
		{"cargo test -- --list", false},
		{"make test -n", false},
		{"make -n test", false},
		{"npm run test -- --watch", false},
		{"dotnet test --list-tests", false},
		{"go test ./... && echo ok", false},
		// 真执行形态不误伤：-run 真模式、-v verbose、cd 后验证。
		{"go test -run TestA ./...", true},
		{"go test -v ./...", true},
		{"go test -run '^$' -bench . ./...", true},
		{"cd ada_go && go test ./...", true},
		{"go -C ada_go test ./...", true},
		{"make -C ada_go test", true},
		{"npm --prefix web run test", true},
		{"cargo test -- --exact", true},
		{"go test -run 'TestA|TestB' ./...", true},
		{"go test -count=1 ./... && cd sub && go vet ./...", true},
		{"cd sub", false},
		{"go test example.com/pkg/...", false},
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
	if f.writes != 1 || f.verified() {
		t.Fatalf("写后未验证: %+v", f)
	}
	// ls / 失败测试 / 自报 validation 都不算验证通过。
	tr.observe(call("r1", "run_shell", `{"command":"ls"}`), tools.Result{Status: tools.StatusOK})
	tr.observe(call("r2", "run_shell", `{"command":"go test ./..."}`), tools.Result{Status: tools.StatusError})
	tr.observe(call("r3", "plugin_verify", ``, tools.TagValidation), tools.Result{Status: tools.StatusOK})
	if f := tr.takeSnapshot("s1", ""); f.verified() {
		t.Fatalf("非验证命令/失败验证/自报标签不应判已验证: %+v", f)
	}
	// 真实已知验证通过。
	tr.observe(call("r4", "run_shell", `{"command":"go test ./..."}`), tools.Result{Status: tools.StatusOK})
	if f := tr.takeSnapshot("s1", ""); !f.verified() {
		t.Fatalf("go test 成功应判已验证: %+v", f)
	}
	// 再次写入后验证失效。
	tr.observe(call("w2", "edit_file", `{"file":"b.go"}`), tools.Result{Status: tools.StatusOK})
	f = tr.takeSnapshot("s1", "")
	if f.verified() || f.writes != 2 {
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

// TestVerifiedPerModuleCoverage 回归：verified 不再是全局布尔——
// 写 A 跑 B 的验证不覆盖 A，小结不得报「剩余:无」；cd/dir 参数与
// 包路径决定覆盖范围，后写文件重新待验证，路径未记录的写入无法
// 被任何验证清掉。
func TestVerifiedPerModuleCoverage(t *testing.T) {
	call := func(id, name, args string) tools.CallInfo {
		return tools.CallInfo{ID: id, SessionID: "s1", Name: name, Args: json.RawMessage(args)}
	}
	ok := tools.Result{Status: tools.StatusOK}

	// 写 ada_go 跑 ada_chat：不覆盖，小结点名未覆盖改动。
	tr := newTracker()
	tr.observe(call("w1", "write_file", `{"path":"ada_go/a.go"}`), ok)
	tr.observe(call("r1", "run_shell", `{"command":"cd ada_chat && go test ./..."}`), ok)
	f := tr.takeSnapshot("s1", "")
	if f.verified() {
		t.Fatalf("写 ada_go 跑 ada_chat 不应判已验证: %+v", f)
	}
	s := auditSummary(&fakeSession{}, f, "做完了")
	if strings.Contains(s, "剩余:无") || !strings.Contains(s, "未确认已知验证通过") {
		t.Fatalf("异模块验证小结不应报剩余无: %s", s)
	}
	// 再跑覆盖 ada_go 的验证（dir 参数定位）：清掉 pending。
	tr.observe(call("r2", "run_shell", `{"command":"go test ./...","dir":"ada_go"}`), ok)
	if f := tr.takeSnapshot("s1", ""); !f.verified() {
		t.Fatalf("dir=ada_go 的 go test ./... 应覆盖 ada_go/a.go: %+v", f)
	}

	// 部分覆盖：两模块都写、只验一个，点名未覆盖文件。
	tr2 := newTracker()
	tr2.observe(call("w1", "write_file", `{"path":"ada_go/a.go"}`), ok)
	tr2.observe(call("w2", "write_file", `{"path":"ada_chat/b.go"}`), ok)
	tr2.observe(call("r1", "run_shell", `{"command":"go test ./ada_go/..."}`), ok)
	f2 := tr2.takeSnapshot("s1", "")
	if f2.verified() || f2.covered != 1 {
		t.Fatalf("只验 ada_go 应为部分覆盖: %+v", f2)
	}
	s2 := auditSummary(&fakeSession{}, f2, "做完了")
	for _, want := range []string{"部分改动已跑已知验证命令", "以下改动未被写后验证覆盖:ada_chat/b.go"} {
		if !strings.Contains(s2, want) {
			t.Fatalf("部分覆盖小结缺 %q: %s", want, s2)
		}
	}
	if strings.Contains(s2, "剩余:无") {
		t.Fatalf("部分覆盖不应报剩余无: %s", s2)
	}
	// 补验 ada_chat 后全覆盖；再写 ada_go 文件又变未验证。
	tr2.observe(call("r2", "run_shell", `{"command":"go test ./ada_chat/..."}`), ok)
	if f := tr2.takeSnapshot("s1", ""); !f.verified() {
		t.Fatalf("两模块都验后应全覆盖: %+v", f)
	}
	tr2.observe(call("w3", "edit_file", `{"path":"ada_go/a.go"}`), ok)
	if f := tr2.takeSnapshot("s1", ""); f.verified() {
		t.Fatalf("验证后重写应重新待验证: %+v", f)
	}

	// 窄包验证不覆盖同模块其它目录；根目录 ./... 全覆盖。
	tr3 := newTracker()
	tr3.observe(call("w1", "write_file", `{"path":"ada_go/plugins/x.go"}`), ok)
	tr3.observe(call("r1", "run_shell", `{"command":"go test ./ada_go/platform/..."}`), ok)
	if f := tr3.takeSnapshot("s1", ""); f.verified() {
		t.Fatalf("窄包验证不应覆盖其它目录: %+v", f)
	}
	tr3.observe(call("r2", "run_shell", `{"command":"go test ./..."}`), ok)
	if f := tr3.takeSnapshot("s1", ""); !f.verified() {
		t.Fatalf("根目录 go test ./... 应全覆盖: %+v", f)
	}

	// 路径未记录的写入：跑什么验证都清不掉，明示无法确认。
	tr4 := newTracker()
	tr4.observe(call("w1", "apply_patch", `{"patch":"..."}`), ok)
	tr4.observe(call("r1", "run_shell", `{"command":"go test ./..."}`), ok)
	f4 := tr4.takeSnapshot("s1", "")
	if f4.verified() {
		t.Fatalf("路径未记录的写入不应判已验证: %+v", f4)
	}
	if s := auditSummary(&fakeSession{}, f4, "做完了"); !strings.Contains(s, "路径未记录,无法确认验证覆盖") {
		t.Fatalf("未知路径小结应明示: %s", s)
	}
}
