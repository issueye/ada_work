package agentloop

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

func (f *fakeSession) ID() string         { return "s" }
func (f *fakeSession) Meta() session.Meta { return f.meta }
func (f *fakeSession) Append(evs ...session.Event) ([]uint64, error) {
	f.events = append(f.events, evs...)
	return []uint64{uint64(len(f.events))}, nil
}
func (f *fakeSession) Events(uint64, int) ([]session.Event, error) { return f.events, nil }
func (f *fakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	return nil, func(context.Context) error { return nil }
}
func (f *fakeSession) Turn() session.TurnInfo { return session.TurnInfo{} }
func (f *fakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return f, func(context.Context) error { return nil }, nil
}
func (f *fakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (f *fakeSession) Project(string) (any, error)                          { return nil, nil }

func planSession(steps []planseam.Step) *fakeSession {
	return &fakeSession{events: []session.Event{{
		Type: planseam.EventUpdated,
		Data: planseam.Encode(planseam.Plan{Steps: steps}),
	}}}
}

// plan 未完成/缺证据/写后未验证只明示差距不打回;纯问答不打扰。
func TestCompletionGaps(t *testing.T) {
	g := newTurnTracker()
	g.observe(tools.CallInfo{Name: "plan_set"}, tools.Result{Status: tools.StatusOK})
	sess := planSession([]planseam.Step{
		{Content: "改代码", Status: planseam.StatusCompleted, Acceptance: "测试绿"},
		{Content: "写文档", Status: planseam.StatusInProgress},
	})
	gaps := completionGaps(sess, g, "汇报")
	joined := strings.Join(gaps, ";")
	if !strings.Contains(joined, "缺证据") || !strings.Contains(joined, "未完成") {
		t.Fatalf("应指出缺证据与未完成: %s", joined)
	}
	if summary := completionSummary(sess, g, gaps); !strings.Contains(summary, "未完成/不符") {
		t.Fatalf("小结应明示未完成: %s", summary)
	}
	// 补证据+全完成+验证后无差距。
	g.observe(tools.CallInfo{Name: "write_file", Args: json.RawMessage(`{"path":"a.go"}`)}, tools.Result{Status: tools.StatusOK})
	g.observe(tools.CallInfo{Name: "run_shell", Args: json.RawMessage(`{"command":"go test"}`)}, tools.Result{Status: tools.StatusOK})
	done := planSession([]planseam.Step{
		{Content: "改代码", Status: planseam.StatusCompleted, Acceptance: "测试绿", Evidence: "go test ./... 绿"},
	})
	if gaps := completionGaps(done, g, "汇报"); len(gaps) != 0 {
		t.Fatalf("全满足不应有差距: %v", gaps)
	}
	summary := completionSummary(done, g, nil)
	for _, want := range []string{"a.go", "已跑命令验证", "1/1", "剩余:无"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("小结缺 %q: %s", want, summary)
		}
	}
	// 纯问答回合:没写入没动 plan,不判定。
	idle := newTurnTracker()
	if gaps := completionGaps(sess, idle, "回答"); gaps != nil {
		t.Fatalf("纯问答不应有差距: %v", gaps)
	}
}

// 38 次探索零写入零 plan 不按纯问答豁免;无正文明示未完成。
func TestCompletionGapsExploreOnlyAndEmptyText(t *testing.T) {
	g := newTurnTracker()
	for i := 0; i < 38; i++ {
		g.observe(tools.CallInfo{Name: "read_file"}, tools.Result{Status: tools.StatusOK})
	}
	gaps := completionGaps(&fakeSession{}, g, "我看完了")
	if !strings.Contains(strings.Join(gaps, ";"), "38 次工具只探索") {
		t.Fatalf("探索型回合应明示差距: %v", gaps)
	}
	if summary := completionSummary(&fakeSession{}, g, gaps); !strings.Contains(summary, "本轮无文件改动") {
		t.Fatalf("探索型回合应有完成核对小结: %s", summary)
	}
	// 无正文:纯问答也算未完成(流截断/只有 reasoning)。
	idle := newTurnTracker()
	gaps = completionGaps(&fakeSession{}, idle, "  ")
	if !strings.Contains(strings.Join(gaps, ";"), "无正文产出") {
		t.Fatalf("无正文应明示未完成: %v", gaps)
	}
	// 阈值以下探索+有正文仍是纯问答,不打扰。
	qa := newTurnTracker()
	for i := 0; i < exploreOnlyToolThreshold-1; i++ {
		qa.observe(tools.CallInfo{Name: "read_file"}, tools.Result{Status: tools.StatusOK})
	}
	if gaps := completionGaps(&fakeSession{}, qa, "结论"); gaps != nil {
		t.Fatalf("少量探索的问答不应有差距: %v", gaps)
	}
}
