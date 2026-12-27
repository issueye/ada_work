package bot

// 批 F：网关 session.create 带 execMode 选模式定性；空模式旧行为；
// 非法模式明示拒绝且不建会话。直接调 handle 走白名单分发。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
)

func gatewayCreateFixture() (*rpcLinkGatewayConn, *app.App) {
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "程序员"}}}
	g := &rpcLinkGateway{
		s:     &Supervisor{app: a},
		specs: []rpcLinkBotSpec{{BotID: 1, BotName: "程序员"}},
		bots:  []*rpcLinkGatewayBot{{spec: rpcLinkBotSpec{BotID: 1, BotName: "程序员"}}},
	}
	return &rpcLinkGatewayConn{g: g, authed: true}, a
}

func TestGatewayCreateExecMode(t *testing.T) {
	conn, a := gatewayCreateFixture()
	create := func(params string) (control.SessionInfo, error) {
		raw, err := conn.handle(context.Background(), control.MethodSessionCreate, json.RawMessage(params))
		if err != nil {
			return control.SessionInfo{}, err
		}
		var info control.SessionInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			t.Fatal(err)
		}
		return info, nil
	}
	info, err := create(`{"botId":1,"title":"主线","execMode":"robot"}`)
	if err != nil || info.ExecMode != control.ExecModeRobot || info.Kind != "main" {
		t.Fatalf("选机器人模式应回定性 robot/main: %v %+v", err, info)
	}
	info, err = create(`{"botId":1,"title":"支线","execMode":"agent"}`)
	if err != nil || info.ExecMode != control.ExecModeAgent || info.Kind != "side" {
		t.Fatalf("选 AGENT 应回定性 agent/side: %v %+v", err, info)
	}
	// 空模式（旧移动端）按类型默认：旁聊 AGENT。
	info, err = create(`{"botId":1,"title":"旧端"}`)
	if err != nil || info.ExecMode != control.ExecModeAgent {
		t.Fatalf("空模式应按默认定性: %v %+v", err, info)
	}
	before := len(a.Sessions)
	if _, err := create(`{"botId":1,"title":"坏","execMode":"turbo"}`); err == nil ||
		!strings.Contains(err.Error(), "execMode 非法") {
		t.Fatalf("非法 execMode 应明示拒绝: %v", err)
	}
	if len(a.Sessions) != before {
		t.Fatal("非法 execMode 不应建会话")
	}
	// 白名单外方法仍拒绝（9 方法口径不被选模式扩大）。
	if _, err := conn.handle(context.Background(), "session.delete", json.RawMessage(`{}`)); err == nil {
		t.Fatal("白名单外方法应拒绝")
	}
}

// 批 F：session.load 随历史下发汇报投影（桌面判定折叠行），
// 移动端只读渲染；无 agent 历史的空壳同样带投影不丢。
func TestGatewayLoadCarriesReports(t *testing.T) {
	conn, a := gatewayCreateFixture()
	s := &app.Session{
		ID: 7, BotID: 1, Title: "主线", Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot,
		Messages: []*app.Message{
			{ID: 1, Role: app.RoleUser, Text: "修登录"},
			{ID: 2, Role: app.RoleAssistant, ExecMode: app.ExecModeRobot,
				Report: &app.ExecReport{Qualifier: "未改文件", Conclusion: "已确认无问题。",
					Todos: []string{"真机复测"}}},
		},
	}
	a.Sessions = []*app.Session{s}
	raw, err := conn.handle(context.Background(), control.MethodSessionLoad,
		json.RawMessage(`{"sessionId":"1:7","history":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var rep control.LoadReply
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Reports) != 1 || rep.Reports[0].Qualifier != "未改文件" ||
		rep.Reports[0].Turn != 0 || len(rep.Reports[0].Todos) != 1 {
		t.Fatalf("load 应带汇报投影: %+v", rep.Reports)
	}
}

// 批 F：client.overview 是白名单第 10 个只读方法；botId 缺失/
// 机器人不在出口范围明示拒绝，白名单外方法仍拒绝。
func TestGatewayClientOverview(t *testing.T) {
	conn, a := gatewayCreateFixture()
	a.Inbox = []*app.InboxEntry{{ID: 1, Key: "k", Kind: app.InboxDone, BotID: 1, Title: "完成"}}
	raw, err := conn.handle(context.Background(), control.MethodClientOverview,
		json.RawMessage(`{"botId":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var ov control.OverviewReply
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatal(err)
	}
	if ov.BotID != 1 || len(ov.Inbox) != 1 || ov.Note == "" {
		t.Fatalf("总览回包不符: %+v", ov)
	}
	if a.Inbox[0].Read {
		t.Fatal("总览只读不能标记已读")
	}
	if _, err := conn.handle(context.Background(), control.MethodClientOverview,
		json.RawMessage(`{}`)); err == nil {
		t.Fatal("缺 botId 应拒绝")
	}
	if _, err := conn.handle(context.Background(), control.MethodClientOverview,
		json.RawMessage(`{"botId":99}`)); err == nil {
		t.Fatal("机器人不在出口范围应拒绝")
	}
	if _, err := conn.handle(context.Background(), "client.overview.write",
		json.RawMessage(`{"botId":1}`)); err == nil {
		t.Fatal("白名单外写方法应拒绝")
	}
}
