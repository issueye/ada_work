package bot

// rpc_link.go 管理桌面端「RPC 连接」插件的一个聚合客户端出口：用户可多选
// 已有的机器人，它们各自在本机一个 stdio RPC agent 里运行，但对移动端只暴露
// 一条 TCP 监听或一个中继房间。客户端连接后经 client.bots.list 拿到机器人，
// 再按机器人 id 与会话 id 的聚合键读写—细节在同目录的 rpc_link_gateway.go。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

const (
	rpcLinkStateStopped  = "stopped"
	rpcLinkStateStarting = "starting"
	rpcLinkStateRunning  = "running"
	rpcLinkStateError    = "error"
)

// rpcLinkState 是 Supervisor 上的 RPC 连接后端状态。gateway 负责一个客户端
// 出口内的全部机器人子进程与网络服务；对插件只暴露单一地址/房间与成员列表。
type rpcLinkState struct {
	mu      sync.Mutex
	loaded  bool
	loadErr string
	config  plugins.RPCLinkConfig

	state    string
	running  bool
	stopping bool
	closed   bool

	gateway   *rpcLinkGateway
	members   []plugins.RPCLinkMemberInfo
	address   string
	addresses []string
	relay     string
	room      string
	message   string
	startedAt time.Time
}

var _ plugins.RPCLinkBackend = (*Supervisor)(nil)

// rpcLinkConfigPath 把配置放在偏好文件旁，与 state.json/config.json 同一个
// 用户配置目录；里面含连接令牌，写盘权限固定为 0600。
func rpcLinkConfigPath() (string, error) {
	cfg, err := app.ConfigFile()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(cfg), "rpc-link.json"), nil
}

// ensureConfigLocked 惰性读取上次成功的 RPC 连接配置；读不到或坏文件不阻塞
// 窗口，错误随状态返回供用户修正。调用方必须持有 l.mu。
func (l *rpcLinkState) ensureConfigLocked() {
	if l.loaded {
		return
	}
	l.loaded = true
	l.state = rpcLinkStateStopped
	l.config = plugins.DefaultRPCLinkConfig()
	path, err := rpcLinkConfigPath()
	if err != nil {
		l.loadErr = "读取 RPC 连接配置路径失败: " + err.Error()
		return
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		l.loadErr = "读取 RPC 连接配置失败: " + err.Error()
		return
	}
	var cfg plugins.RPCLinkConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		l.loadErr = "RPC 连接配置不是合法 JSON: " + err.Error()
		return
	}
	if cfg.Mode == "" {
		cfg.Mode = plugins.RPCLinkModeLAN
	}
	if cfg.Mode == plugins.RPCLinkModeLAN && strings.TrimSpace(cfg.Listen) == "" {
		cfg.Listen = plugins.DefaultRPCLinkConfig().Listen
	}
	l.config = cfg
}

func saveRPCLinkConfig(cfg plugins.RPCLinkConfig) error {
	path, err := rpcLinkConfigPath()
	if err != nil {
		return fmt.Errorf("确定 RPC 连接配置路径失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 RPC 连接配置失败: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("写入 RPC 连接配置失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("替换 RPC 连接配置失败: %w", err)
	}
	return nil
}

// infoLocked 把内部状态折成插件可见快照。调用方必须持有 l.mu。
func (l *rpcLinkState) infoLocked() plugins.RPCLinkInfo {
	info := plugins.RPCLinkInfo{
		Available: true, State: l.state, Running: l.running, Config: l.config,
		Message: l.message,
	}
	if len(l.members) > 0 {
		info.Members = append([]plugins.RPCLinkMemberInfo(nil), l.members...)
	}
	info.Address = l.address
	info.Addresses = append([]string(nil), l.addresses...)
	info.Relay = l.relay
	info.Room = l.room
	if !l.startedAt.IsZero() {
		info.StartedAt = l.startedAt.UTC().Format(time.RFC3339)
	}
	if info.State == "" {
		info.State = rpcLinkStateStopped
	}
	if l.message == "" && l.state == rpcLinkStateStopped {
		info.Message = l.loadErr
	}
	return info
}

// RPCLinkInfo 实现 plugins.RPCLinkBackend。
func (s *Supervisor) RPCLinkInfo() plugins.RPCLinkInfo {
	l := &s.rpcLink
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureConfigLocked()
	return l.infoLocked()
}

// normalizeRPCLinkConfig 在启动前给出比子进程 stderr 更好懂的中文校验。
// LAN 监听非回环地址必须有访问令牌(与 ada rpc 的约束一致)；中继房间严格
// 遵循 hostrelay.ValidRoom，地址归一成 host:port。
func normalizeRPCLinkConfig(cfg plugins.RPCLinkConfig) (plugins.RPCLinkConfig, error) {
	out := plugins.RPCLinkConfig{
		Mode: strings.TrimSpace(cfg.Mode), Listen: strings.TrimSpace(cfg.Listen),
		Relay: strings.TrimSpace(cfg.Relay), Room: strings.TrimSpace(cfg.Room),
		Token: strings.TrimSpace(cfg.Token),
	}
	if len(cfg.BotIDs) > 0 {
		out.BotIDs = append([]int(nil), cfg.BotIDs...)
	}
	if out.Mode == "" {
		out.Mode = plugins.RPCLinkModeLAN
	}
	switch out.Mode {
	case plugins.RPCLinkModeLAN:
		if out.Listen == "" {
			return plugins.RPCLinkConfig{}, errors.New("请填写监听地址，例如 0.0.0.0:17890")
		}
		if _, err := strconv.Atoi(out.Listen); err == nil {
			out.Listen = "0.0.0.0:" + out.Listen
		}
		host, port, err := net.SplitHostPort(out.Listen)
		if err != nil {
			return plugins.RPCLinkConfig{}, fmt.Errorf("监听地址应为 host:port（例如 0.0.0.0:17890），收到 %q", out.Listen)
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 0 || n > 65535 {
			return plugins.RPCLinkConfig{}, fmt.Errorf("监听端口不合法: %q", port)
		}
		if out.Token == "" && !rpcLinkLoopbackHost(host) {
			return plugins.RPCLinkConfig{}, fmt.Errorf("监听 %s 会暴露给局域网里的其它设备，必须设置访问令牌", out.Listen)
		}
	case plugins.RPCLinkModeRelay:
		if out.Relay == "" {
			return plugins.RPCLinkConfig{}, errors.New("请填写中继地址")
		}
		target, err := hostrelay.NormalizeAddr(out.Relay)
		if err != nil {
			return plugins.RPCLinkConfig{}, err
		}
		out.Relay = target
		if !hostrelay.ValidRoom(out.Room) {
			return plugins.RPCLinkConfig{}, errors.New("房间号需为 1–64 个字符，且不能包含换行")
		}
	default:
		return plugins.RPCLinkConfig{}, fmt.Errorf("未知的连接模式: %q", out.Mode)
	}
	return out, nil
}

func rpcLinkLoopbackHost(host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// rpcLinkLANAddresses 把实际监听地址折成手机可以填的地址。监听 0.0.0.0/::
// 时枚举本机非回环单播地址；具体 IP/localhost 原样保留 host:port。
func rpcLinkLANAddresses(bound string) []string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(bound))
	if err != nil {
		return nil
	}
	host = strings.Trim(host, "[]")
	var out []string
	if host == "" || host == "0.0.0.0" || host == "::" {
		seen := map[string]bool{}
		addrs, err := net.InterfaceAddrs()
		if err == nil {
			for _, a := range addrs {
				var ip net.IP
				switch v := a.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || !ip.IsGlobalUnicast() {
					continue
				}
				addr := net.JoinHostPort(ip.String(), port)
				if !seen[addr] {
					seen[addr] = true
					out = append(out, addr)
				}
			}
		}
		sort.Strings(out)
		return out
	}
	if strings.EqualFold(host, "localhost") {
		return []string{net.JoinHostPort("127.0.0.1", port)}
	}
	return []string{net.JoinHostPort(host, port)}
}

// runtimePath 统一了普通机器人和 RPC 连接进程的 Agent 路径选择。
func (s *Supervisor) runtimePath() (string, error) {
	runtimePath := strings.TrimSpace(s.app.Prefs.RuntimePath)
	if runtimePath == "" {
		runtimePath = strings.TrimSpace(os.Getenv("ADA_BOT_RUNTIME"))
	}
	if runtimePath == "" {
		return "", configErrorf("没有配置 Agent 路径，请在设置里选择 ada（或其他 RPC agent）")
	}
	if abs, err := filepath.Abs(runtimePath); err != nil {
		return "", configErrorf("Agent 路径非法: %v", err)
	} else {
		runtimePath = abs
	}
	if info, err := os.Stat(runtimePath); err != nil || info.IsDir() {
		return "", configErrorf("Agent 路径不存在或不是文件: %s", runtimePath)
	}
	return runtimePath, nil
}

// RPCLinkStart 实现 plugins.RPCLinkBackend：校验多选机器人，保存单一监听/房间
// 配置，创建聚合网关并异步初始化全部机器人子进程。对外仅有一个出口；各机器人
// 的会话/事件在网关内以聚合键路由。
func (s *Supervisor) RPCLinkStart(inBots []*app.Bot, cfg plugins.RPCLinkConfig) (plugins.RPCLinkInfo, error) {
	l := &s.rpcLink
	l.mu.Lock()
	l.ensureConfigLocked()
	if l.closed {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, errors.New("窗口正在关闭，不能开启 RPC 连接")
	}
	if l.stopping {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, errors.New("正在停止 RPC 连接，请稍后再试")
	}
	if l.gateway != nil {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, errors.New("RPC 连接已经在运行，请先停止当前连接")
	}
	seen := map[int]bool{}
	bots := make([]*app.Bot, 0, len(inBots))
	for _, b := range inBots {
		if b == nil || seen[b.ID] {
			continue
		}
		seen[b.ID] = true
		bots = append(bots, b)
	}
	sort.SliceStable(bots, func(i, j int) bool { return bots[i].ID < bots[j].ID })
	if len(bots) == 0 {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, errors.New("至少选择一个已有的机器人")
	}
	norm, err := normalizeRPCLinkConfig(cfg)
	if err != nil {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, err
	}
	runtimePath, err := s.runtimePath()
	if err != nil {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, err
	}
	args := append([]string(nil), s.rpcArgs()...)
	if len(args) == 0 {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, errors.New("需要 Agent preset 或 ADA_BOT_RUNTIME_ARGS")
	}
	specs := make([]rpcLinkBotSpec, 0, len(bots))
	members := make([]plugins.RPCLinkMemberInfo, 0, len(bots))
	for _, b := range bots {
		ws := strings.TrimSpace(s.app.EffectiveWorkspace(b))
		if ws == "" {
			info := l.infoLocked()
			l.mu.Unlock()
			return info, fmt.Errorf("机器人「%s」没有可用工作区", b.Name)
		}
		if info, err := os.Stat(ws); err != nil || !info.IsDir() {
			info := l.infoLocked()
			l.mu.Unlock()
			return info, configErrorf("机器人「%s」的工作目录不存在或不是文件夹: %s", b.Name, ws)
		}
		specs = append(specs, rpcLinkBotSpec{
			BotID: b.ID, BotName: b.Name, Description: b.Description, Model: b.Model,
			Workspace: ws, Cwd: ws, Env: s.baseEnv(b),
		})
		members = append(members, plugins.RPCLinkMemberInfo{
			BotID: b.ID, BotName: b.Name, Description: b.Description, Model: b.Model, Workspace: ws,
		})
	}
	norm.BotIDs = make([]int, 0, len(bots))
	for _, b := range bots {
		norm.BotIDs = append(norm.BotIDs, b.ID)
	}
	if err := saveRPCLinkConfig(norm); err != nil {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, err
	}
	l.config = norm
	l.loadErr = ""
	l.state = rpcLinkStateStarting
	l.running = true
	l.stopping = false
	l.members = members
	l.address = ""
	l.addresses = nil
	l.relay = ""
	l.room = ""
	if norm.Mode == plugins.RPCLinkModeRelay {
		l.relay = norm.Relay
		l.room = norm.Room
	}
	l.message = "正在启动客户端…"
	l.startedAt = time.Now()
	g := newRPCLinkGateway(s, l, norm, specs, runtimePath, args)
	l.gateway = g
	info := l.infoLocked()
	l.mu.Unlock()

	go g.run()
	return info, nil
}

// RPCLinkStop 实现 plugins.RPCLinkBackend：停掉聚合出口、全部机器人子进程和
// 当前客户端连接，保留配置供下次启动。
func (s *Supervisor) RPCLinkStop() (plugins.RPCLinkInfo, error) {
	l := &s.rpcLink
	l.mu.Lock()
	l.ensureConfigLocked()
	if l.stopping {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, nil
	}
	g := l.gateway
	if g == nil {
		l.state = rpcLinkStateStopped
		l.running = false
		l.message = "RPC 连接已停止"
		l.members = nil
		l.address = ""
		l.addresses = nil
		l.relay = ""
		l.room = ""
		info := l.infoLocked()
		l.mu.Unlock()
		return info, nil
	}
	l.stopping = true
	l.message = "正在停止 RPC 连接…"
	l.mu.Unlock()

	g.shutdown()
	select {
	case <-g.done:
	case <-time.After(5 * time.Second):
		l.mu.Lock()
		l.stopping = false
		info := l.infoLocked()
		l.mu.Unlock()
		return info, errors.New("停止 RPC 连接超时")
	}
	l.mu.Lock()
	if l.gateway == g {
		l.gateway = nil
		l.state = rpcLinkStateStopped
		l.running = false
		l.stopping = false
		l.members = nil
		l.address = ""
		l.addresses = nil
		l.relay = ""
		l.room = ""
		l.message = "RPC 连接已停止"
	}
	info := l.infoLocked()
	l.mu.Unlock()
	return info, nil
}

// RPCLinkClose 在宿主退出时回收全部子进程；关闭后不允许再 Start。
func (s *Supervisor) RPCLinkClose() {
	l := &s.rpcLink
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	_, _ = s.RPCLinkStop()
}
