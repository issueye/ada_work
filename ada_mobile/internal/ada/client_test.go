package ada

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

type fakeServer struct {
	addr     string
	ln       net.Listener
	token    string
	decision chan control.PermissionDecision
}

func startFakeServer(t *testing.T, token string) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{addr: ln.Addr().String(), ln: ln, token: token, decision: make(chan control.PermissionDecision, 4)}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(nc)
		}
	}()
	return s
}

func (s *fakeServer) serve(nc net.Conn) {
	defer func() { _ = nc.Close() }()
	conn := wire.NewConn(context.Background(), nc, nc)
	defer func() { _ = conn.Close() }()
	conn.SetRequestHandler(func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		switch method {
		case control.MethodHello:
			var req control.HelloRequest
			_ = json.Unmarshal(params, &req)
			if req.Token != s.token {
				return nil, seamerr.New(seamerr.ErrAuth, "fake", "访问令牌无效", false)
			}
			return json.Marshal(control.HelloReply{Server: "ada", Caps: control.ServerCaps{
				Tools: []string{"read_file", "image_read"}, Plugins: []string{"img-helper"},
			}})
		case control.MethodSessionList:
			return json.Marshal([]control.SessionInfo{{ID: "s1", Title: "旧对话"}})
		case control.MethodClientBotsList:
			return json.Marshal([]control.ClientBotInfo{{ID: 1, Name: "小张"}})
		case control.MethodSessionCreate:
			var req control.CreateRequest
			_ = json.Unmarshal(params, &req)
			return json.Marshal(control.SessionInfo{ID: "s2", Title: req.Title, ExecMode: req.ExecMode})
		case control.MethodSessionLoad:
			return json.Marshal(control.LoadReply{Session: control.SessionInfo{ID: "s1", Title: "旧对话"}})
		case control.MethodSessionCancel:
			return json.Marshal(control.CancelReply{Cancelled: true})
		case control.MethodSessionPrompt:
			var req control.PromptRequest
			_ = json.Unmarshal(params, &req)
			s.emit(conn, req.SessionID, control.UpdateAssistantDelta, map[string]string{"text": "你好，"})
			out, err := conn.Request(ctx, control.MethodSessionPermission, control.PermissionRequest{
				SessionID: req.SessionID, Tool: "run_shell", Title: "run_shell: ls",
				Options: []control.PermissionOption{
					{ID: control.OptionAllowOnce, Label: "允许一次", Kind: control.OptionAllowOnce},
					{ID: control.OptionRejectOnce, Label: "拒绝一次", Kind: control.OptionRejectOnce},
				},
			})
			if err == nil {
				var dec control.PermissionDecision
				_ = json.Unmarshal(out, &dec)
				s.decision <- dec
			}
			s.emit(conn, req.SessionID, control.UpdateAssistantDelta, map[string]string{"text": "世界"})
			return json.Marshal(control.TurnResult{ID: "t1", Text: "你好，世界"})
		}
		return nil, seamerr.Unimplemented("fake", "未知方法 "+method)
	})
	_ = conn.Serve()
}

func (s *fakeServer) emit(conn *wire.Conn, sessionID, kind string, data any) {
	raw, _ := json.Marshal(data)
	_ = conn.Emit(wire.EventUpdate, control.Update{SessionID: sessionID, Kind: kind, Data: raw})
}

func TestNormalizeAddr(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"127.0.0.1", "127.0.0.1:17890"},
		{"192.168.1.8:9000", "192.168.1.8:9000"},
		{"tcp://10.0.0.2:17890", "10.0.0.2:17890"},
		{"[::1]:17890", "[::1]:17890"},
		{"::1", "[::1]:17890"},
	} {
		got, err := NormalizeAddr(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeAddr(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := NormalizeAddr(""); err == nil {
		t.Fatal("空地址应报错")
	}
}

func TestClientDialHelloAndAuth(t *testing.T) {
	srv := startFakeServer(t, "s3cret")

	// 错误令牌:hello 返回 EAUTH。
	bad, err := Dial(context.Background(), srv.addr, "wrong", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := bad.Hello(ctx); !seamerr.Is(err, seamerr.ErrAuth) {
		t.Fatalf("错误令牌应返回 EAUTH, 实际 %v", err)
	}

	// 正确令牌:拿到能力清单。
	updates := make(chan control.Update, 8)
	cli, err := Dial(context.Background(), srv.addr, "s3cret", func(u control.Update) { updates <- u })
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	rep, err := cli.Hello(ctx)
	if err != nil {
		t.Fatalf("hello 失败: %v", err)
	}
	if rep.Server != "ada" || len(rep.Caps.Tools) != 2 {
		t.Fatalf("hello 能力不符: %+v", rep)
	}

	// 会话接口。
	list, err := cli.ListSessions(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "s1" {
		t.Fatalf("list 不符: %+v err=%v", list, err)
	}
	bots, err := cli.ListBots(ctx)
	if err != nil || len(bots) != 1 || bots[0].Name != "小张" {
		t.Fatalf("client.bots.list 不符: %+v err=%v", bots, err)
	}
	created, err := cli.CreateSession(ctx, 1, "手机对话", "")
	if err != nil || created.ID != "s2" || created.Title != "手机对话" || created.ExecMode != "" {
		t.Fatalf("create 不符: %+v err=%v", created, err)
	}
	// 批 F：选模式创建把 execMode 带到网关（定性由网关回包确认）。
	created, err = cli.CreateSessionMode(ctx, 1, "机器人对话", "", control.ExecModeRobot)
	if err != nil || created.ExecMode != control.ExecModeRobot {
		t.Fatalf("create 带 execMode 不符: %+v err=%v", created, err)
	}
	loaded, err := cli.LoadSession(ctx, "s1")
	if err != nil || loaded.Session.ID != "s1" {
		t.Fatalf("load 不符: %+v err=%v", loaded, err)
	}
	cancelled, err := cli.Cancel(ctx, "s1")
	if err != nil || !cancelled {
		t.Fatalf("cancel 不符: %v %v", cancelled, err)
	}

	// 反向权限请求:agent 在 prompt 中途发 session.permission,客户端回调作答。
	cli.Handle(control.MethodSessionPermission, func(_ context.Context, raw json.RawMessage) (any, error) {
		var req control.PermissionRequest
		if err := json.Unmarshal(raw, &req); err != nil || req.Tool != "run_shell" {
			t.Errorf("权限请求载荷不符: %s", raw)
		}
		return control.PermissionDecision{OptionID: control.OptionAllowOnce}, nil
	})
	res, err := cli.Prompt(ctx, "s1", "跑一下")
	if err != nil {
		t.Fatalf("prompt 失败: %v", err)
	}
	if res.Text != "你好，世界" {
		t.Fatalf("prompt 结果不符: %+v", res)
	}
	select {
	case dec := <-srv.decision:
		if dec.OptionID != control.OptionAllowOnce {
			t.Fatalf("权限回答没有送达服务端: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("服务端没有收到权限回答")
	}
	var got strings.Builder
	deadline := time.After(2 * time.Second)
	for got.Len() < len("你好，世界") {
		select {
		case u := <-updates:
			if u.Kind == control.UpdateAssistantDelta {
				var p struct {
					Text string `json:"text"`
				}
				_ = json.Unmarshal(u.Data, &p)
				got.WriteString(p.Text)
			}
		case <-deadline:
			t.Fatalf("没有收到全部增量: %q", got.String())
		}
	}
	if got.String() != "你好，世界" {
		t.Fatalf("增量不符: %q", got.String())
	}
}
