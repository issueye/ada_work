package bot

// rpc_link_gateway.go 是聚合客户端出口的实现。一个出口 / 一个房间背后可以
// 有多个机器人：网关为每个机器人启动一条 stdio RPC agent（没有端口），在
// 唯一对外连接上增加 client.bots.list，并把机器人 id 编进会话 id 来路由。

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"

	"ada_chat/internal/plugins"
	"ada_chat/internal/rpcclient"
)

const rpcLinkAskMethod = "ask.request"

func rpcLinkInvalid(msg string) error {
	return seamerr.New(seamerr.ErrInvalid, "rpc-link", msg, false)
}

// rpcLinkBotSpec 是从桌面当前状态在 UI 线程抄下来的机器人启动规格。网关
// 线程只使用这份拷贝，不再跨线程读 App。
type rpcLinkBotSpec struct {
	BotID       int
	BotName     string
	Description string
	Model       string
	Workspace   string
	Cwd         string
	Env         []string
}

type rpcLinkGatewayBot struct {
	spec   rpcLinkBotSpec
	cli    *rpcclient.Client
	cmd    *exec.Cmd
	exited chan struct{}
}

// rpcLinkGateway 一次运行的一个聚合客户端出口。
type rpcLinkGateway struct {
	s           *Supervisor
	l           *rpcLinkState
	cfg         plugins.RPCLinkConfig
	specs       []rpcLinkBotSpec
	runtimePath string
	args        []string
	ctx         context.Context
	cancel      context.CancelFunc

	mu        sync.Mutex
	bots      []*rpcLinkGatewayBot
	listener  net.Listener
	conn      *wire.Conn
	connClose io.Closer
	caps      control.ServerCaps

	failureMu sync.Mutex
	failure   error

	wg           sync.WaitGroup
	shutdownOnce sync.Once
	done         chan struct{}
}

func newRPCLinkGateway(s *Supervisor, l *rpcLinkState, cfg plugins.RPCLinkConfig, specs []rpcLinkBotSpec, runtimePath string, args []string) *rpcLinkGateway {
	ctx, cancel := context.WithCancel(context.Background())
	return &rpcLinkGateway{
		s: s, l: l, cfg: cfg, specs: specs, runtimePath: runtimePath, args: args,
		ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
}

func (g *rpcLinkGateway) run() {
	// runInner 阻塞到出口停止；无论从哪个路径退出都先回收资源，再发布最终状态。
	// done 在 finish 完成后才关闭，Stop 因此总能看到已写入的 stopped/error。
	err := g.runInner()
	g.shutdown()
	g.wg.Wait()
	if err == nil {
		if f := g.firstFailure(); f != nil {
			err = f
		}
	}
	g.finish(err)
	close(g.done)
}

func (g *rpcLinkGateway) firstFailure() error {
	g.failureMu.Lock()
	defer g.failureMu.Unlock()
	return g.failure
}

func (g *rpcLinkGateway) setFailure(err error) {
	if err == nil {
		return
	}
	g.failureMu.Lock()
	if g.failure == nil {
		g.failure = err
	}
	g.failureMu.Unlock()
}

// shutdown 可被 Stop、run 结尾以及子进程意外退出同时调用；sync.Once 确保
// 只关闭一次。关闭网络读端比只关逻辑连接更可靠：阻塞在 read 的连接要靠它唤醒。
func (g *rpcLinkGateway) shutdown() {
	g.shutdownOnce.Do(func() {
		g.cancel()
		g.mu.Lock()
		ln := g.listener
		g.listener = nil
		conn := g.conn
		closer := g.connClose
		g.conn = nil
		g.connClose = nil
		bots := append([]*rpcLinkGatewayBot(nil), g.bots...)
		g.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
		if closer != nil {
			_ = closer.Close()
		}
		if conn != nil {
			_ = conn.Close()
		}
		for _, b := range bots {
			if b.cli != nil {
				_ = b.cli.Close()
			}
			if b.cmd != nil && b.cmd.Process != nil {
				_ = b.cmd.Process.Kill()
			}
		}
	})
}

// finish 把结束原因写回插件状态。用户主动 Stop（stopping=true）统一显示 stopped；
// 自动初始化失败/子进程退出则显示 error 及中文原因，之后可直接重新 Start。
func (g *rpcLinkGateway) finish(err error) {
	l := g.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.gateway != g {
		return
	}
	wasStopping := l.stopping
	l.gateway = nil
	l.running = false
	l.stopping = false
	l.members = nil
	l.address = ""
	l.addresses = nil
	l.relay = ""
	l.room = ""
	if err != nil && !wasStopping {
		l.state = rpcLinkStateError
		l.message = err.Error()
		return
	}
	l.state = rpcLinkStateStopped
	l.message = "RPC 连接已停止"
}

func (g *rpcLinkGateway) runInner() error {
	if err := g.startBots(); err != nil {
		return err
	}
	if err := g.initBots(); err != nil {
		return err
	}
	if g.cfg.Mode == plugins.RPCLinkModeRelay {
		return g.runRelay()
	}
	return g.runLAN()
}

// startBots 为每个所选机器人启动一条 stdio RPC 进程（不是监听／中继！）。
// 端口只有一个：由 runLAN 或 hostrelay.RunAgent 绑定。
func (g *rpcLinkGateway) startBots() error {
	for _, spec := range g.specs {
		cmd := exec.CommandContext(g.ctx, g.runtimePath, g.args...)
		cmd.Dir = spec.Cwd
		cmd.Env = append([]string(nil), spec.Env...)
		hideWindow(cmd)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return fmt.Errorf("机器人「%s」的 stdin 不可用: %w", spec.BotName, err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return fmt.Errorf("机器人「%s」的 stdout 不可用: %w", spec.BotName, err)
		}
		cmd.Stderr = &rpcLinkGatewayLogWriter{prefix: "[rpc-link:" + spec.BotName + "] "}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("启动机器人「%s」失败: %w", spec.BotName, err)
		}
		cli := rpcclient.New(stdout, stdin)
		gb := &rpcLinkGatewayBot{spec: spec, cli: cli, cmd: cmd, exited: make(chan struct{})}
		g.mu.Lock()
		g.bots = append(g.bots, gb)
		g.mu.Unlock()

		botID := spec.BotID
		cli.OnUpdate(func(u control.Update) { g.forwardUpdate(botID, u) })
		cli.Handle(control.MethodSessionPermission, func(ctx context.Context, params json.RawMessage) (any, error) {
			return g.forwardReverse(ctx, botID, control.MethodSessionPermission, params)
		})
		cli.Handle(rpcLinkAskMethod, func(ctx context.Context, params json.RawMessage) (any, error) {
			return g.forwardReverse(ctx, botID, rpcLinkAskMethod, params)
		})
		go func() {
			werr := cmd.Wait()
			close(gb.exited)
			if g.ctx.Err() != nil {
				return
			}
			msg := fmt.Sprintf("机器人「%s」的 RPC 进程已退出", spec.BotName)
			if werr != nil {
				msg += ": " + werr.Error()
			}
			g.setFailure(fmt.Errorf("%s", msg))
			g.shutdown()
		}()
	}
	return nil
}

// initBots 并行完成每个子进程的 hello。子进程不含任何对外监听，只有网关
// 在全部机器人就绪后开出唯一出口。
func (g *rpcLinkGateway) initBots() error {
	g.mu.Lock()
	bots := append([]*rpcLinkGatewayBot(nil), g.bots...)
	g.mu.Unlock()
	ctx, cancel := context.WithTimeout(g.ctx, 20*time.Second)
	defer cancel()

	caps := make([]*rpcclient.Capabilities, len(bots))
	errs := make([]error, len(bots))
	var wg sync.WaitGroup
	for i, b := range bots {
		wg.Add(1)
		go func(i int, b *rpcLinkGatewayBot) {
			defer wg.Done()
			caps[i], errs[i] = b.cli.HelloWith(ctx, control.HelloRequest{ClientName: "ada_mobile"})
		}(i, b)
	}
	wg.Wait()
	if err := g.ctx.Err(); err != nil {
		return err
	}
	for i, err := range errs {
		if err != nil {
			return fmt.Errorf("初始化机器人「%s」失败: %w", bots[i].spec.BotName, err)
		}
	}
	g.mu.Lock()
	g.caps = mergeRPCLinkCaps(caps)
	g.mu.Unlock()
	return nil
}

// mergeRPCLinkCaps 把所选机器人的能力并集给移动端「能力」页展示。真实服务端
// 各机器人可能工具不同；并集标明共同能用的工具与插件，不改变每个机器人实际范围。
func mergeRPCLinkCaps(items []*rpcclient.Capabilities) control.ServerCaps {
	out := control.ServerCaps{}
	toolSeen := map[string]bool{}
	pluginSeen := map[string]bool{}
	for _, c := range items {
		if c == nil {
			continue
		}
		for _, name := range c.Tools {
			if name != "" && !toolSeen[name] {
				toolSeen[name] = true
				out.Tools = append(out.Tools, name)
			}
		}
		for _, d := range c.ToolDetails {
			if d.Name != "" && !toolSeen[d.Name] {
				toolSeen[d.Name] = true
				out.Tools = append(out.Tools, d.Name)
				out.ToolDetails = append(out.ToolDetails, d)
			} else if d.Name != "" && !containsToolDetail(out.ToolDetails, d.Name) {
				out.ToolDetails = append(out.ToolDetails, d)
			}
		}
		for _, name := range c.Plugins {
			if name != "" && !pluginSeen[name] {
				pluginSeen[name] = true
				out.Plugins = append(out.Plugins, name)
			}
		}
		for _, p := range c.PluginDetails {
			if p.ID != "" && !pluginSeen[p.ID] {
				pluginSeen[p.ID] = true
				out.Plugins = append(out.Plugins, p.ID)
				out.PluginDetails = append(out.PluginDetails, p)
			} else if p.ID != "" && !containsPluginDetail(out.PluginDetails, p.ID) {
				out.PluginDetails = append(out.PluginDetails, p)
			}
		}
	}
	return out
}

func containsToolDetail(list []control.CapTool, name string) bool {
	for _, d := range list {
		if d.Name == name {
			return true
		}
	}
	return false
}

func containsPluginDetail(list []control.CapPlugin, id string) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (g *rpcLinkGateway) capsCopy() control.ServerCaps {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.caps
	out.Tools = append([]string(nil), g.caps.Tools...)
	out.Plugins = append([]string(nil), g.caps.Plugins...)
	out.ToolDetails = append([]control.CapTool(nil), g.caps.ToolDetails...)
	out.PluginDetails = append([]control.CapPlugin(nil), g.caps.PluginDetails...)
	return out
}

// publishLAN 在监听成功后只发布这一个实际地址及其可填的接口地址列表。
func (g *rpcLinkGateway) publishLAN(addr string) {
	l := g.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.gateway != g || l.stopping {
		return
	}
	l.address = addr
	l.addresses = rpcLinkLANAddresses(addr)
	l.state = rpcLinkStateRunning
	l.running = true
	l.message = "RPC 客户端服务已启动，等待移动端连接"
}

func (g *rpcLinkGateway) publishRelay() {
	l := g.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.gateway != g || l.stopping {
		return
	}
	l.state = rpcLinkStateRunning
	l.running = true
	l.relay = g.cfg.Relay
	l.room = g.cfg.Room
	l.message = "已连接中继，房间 " + g.cfg.Room + " 上线"
}

func (g *rpcLinkGateway) runLAN() error {
	ln, err := net.Listen("tcp", g.cfg.Listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", g.cfg.Listen, err)
	}
	g.mu.Lock()
	if g.ctx.Err() != nil {
		g.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	g.listener = ln
	g.mu.Unlock()
	g.publishLAN(ln.Addr().String())

	var busy atomic.Bool
	for {
		c, err := ln.Accept()
		if err != nil {
			if g.ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("接受连接失败: %w", err)
		}
		if !busy.CompareAndSwap(false, true) {
			// 与 ada rpc 原有语义一致：只服务一台手机，重连时会重新接受。
			_ = c.Close()
			continue
		}
		g.wg.Add(1)
		go func(c net.Conn) {
			defer g.wg.Done()
			defer busy.Store(false)
			_ = g.serveConn(c)
		}(c)
	}
}

func (g *rpcLinkGateway) runRelay() error {
	opts := hostrelay.AgentOptions{
		Addr: g.cfg.Relay, Room: g.cfg.Room, Token: g.cfg.Token,
		Logf: func(format string, args ...any) {
			msg := fmt.Sprintf(format, args...)
			log.Printf("[rpc-link] %s", msg)
			if strings.Contains(msg, "已连接中继") {
				g.publishRelay()
			}
		},
	}
	err := hostrelay.RunAgent(g.ctx, opts, func(conn io.ReadWriteCloser) error {
		return g.serveConn(conn)
	})
	if err != nil && g.ctx.Err() == nil {
		return fmt.Errorf("中继服务失败: %w", err)
	}
	return nil
}

type rpcLinkGatewayLogWriter struct{ prefix string }

func (w *rpcLinkGatewayLogWriter) Write(p []byte) (int, error) {
	text := strings.TrimSpace(string(p))
	if text != "" {
		log.Printf("%s%s", w.prefix, text)
	}
	return len(p), nil
}

// serveConn 在单一对外连接上处理聚合客户端协议。切换/重连由上层 Accept 或
// hostrelay.RunAgent 负责；这里不依赖 kernel App，也不开第二个出口。
func (g *rpcLinkGateway) serveConn(rwc io.ReadWriteCloser) error {
	ctx, cancel := context.WithCancel(g.ctx)
	defer cancel()
	conn := wire.NewConn(ctx, rwc, rwc)
	cc := &rpcLinkGatewayConn{g: g, conn: conn, authed: g.cfg.Token == ""}
	conn.SetRequestHandler(cc.handle)

	g.mu.Lock()
	if g.ctx.Err() != nil {
		g.mu.Unlock()
		_ = rwc.Close()
		return nil
	}
	g.conn, g.connClose = conn, rwc
	g.mu.Unlock()

	err := conn.Serve()
	g.mu.Lock()
	if g.conn == conn {
		g.conn, g.connClose = nil, nil
	}
	g.mu.Unlock()
	_ = conn.Close()
	_ = rwc.Close()
	return err
}

func (g *rpcLinkGateway) forwardUpdate(botID int, u control.Update) {
	if u.Kind == "" || u.SessionID == "" || g.ctx.Err() != nil {
		return
	}
	u.SessionID = control.JoinClientSessionID(botID, u.SessionID)
	g.mu.Lock()
	conn := g.conn
	g.mu.Unlock()
	if conn != nil {
		_ = conn.Emit(wire.EventUpdate, u)
	}
}

// forwardReverse 把一个机器人发起的权限/提问请求转给当前手机连接；它的
// sessionId 同样换成本网关的聚合键，回答由手机在同一请求上返回。
func (g *rpcLinkGateway) forwardReverse(ctx context.Context, botID int, method string, params json.RawMessage) (any, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(params, &m); err != nil {
		return nil, fmt.Errorf("反向请求参数非法: %w", err)
	}
	sessionRaw, ok := m["sessionId"]
	var sessionID string
	if ok {
		_ = json.Unmarshal(sessionRaw, &sessionID)
	}
	if sessionID == "" {
		return nil, fmt.Errorf("反向请求缺少 sessionId")
	}
	key, _ := json.Marshal(control.JoinClientSessionID(botID, sessionID))
	m["sessionId"] = key
	reqParams, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	conn := g.conn
	g.mu.Unlock()
	if conn == nil {
		return nil, fmt.Errorf("手机端尚未连接")
	}
	out, err := conn.Request(ctx, method, json.RawMessage(reqParams))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(out), nil
}

func (g *rpcLinkGateway) clientBots() []control.ClientBotInfo {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]control.ClientBotInfo, 0, len(g.bots))
	for _, b := range g.bots {
		out = append(out, control.ClientBotInfo{
			ID: b.spec.BotID, Name: b.spec.BotName, Description: b.spec.Description,
			Model: b.spec.Model, Workspace: b.spec.Workspace,
		})
	}
	return out
}

func (g *rpcLinkGateway) botByID(id int) *rpcLinkGatewayBot {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, b := range g.bots {
		if b.spec.BotID == id {
			return b
		}
	}
	return nil
}

// rpcLinkGatewayConn 是一条手机连接上的认证与会话路由状态。
type rpcLinkGatewayConn struct {
	g      *rpcLinkGateway
	conn   *wire.Conn
	mu     sync.Mutex
	authed bool
}

func (c *rpcLinkGatewayConn) authenticated() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.authed
}

func (c *rpcLinkGatewayConn) handle(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == control.MethodHello {
		var req control.HelloRequest
		if len(params) > 0 && string(params) != "null" {
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, seamerr.New(seamerr.ErrInvalid, "rpc-link", "hello 参数非法: "+err.Error(), false)
			}
		}
		if c.g.cfg.Token != "" {
			if subtle.ConstantTimeCompare([]byte(req.Token), []byte(c.g.cfg.Token)) != 1 {
				return nil, seamerr.New(seamerr.ErrAuth, "rpc-link", "访问令牌不正确", false)
			}
			c.mu.Lock()
			c.authed = true
			c.mu.Unlock()
		}
		rep := control.HelloReply{Server: "A哒客户端", Caps: c.g.capsCopy()}
		return json.Marshal(rep)
	}
	if c.g.cfg.Token != "" && !c.authenticated() {
		return nil, seamerr.New(seamerr.ErrAuth, "rpc-link", "请先完成 hello 令牌认证", false)
	}
	switch method {
	case control.MethodClientBotsList:
		return json.Marshal(c.g.clientBots())
	case control.MethodSessionList:
		return c.g.listSessions(ctx)
	case control.MethodSessionCreate:
		return c.g.createSession(ctx, params)
	case control.MethodSessionLoad:
		return c.g.loadSession(ctx, params)
	case control.MethodSessionPrompt:
		return c.g.promptSession(ctx, params)
	case control.MethodSessionInject:
		return c.g.injectSession(ctx, params)
	case control.MethodSessionCancel:
		return c.g.cancelSession(ctx, params)
	case control.MethodSessionClose:
		return c.g.closeSession(ctx, params)
	default:
		return nil, seamerr.Unimplemented("rpc-link", "聚合客户端不支持方法: "+method)
	}
}

func (g *rpcLinkGateway) listSessions(ctx context.Context) (json.RawMessage, error) {
	out := make([]control.SessionInfo, 0)
	for _, b := range g.botList() {
		list, err := b.cli.ListSessions(ctx)
		if err != nil {
			return nil, fmt.Errorf("读取机器人「%s」的会话失败: %w", b.spec.BotName, err)
		}
		for _, s := range list {
			if s.ID == "" {
				continue
			}
			s.ID = control.JoinClientSessionID(b.spec.BotID, s.ID)
			s.BotID = b.spec.BotID
			out = append(out, s)
		}
	}
	return json.Marshal(out)
}

func (g *rpcLinkGateway) botList() []*rpcLinkGatewayBot {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]*rpcLinkGatewayBot(nil), g.bots...)
}

func (g *rpcLinkGateway) routeSession(key string) (*rpcLinkGatewayBot, string, error) {
	botID, sessionID, ok := control.SplitClientSessionID(key)
	if !ok {
		return nil, "", rpcLinkInvalid("会话标识非法（缺少机器人前缀）")
	}
	b := g.botByID(botID)
	if b == nil {
		return nil, "", rpcLinkInvalid(fmt.Sprintf("机器人 %d 不存在", botID))
	}
	return b, sessionID, nil
}

func (g *rpcLinkGateway) createSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req struct {
		BotID int            `json:"botId"`
		Title string         `json:"title"`
		Cwd   string         `json:"cwd"`
		Meta  map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.create 参数非法: " + err.Error())
	}
	b := g.botByID(req.BotID)
	if b == nil {
		return nil, rpcLinkInvalid(fmt.Sprintf("机器人 %d 不存在，无法新建会话", req.BotID))
	}
	info, err := b.cli.NewSession(ctx, req.Title, req.Cwd)
	if err != nil {
		return nil, err
	}
	info.ID = control.JoinClientSessionID(b.spec.BotID, info.ID)
	info.BotID = b.spec.BotID
	return json.Marshal(info)
}

func (g *rpcLinkGateway) loadSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req control.LoadRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.load 参数非法: " + err.Error())
	}
	b, rawID, err := g.routeSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	rep, err := b.cli.LoadSession(ctx, rawID, req.Cwd)
	if err != nil {
		return nil, err
	}
	rep.Session.ID = req.SessionID
	rep.Session.BotID = b.spec.BotID
	for i := range rep.Updates {
		if rep.Updates[i].SessionID != "" {
			rep.Updates[i].SessionID = req.SessionID
		}
	}
	return json.Marshal(rep)
}

func (g *rpcLinkGateway) promptSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req control.PromptRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.prompt 参数非法: " + err.Error())
	}
	b, rawID, err := g.routeSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	rep, err := b.cli.Prompt(ctx, rawID, req.Text, req.Images)
	if err != nil {
		return nil, err
	}
	return json.Marshal(rep)
}

func (g *rpcLinkGateway) injectSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req control.InjectRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.inject 参数非法: " + err.Error())
	}
	b, rawID, err := g.routeSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	if err := b.cli.Inject(ctx, rawID, req.Text); err != nil {
		return nil, err
	}
	return json.RawMessage("null"), nil
}

func (g *rpcLinkGateway) cancelSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.cancel 参数非法: " + err.Error())
	}
	b, rawID, err := g.routeSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	cancelled, err := b.cli.Cancel(ctx, rawID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(control.CancelReply{Cancelled: cancelled})
}

func (g *rpcLinkGateway) closeSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.close 参数非法: " + err.Error())
	}
	b, rawID, err := g.routeSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	if err := b.cli.CloseSession(ctx, rawID); err != nil {
		return nil, err
	}
	return json.RawMessage("null"), nil
}
