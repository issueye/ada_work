package ui_test

// 「RPC 连接」整页由内置 UI 插件 rpc-link 绘制；这里走真实的插件装载与
// host.rpclink.* 桥，只把启动子进程的后端替换成记录调用的替身，验证多选
// 已有机器人、LAN 与中继两种模式的表单、状态与停止流程。

import (
	"strconv"
	"sync"
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

type rpcLinkStartCall struct {
	BotIDs []int
	Config plugins.RPCLinkConfig
}

type rpcLinkFakeBackend struct {
	mu        sync.Mutex
	info      plugins.RPCLinkInfo
	starts    []rpcLinkStartCall
	stopCalls int
}

func (f *rpcLinkFakeBackend) snapshot() plugins.RPCLinkInfo {
	out := f.info
	out.Targets = make([]plugins.RPCLinkTargetInfo, len(f.info.Targets))
	for i, t := range f.info.Targets {
		out.Targets[i] = t
		out.Targets[i].Addresses = append([]string(nil), t.Addresses...)
	}
	return out
}

func (f *rpcLinkFakeBackend) RPCLinkInfo() plugins.RPCLinkInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshot()
}

func (f *rpcLinkFakeBackend) RPCLinkStart(bots []*app.Bot, cfg plugins.RPCLinkConfig) (plugins.RPCLinkInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]int, 0, len(bots))
	for _, b := range bots {
		ids = append(ids, b.ID)
	}
	f.starts = append(f.starts, rpcLinkStartCall{BotIDs: ids, Config: cfg})
	f.info.Config = cfg
	f.info.Config.BotIDs = append([]int(nil), ids...)
	f.info.Running = true
	f.info.State = "running"
	f.info.Message = ""
	f.info.Targets = nil
	for i, b := range bots {
		t := plugins.RPCLinkTargetInfo{
			BotID: b.ID, BotName: b.Name, Workspace: b.Workspace,
			State: "running", Running: true, PID: 4242 + i,
		}
		port := 17890 + i
		if cfg.Mode == plugins.RPCLinkModeRelay {
			room := cfg.Room
			if i > 0 {
				room += "-" + strconv.Itoa(b.ID)
			}
			t.Relay = cfg.Relay
			t.Room = room
			t.Message = "已连接中继，房间 " + room + " 上线"
		} else {
			t.Address = "192.168.1.20:" + strconv.Itoa(port)
			t.Addresses = []string{"192.168.1.20:" + strconv.Itoa(port)}
			t.Message = "RPC 服务已启动，等待移动端连接"
		}
		f.info.Targets = append(f.info.Targets, t)
	}
	return f.snapshot(), nil
}

func (f *rpcLinkFakeBackend) RPCLinkStop() (plugins.RPCLinkInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalls++
	f.info.Running = false
	f.info.State = "stopped"
	f.info.Targets = nil
	f.info.Message = "RPC 连接已停止"
	return f.snapshot(), nil
}

func (f *rpcLinkFakeBackend) RPCLinkClose() {}

func (f *rpcLinkFakeBackend) lastStart() rpcLinkStartCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.starts) == 0 {
		return rpcLinkStartCall{}
	}
	return f.starts[len(f.starts)-1]
}

func TestRPCLinkPageMultiSelectStartsLANAndRelay(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{
		{ID: 1, Name: "小张", Workspace: t.TempDir()},
		{ID: 2, Name: "小李", Workspace: t.TempDir()},
		{ID: 3, Name: "小王", Workspace: t.TempDir()},
	}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	fake := &rpcLinkFakeBackend{info: plugins.RPCLinkInfo{
		Available: true, State: "stopped", Config: plugins.DefaultRPCLinkConfig(),
	}}
	h.SetRPCLinkBackend(fake)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 1000)
	tt.Frame()
	if !h.OpenPage("rpc-link") {
		t.Fatal("RPC 连接插件不能占用 page.main")
	}
	waitText(t, tt, "供移动端连接桌面端的 RPC agent")
	waitText(t, tt, "已有机器人")
	waitUntil(t, tt, "已选 1 / 3")
	waitText(t, tt, "小张")
	waitText(t, tt, "小李")
	waitText(t, tt, "小王")
	waitText(t, tt, "开启 RPC 连接")

	// 勾选第二个机器人：默认只有当前会话的小张，允许再勾选已有机器人。
	box, ok := tt.AccessByRole(mui.RoleCheckBox, "小李")
	if !ok {
		t.Fatalf("找不到小李的勾选框: %+v", tt.AccessAll())
	}
	tt.ClickAt(box.Bounds.X+box.Bounds.W/2, box.Bounds.Y+box.Bounds.H/2)
	waitUntil(t, tt, "已选 2 / 3")

	if got := waitMCPHeaderField(t, tt, "监听地址，如 0.0.0.0:17890").Value; got != "0.0.0.0:17890" {
		t.Fatalf("监听地址默认值不符: %q", got)
	}
	shot(t, tt, "rpc-link-settings.png")
	fillMCPHeaderField(t, tt, "访问令牌（手机连接时填同一个）", "tok-lan")
	clickRoleButton(t, tt, "开启 RPC 连接")
	waitUntil(t, tt, "192.168.1.20:17890")
	waitUntil(t, tt, "192.168.1.20:17891")
	waitUntil(t, tt, "运行中")
	if call := fake.lastStart(); len(call.BotIDs) != 2 || call.BotIDs[0] != 1 || call.BotIDs[1] != 2 ||
		call.Config.Mode != "lan" || call.Config.Listen != "0.0.0.0:17890" || call.Config.Token != "tok-lan" {
		t.Fatalf("LAN 多选启动参数不符: %+v", call)
	}
	shot(t, tt, "rpc-link-lan-running.png")

	clickRoleButton(t, tt, "停止全部连接")
	waitUntil(t, tt, "RPC 连接已停止")
	if _, ok := tt.Find("停止全部连接"); ok {
		t.Fatal("停止后不应继续显示停止全部连接")
	}
	waitUntil(t, tt, "已选 2 / 3")
	if err := tt.Click("中继连接"); err != nil {
		t.Fatalf("切中继连接模式失败: %v", err)
	}
	tt.Frame()
	waitMCPHeaderField(t, tt, "中继地址，如 relay.example.com:17900")
	fillMCPHeaderField(t, tt, "中继地址，如 relay.example.com:17900", "relay.example.com:17900")
	fillMCPHeaderField(t, tt, "房间号，如 office-desktop", "办公室")
	clickRoleButton(t, tt, "开启 RPC 连接")
	waitUntil(t, tt, "中继：relay.example.com:17900")
	waitUntil(t, tt, "房间号：办公室")
	waitUntil(t, tt, "房间号：办公室-2")
	if call := fake.lastStart(); len(call.BotIDs) != 2 || call.BotIDs[0] != 1 || call.BotIDs[1] != 2 ||
		call.Config.Mode != "relay" || call.Config.Relay != "relay.example.com:17900" ||
		call.Config.Room != "办公室" || call.Config.Token != "tok-lan" {
		t.Fatalf("中继多选启动参数不符: %+v", call)
	}
	shot(t, tt, "rpc-link-relay-running.png")
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("返回对话失败: %v", err)
	}
	waitNoText(t, tt, "已有机器人")
	if h.PageOwner() != "" {
		t.Fatalf("返回后 page.main 应空闲,实际 %q", h.PageOwner())
	}
}
