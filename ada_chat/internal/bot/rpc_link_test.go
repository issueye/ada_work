package bot

// RPC 连接后端测试用当前测试二进制充当假的 ada rpc：它按真实 CLI 的
// 输出行（RPC 服务 / 中继连接 / 已连接中继）回报状态，并记录收到的参数。
// 这样无需依赖发布版 ada.exe 也能覆盖 launcher、参数与环境变量。

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

type rpcLinkHelperRecord struct {
	Args   []string `json:"args"`
	APIKey string   `json:"apiKey"`
	Cwd    string   `json:"cwd"`
}

func TestRPCLinkHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_RPC_LINK_HELPER") != "1" {
		return
	}
	args := os.Args[1:]
	cwd, _ := os.Getwd()
	raw, _ := json.Marshal(rpcLinkHelperRecord{Args: args, APIKey: os.Getenv("ADA_LLM_API_KEY"), Cwd: cwd})
	_ = os.WriteFile(os.Getenv("RPC_LINK_HELPER_OUT"), raw, 0o600)
	if os.Getenv("RPC_LINK_HELPER_FAIL") == "1" {
		_, _ = os.Stderr.WriteString("加载失败: 测试子进程故意失败\n")
		os.Exit(3)
	}
	if i := slices.Index(args, "-relay"); i >= 0 && i+1 < len(args) {
		room := ""
		if j := slices.Index(args, "-room"); j >= 0 && j+1 < len(args) {
			room = args[j+1]
		}
		_, _ = os.Stdout.WriteString("中继连接: " + args[i+1] + "（房间 " + room + "）\n")
		_, _ = os.Stderr.WriteString("中继: 已连接中继，房间 " + room + " 上线\n")
		time.Sleep(time.Hour)
		return
	}
	if i := slices.Index(args, "-listen"); i >= 0 && i+1 < len(args) {
		_, _ = os.Stdout.WriteString("RPC 服务: tcp://" + args[i+1] + "\n")
	}
	time.Sleep(time.Hour)
}

func newRPCLinkTest(t *testing.T) (*Supervisor, *app.Bot, string) {
	t.Helper()
	restoreConfig := app.SetConfigPath(filepath.Join(t.TempDir(), "config.json"))
	t.Cleanup(restoreConfig)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "rpc-link-call.json")
	t.Setenv("GO_WANT_RPC_LINK_HELPER", "1")
	t.Setenv("RPC_LINK_HELPER_OUT", out)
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
	b := &app.Bot{ID: 1, Name: "小张", Workspace: t.TempDir()}
	return sup, b, out
}

func waitRPCLink(t *testing.T, sup *Supervisor, match func(plugins.RPCLinkInfo) bool) plugins.RPCLinkInfo {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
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

func waitRPCLinkCall(t *testing.T, path string) rpcLinkHelperRecord {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil {
			var rec rpcLinkHelperRecord
			if json.Unmarshal(raw, &rec) == nil && len(rec.Args) > 0 {
				return rec
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 RPC 连接子进程参数文件超时: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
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
	got, err = normalizeRPCLinkConfig(plugins.RPCLinkConfig{Mode: "lan", Listen: "17890", Token: " tok "})
	if err != nil {
		t.Fatalf("裸端口应归一为对外监听: %v", err)
	}
	if got.Listen != "0.0.0.0:17890" || got.Token != "tok" {
		t.Fatalf("裸端口/令牌归一不符: %+v", got)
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

func TestRPCLinkLANLifecycle(t *testing.T) {
	sup, b, callPath := newRPCLinkTest(t)
	cfgPath, err := rpcLinkConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfgPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("首次启动前不应存在 rpc-link.json: %v", err)
	}
	info, err := sup.RPCLinkStart(b, plugins.RPCLinkConfig{Mode: "lan", Listen: "127.0.0.1:17890", Token: "tok-123"})
	if err != nil {
		t.Fatalf("启动 RPC 连接: %v", err)
	}
	if !info.Running || info.TargetBotName != "小张" || info.TargetWorkspace != b.Workspace {
		t.Fatalf("启动快照应指向目标机器人: %+v", info)
	}
	info = waitRPCLink(t, sup, func(v plugins.RPCLinkInfo) bool {
		return v.State == "running" && v.Address == "127.0.0.1:17890"
	})
	if info.PID <= 0 || len(info.Addresses) == 0 || info.Addresses[0] != "127.0.0.1:17890" {
		t.Fatalf("LAN 就绪状态不符: %+v", info)
	}
	rec := waitRPCLinkCall(t, callPath)
	for _, want := range []string{"-listen", "127.0.0.1:17890", "-token", "tok-123"} {
		if !slices.Contains(rec.Args, want) {
			t.Fatalf("子进程参数缺少 %q: %v", want, rec.Args)
		}
	}
	if rec.APIKey != "sk-rpc-link-test" || rec.Cwd != b.Workspace {
		t.Fatalf("子进程环境/工作目录不符: %+v", rec)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved plugins.RPCLinkConfig
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Mode != "lan" || saved.Listen != "127.0.0.1:17890" || saved.Token != "tok-123" {
		t.Fatalf("rpc-link.json 未保存 LAN 配置: %v %s", err, raw)
	}
	stopped, err := sup.RPCLinkStop()
	if err != nil {
		t.Fatalf("停止 RPC 连接: %v", err)
	}
	if stopped.Running || stopped.State != "stopped" || stopped.PID != 0 {
		t.Fatalf("停止后状态不符: %+v", stopped)
	}
}

func TestRPCLinkRelayLifecycle(t *testing.T) {
	sup, b, callPath := newRPCLinkTest(t)
	_, err := sup.RPCLinkStart(b, plugins.RPCLinkConfig{Mode: "relay", Relay: "relay.example", Room: "办公室-1", Token: "rtok"})
	if err != nil {
		t.Fatalf("连接中继: %v", err)
	}
	info := waitRPCLink(t, sup, func(v plugins.RPCLinkInfo) bool { return v.State == "running" })
	if !strings.Contains(info.Message, "已连接中继") || info.Config.Relay != "relay.example:17900" {
		t.Fatalf("中继就绪状态不符: %+v", info)
	}
	rec := waitRPCLinkCall(t, callPath)
	for _, want := range []string{"-relay", "relay.example:17900", "-room", "办公室-1", "-token", "rtok"} {
		if !slices.Contains(rec.Args, want) {
			t.Fatalf("中继子进程参数缺少 %q: %v", want, rec.Args)
		}
	}
	stopped, err := sup.RPCLinkStop()
	if err != nil || stopped.Running || stopped.State != "stopped" {
		t.Fatalf("停止中继连接后状态不符: info=%+v err=%v", stopped, err)
	}
}

func TestRPCLinkProcessFailureIsVisible(t *testing.T) {
	sup, b, _ := newRPCLinkTest(t)
	t.Setenv("RPC_LINK_HELPER_FAIL", "1")
	if _, err := sup.RPCLinkStart(b, plugins.RPCLinkConfig{Mode: "lan", Listen: "127.0.0.1:17891"}); err != nil {
		t.Fatalf("子进程应能启动并随后退出: %v", err)
	}
	info := waitRPCLink(t, sup, func(v plugins.RPCLinkInfo) bool { return v.State == "error" })
	if info.Running || !strings.Contains(info.Message, "加载失败") {
		t.Fatalf("退出原因应进入状态: %+v", info)
	}
}
