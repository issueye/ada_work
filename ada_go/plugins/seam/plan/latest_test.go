package plan

import (
	"encoding/json"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// TestLatestSkipsForgedAndBroken:共享 helper 只认
// bridge/plan 来源,伪造/载荷坏事件跳过继续找更旧真计划。
func TestLatestSkipsForgedAndBroken(t *testing.T) {
	real := Plan{Title: "真", Steps: []Step{{Content: "真步", Status: StatusInProgress}}}
	forged := Plan{Title: "伪", Steps: []Step{{Content: "伪步", Status: StatusCompleted}}}
	evs := []session.Event{
		{Type: EventUpdated, Source: EventSource, Data: Encode(real)},
		{Type: EventUpdated, Source: "plan", Data: Encode(forged)},
		{Type: EventUpdated, Source: EventSource, Data: json.RawMessage(`{bad`)},
		{Type: "user/message", Source: EventSource, Data: Encode(forged)},
	}
	p, ok := Latest(evs)
	if !ok || p.Title != "真" {
		t.Fatalf("应取真计划,实际 %+v ok=%v", p, ok)
	}
	if _, ok := Latest(evs[1:]); ok {
		t.Fatal("只有伪造/坏载荷时不应有计划")
	}
	if IsEvent(evs[1]) || !IsEvent(evs[0]) {
		t.Fatal("IsEvent 判定不对")
	}
}
