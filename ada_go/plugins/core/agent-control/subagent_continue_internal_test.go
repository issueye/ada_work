package controlgo

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type childFakeSession struct {
	meta   session.Meta
	events []session.Event
}

func (s *childFakeSession) ID() string         { return "child-1" }
func (s *childFakeSession) Meta() session.Meta { return s.meta }
func (s *childFakeSession) Append(evs ...session.Event) ([]uint64, error) {
	out := make([]uint64, len(evs))
	for i, ev := range evs {
		ev.Seq = uint64(len(s.events) + 1)
		s.events = append(s.events, ev)
		out[i] = ev.Seq
	}
	return out, nil
}
func (s *childFakeSession) Events(from uint64, limit int) ([]session.Event, error) {
	return s.events, nil
}
func (s *childFakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	ch := make(chan session.Event)
	return ch, func(context.Context) error { return nil }
}
func (s *childFakeSession) Turn() session.TurnInfo { return session.TurnInfo{} }
func (s *childFakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return s, func(context.Context) error { return nil }, nil
}
func (s *childFakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (s *childFakeSession) Project(string) (any, error)                          { return nil, nil }

type scopedFakeRunner struct{ opts seamagent.RunOptions }

func (r *scopedFakeRunner) Open(context.Context, session.Meta) (session.Session, error) {
	return nil, nil
}
func (r *scopedFakeRunner) Run(context.Context, session.Session, string) (seamagent.Result, error) {
	return seamagent.Result{Text: "unscoped"}, nil
}
func (r *scopedFakeRunner) RunScoped(_ context.Context, _ session.Session, text string, opts seamagent.RunOptions) (seamagent.Result, error) {
	r.opts = opts
	return seamagent.Result{Text: "scoped:" + text}, nil
}

// 子会话直发续聊按落盘档案范围续跑;无范围记录的旧子会话明示拒绝。
func TestPromptChildSessionScopedContinue(t *testing.T) {
	runner := &scopedFakeRunner{}
	svc := New(runner, nil)
	child := &childFakeSession{meta: session.Meta{Parent: "parent-1", Agent: "explore", Depth: 1}}
	svc.sessions["child-1"] = &managed{sess: child}
	raw, _ := json.Marshal(control.PromptRequest{SessionID: "child-1", Text: "追问"})
	if _, err := svc.prompt(context.Background(), raw); err == nil ||
		!strings.Contains(err.Error(), "没有档案范围记录") {
		t.Fatalf("旧子会话无范围记录应明示拒绝: %v", err)
	}
	data, _ := json.Marshal(subagent.ScopeRecord{
		Agent: "explore", Tools: tools.Scope{Allow: []string{"read_file"}, Deny: []string{"subagent"}},
	})
	_, _ = child.Append(session.Event{Type: subagent.ScopeEventType, Data: data, Ignorable: true})
	out, err := svc.prompt(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "scoped:追问") {
		t.Fatalf("应按范围续跑: %s", out)
	}
	if len(runner.opts.Tools.Allow) != 1 || runner.opts.Tools.Allow[0] != "read_file" || runner.opts.MaxSteps != 120 {
		t.Fatalf("范围/步数应按记录+默认兜底: %+v", runner.opts)
	}
}
