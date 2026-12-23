package bot

// rpc_link.go 在桌面上按需启动一个 `ada rpc -listen` 或 `ada rpc --relay`
// 子进程，把移动端需要的 TCP/中继入口交给同一个 Supervisor 管理。
// 它不是把桌面的 stdio RPC 连接改造成网络入口:桌面机器人的会话仍走原来的
// stdin/stdout，移动端连接的是一个使用相同机器人配置的独立 RPC agent。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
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

// rpcLinkState 是 Supervisor 上 RPC 连接后端的可变状态。一次只允许一个服务。
type rpcLinkState struct {
	mu      sync.Mutex
	loaded  bool
	loadErr string
	config  plugins.RPCLinkConfig
	state   string
	running bool
	pid     int

	targetBotID     int
	targetBotName   string
	targetWorkspace string

	address   string
	addresses []string
	message   string
	startedAt time.Time

	run      int
	cmd      *exec.Cmd
	done     chan struct{}
	stopping bool
	closed   bool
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
	if l.state == "" {
		l.state = rpcLinkStateStopped
	}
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
	state := l.state
	if state == "" {
		state = rpcLinkStateStopped
	}
	info := plugins.RPCLinkInfo{
		Available: true, State: state, Running: l.running, PID: l.pid,
		Config:      l.config,
		TargetBotID: l.targetBotID, TargetBotName: l.targetBotName, TargetWorkspace: l.targetWorkspace,
		Address: l.address, Addresses: append([]string(nil), l.addresses...),
		Message: l.message, StartedAt: "",
	}
	if info.Message == "" {
		info.Message = l.loadErr
	}
	if !l.startedAt.IsZero() {
		info.StartedAt = l.startedAt.UTC().Format(time.RFC3339)
	}
	if !l.running {
		// 进程退出后 PID 已回收；残留的 pid 会误导读进程表的人。
		info.PID = 0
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

// rpcLinkNetArgs 把模式转成 ada rpc 自己的网络参数。token 只放在命令行，
// 不写日志、不拼进错误文本。
func rpcLinkNetArgs(cfg plugins.RPCLinkConfig) []string {
	if cfg.Mode == plugins.RPCLinkModeRelay {
		out := []string{"-relay", cfg.Relay, "-room", cfg.Room}
		if cfg.Token != "" {
			out = append(out, "-token", cfg.Token)
		}
		return out
	}
	out := []string{"-listen", cfg.Listen}
	if cfg.Token != "" {
		out = append(out, "-token", cfg.Token)
	}
	return out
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

// RPCLinkStart 实现 plugins.RPCLinkBackend。它只拉起子进程；就绪状态由
// stdout/stderr 的读取协程异步更新，Host 的调用不会等 preset 装配完成。
func (s *Supervisor) RPCLinkStart(b *app.Bot, cfg plugins.RPCLinkConfig) (plugins.RPCLinkInfo, error) {
	l := &s.rpcLink
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureConfigLocked()
	if l.closed {
		return l.infoLocked(), errors.New("窗口正在关闭，不能开启 RPC 连接")
	}
	if l.running || l.cmd != nil {
		return l.infoLocked(), errors.New("RPC 连接已经在运行，请先停止当前连接")
	}
	if b == nil {
		return l.infoLocked(), errors.New("当前没有可用的机器人")
	}
	norm, err := normalizeRPCLinkConfig(cfg)
	if err != nil {
		return l.infoLocked(), err
	}
	runtimePath, err := s.runtimePath()
	if err != nil {
		return l.infoLocked(), err
	}
	ws := strings.TrimSpace(s.app.EffectiveWorkspace(b))
	if ws == "" {
		return l.infoLocked(), errors.New("当前机器人没有可用工作区")
	}
	info, err := os.Stat(ws)
	if err != nil || !info.IsDir() {
		return l.infoLocked(), configErrorf("工作目录不存在或不是文件夹: %s", ws)
	}
	if err := saveRPCLinkConfig(norm); err != nil {
		return l.infoLocked(), err
	}

	args := append(s.rpcArgs(), rpcLinkNetArgs(norm)...)
	cmd := exec.Command(runtimePath, args...)
	cmd.Dir = ws
	cmd.Env = s.baseEnv(b)
	hideWindow(cmd)
	l.run++
	run := l.run
	cmd.Stdout = &rpcLinkLineWriter{link: l, run: run, stream: "stdout"}
	cmd.Stderr = &rpcLinkLineWriter{link: l, run: run, stream: "stderr"}
	if err := cmd.Start(); err != nil {
		l.state = rpcLinkStateError
		l.message = "启动 RPC 连接失败: " + err.Error()
		return l.infoLocked(), fmt.Errorf("启动 RPC 连接失败: %w", err)
	}

	l.config = norm
	l.loadErr = ""
	l.cmd = cmd
	l.done = make(chan struct{})
	l.stopping = false
	l.running = true
	l.pid = cmd.Process.Pid
	l.state = rpcLinkStateStarting
	l.address = ""
	l.addresses = nil
	l.message = "正在启动 RPC 连接…"
	l.startedAt = time.Now()
	l.targetBotID = b.ID
	l.targetBotName = b.Name
	l.targetWorkspace = ws
	go s.waitRPCLink(run, cmd)
	return l.infoLocked(), nil
}

// waitRPCLink 收尾一次子进程：回收 PID，并按是否用户停止区分 stopped/error。
func (s *Supervisor) waitRPCLink(run int, cmd *exec.Cmd) {
	err := cmd.Wait()
	l := &s.rpcLink
	l.mu.Lock()
	if run != l.run {
		l.mu.Unlock()
		return
	}
	stopped := l.stopping
	l.cmd = nil
	l.running = false
	l.pid = 0
	l.address = ""
	l.addresses = nil
	if stopped {
		l.state = rpcLinkStateStopped
		l.message = "RPC 连接已停止"
	} else {
		l.state = rpcLinkStateError
		detail := l.message
		l.message = "RPC 连接进程已退出"
		if detail != "" && detail != "正在启动 RPC 连接…" {
			l.message += "：" + detail
		}
		if err != nil {
			l.message += " (" + err.Error() + ")"
		}
	}
	if l.done != nil {
		close(l.done)
		l.done = nil
	}
	l.stopping = false
	l.mu.Unlock()
}

// RPCLinkStop 实现 plugins.RPCLinkBackend。向子进程发 Kill 后等它的 Wait
// 完成；保留配置和上次目标信息，用户可以改完参数立即重试。
func (s *Supervisor) RPCLinkStop() (plugins.RPCLinkInfo, error) {
	l := &s.rpcLink
	l.mu.Lock()
	l.ensureConfigLocked()
	if l.cmd == nil {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, nil
	}
	cmd, done := l.cmd, l.done
	if !l.stopping {
		l.stopping = true
		l.message = "正在停止 RPC 连接…"
	}
	l.mu.Unlock()

	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return s.RPCLinkInfo(), errors.New("停止 RPC 连接超时")
		}
	}
	l.mu.Lock()
	info := l.infoLocked()
	l.mu.Unlock()
	return info, nil
}

// RPCLinkClose 在宿主退出时回收子进程；关闭后不允许再 Start。
func (s *Supervisor) RPCLinkClose() {
	l := &s.rpcLink
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	_, _ = s.RPCLinkStop()
}

// rpcLinkLineWriter 逐行读取 ada rpc 的 stdout/stderr。单独一个缓冲器挂在
// 每个流上，防止两个流的分片互相拼接；handleRPCLinkLine 会检查 run 世代，
// 旧进程延迟到达的输出不能覆盖新进程的状态。
type rpcLinkLineWriter struct {
	link   *rpcLinkState
	run    int
	stream string

	mu  sync.Mutex
	buf []byte
}

func (w *rpcLinkLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
		if line != "" {
			w.link.observeRPCLinkLine(w.run, w.stream, line)
		}
	}
	if len(w.buf) > 1<<20 {
		w.buf = w.buf[len(w.buf)-(1<<20):]
	}
	w.mu.Unlock()
	return len(p), nil
}

// observeRPCLinkLine 把子进程输出转成状态机转换，并写进宿主日志方便排查。
func (l *rpcLinkState) observeRPCLinkLine(run int, stream, line string) {
	log.Printf("[rpc-link] %s", line)
	l.mu.Lock()
	defer l.mu.Unlock()
	if run != l.run || l.stopping || !l.running {
		return
	}
	switch stream {
	case "stdout":
		if strings.HasPrefix(line, "RPC 服务: tcp://") {
			l.address = strings.TrimPrefix(line, "RPC 服务: tcp://")
			l.addresses = rpcLinkLANAddresses(l.address)
			l.state = rpcLinkStateRunning
			l.message = "RPC 服务已启动，等待移动端连接"
			return
		}
		if strings.HasPrefix(line, "中继连接:") {
			// stdout 与 stderr 由两条管道并发到达；若「已连接中继」先到，
			// 这里不能把状态倒回 starting。
			if l.state != rpcLinkStateRunning {
				l.state = rpcLinkStateStarting
				l.message = line
			}
			return
		}
	case "stderr":
		switch {
		case strings.Contains(line, "已连接中继"):
			l.state = rpcLinkStateRunning
			l.message = strings.TrimPrefix(line, "中继: ")
		case strings.Contains(line, "连接中继失败"):
			l.state = rpcLinkStateStarting
			l.message = strings.TrimPrefix(line, "中继: ")
		default:
			l.message = line
		}
	}
}
