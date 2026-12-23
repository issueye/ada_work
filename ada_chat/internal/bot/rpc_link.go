package bot

// rpc_link.go 在桌面上按需启动 `ada rpc -listen` 或 `ada rpc --relay` 子进程，
// 把移动端需要的 TCP/中继入口交给同一个 Supervisor 管理。插件可多选已有的
// 机器人：每个被选机器人各起一个独立 RPC agent，局域网依次分配端口，中继
// 用同一中继地址和派生房间号。它不是把桌面现有 stdio RPC 直接暴露到网络。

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

// rpcLinkJob 是一次被选机器人对应的一个子进程及其展示状态；所有字段都由
// rpcLinkState.mu 保护。
type rpcLinkJob struct {
	run       int
	botID     int
	botName   string
	workspace string

	state   string
	running bool
	pid     int

	address   string
	addresses []string
	relay     string
	room      string
	message   string
	startedAt time.Time

	cmd      *exec.Cmd
	done     chan struct{}
	stopping bool
}

// rpcLinkState 是 Supervisor 上 RPC 连接后端的可变状态。一次启动会为每个
// 已选机器人各放一个 job；未运行且没有错误 job 时才允许重新启动。
type rpcLinkState struct {
	mu      sync.Mutex
	loaded  bool
	loadErr string
	config  plugins.RPCLinkConfig
	jobs    []*rpcLinkJob
	message string

	run      int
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

func rpcLinkOverallState(jobs []*rpcLinkJob) string {
	if len(jobs) == 0 {
		return rpcLinkStateStopped
	}
	hasRunning, hasStarting, hasError := false, false, false
	for _, j := range jobs {
		switch j.state {
		case rpcLinkStateRunning:
			hasRunning = true
		case rpcLinkStateStarting:
			hasStarting = true
		case rpcLinkStateError:
			hasError = true
		}
	}
	if hasError {
		return rpcLinkStateError
	}
	if hasStarting {
		return rpcLinkStateStarting
	}
	if hasRunning {
		return rpcLinkStateRunning
	}
	return rpcLinkStateStopped
}

// infoLocked 把内部状态折成插件可见快照。调用方必须持有 l.mu。
func (l *rpcLinkState) infoLocked() plugins.RPCLinkInfo {
	info := plugins.RPCLinkInfo{
		Available: true, State: rpcLinkOverallState(l.jobs), Config: l.config,
		Message: l.message,
	}
	if len(l.jobs) == 0 && info.Message == "" {
		info.Message = l.loadErr
	}
	for _, j := range l.jobs {
		t := plugins.RPCLinkTargetInfo{
			BotID: j.botID, BotName: j.botName, Workspace: j.workspace,
			State: j.state, Running: j.running, Relay: j.relay, Room: j.room,
			Address: j.address, Addresses: append([]string(nil), j.addresses...),
			Message: j.message,
		}
		if j.running {
			t.PID = j.pid
			info.Running = true
		}
		info.Targets = append(info.Targets, t)
		if !j.startedAt.IsZero() && info.StartedAt == "" {
			info.StartedAt = j.startedAt.UTC().Format(time.RFC3339)
		}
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

// rpcLinkListenPlan 给多选的机器人依次分配端口：第一个用表单监听地址，
// 其余从同一 host 的基础端口 +1 开始；端口填 0 时每个子进程各自拿系统端口。
func rpcLinkListenPlan(listen string, count int) ([]string, error) {
	if count <= 1 {
		return []string{listen}, nil
	}
	host, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("监听地址非法: %q", listen)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil, fmt.Errorf("监听端口不合法: %q", portText)
	}
	out := make([]string, 0, count)
	if port == 0 {
		for i := 0; i < count; i++ {
			out = append(out, net.JoinHostPort(host, "0"))
		}
		return out, nil
	}
	if port+count-1 > 65535 {
		return nil, fmt.Errorf("从 %d 起的端口不够 %d 个机器人使用，请改用较小的起始端口", port, count)
	}
	for i := 0; i < count; i++ {
		out = append(out, net.JoinHostPort(host, strconv.Itoa(port+i)))
	}
	return out, nil
}

// rpcLinkRoomFor 给多选中继的机器人分配不冲突的房间号：第一个沿用表单
// 房间，其余追加 bot-id 后缀（超长时截短前缀，保证 1–64 个字符的约束）。
func rpcLinkRoomFor(base string, botID, index int) string {
	if index == 0 {
		return base
	}
	suffix := []rune("-" + strconv.Itoa(botID))
	prefix := []rune(base)
	if keep := hostrelay.MaxRoomRunes - len(suffix); len(prefix) > keep {
		if keep < 0 {
			keep = 0
		}
		prefix = prefix[:keep]
	}
	return string(prefix) + string(suffix)
}

// rpcLinkNetArgs 把目标转成 ada rpc 自己的网络参数。token 只放在命令行，
// 不写日志、不拼进错误文本。
func rpcLinkNetArgs(cfg plugins.RPCLinkConfig, listen, room string) []string {
	var out []string
	if cfg.Mode == plugins.RPCLinkModeRelay {
		out = []string{"-relay", cfg.Relay, "-room", room}
	} else {
		out = []string{"-listen", listen}
	}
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

// RPCLinkStart 实现 plugins.RPCLinkBackend。它会为每个已选机器人各启动一个
// `ada rpc` 子进程；任何单个 bot 的校验失败都直接返回错误，不让部分机器人
// 悄悄启动。每个子进程的 Start 失败则留在它自己的目标状态里，其它仍继续。
func (s *Supervisor) RPCLinkStart(inBots []*app.Bot, cfg plugins.RPCLinkConfig) (plugins.RPCLinkInfo, error) {
	l := &s.rpcLink
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureConfigLocked()
	if l.closed {
		return l.infoLocked(), errors.New("窗口正在关闭，不能开启 RPC 连接")
	}
	if l.stopping {
		return l.infoLocked(), errors.New("正在停止 RPC 连接，请稍后再试")
	}
	for _, j := range l.jobs {
		if j.running {
			return l.infoLocked(), errors.New("RPC 连接已经在运行，请先停止当前连接")
		}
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
		return l.infoLocked(), errors.New("至少选择一个已有的机器人")
	}
	norm, err := normalizeRPCLinkConfig(cfg)
	if err != nil {
		return l.infoLocked(), err
	}
	runtimePath, err := s.runtimePath()
	if err != nil {
		return l.infoLocked(), err
	}
	type rpcLinkPlan struct {
		bot    *app.Bot
		ws     string
		listen string
		room   string
	}
	plans := make([]rpcLinkPlan, 0, len(bots))
	for _, b := range bots {
		ws := strings.TrimSpace(s.app.EffectiveWorkspace(b))
		if ws == "" {
			return l.infoLocked(), fmt.Errorf("机器人「%s」没有可用工作区", b.Name)
		}
		if info, err := os.Stat(ws); err != nil || !info.IsDir() {
			return l.infoLocked(), configErrorf("机器人「%s」的工作目录不存在或不是文件夹: %s", b.Name, ws)
		}
		plans = append(plans, rpcLinkPlan{bot: b, ws: ws})
	}
	if norm.Mode == plugins.RPCLinkModeLAN {
		addrs, err := rpcLinkListenPlan(norm.Listen, len(plans))
		if err != nil {
			return l.infoLocked(), err
		}
		for i := range plans {
			plans[i].listen = addrs[i]
		}
	} else {
		for i := range plans {
			plans[i].room = rpcLinkRoomFor(norm.Room, plans[i].bot.ID, i)
		}
	}
	norm.BotIDs = make([]int, 0, len(plans))
	for _, p := range plans {
		norm.BotIDs = append(norm.BotIDs, p.bot.ID)
	}
	if err := saveRPCLinkConfig(norm); err != nil {
		return l.infoLocked(), err
	}

	l.config = norm
	l.loadErr = ""
	l.message = ""
	jobs := make([]*rpcLinkJob, 0, len(plans))
	for _, p := range plans {
		l.run++
		j := &rpcLinkJob{
			run: l.run, botID: p.bot.ID, botName: p.bot.Name, workspace: p.ws,
			state: rpcLinkStateStarting, message: "正在启动 RPC 连接…",
		}
		if norm.Mode == plugins.RPCLinkModeRelay {
			j.relay, j.room = norm.Relay, p.room
		} else {
			j.address = p.listen
		}
		args := append(s.rpcArgs(), rpcLinkNetArgs(norm, p.listen, p.room)...)
		cmd := exec.Command(runtimePath, args...)
		cmd.Dir = p.ws
		cmd.Env = s.baseEnv(p.bot)
		hideWindow(cmd)
		cmd.Stdout = &rpcLinkLineWriter{link: l, run: j.run, stream: "stdout"}
		cmd.Stderr = &rpcLinkLineWriter{link: l, run: j.run, stream: "stderr"}
		if err := cmd.Start(); err != nil {
			j.state = rpcLinkStateError
			j.message = "启动 RPC 连接失败: " + err.Error()
			jobs = append(jobs, j)
			continue
		}
		j.cmd = cmd
		j.done = make(chan struct{})
		j.running = true
		j.pid = cmd.Process.Pid
		j.startedAt = time.Now()
		jobs = append(jobs, j)
		go s.waitRPCLinkJob(j, cmd)
	}
	l.jobs = jobs
	return l.infoLocked(), nil
}

// waitRPCLinkJob 收尾一个子进程：回收 PID，并按是否用户停止区分 stopped/error。
func (s *Supervisor) waitRPCLinkJob(j *rpcLinkJob, cmd *exec.Cmd) {
	err := cmd.Wait()
	l := &s.rpcLink
	l.mu.Lock()
	j.running = false
	j.pid = 0
	j.cmd = nil
	j.address = ""
	j.addresses = nil
	if j.stopping {
		j.state = rpcLinkStateStopped
		j.message = "RPC 连接已停止"
	} else {
		j.state = rpcLinkStateError
		detail := j.message
		j.message = "RPC 连接进程已退出"
		if detail != "" && detail != "正在启动 RPC 连接…" {
			j.message += "：" + detail
		}
		if err != nil {
			j.message += " (" + err.Error() + ")"
		}
	}
	if j.done != nil {
		close(j.done)
		j.done = nil
	}
	l.mu.Unlock()
}

// RPCLinkStop 实现 plugins.RPCLinkBackend：停止本轮所有子进程并清空目标状态。
// 保留配置，用户可以改完参数立即重试。
func (s *Supervisor) RPCLinkStop() (plugins.RPCLinkInfo, error) {
	l := &s.rpcLink
	l.mu.Lock()
	l.ensureConfigLocked()
	if l.stopping {
		info := l.infoLocked()
		l.mu.Unlock()
		return info, errors.New("正在停止 RPC 连接，请稍后再试")
	}
	if len(l.jobs) == 0 {
		l.message = "RPC 连接已停止"
		info := l.infoLocked()
		l.mu.Unlock()
		return info, nil
	}
	l.stopping = true
	waits := make([]chan struct{}, 0, len(l.jobs))
	for _, j := range l.jobs {
		if !j.running {
			continue
		}
		j.stopping = true
		j.message = "正在停止 RPC 连接…"
		if j.done != nil {
			waits = append(waits, j.done)
		}
		if j.cmd != nil && j.cmd.Process != nil {
			_ = j.cmd.Process.Kill()
		}
	}
	l.mu.Unlock()

	for _, done := range waits {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			l.mu.Lock()
			l.stopping = false
			info := l.infoLocked()
			l.mu.Unlock()
			return info, errors.New("停止 RPC 连接超时")
		}
	}
	l.mu.Lock()
	l.jobs = nil
	l.stopping = false
	l.message = "RPC 连接已停止"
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

// rpcLinkLineWriter 逐行读取 ada rpc 的 stdout/stderr。每个流一个缓冲器，
// 防止两个流的分片互相拼接；observeRPCLinkLine 按 run 世代匹配 job，
// 旧进程延迟到达的输出不可能覆盖新进程的状态。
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

// observeRPCLinkLine 把某个 job 的输出转成状态机转换，并写进宿主日志方便排查。
func (l *rpcLinkState) observeRPCLinkLine(run int, stream, line string) {
	log.Printf("[rpc-link] %s", line)
	l.mu.Lock()
	defer l.mu.Unlock()
	var j *rpcLinkJob
	for _, x := range l.jobs {
		if x.run == run {
			j = x
			break
		}
	}
	if j == nil || j.stopping || !j.running {
		return
	}
	switch stream {
	case "stdout":
		if strings.HasPrefix(line, "RPC 服务: tcp://") {
			j.address = strings.TrimPrefix(line, "RPC 服务: tcp://")
			j.addresses = rpcLinkLANAddresses(j.address)
			j.state = rpcLinkStateRunning
			j.message = "RPC 服务已启动，等待移动端连接"
			return
		}
		if strings.HasPrefix(line, "中继连接:") {
			// stdout 与 stderr 由两条管道并发到达；若「已连接中继」先到，
			// 这里不能把状态倒回 starting。
			if j.state != rpcLinkStateRunning {
				j.state = rpcLinkStateStarting
				j.message = line
			}
			return
		}
	case "stderr":
		switch {
		case strings.Contains(line, "已连接中继"):
			j.state = rpcLinkStateRunning
			j.message = strings.TrimPrefix(line, "中继: ")
		case strings.Contains(line, "连接中继失败"):
			j.state = rpcLinkStateStarting
			j.message = strings.TrimPrefix(line, "中继: ")
		default:
			j.message = line
		}
	}
}
