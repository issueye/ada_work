package bot

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

type fakeLiveEngine struct {
	engine
	rep      control.LoadReply
	loadErr  error
	cancelOK bool
	gotLoad  string
	gotCanc  string
}

func (f *fakeLiveEngine) loadSessionWithHistory(_ context.Context, id, _ string) (control.LoadReply, error) {
	f.gotLoad = id
	return f.rep, f.loadErr
}

func (f *fakeLiveEngine) cancelSessionRPC(_ context.Context, id string) (bool, error) {
	f.gotCanc = id
	return f.cancelOK, nil
}

func TestSupervisorLiveSessionPrefersOwningInstance(t *testing.T) {
	other := &fakeLiveEngine{}
	owner := &fakeLiveEngine{
		rep:      control.LoadReply{Session: control.SessionInfo{ID: "rpc-live", Title: "实时会话"}},
		cancelOK: true,
	}
	s := &Supervisor{instances: map[string]*instance{
		"other": {rpc: other},
		"owner": {
			rpc:         owner,
			rpcSessions: map[int]string{42: "rpc-live"},
			rpcBindings: map[string]rpcBinding{"rpc-live": {BotID: 7, SessionID: 42, Ended: false}},
		},
	}}

	rep, handled, err := s.liveLoadSession(context.Background(), 7, 42, "rpc-live")
	if err != nil || !handled || rep.Session.Title != "实时会话" || owner.gotLoad != "rpc-live" || other.gotLoad != "" {
		t.Fatalf("应优先命中持有会话的实例: handled=%v err=%v got=%q", handled, err, owner.gotLoad)
	}

	ok, handled, err := s.liveCancelSession(context.Background(), 7, 42, "rpc-live")
	if err != nil || !handled || !ok || owner.gotCanc != "rpc-live" || other.gotCanc != "" {
		t.Fatalf("取消应路由到持有该会话的实例: handled=%v ok=%v err=%v", handled, ok, err)
	}

	// 非本实例的会话：返回 handled=false 让网关回退到自己的子进程。
	_, handled, _ = s.liveLoadSession(context.Background(), 7, 99, "rpc-other")
	if handled {
		t.Fatal("未知会话不应命中 Supervisor 实例")
	}

	// 只有已结束绑定时仍能命中同一实例读历史。
	s2 := &Supervisor{instances: map[string]*instance{
		"ended": {rpc: owner, rpcBindings: map[string]rpcBinding{"rpc-old": {BotID: 7, SessionID: 10, Ended: true}}},
	}}
	if eng := s2.liveSessionEngine(7, 10, "rpc-old"); eng != owner {
		t.Fatal("已结束绑定也应能在原实例上读取历史")
	}
}
