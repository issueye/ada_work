package bot

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
)

// fakeInjectEngine 只记录 Inject 落到的 RPC 会话。
type fakeInjectEngine struct {
	injected []string
	turns    []int
	keys     []string
}

func (e *fakeInjectEngine) Initialize(context.Context) (*client.Capabilities, error) {
	return nil, nil
}
func (e *fakeInjectEngine) NewSession(context.Context, string, string, string) (string, error) {
	return "", nil
}
func (e *fakeInjectEngine) LoadSession(context.Context, string, string) error { return nil }
func (e *fakeInjectEngine) ListSessions(context.Context, string) ([]control.SessionInfo, error) {
	return nil, nil
}
func (e *fakeInjectEngine) PromptWithImages(context.Context, string, string, []client.Image, app.ModeProjection, int) (client.TurnResult, error) {
	return client.TurnResult{}, nil
}
func (e *fakeInjectEngine) Inject(_ context.Context, sessionID, text string) error {
	e.injected = append(e.injected, sessionID+":"+text)
	return nil
}
func (e *fakeInjectEngine) InjectTurn(_ context.Context, sessionID, text string, turn int, key string) error {
	e.injected = append(e.injected, sessionID+":"+text)
	e.turns = append(e.turns, turn)
	e.keys = append(e.keys, key)
	return nil
}
func (e *fakeInjectEngine) Cancel(context.Context, string) error { return nil }
func (e *fakeInjectEngine) SteerSubagent(context.Context, string, string, string) (string, error) {
	return "delivered", nil
}
func (e *fakeInjectEngine) StopSubagent(context.Context, string, string) (bool, error) {
	return true, nil
}
func (e *fakeInjectEngine) PluginHealth(context.Context) (control.PluginHealthReply, error) {
	return control.PluginHealthReply{}, nil
}
func (e *fakeInjectEngine) Handle(string, client.Handler) {}
func (e *fakeInjectEngine) OnUpdate(func(control.Update)) {}
func (e *fakeInjectEngine) Done() <-chan struct{}         { return nil }
func (e *fakeInjectEngine) Close() error                  { return nil }

// 赵云评审 9:带轮次注入只落目标轮绑定的 RPC 会话;目标轮
// 已收尾/会话不符时拒绝,不串到同会话的下一轮。
func TestInjectContextForTurn(t *testing.T) {
	eng := &fakeInjectEngine{}
	r := &instance{
		rpc:         eng,
		rpcSessions: map[int]string{7: "rpc-1"},
		rpcBindings: map[string]rpcBinding{
			"rpc-1": {BotID: 1, Turn: 5, SessionID: 7},
		},
		rpcTurns: map[int]string{5: "rpc-1"},
	}
	s := &Supervisor{instances: map[string]*instance{"k": r}}
	if err := s.InjectContextForTurn(7, 3, "迟到预算", "budget:7:3:100:1000"); err == nil {
		t.Fatal("旧轮注入应拒绝")
	}
	if err := s.InjectContextForTurn(8, 5, "串会话", "budget:8:5:100:1000"); err == nil {
		t.Fatal("会话不符应拒绝")
	}
	if len(eng.injected) != 0 {
		t.Fatalf("拒绝的注入不应落引擎: %v", eng.injected)
	}
	if err := s.InjectContextForTurn(7, 5, "本轮预算", "budget:7:5:100:1000"); err != nil {
		t.Fatal(err)
	}
	if len(eng.injected) != 1 || eng.injected[0] != "rpc-1:本轮预算" ||
		len(eng.turns) != 1 || eng.turns[0] != 5 ||
		len(eng.keys) != 1 || eng.keys[0] != "budget:7:5:100:1000" {
		t.Fatalf("应带 turn+幂等键注入本轮 RPC 会话: %v turns=%v keys=%v", eng.injected, eng.turns, eng.keys)
	}
	// 本轮收尾标记后拒绝,即使 rpcTurns 尚未清理。
	bind := r.rpcBindings["rpc-1"]
	bind.Ended = true
	r.rpcBindings["rpc-1"] = bind
	if err := s.InjectContextForTurn(7, 5, "收尾后", "budget:7:5:100:1000"); err == nil {
		t.Fatal("已收尾轮次注入应拒绝")
	}
}
