package bot

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

type recordingEngine struct{ sent []string }

func (r *recordingEngine) Start(*app.Bot) error { return nil }
func (r *recordingEngine) Stop(int) error       { return nil }
func (r *recordingEngine) Send(_ *app.Bot, _ int, text string, _ int) error {
	r.sent = append(r.sent, text)
	return nil
}
func (r *recordingEngine) Cancel(int, int) error { return nil }
func (r *recordingEngine) Approve(int, string, bool, string) error {
	return nil
}
func (r *recordingEngine) Close() error { return nil }

func TestRPCBotListAndSend(t *testing.T) {
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "小张", Workspace: "E:/a"},
			{ID: 2, Name: "小李", Workspace: "E:/b"},
		},
		Sessions: []*app.Session{{ID: 1, Title: "旧会话", BotID: 2}},
		Engine:   &recordingEngine{},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, Turn: 1}}}

	params, _ := json.Marshal(map[string]string{"sessionId": "s1"})
	raw, err := s.rpcBotList(r, params)
	if err != nil {
		t.Fatalf("bot.list 失败: %v", err)
	}
	bots, ok := raw.(map[string]any)["bots"].([]app.BotOpsInfo)
	if !ok || len(bots) != 2 || !bots[0].Self {
		t.Fatalf("bot.list 结果不符: %#v", raw)
	}

	params, _ = json.Marshal(map[string]string{"sessionId": "s1", "to": "小李", "text": "你好"})
	raw, err = s.rpcBotSend(r, params)
	if err != nil {
		t.Fatalf("bot.send 失败: %v", err)
	}
	res, ok := raw.(BotSendResultView)
	if !ok || res.SessionID != 1 || res.To.Name != "小李" {
		t.Fatalf("bot.send 结果不符: %#v", raw)
	}
	msgs := a.SessionByID(1).Messages
	if len(msgs) != 2 || !strings.HasPrefix(msgs[0].Text, "【来自 小张】") {
		t.Fatalf("目标会话消息不符: %+v", msgs)
	}
}

// TestRPCBotMethodsOverRPC 走一遍真实 RPC 反向请求:agent → host 的 bot/list、
// bot/send 注册与结果编码,而不是直接调用处理器。
func TestRPCBotMethodsOverRPC(t *testing.T) {
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "小张", Workspace: "E:/a"},
			{ID: 2, Name: "小李", Workspace: "E:/b"},
		},
		Sessions: []*app.Session{{ID: 1, Title: "旧会话", BotID: 2}},
		Engine:   &recordingEngine{},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	hostEnd, agentEnd := net.Pipe()
	host := client.New(hostEnd, hostEnd, client.Options{Name: "ada_chat"})
	t.Cleanup(func() { _ = host.Close(); _ = agentEnd.Close() })
	agent := wire.NewConn(context.Background(), agentEnd, agentEnd)
	go func() { _ = agent.Serve() }()
	t.Cleanup(func() { _ = agent.Close() })
	r := &instance{rpc: &rpcEngine{cli: host}, rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}
	s.bindRPC(r)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	call := func(method string, params any, out any) error {
		raw, rerr := agent.Request(ctx, method, params)
		if rerr != nil {
			return rerr
		}
		return json.Unmarshal(raw, out)
	}
	var list struct {
		Bots []app.BotOpsInfo `json:"bots"`
	}
	if err := call("bot.list", map[string]string{"sessionId": "s1"}, &list); err != nil {
		t.Fatalf("bot.list 失败: %v", err)
	}
	if len(list.Bots) != 2 || !list.Bots[0].Self {
		t.Fatalf("bot.list 结果不符: %+v", list.Bots)
	}

	var sent BotSendResultView
	if err := call("bot.send", map[string]string{
		"sessionId": "s1", "to": "小李", "text": "你好",
	}, &sent); err != nil {
		t.Fatalf("bot.send 失败: %v", err)
	}
	if sent.To.Name != "小李" || sent.SessionID != 1 {
		t.Fatalf("bot.send 结果不符: %+v", sent)
	}

	var read BotReadResultView
	if err := call("bot.read", map[string]any{
		"sessionId": "s1", "to": "小李", "limit": 2,
	}, &read); err != nil {
		t.Fatalf("bot.read 失败: %v", err)
	}
	if read.SessionID != 1 || len(read.Messages) != 2 {
		t.Fatalf("bot.read 结果不符: %+v", read)
	}
	if !strings.HasPrefix(read.Messages[0].Text, "【来自 小张】") {
		t.Fatalf("应读到跨机器人消息: %+v", read.Messages)
	}
}

func TestRPCBotOpsRequireBinding(t *testing.T) {
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小张"}}}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{}}
	params, _ := json.Marshal(map[string]string{"sessionId": "s1"})
	if _, err := s.rpcBotList(r, params); err == nil {
		t.Fatal("没有会话绑定应拒绝")
	}
}

// opsApp 造一个最小工作台:state/config 指向临时文件,机器人 1 是发起方。
// 新建机器人会 persist,不能写到本机真实的 state.json。
func opsApp(t *testing.T) *app.App {
	t.Helper()
	dir := t.TempDir()
	restoreState := app.SetStatePath(filepath.Join(dir, "state.json"))
	t.Cleanup(restoreState)
	restoreConfig := app.SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restoreConfig)
	a := app.New()
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", Workspace: dir, Permission: app.PermissionWorkspace,
	}}
	a.Engine = &recordingEngine{}
	a.SetDispatch(func(fn func()) { fn() })
	return a
}

// TestRPCBotAdd 守住 bot/add:发起方由会话绑定确定,工作目录默认落在发起方,
// 权限不能高于发起方。
func TestRPCBotAdd(t *testing.T) {
	a := opsApp(t)
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "小林", "instruction": "先读代码", "description": "代码助手",
	})
	raw, err := s.rpcBotAdd(r, params)
	if err != nil {
		t.Fatalf("bot.add 失败: %v", err)
	}
	res, ok := raw.(BotAddResultView)
	if !ok || res.Bot.Name != "小林" {
		t.Fatalf("bot.add 结果不符: %#v", raw)
	}
	if res.Bot.Workspace != filepath.Clean(a.BotByID(1).Workspace) {
		t.Fatalf("工作目录应默认落在发起方: %+v", res.Bot)
	}
	if res.Bot.Permission != app.PermissionWorkspace {
		t.Fatalf("默认权限应为工作区修改: %+v", res.Bot)
	}
	if got := a.BotByID(res.Bot.ID); got == nil || got.Name != "小林" {
		t.Fatalf("机器人没有进工作台: %+v", got)
	}

	// 发起方是工作区修改,新建完全权限的机器人要拒绝(不能借 bot/add 提权)。
	params, _ = json.Marshal(map[string]any{
		"sessionId": "s1", "name": "越权", "permission": app.PermissionFull,
	})
	if _, err := s.rpcBotAdd(r, params); err == nil || !strings.Contains(err.Error(), "不能高于") {
		t.Fatalf("提权应拒绝,实际 %v", err)
	}
}

// TestRPCBotUpdate 守住 bot/update:目标按名字解析,只改传入的字段,
// 权限不能高于发起方,不能改自己的进程级配置。
func TestRPCBotUpdate(t *testing.T) {
	a := opsApp(t)
	a.Bots = append(a.Bots, &app.Bot{
		ID: 2, Name: "小林", Workspace: a.BotByID(1).Workspace, Permission: app.PermissionWorkspace,
	})
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小林", "name": "新名字", "description": "代码助手",
	})
	raw, err := s.rpcBotUpdate(r, params)
	if err != nil {
		t.Fatalf("bot.update 失败: %v", err)
	}
	res, ok := raw.(BotUpdateResultView)
	if !ok || res.Bot.Name != "新名字" {
		t.Fatalf("bot.update 结果不符: %#v", raw)
	}
	if got := a.BotByID(2); got.Name != "新名字" || got.Description != "代码助手" {
		t.Fatalf("字段没有写回机器人: %+v", got)
	}

	// 发起方是工作区修改,不能把目标提到完全权限。
	params, _ = json.Marshal(map[string]any{
		"sessionId": "s1", "to": "新名字", "permission": app.PermissionFull,
	})
	if _, err := s.rpcBotUpdate(r, params); err == nil || !strings.Contains(err.Error(), "不能高于") {
		t.Fatalf("提权应拒绝,实际 %v", err)
	}
	// 改自己的模型会重启承载当前这一轮的进程,必须拒绝。
	params, _ = json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小张", "model": "other-model",
	})
	if _, err := s.rpcBotUpdate(r, params); err == nil || !strings.Contains(err.Error(), "不能修改自己") {
		t.Fatalf("改自己的模型应拒绝,实际 %v", err)
	}
	// 没有字段要改时宿主拒绝(空请求不该白白重启一次进程)。
	params, _ = json.Marshal(map[string]any{"sessionId": "s1", "to": "新名字"})
	if _, err := s.rpcBotUpdate(r, params); err == nil {
		t.Fatal("没有任何字段的更新应拒绝")
	}
}

// TestRPCBotSendAwaitAndWake 守住两种唤醒:
// 1) await=true 时登记等待,目标完成一轮后自动把结果送回发起会话;
// 2) bot_wake 主动把消息送进目标会话并开始一轮。
func TestRPCBotSendAwaitAndWake(t *testing.T) {
	a := opsApp(t)
	a.Bots = append(a.Bots, &app.Bot{
		ID: 2, Name: "小林", Workspace: a.BotByID(1).Workspace, Permission: app.PermissionWorkspace,
	})
	own, err := a.NewBotSession(1)
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	target, err := a.NewBotSession(2)
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}

	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, Turn: 1, SessionID: own.ID}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小林", "text": "跑一下测试", "await": true, "note": "等结果",
	})
	raw, err := s.rpcBotSend(r, params)
	if err != nil {
		t.Fatalf("bot.send 失败: %v", err)
	}
	res := raw.(BotSendResultView)
	if !res.Waiting {
		t.Fatalf("await=true 应标记等待: %+v", res)
	}
	if len(a.WaitersFor(1)) != 1 {
		t.Fatalf("应登记一条等待: %+v", a.WaitersFor(1))
	}
	w := a.WaitersFor(1)[0]
	if w.FromBotID != 1 || w.FromSessionID != own.ID || w.ToBotID != 2 || w.ToSessionID != target.ID {
		t.Fatalf("等待登记不符: %+v", w)
	}

	// 目标完成这一轮:结果自动送回发起会话,等待清空。
	turn := a.SessionByID(target.ID).Messages[len(a.SessionByID(target.ID).Messages)-1].ID
	a.BotTurnDone(2, turn, "测试通过")
	if len(a.WaitersFor(1)) != 0 {
		t.Fatalf("完成后应清掉等待: %+v", a.WaitersFor(1))
	}
	if a.SessionByID(target.ID).Running() {
		t.Fatalf("完成后目标不应还在生成")
	}
	msgs := a.SessionByID(own.ID).Messages
	if len(msgs) == 0 || !strings.Contains(msgs[len(msgs)-2].Text, "测试通过") {
		t.Fatalf("发起会话应收到完成结果: %+v", msgs)
	}

	// 主动唤醒:小张唤醒小林,消息进小林的会话并开始一轮。
	params, _ = json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小林", "text": "再看一眼",
	})
	raw, err = s.rpcBotWake(r, params)
	if err != nil {
		t.Fatalf("bot.wake 失败: %v", err)
	}
	woke := raw.(BotWakeResultView)
	if woke.SessionID != target.ID || woke.Queued {
		t.Fatalf("主动唤醒结果不符: %+v", woke)
	}
	woken := a.SessionByID(target.ID).Messages
	if len(woken) < 2 || !strings.Contains(woken[len(woken)-2].Text, "【小张 唤醒】再看一眼") {
		t.Fatalf("目标会话应收到唤醒消息: %+v", woken)
	}
}

// TestRPCBotAddOverRPC 走一遍真实 RPC 反向请求:请求带 sessionId,参数按
// BotCreateInput 的 JSON 字段解码,结果按 BotAddResultView 编码。
func TestRPCBotAddOverRPC(t *testing.T) {
	a := opsApp(t)
	s := &Supervisor{app: a}
	hostEnd, agentEnd := net.Pipe()
	host := client.New(hostEnd, hostEnd, client.Options{Name: "ada_chat"})
	t.Cleanup(func() { _ = host.Close(); _ = agentEnd.Close() })
	agent := wire.NewConn(context.Background(), agentEnd, agentEnd)
	go func() { _ = agent.Serve() }()
	t.Cleanup(func() { _ = agent.Close() })
	r := &instance{rpc: &rpcEngine{cli: host}, rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}
	s.bindRPC(r)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	call := func(method string, params any, out any) error {
		raw, rerr := agent.Request(ctx, method, params)
		if rerr != nil {
			return rerr
		}
		return json.Unmarshal(raw, out)
	}
	var added BotAddResultView
	if err := call("bot.add", map[string]any{
		"sessionId": "s1", "name": "小林", "permission": app.PermissionWorkspace,
		"workspace": filepath.Dir(filepath.Dir(a.BotByID(1).Workspace)),
	}, &added); err != nil {
		t.Fatalf("bot.add 失败: %v", err)
	}
	if added.Bot.ID == 0 || added.Bot.Name != "小林" {
		t.Fatalf("bot.add 结果不符: %+v", added.Bot)
	}
	if a.BotByID(added.Bot.ID) == nil {
		t.Fatalf("机器人没有进工作台: %+v", added.Bot)
	}

	// 同一通道再改一次名,验证 *string 字段在 JSON 编解码里只带给出的那一项。
	var updated BotUpdateResultView
	if err := call("bot.update", map[string]any{
		"sessionId": "s1", "to": "小林", "name": "小林二号",
	}, &updated); err != nil {
		t.Fatalf("bot.update 失败: %v", err)
	}
	if updated.Bot.Name != "小林二号" {
		t.Fatalf("bot.update 结果不符: %+v", updated.Bot)
	}
	if got := a.BotByID(added.Bot.ID); got.Name != "小林二号" || got.Permission != app.PermissionWorkspace {
		t.Fatalf("改名不应动到其它字段: %+v", got)
	}
}
