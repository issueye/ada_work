package bot

// RPC 连接后端测试用当前测试二进制充当 stdio 的假 ada rpc：子进程不监听
// 端口，只按 control-rpc 线协议应答 hello / 会话方法。聚合网关必须在唯一
// TCP 出口上路由到各机器人，并把会话 id 编成 botID:sessionID 的聚合键。

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
	controlrpc "github.com/issueye/ada_go_v2/plugins/provider/control-rpc"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

type rpcLinkFakeAgent struct {
	name string
	mu   sync.Mutex
	next int
	emit func(control.Update)
	// registered 模拟真实 agent-control 的内存会话表:只有 create/load 过的
	// 会话才能 prompt,桌面进程创建的会话在本进程里直接 prompt 会报不存在。
	registered map[string]bool
}

func (f *rpcLinkFakeAgent) Invoke(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case control.MethodHello:
		return json.Marshal(control.HelloReply{Server: "ada", Caps: control.ServerCaps{
			Tools: []string{"tool-" + f.name, "shared"}, Plugins: []string{"plugin-" + f.name, "common"},
		}})
	case control.MethodSessionList:
		return json.Marshal([]control.SessionInfo{{
			ID: "s", Title: f.name + " 的会话", UpdatedAt: time.Now(),
		}})
	case control.MethodSessionCreate:
		var req control.CreateRequest
		_ = json.Unmarshal(params, &req)
		f.mu.Lock()
		f.next++
		id := fmt.Sprintf("new-%d", f.next)
		if f.registered == nil {
			f.registered = map[string]bool{}
		}
		f.registered[id] = true
		f.mu.Unlock()
		return json.Marshal(control.SessionInfo{ID: id, Title: req.Title, UpdatedAt: time.Now()})
	case control.MethodSessionLoad:
		var req control.LoadRequest
		_ = json.Unmarshal(params, &req)
		f.mu.Lock()
		if f.registered == nil {
			f.registered = map[string]bool{}
		}
		f.registered[req.SessionID] = true
		f.mu.Unlock()
		return json.Marshal(control.LoadReply{Session: control.SessionInfo{ID: req.SessionID, Title: f.name + " 的会话"}})
	case control.MethodSessionPrompt:
		var req control.PromptRequest
		_ = json.Unmarshal(params, &req)
		f.mu.Lock()
		known := f.registered[req.SessionID]
		f.mu.Unlock()
		if !known {
			return nil, fmt.Errorf("EINVALID: control: 会话不存在: %s", req.SessionID)
		}
		if f.emit != nil {
			f.emit(control.Update{
				SessionID: req.SessionID, Kind: control.UpdateAssistantDelta,
				Data: json.RawMessage(`{"text":"stream"}`),
			})
		}
		return json.Marshal(control.TurnResult{Text: "echo@" + f.name + ": " + req.Text})
	case control.MethodSessionCancel:
		return json.Marshal(control.CancelReply{Cancelled: true})
	case control.MethodSessionClose:
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(params, &req)
		f.mu.Lock()
		delete(f.registered, req.SessionID)
		f.mu.Unlock()
		return json.RawMessage("null"), nil
	case control.MethodSessionInject:
		return json.RawMessage("null"), nil
	default:
		return nil, fmt.Errorf("fake agent 不支持方法 %s", method)
	}
}

func TestRPCLinkHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_RPC_LINK_HELPER") != "1" {
		return
	}
	if os.Getenv("RPC_LINK_HELPER_FAIL") == "1" {
		_, _ = os.Stderr.WriteString("测试子进程故意退出\n")
		os.Exit(3)
	}
	conn := controlrpc.NewConn(context.Background(), os.Stdin, os.Stdout)
	fake := &rpcLinkFakeAgent{name: os.Getenv("ADA_BOT_NAME")}
	fake.emit = func(u control.Update) { _ = conn.Emit(wire.EventUpdate, u) }
	srv := controlrpc.NewServer(conn, fake)
	if err := srv.Serve(); err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
	os.Exit(0)
}

func newRPCLinkTest(t *testing.T) (*Supervisor, *app.Bot) {
	t.Helper()
	restoreConfig := app.SetConfigPath(filepath.Join(t.TempDir(), "config.json"))
	t.Cleanup(restoreConfig)
	restoreState := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restoreState)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GO_WANT_RPC_LINK_HELPER", "1")
	t.Setenv("RPC_LINK_HELPER_FAIL", "")
	a := &app.App{Prefs: app.Prefs{RuntimePath: exe, AgentPreset: "preset.json", APIKey: "sk-rpc-link-test"}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	sup.args = []string{"-test.run=^TestRPCLinkHelperProcess$", "-test.timeout=30s", "--"}
	t.Cleanup(func() {
		sup.RPCLinkClose()
		_ = sup.Close()
	})
	b := &app.Bot{ID: 1, Name: "小张", Description: "测试机器人", Model: "test-model", Workspace: t.TempDir()}
	return sup, b
}

func waitRPCLink(t *testing.T, sup *Supervisor, match func(plugins.RPCLinkInfo) bool) plugins.RPCLinkInfo {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		info := sup.RPCLinkInfo()
		if match(info) {
			return info
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 RPC 连接状态超时: %+v", info)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func rpcLinkFreeTCPPortBase(t *testing.T) int {
	t.Helper()
	for tries := 0; tries < 30; tries++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if port >= 65535 {
			continue
		}
		next, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port+1))
		if err == nil {
			_ = next.Close()
			return port
		}
	}
	t.Fatal("找不到相邻的两个空闲端口")
	return 0
}

func rpcLinkRawCall(t *testing.T, ctx context.Context, conn *wire.Conn, method string, params any, out any) {
	t.Helper()
	raw, err := conn.Request(ctx, method, params)
	if err != nil {
		t.Fatalf("%s 失败: %v", method, err)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s 结果解码失败: %v (%s)", method, err, raw)
		}
	}
}

func TestNormalizeRPCLinkConfigRules(t *testing.T) {
	got, err := normalizeRPCLinkConfig(plugins.RPCLinkConfig{Mode: "lan", Listen: "127.0.0.1:17890"})
	if err != nil {
		t.Fatalf("本机监听可免令牌: %v", err)
	}
	if got.Listen != "127.0.0.1:17890" {
		t.Fatalf("监听地址应保留: %+v", got)
	}
	if _, err := normalizeRPCLinkConfig(plugins.RPCLinkConfig{Mode: "lan", Listen: "0.0.0.0:17890"}); err == nil {
		t.Fatal("对外监听没有令牌应被拒绝")
	}
	got, err = normalizeRPCLinkConfig(plugins.RPCLinkConfig{Mode: "lan", Listen: "17890", Token: " tok ", BotIDs: []int{3, 1}})
	if err != nil {
		t.Fatalf("裸端口应归一为对外监听: %v", err)
	}
	if got.Listen != "0.0.0.0:17890" || got.Token != "tok" || len(got.BotIDs) != 2 {
		t.Fatalf("裸端口/令牌/多选机器人归一不符: %+v", got)
	}
	if _, err := normalizeRPCLinkConfig(plugins.RPCLinkConfig{Mode: "lan", Listen: "no-port", Token: "x"}); err == nil {
		t.Fatal("监听地址缺少端口应报错")
	}
	got, err = normalizeRPCLinkConfig(plugins.RPCLinkConfig{Mode: "relay", Relay: "relay.example", Room: "办公室-1"})
	if err != nil {
		t.Fatalf("中继配置应合法: %v", err)
	}
	if got.Relay != "relay.example:17900" {
		t.Fatalf("中继地址省略端口应补 17900: %+v", got)
	}
	got, err = normalizeRPCLinkConfig(plugins.RPCLinkConfig{Mode: "relay", Relay: "tls://relay.example", Room: "办公室-1"})
	if err != nil {
		t.Fatalf("TLS 中继配置应合法: %v", err)
	}
	if got.Relay != "tls://relay.example:17900" {
		t.Fatalf("TLS 中继地址应保留 tls:// 并补 17900: %+v", got)
	}
	for _, bad := range []plugins.RPCLinkConfig{
		{Mode: "relay", Relay: "", Room: "r"},
		{Mode: "relay", Relay: "relay.example", Room: ""},
		{Mode: "relay", Relay: "relay.example", Room: strings.Repeat("x", 65)},
		{Mode: "bogus"},
	} {
		if _, err := normalizeRPCLinkConfig(bad); err == nil {
			t.Fatalf("非法配置应被拒绝: %+v", bad)
		}
	}
}

// TestRPCLinkOneEgressListsBotsAndRoutesSessions 守住「多选机器人但只有一个
// 出口」：info 只有一个地址、按端口+1 不能连；经这唯一地址能列出两个机器人
// 和它们各自的会话，创建/提示路由到对应机器人，事件带上聚合会话键。
func TestRPCLinkOneEgressListsBotsAndRoutesSessions(t *testing.T) {
	sup, b1 := newRPCLinkTest(t)
	b2 := &app.Bot{ID: 2, Name: "小李", Description: "另一个机器人", Workspace: t.TempDir()}
	sup.app.Bots = []*app.Bot{b1, b2}
	now := time.Now()
	sup.app.Sessions = []*app.Session{
		{ID: 101, BotID: 1, Title: "小张的桌面会话", Updated: now.Add(-time.Minute), RPCSessionID: "s"},
		{ID: 102, BotID: 2, Title: "小李的桌面会话", Updated: now, RPCSessionID: "s"},
	}
	base := rpcLinkFreeTCPPortBase(t)
	cfg := plugins.RPCLinkConfig{Mode: "lan", Listen: fmt.Sprintf("127.0.0.1:%d", base), Token: "egress-tok"}
	if _, err := sup.RPCLinkStart([]*app.Bot{b2, b1}, cfg); err != nil {
		t.Fatalf("启动聚合 RPC 客户端: %v", err)
	}
	info := waitRPCLink(t, sup, func(v plugins.RPCLinkInfo) bool {
		return v.State == "running" && v.Running && v.Address != ""
	})
	if want := fmt.Sprintf("127.0.0.1:%d", base); info.Address != want || len(info.Addresses) != 1 || info.Addresses[0] != want {
		t.Fatalf("必须只有一个出口地址 %s: %+v", want, info)
	}
	if len(info.Members) != 2 || info.Members[0].BotID != 1 || info.Members[1].BotID != 2 {
		t.Fatalf("多选机器人应作为同一个出口的成员: %+v", info.Members)
	}
	if info.Members[0].Model != "test-model" || info.Members[0].Description != "测试机器人" {
		t.Fatalf("成员元数据缺失: %+v", info.Members[0])
	}
	if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", base+1), 150*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatal("多选机器人时不应为第二个机器人另开端口")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	nc, err := net.DialTimeout("tcp", info.Address, 2*time.Second)
	if err != nil {
		t.Fatalf("连接唯一出口失败: %v", err)
	}
	conn := wire.NewConn(ctx, nc, nc)
	go func() { _ = conn.Serve() }()
	defer func() {
		_ = conn.Close()
		_ = nc.Close()
	}()

	// 令牌在 hello 之前拒绝其它方法。
	if _, err := conn.Request(ctx, control.MethodClientBotsList, map[string]any{}); err == nil {
		t.Fatal("未 hello 认证不应能列机器人")
	}
	var hello control.HelloReply
	rpcLinkRawCall(t, ctx, conn, control.MethodHello, control.HelloRequest{Token: "egress-tok", ClientName: "test"}, &hello)
	if hello.Server != "A哒客户端" {
		t.Fatalf("聚合出口的 server 名不符: %q", hello.Server)
	}
	if len(hello.Caps.Tools) != 3 || len(hello.Caps.Plugins) != 3 {
		t.Fatalf("能力应为多机器人并集去重,实际 tools=%v plugins=%v", hello.Caps.Tools, hello.Caps.Plugins)
	}

	var bots []control.ClientBotInfo
	rpcLinkRawCall(t, ctx, conn, control.MethodClientBotsList, map[string]any{}, &bots)
	if len(bots) != 2 || bots[0].ID != 1 || bots[0].Name != "小张" || bots[1].ID != 2 || bots[1].Name != "小李" {
		t.Fatalf("client.bots.list 结果不符: %+v", bots)
	}

	var sessions []control.SessionInfo
	rpcLinkRawCall(t, ctx, conn, control.MethodSessionList, map[string]any{}, &sessions)
	if len(sessions) != 2 || sessions[0].ID != "2:102" || sessions[0].BotID != 2 ||
		sessions[1].ID != "1:101" || sessions[1].BotID != 1 ||
		sessions[0].Title != "小李的桌面会话" || sessions[1].Title != "小张的桌面会话" {
		t.Fatalf("会话列表应来自桌面 App.Sessions 并带机器人/聚合 id: %+v", sessions)
	}

	// 旧桌面对话的 agent 历史藏在 RPCSessionID 指向的 JSONL 里；用 App 的
	// 数字会话 id 作聚合键，仍能按 rpcSessionId 加载那份历史。
	var existing control.LoadReply
	rpcLinkRawCall(t, ctx, conn, control.MethodSessionLoad, map[string]any{"sessionId": "1:101", "history": true}, &existing)
	if existing.Session.ID != "1:101" || existing.Session.BotID != 1 || existing.Session.Title != "小张的桌面会话" {
		t.Fatalf("桌面旧会话加载结果不符: %+v", existing.Session)
	}

	var created control.SessionInfo
	rpcLinkRawCall(t, ctx, conn, control.MethodSessionCreate, map[string]any{"botId": 2, "title": "手机新建"}, &created)
	if created.BotID != 2 || !strings.HasPrefix(created.ID, "2:") || created.Title != "手机新建" {
		t.Fatalf("给机器人 2 新建会话的返回不符: %+v", created)
	}
	if len(sup.app.Sessions) != 3 || sup.app.Sessions[0].ID != 1 || sup.app.Sessions[0].BotID != 2 {
		t.Fatalf("移动端新建应写进桌面会话目录且不改变桌面 ActiveID: %+v", sup.app.Sessions)
	}

	var loaded control.LoadReply
	rpcLinkRawCall(t, ctx, conn, control.MethodSessionLoad, map[string]any{"sessionId": created.ID, "history": true}, &loaded)
	if loaded.Session.ID != created.ID || loaded.Session.BotID != 2 {
		t.Fatalf("session.load 的聚合 id 未保持: %+v", loaded.Session)
	}

	events := make(chan control.Update, 4)
	conn.SetEventHandler(func(ev string, payload json.RawMessage) {
		if ev != wire.EventUpdate {
			return
		}
		var u control.Update
		if json.Unmarshal(payload, &u) == nil {
			events <- u
		}
	})
	var result control.TurnResult
	rpcLinkRawCall(t, ctx, conn, control.MethodSessionPrompt, control.PromptRequest{
		SessionID: created.ID, Text: "你好",
	}, &result)
	// 网关轮次与桌面同口径带 preamble(主会话机器人模式契约),
	// echo 回显里应能看到路由目标、契约 preamble 与用户原话。
	if !strings.HasPrefix(result.Text, "echo@小李: ") ||
		!strings.Contains(result.Text, "机器人模式") ||
		!strings.HasSuffix(result.Text, "你好") {
		t.Fatalf("session.prompt 未路由到机器人 2 或 preamble 未对齐: %+v", result)
	}
	if got := sup.app.SessionRPCID(1); got == "" {
		t.Fatal("首次 prompt 后应把子 agent 的会话 id 写回桌面 App 的 RPCSessionID")
	}
	if s := sup.app.SessionByID(1); s == nil || s.Title != "你好" {
		t.Fatalf("移动端首条消息应同步桌面会话标题: %+v", s)
	}
	if s := sup.app.SessionByID(1); s == nil || len(s.Messages) != 2 ||
		s.Messages[0].Role != app.RoleUser || s.Messages[0].Text != "你好" ||
		s.Messages[1].Role != app.RoleAssistant || s.Messages[1].Text != "stream" ||
		s.Messages[1].Streaming {
		t.Fatalf("移动端 prompt 应同步成桌面 App 的 user/assistant 消息投影: %+v", s)
	}
	select {
	case u := <-events:
		if u.SessionID != created.ID || u.Kind != control.UpdateAssistantDelta {
			t.Fatalf("事件未带聚合会话 id: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到聚合网关转发的 update 事件")
	}
	// 移动端发起轮次收尾后网关实时补汇报投影（批 F）：定性/折叠行
	// 随 report/projection 到达，手机不必重拉历史。
	select {
	case u := <-events:
		if u.SessionID != created.ID || u.Kind != control.UpdateReportProjection {
			t.Fatalf("移动轮次收尾应推汇报投影: %+v", u)
		}
		var proj control.ReportProjection
		if err := json.Unmarshal(u.Data, &proj); err != nil ||
			proj.ExecMode != control.ExecModeRobot || proj.Qualifier == "" || len(proj.Folds) == 0 {
			t.Fatalf("汇报投影载荷不符: %+v err=%v", proj, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到汇报投影事件")
	}
	// 桌面 Supervisor 自己跑出的实时事件也要镜像给手机，同一桌面会话的
	// 旧 rpcSessionId "s" 必须改写成聚合键 1:101。
	desktopInstance := &instance{rpcBindings: map[string]rpcBinding{
		"s": {BotID: 1, Turn: 1, SessionID: 101},
	}}
	sup.rpcUpdate(desktopInstance, control.Update{
		SessionID: "s", TurnID: "turn-2", Kind: session.TypeUserMessage,
		Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"桌面新提问"}]}`),
	})
	select {
	case u := <-events:
		if u.SessionID != "1:101" || u.Kind != session.TypeUserMessage {
			t.Fatalf("桌面实时事件未按桌面 App 会话映射: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到桌面 Supervisor 镜像的 update 事件")
	}

	stopped, err := sup.RPCLinkStop()
	if err != nil {
		t.Fatalf("停止聚合客户端: %v", err)
	}
	if stopped.State != "stopped" || stopped.Running || len(stopped.Members) != 0 || stopped.Address != "" || len(stopped.Addresses) != 0 {
		t.Fatalf("停止后状态不符: %+v", stopped)
	}
}

func TestRPCLinkRelayUsesOneRoom(t *testing.T) {
	sup, b1 := newRPCLinkTest(t)
	b2 := &app.Bot{ID: 2, Name: "小李", Workspace: t.TempDir()}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serverCtx, serverCancel := context.WithCancel(context.Background())
	serverDone := make(chan struct{})
	go func() {
		_ = hostrelay.ServeTCP(serverCtx, ln, hostrelay.ServerOptions{Token: "relay-tok"})
		close(serverDone)
	}()
	defer func() {
		serverCancel()
		select {
		case <-serverDone:
		case <-time.After(2 * time.Second):
		}
	}()

	relayAddr := ln.Addr().String()
	cfg := plugins.RPCLinkConfig{Mode: "relay", Relay: relayAddr, Room: "办公室", Token: "relay-tok"}
	if _, err := sup.RPCLinkStart([]*app.Bot{b1, b2}, cfg); err != nil {
		t.Fatalf("启动聚合中继: %v", err)
	}
	info := waitRPCLink(t, sup, func(v plugins.RPCLinkInfo) bool { return v.State == "running" })
	if info.Room != "办公室" || info.Relay != relayAddr || info.Address != "" || len(info.Addresses) != 0 {
		t.Fatalf("多选中继也只能用原房间一个出口: %+v", info)
	}
	if len(info.Members) != 2 {
		t.Fatalf("中继出口应包含两个机器人: %+v", info.Members)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ep, err := hostrelay.DialClient(ctx, relayAddr, "办公室", "relay-tok")
	if err != nil {
		t.Fatalf("经唯一中继房间连接客户端: %v", err)
	}
	defer func() { _ = ep.Close() }()
	conn := wire.NewConn(ctx, ep, ep)
	go func() { _ = conn.Serve() }()
	defer func() { _ = conn.Close() }()
	var hello control.HelloReply
	rpcLinkRawCall(t, ctx, conn, control.MethodHello, control.HelloRequest{Token: "relay-tok"}, &hello)
	var bots []control.ClientBotInfo
	rpcLinkRawCall(t, ctx, conn, control.MethodClientBotsList, map[string]any{}, &bots)
	if len(bots) != 2 {
		t.Fatalf("中继客户端应看到两个机器人: %+v", bots)
	}
	if _, err := sup.RPCLinkStop(); err != nil {
		t.Fatalf("停止聚合中继: %v", err)
	}
}

func TestRPCLinkProcessFailureIsVisible(t *testing.T) {
	sup, b := newRPCLinkTest(t)
	t.Setenv("RPC_LINK_HELPER_FAIL", "1")
	if _, err := sup.RPCLinkStart([]*app.Bot{b}, plugins.RPCLinkConfig{Mode: "lan", Listen: "127.0.0.1:0"}); err != nil {
		t.Fatalf("子进程应能启动并随后失败: %v", err)
	}
	info := waitRPCLink(t, sup, func(v plugins.RPCLinkInfo) bool {
		return v.State == "error"
	})
	if info.Running || info.Message == "" || !strings.Contains(info.Message, "小张") {
		t.Fatalf("失败应进入可见错误状态: %+v", info)
	}
}

// TestRPCLinkDesktopSessionSyncsAndMobileCanPrompt 复现双端经中继/局域网的
// 两个问题:桌面端新建会话移动端不自动出现;移动端在桌面发起的会话里发送
// 报「会话不存在」(网关子进程从没加载过桌面进程创建的会话)。
func TestRPCLinkDesktopSessionSyncsAndMobileCanPrompt(t *testing.T) {
	sup, b1 := newRPCLinkTest(t)
	sup.app.Bots = []*app.Bot{b1}
	now := time.Now()
	sup.app.Sessions = []*app.Session{
		{ID: 101, BotID: 1, Title: "明天天气", Updated: now, RPCSessionID: "sess-desktop-1"},
	}
	cfg := plugins.RPCLinkConfig{Mode: "lan", Listen: "127.0.0.1:0", Token: "sync-tok"}
	if _, err := sup.RPCLinkStart([]*app.Bot{b1}, cfg); err != nil {
		t.Fatalf("启动聚合出口: %v", err)
	}
	info := waitRPCLink(t, sup, func(v plugins.RPCLinkInfo) bool {
		return v.State == "running" && v.Address != ""
	})
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	nc, err := net.DialTimeout("tcp", info.Address, 2*time.Second)
	if err != nil {
		t.Fatalf("连接出口失败: %v", err)
	}
	conn := wire.NewConn(ctx, nc, nc)
	go func() { _ = conn.Serve() }()
	defer func() {
		_ = conn.Close()
		_ = nc.Close()
	}()
	events := make(chan control.Update, 8)
	conn.SetEventHandler(func(ev string, payload json.RawMessage) {
		if ev != wire.EventUpdate {
			return
		}
		var u control.Update
		if json.Unmarshal(payload, &u) == nil {
			events <- u
		}
	})
	var hello control.HelloReply
	rpcLinkRawCall(t, ctx, conn, control.MethodHello, control.HelloRequest{Token: "sync-tok"}, &hello)

	// 问题二:移动端在桌面发起的会话(1:101)里发送,必须成功而不是会话不存在。
	var result control.TurnResult
	rpcLinkRawCall(t, ctx, conn, control.MethodSessionPrompt, control.PromptRequest{
		SessionID: "1:101", Text: "温度走向",
	}, &result)
	if result.Text != "echo@小张: 温度走向" {
		t.Fatalf("移动端在桌面会话发送结果不符: %+v", result)
	}

	// 问题一:桌面端新建会话,已连接的移动端应收到 session/created 通知。
	created, err := sup.app.NewBotSession(1)
	if err != nil {
		t.Fatal(err)
	}
	wantKey := control.JoinClientSessionID(1, fmt.Sprintf("%d", created.ID))
	deadline := time.After(3 * time.Second)
	for {
		select {
		case u := <-events:
			if u.Kind != control.UpdateSessionCreated {
				continue
			}
			if u.SessionID != wantKey {
				t.Fatalf("session/created 聚合键不符: %q want %q", u.SessionID, wantKey)
			}
			var info control.SessionInfo
			if json.Unmarshal(u.Data, &info) != nil || info.ID != wantKey || info.BotID != 1 {
				t.Fatalf("session/created 载荷不符: %+v", info)
			}
			return
		case <-deadline:
			t.Fatal("桌面新建会话后移动端未收到 session/created 通知")
		}
	}
}
