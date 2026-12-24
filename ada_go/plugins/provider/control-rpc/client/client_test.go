package client_test

// 共享客户端的行为:typed 方法、事件、反向请求与错误码(桌面/移动共用)。
// 用 control-rpc 端点作对端(net.Pipe),两端共用同一份线格式实现。

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	controlrpc "github.com/issueye/ada_go_v2/plugins/provider/control-rpc"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// fakeControl 是最小的 agent 侧控制层:按方法返回固定结果。
type fakeControl struct{}

func (fakeControl) Invoke(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case control.MethodHello:
		return json.Marshal(control.HelloReply{Server: "ada", Caps: control.ServerCaps{
			Tools: []string{"read_file"}, Plugins: []string{"seam-tools"},
			ToolDetails: []control.CapTool{{
				Name: "read_file", Summary: "读取文件", ReadOnly: true,
				Input: map[string]any{"type": "object"},
			}},
			PluginDetails: []control.CapPlugin{{
				ID: "seam-tools", Name: "工具服务", Version: "0.1.0", Description: "工具注册表",
				Tools:  []string{"read_file"},
				Skills: []control.CapPluginSkill{{Name: "工具服务说明", Description: "读取工具索引"}},
				Readme: "# 工具服务\n\n提供 read_file。",
			}},
		}})
	case control.MethodSessionCreate:
		return json.Marshal(control.SessionInfo{ID: "s1", Title: "demo"})
	case control.MethodSessionList:
		return json.Marshal([]control.SessionInfo{{ID: "s1", Title: "demo"}})
	case control.MethodSessionPrompt:
		return json.Marshal(control.TurnResult{StopReason: "end_turn"})
	case control.MethodSessionCancel:
		return json.Marshal(control.CancelReply{Cancelled: true})
	case control.MethodSessionInject:
		return json.RawMessage(`{}`), nil
	default:
		return nil, seamerr.Unimplemented("agent", "没有实现: "+method)
	}
}

func TestHelloAndSessionMethods(t *testing.T) {
	// 自建一对管道:客户端 owns b 的读写,服务端 owns a。
	a, b := net.Pipe()
	srvConn := controlrpc.NewConn(context.Background(), a, a)
	go func() { _ = controlrpc.NewServer(srvConn, fakeControl{}).Serve() }()
	cli := client.New(b, b, client.Options{Name: "ada_chat"})
	defer func() { _ = cli.Close(); _ = srvConn.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rep, err := cli.Hello(ctx)
	caps := client.CapabilitiesOf(rep)
	if err != nil || caps == nil || len(caps.Tools) != 1 || caps.Plugins[0] != "seam-tools" {
		t.Fatalf("hello 结果不符: %+v err=%v", caps, err)
	}
	if len(caps.ToolDetails) != 1 || caps.ToolDetails[0].Summary != "读取文件" ||
		!caps.ToolDetails[0].ReadOnly || caps.ToolDetails[0].Input["type"] != "object" {
		t.Fatalf("hello 应带回工具明细: %+v", caps.ToolDetails)
	}
	if len(caps.PluginDetails) != 1 || caps.PluginDetails[0].Version != "0.1.0" ||
		caps.PluginDetails[0].Description != "工具注册表" ||
		len(caps.PluginDetails[0].Tools) != 1 || caps.PluginDetails[0].Tools[0] != "read_file" ||
		len(caps.PluginDetails[0].Skills) != 1 || caps.PluginDetails[0].Skills[0].Name != "工具服务说明" ||
		caps.PluginDetails[0].Readme != "# 工具服务\n\n提供 read_file。" {
		t.Fatalf("hello 应带回插件明细: %+v", caps.PluginDetails)
	}
	info, err := cli.NewSession(ctx, "demo", "")
	if err != nil || info.ID != "s1" {
		t.Fatalf("session.create 结果不符: %+v err=%v", info, err)
	}
	list, err := cli.ListSessions(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "s1" {
		t.Fatalf("session.list 结果不符: %+v err=%v", list, err)
	}
	turn, err := cli.Prompt(ctx, "s1", "hi")
	if err != nil || turn.StopReason != "end_turn" {
		t.Fatalf("prompt 结果不符: %+v err=%v", turn, err)
	}
	cancelled, err := cli.Cancel(ctx, "s1")
	if err != nil || !cancelled {
		t.Fatalf("cancel 应返回 cancelled=true: %v err=%v", cancelled, err)
	}
}

func TestUpdateEvents(t *testing.T) {
	a, b := net.Pipe()
	srvConn := controlrpc.NewConn(context.Background(), a, a)
	go func() { _ = controlrpc.NewServer(srvConn, fakeControl{}).Serve() }()
	cli := client.New(b, b, client.Options{Name: "ada_chat"})
	defer func() { _ = cli.Close(); _ = srvConn.Close() }()

	got := make(chan client.Update, 1)
	cli.OnUpdate(func(u client.Update) { got <- u })
	if err := srvConn.Emit(controlrpc.EventUpdate, control.Update{
		SessionID: "s1", TurnID: "t1", Kind: control.UpdateAssistantDelta,
		Data: json.RawMessage(`{"text":"hi"}`),
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case u := <-got:
		if u.Kind != control.UpdateAssistantDelta || string(u.Data) != `{"text":"hi"}` {
			t.Fatalf("事件内容不符: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到更新事件")
	}
}

// 反向请求:agent 发 session.permission,桌面按选项回答;未注册的方法按 EUNIMPLEMENTED 拒绝。
func TestReverseRequests(t *testing.T) {
	a, b := net.Pipe()
	srvConn := controlrpc.NewConn(context.Background(), a, a)
	cli := client.New(b, b, client.Options{Name: "ada_chat"})
	defer func() { _ = cli.Close(); _ = srvConn.Close() }()
	go func() { _ = srvConn.Serve() }()

	cli.Handle(control.MethodSessionPermission, func(_ context.Context, _ json.RawMessage) (any, error) {
		return control.PermissionDecision{OptionID: control.OptionAllowOnce}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := srvConn.Request(ctx, control.MethodSessionPermission, control.PermissionRequest{SessionID: "s1"})
	if err != nil {
		t.Fatalf("反向请求失败: %v", err)
	}
	var dec control.PermissionDecision
	if err := json.Unmarshal(raw, &dec); err != nil || dec.OptionID != control.OptionAllowOnce {
		t.Fatalf("权限应答不符: %s err=%v", raw, err)
	}
	if _, err := srvConn.Request(ctx, "fs.read", map[string]any{}); err == nil || !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("未注册的反向方法应返回 EUNIMPLEMENTED: %v", err)
	}
}
