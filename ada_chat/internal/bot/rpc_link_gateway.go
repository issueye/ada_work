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
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

func rpcLinkInvalid(msg string) error {
	return seamerr.New(seamerr.ErrInvalid, "rpc-link", msg, false)
}

// rpcLinkBotSpec 是从桌面当前状态在 UI 线程抄下来的机器人启动规格。网关
// 线程只使用这份拷贝；会话目录等仍需读 App 的数据经 App.OnUI 回到 UI 线程。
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
	cli    *client.Client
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

	mu       sync.Mutex
	bots     []*rpcLinkGatewayBot
	listener net.Listener
	// conn 只发布已完成 hello 鉴权的连接:出站 update/汇报与反向
	// 请求只认它,未鉴权连接拿不到任何推送,也不能代答权限/提问。
	// activeConn 是当前 serveConn 的连接(不论鉴权),只供 shutdown
	// 关闭读端唤醒阻塞,不作任何数据通道。
	conn        *wire.Conn
	connClose   io.Closer
	activeConn  *wire.Conn
	activeClose io.Closer
	caps        control.ServerCaps

	// sessionKeys 把子 agent 的原始 rpcSessionId 映射到移动端聚合键；流式
	// update 每份增量都要查，不能每份都去等 UI 线程读 App.Sessions。
	keyMu       sync.Mutex
	sessionKeys map[string]string
	// sessionTurns 记录移动端 prompt 在桌面 App 里创建的那个 assistant turn id，
	// 子 agent 的流式 update 用它回填桌面的 Message/Tool 投影。
	sessionTurns map[string]int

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
		ctx: ctx, cancel: cancel, done: make(chan struct{}), sessionKeys: map[string]string{},
		sessionTurns: map[string]int{},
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
		active := g.activeConn
		activeCloser := g.activeClose
		g.conn = nil
		g.connClose = nil
		g.activeConn = nil
		g.activeClose = nil
		bots := append([]*rpcLinkGatewayBot(nil), g.bots...)
		g.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
		if closer != nil {
			_ = closer.Close()
		}
		if activeCloser != nil {
			// 与 closer 同一连接时重复 Close 只回错误,忽略即可。
			_ = activeCloser.Close()
		}
		if conn != nil {
			_ = conn.Close()
		}
		if active != nil && active != conn {
			_ = active.Close()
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
		cli := client.New(stdout, stdin, client.Options{Name: "ada_chat"})
		gb := &rpcLinkGatewayBot{spec: spec, cli: cli, cmd: cmd, exited: make(chan struct{})}
		g.mu.Lock()
		g.bots = append(g.bots, gb)
		g.mu.Unlock()

		botID := spec.BotID
		cli.OnUpdate(func(u control.Update) { g.forwardChildUpdate(botID, u) })
		cli.Handle(control.MethodSessionPermission, func(ctx context.Context, params json.RawMessage) (any, error) {
			return g.forwardReverse(ctx, botID, control.MethodSessionPermission, params)
		})
		// 扩展 handler 由 hello 登记表注册(见 hello_registry.go):
		// ask 转发手机、host.computer 透传桌面进程、memory 由桌面宿主
		// 按连接绑定的机器人身份承接;声明列表同样由登记表生成。
		registerHelloGateway(g, cli, botID)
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

	caps := make([]*client.Capabilities, len(bots))
	errs := make([]error, len(bots))
	var wg sync.WaitGroup
	for i, b := range bots {
		wg.Add(1)
		go func(i int, b *rpcLinkGatewayBot) {
			defer wg.Done()
			var rep control.HelloReply
			rep, errs[i] = b.cli.HelloWith(ctx, control.HelloRequest{ClientName: "ada_mobile", Extensions: helloExtensionNames(sideGateway)})
			if errs[i] == nil {
				caps[i] = client.CapabilitiesOf(rep)
			}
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
func mergeRPCLinkCaps(items []*client.Capabilities) control.ServerCaps {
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
	// 鉴权状态一律从未鉴权起步:无令牌配置也要先过 hello 才发布
	// 连接,出站/反向通道不认「连上即信任」。
	cc := &rpcLinkGatewayConn{g: g, conn: conn, closer: rwc}
	conn.SetRequestHandler(cc.handle)

	g.mu.Lock()
	if g.ctx.Err() != nil {
		g.mu.Unlock()
		_ = rwc.Close()
		return nil
	}
	g.activeConn, g.activeClose = conn, rwc
	g.mu.Unlock()

	err := conn.Serve()
	// 断开即清:已发布连接与 active 记录都摘掉,后续出站/反向
	// fail-closed,不往已断开(或下一条未鉴权)连接上发。
	g.mu.Lock()
	if g.conn == conn {
		g.conn, g.connClose = nil, nil
	}
	if g.activeConn == conn {
		g.activeConn, g.activeClose = nil, nil
	}
	g.mu.Unlock()
	_ = conn.Close()
	_ = rwc.Close()
	return err
}

// publishConn 在 hello 鉴权通过后发布连接:此后出站 update/汇报
// 与反向请求才认这条连接。连接已断开/网关已停/已被新连接顶替
// 时不发布,防陈旧连接复活成数据通道。
func (g *rpcLinkGateway) publishConn(cc *rpcLinkGatewayConn) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx.Err() != nil || g.activeConn != cc.conn {
		return
	}
	g.conn, g.connClose = cc.conn, cc.closer
}

// unpublishConn 摘掉已发布连接(hello 鉴权失败时):先前鉴权过
// 的连接再报错误令牌,按未鉴权处理,不保留旧信任。
func (g *rpcLinkGateway) unpublishConn(cc *rpcLinkGatewayConn) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.conn == cc.conn {
		g.conn, g.connClose = nil, nil
	}
}

// authedConn 取已鉴权发布的连接;无(未连/未过 hello/已断开)
// 返回 nil,调用方 fail-closed:出站丢弃、反向报错,不降级发送。
func (g *rpcLinkGateway) authedConn() *wire.Conn {
	if g.ctx.Err() != nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.conn
}

func (g *rpcLinkGateway) forwardUpdate(botID int, u control.Update) {
	if u.Kind == "" || u.SessionID == "" {
		return
	}
	// 无已鉴权连接直接丢弃,不查会话映射、不往未鉴权连接推送。
	conn := g.authedConn()
	if conn == nil {
		return
	}
	key := g.aggregateSessionKey(botID, u.SessionID)
	if key == "" {
		return
	}
	u.SessionID = key
	_ = conn.Emit(wire.EventUpdate, u)
}

// forwardChildUpdate 是手机自己触发的子 agent 事件：用户消息已经由手机先
// 加到本地消息里，这里只过滤 tool/assistant 等其余事件，避免重复气泡。
// 桌面 Supervisor 的实时事件（含桌面端新发起的 user/message）走 forwardUpdate。
func (g *rpcLinkGateway) forwardChildUpdate(botID int, u control.Update) {
	if u.Kind == session.TypeUserMessage {
		return
	}
	// 把同一条子 agent 更新也投影到桌面 App.Session，桌面端才能看到手机
	// 发起的提问、流式回复与工具卡（BeginGatewayTurn 已建好 assistant 占位）。
	if turn := g.sessionTurn(botID, u.SessionID); turn > 0 {
		g.s.applyControlUpdateToApp(botID, turn, u)
	}
	g.forwardUpdate(botID, u)
}

// forwardGatewayUpdate 是桌面自身 Supervisor 的实时事件入口：同一会话的
// 流式输出、工具卡、上下文注入与回顾也进当前手机的聚合连接，而不只依赖 session.load
// 打开时的快照。已停止或未启动网关时快速返回。
func (l *rpcLinkState) forwardGatewayUpdate(botID int, u control.Update) {
	l.mu.Lock()
	g := l.gateway
	l.mu.Unlock()
	if g != nil {
		g.forwardUpdate(botID, u)
	}
}

// forwardSessionCreated 把桌面端新建的会话推给当前手机连接(session/created),
// 手机据此把新会话插入目录,不必手动刷新。机器人不在本出口选中范围、网关
// 未启动或手机未连接时直接丢弃——手机下次连接/刷新时目录里自然有它。
func (l *rpcLinkState) forwardSessionCreated(info app.SessionCreatedInfo) {
	l.mu.Lock()
	g := l.gateway
	l.mu.Unlock()
	if g == nil || g.authedConn() == nil || g.botByID(info.BotID) == nil {
		return
	}
	key := control.JoinClientSessionID(info.BotID, strconv.Itoa(info.SessionID))
	title := strings.TrimSpace(info.Title)
	if title == "" {
		title = "未命名对话"
	}
	data, err := json.Marshal(control.SessionInfo{
		ID: key, Title: title, UpdatedAt: info.UpdatedAt, BotID: info.BotID,
		Kind: info.Kind, ExecMode: info.ExecMode,
	})
	if err != nil {
		return
	}
	if conn := g.authedConn(); conn != nil {
		_ = conn.Emit(wire.EventUpdate, control.Update{
			SessionID: key, Kind: control.UpdateSessionCreated, Data: data,
		})
	}
}

func (g *rpcLinkGateway) setSessionTurn(botID int, raw string, turn int) {
	mapKey := rpcLinkRawSessionMapKey(botID, raw)
	g.keyMu.Lock()
	g.sessionTurns[mapKey] = turn
	g.keyMu.Unlock()
}

func (g *rpcLinkGateway) sessionTurn(botID int, raw string) int {
	mapKey := rpcLinkRawSessionMapKey(botID, raw)
	g.keyMu.Lock()
	turn := g.sessionTurns[mapKey]
	g.keyMu.Unlock()
	return turn
}

func rpcLinkRawSessionMapKey(botID int, raw string) string {
	return strconv.Itoa(botID) + "\x00" + raw
}

// rememberSessionKey 把子 agent 原始 rpcSessionId 与手机聚合键关联，供流式
// update 与反向请求同步改写 sessionId。
func (g *rpcLinkGateway) rememberSessionKey(botID int, raw, aggregate string) {
	if botID <= 0 || raw == "" || aggregate == "" {
		return
	}
	g.keyMu.Lock()
	g.sessionKeys[rpcLinkRawSessionMapKey(botID, raw)] = aggregate
	g.keyMu.Unlock()
}

// aggregateSessionKey 流式 update 的热路径：命中缓存不发 UI 调用；首次见到
// 某条旧桌面会话的 rpcSessionId 时，才回 UI 线程在 App.Sessions 里查一次。
func (g *rpcLinkGateway) aggregateSessionKey(botID int, raw string) string {
	mapKey := rpcLinkRawSessionMapKey(botID, raw)
	g.keyMu.Lock()
	key := g.sessionKeys[mapKey]
	g.keyMu.Unlock()
	if key != "" {
		return key
	}
	if !g.s.app.OnUI(func() {
		for _, s := range g.s.app.Sessions {
			if s != nil && s.BotID == botID && s.RPCSessionID == raw {
				key = control.JoinClientSessionID(botID, strconv.Itoa(s.ID))
				return
			}
		}
	}) {
		return ""
	}
	g.rememberSessionKey(botID, raw, key)
	return key
}

// forwardReverse 把一个机器人发起的权限/提问请求转给当前手机连接；它的
// sessionId 同样换成本网关的聚合键，回答由手机在同一请求上返回。
func (g *rpcLinkGateway) forwardReverse(ctx context.Context, botID int, method string, params json.RawMessage) (any, error) {
	// 反向通道 fail-closed:无已鉴权连接直接报错,不解析参数、
	// 不查会话,更不让未鉴权连接代答权限/提问。
	conn := g.authedConn()
	if conn == nil {
		return nil, fmt.Errorf("手机端尚未连接或未完成鉴权")
	}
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
	aggregate := g.aggregateSessionKey(botID, sessionID)
	if aggregate == "" {
		return nil, fmt.Errorf("未找到该机器人会话对应的桌面会话")
	}
	key, _ := json.Marshal(aggregate)
	m["sessionId"] = key
	reqParams, err := json.Marshal(m)
	if err != nil {
		return nil, err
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

// pluginHealth 把移动端的 plugin.health 按 botId 转发给对应机器人的
// 子 agent。它是正向核心方法(与 session.* 同族),不进 hello 反向
// 扩展登记表;登记处就是 handle 的方法 switch。botId 缺失/机器人不
// 在网关里/子 agent 没注入健康数据源都明示报错,不给空清单。
func (g *rpcLinkGateway) pluginHealth(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req control.PluginHealthRequest
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, rpcLinkInvalid("plugin.health 参数非法: " + err.Error())
		}
	}
	if req.BotID <= 0 {
		return nil, rpcLinkInvalid("plugin.health 需要 botId 指定机器人")
	}
	b := g.botByID(req.BotID)
	if b == nil || b.cli == nil {
		return nil, seamerr.New(seamerr.ErrUnavailable, "rpc-link",
			fmt.Sprintf("机器人 %d 没有运行中的 agent 进程", req.BotID), true)
	}
	rep, err := b.cli.PluginHealth(ctx, 0)
	if err != nil {
		return nil, err
	}
	return json.Marshal(rep)
}

// rpcLinkGatewayConn 是一条手机连接上的认证与会话路由状态。
type rpcLinkGatewayConn struct {
	g      *rpcLinkGateway
	conn   *wire.Conn
	closer io.Closer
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
		if c.g.cfg.Token != "" &&
			subtle.ConstantTimeCompare([]byte(req.Token), []byte(c.g.cfg.Token)) != 1 {
			c.mu.Lock()
			c.authed = false
			c.mu.Unlock()
			c.g.unpublishConn(c)
			return nil, seamerr.New(seamerr.ErrAuth, "rpc-link", "访问令牌不正确", false)
		}
		c.mu.Lock()
		c.authed = true
		c.mu.Unlock()
		// hello 通过才发布连接:发布前出站/反向一律 fail-closed。
		c.g.publishConn(c)
		rep := control.HelloReply{Server: "A哒客户端", Caps: c.g.capsCopy()}
		return json.Marshal(rep)
	}
	if !c.authenticated() {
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
	case control.MethodPluginHealth:
		return c.g.pluginHealth(ctx, params)
	case control.MethodClientOverview:
		return c.g.clientOverview(params)
	default:
		return nil, seamerr.Unimplemented("rpc-link", "聚合客户端不支持方法: "+method)
	}
}

// clientOverview 是只读总览（批 F，白名单第 10 个方法）：收件箱/
// 断点恢复/四块记忆只读投影下发移动端。不标记已读、不改记忆、
// 不发起恢复（恢复明示桌面做，防跨端重复续跑）；机器人不在
// 本出口选中范围明示拒绝，不给空总览冒充无数据。
func (g *rpcLinkGateway) clientOverview(params json.RawMessage) (json.RawMessage, error) {
	var req control.OverviewRequest
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, rpcLinkInvalid("client.overview 参数非法: " + err.Error())
		}
	}
	if req.BotID <= 0 {
		return nil, rpcLinkInvalid("client.overview 需要 botId 指定机器人")
	}
	if g.botByID(req.BotID) == nil {
		return nil, rpcLinkInvalid(fmt.Sprintf("机器人 %d 不在本出口范围内", req.BotID))
	}
	var (
		out control.OverviewReply
		err error
	)
	if !g.s.app.OnUI(func() { out, err = g.s.app.BotOverview(req.BotID) }) {
		return nil, fmt.Errorf("桌面界面线程繁忙，稍后重试")
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// rpcLinkDesktopSession 是 App 里一条桌面会话的只读快照。桌面会话以 App 的
// 数字 id 为目录项，agent 侧的 rpcSessionId 只用于找 JSONL 历史；二者不能混用。
type rpcLinkDesktopSession struct {
	ID           int
	BotID        int
	Title        string
	UpdatedAt    time.Time
	RPCSessionID string
	Running      bool
	Kind         string
	ExecMode     string
}

// desktopSessions 在 UI 线程读 App.Sessions。控制层的 session.list 只枚举
// 当前子进程内存里的会话表，读不到桌面已经落盘的旧会话；会话目录必须来自
// 桌面 App 的真实持久化列表（见 App.NewGatewaySession/NewBotSession）。
func (g *rpcLinkGateway) desktopSessions() ([]rpcLinkDesktopSession, error) {
	selected := make(map[int]bool, len(g.specs))
	for _, spec := range g.specs {
		selected[spec.BotID] = true
	}
	var out []rpcLinkDesktopSession
	if !g.s.app.OnUI(func() {
		for _, s := range g.s.app.Sessions {
			if s == nil || !selected[s.BotID] {
				continue
			}
			out = append(out, rpcLinkDesktopSession{
				ID: s.ID, BotID: s.BotID, Title: s.Title, UpdatedAt: s.Updated,
				RPCSessionID: s.RPCSessionID, Running: s.Running(),
				Kind: app.SessionKindOf(s), ExecMode: g.s.app.EffectiveExecMode(s),
			})
		}
	}) {
		return nil, fmt.Errorf("桌面界面线程繁忙，稍后刷新会话目录")
	}
	return out, nil
}

// lookupDesktopSession 通过聚合键里的 App 会话数字 id 找回桌面会话记录；
// 找不到或机器人对不上时拒绝，避免旧会话 id 被误路由到别人的历史。
func (g *rpcLinkGateway) lookupDesktopSession(key string) (rpcLinkDesktopSession, error) {
	botID, rawID, ok := control.SplitClientSessionID(key)
	if !ok {
		return rpcLinkDesktopSession{}, rpcLinkInvalid("会话标识非法（缺少机器人前缀）")
	}
	appID, err := strconv.Atoi(rawID)
	if err != nil || appID <= 0 {
		return rpcLinkDesktopSession{}, rpcLinkInvalid("会话标识非法（缺少桌面会话 id）")
	}
	if g.botByID(botID) == nil {
		return rpcLinkDesktopSession{}, rpcLinkInvalid(fmt.Sprintf("机器人 %d 不存在", botID))
	}
	var (
		found bool
		out   rpcLinkDesktopSession
	)
	if !g.s.app.OnUI(func() {
		for _, s := range g.s.app.Sessions {
			if s == nil || s.ID != appID || s.BotID != botID {
				continue
			}
			out = rpcLinkDesktopSession{
				ID: s.ID, BotID: s.BotID, Title: s.Title, UpdatedAt: s.Updated,
				RPCSessionID: s.RPCSessionID, Running: s.Running(),
				Kind: app.SessionKindOf(s), ExecMode: g.s.app.EffectiveExecMode(s),
			}
			found = true
			return
		}
	}) {
		return rpcLinkDesktopSession{}, fmt.Errorf("桌面界面线程繁忙，稍后重试")
	}
	if !found {
		return rpcLinkDesktopSession{}, rpcLinkInvalid("会话不存在或已被删除")
	}
	if out.RPCSessionID != "" {
		g.rememberSessionKey(botID, out.RPCSessionID, control.JoinClientSessionID(botID, strconv.Itoa(out.ID)))
	}
	return out, nil
}

// ensureChildSession 为尚无 agent 会话 id 的桌面会话惰性建一个子 agent 会话，
// 并把对应 id 写回桌面 App 的 RPCSessionID。已有的桌面会话直接复用原 id。
func (g *rpcLinkGateway) ensureChildSession(ctx context.Context, b *rpcLinkGatewayBot, d rpcLinkDesktopSession) (string, error) {
	if strings.TrimSpace(d.RPCSessionID) != "" {
		return d.RPCSessionID, nil
	}
	// 创建时声明模式投影(批 1),与桌面 Supervisor 同口径。
	info, err := b.cli.NewSessionMode(ctx, d.Title, "", d.ExecMode, d.Kind)
	if err != nil {
		return "", err
	}
	if !g.s.app.OnUI(func() { g.s.app.SetSessionRPCID(d.ID, info.ID) }) {
		return "", fmt.Errorf("保存会话关联超时")
	}
	g.rememberSessionKey(d.BotID, info.ID, control.JoinClientSessionID(d.BotID, strconv.Itoa(d.ID)))
	return info.ID, nil
}

func (g *rpcLinkGateway) listSessions(ctx context.Context) (json.RawMessage, error) {
	rows, err := g.desktopSessions()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].UpdatedAt.After(rows[j].UpdatedAt) })
	out := make([]control.SessionInfo, 0, len(rows))
	for _, s := range rows {
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "未命名对话"
		}
		key := control.JoinClientSessionID(s.BotID, strconv.Itoa(s.ID))
		if s.RPCSessionID != "" {
			g.rememberSessionKey(s.BotID, s.RPCSessionID, key)
		}
		out = append(out, control.SessionInfo{
			ID: key, Title: title,
			UpdatedAt: s.UpdatedAt, BotID: s.BotID,
			Kind: s.Kind, ExecMode: s.ExecMode,
		})
	}
	return json.Marshal(out)
}

func (g *rpcLinkGateway) botList() []*rpcLinkGatewayBot {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]*rpcLinkGatewayBot(nil), g.bots...)
}

func (g *rpcLinkGateway) createSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req struct {
		BotID int    `json:"botId"`
		Title string `json:"title"`
		// ExecMode 是移动端创建前选定的对话模式(批 F):robot/agent
		// 创建即定性固定;空=不选按默认定性(旧移动端不变)。
		ExecMode string `json:"execMode"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.create 参数非法: " + err.Error())
	}
	if req.ExecMode != "" && control.NormalizeExecMode(req.ExecMode) == "" {
		return nil, rpcLinkInvalid("session.create execMode 非法: " + req.ExecMode +
			"（可选 robot 机器人模式 / agent AGENT 模式，创建时定性后固定）")
	}
	b := g.botByID(req.BotID)
	if b == nil {
		return nil, rpcLinkInvalid(fmt.Sprintf("机器人 %d 不存在，无法新建会话", req.BotID))
	}
	var (
		appID     int
		title     string
		updated   time.Time
		kind      string
		execMode  string
		createErr error
	)
	if !g.s.app.OnUI(func() {
		s, err := g.s.app.NewGatewaySessionMode(req.BotID, req.Title, req.ExecMode)
		if err != nil {
			createErr = err
			return
		}
		appID, title, updated = s.ID, s.Title, s.Updated
		kind, execMode = s.Kind, g.s.app.EffectiveExecMode(s)
	}) {
		return nil, fmt.Errorf("桌面界面线程繁忙，稍后重试")
	}
	if createErr != nil {
		return nil, createErr
	}
	info := control.SessionInfo{
		ID: control.JoinClientSessionID(req.BotID, strconv.Itoa(appID)), Title: title,
		UpdatedAt: updated, BotID: req.BotID, Kind: kind, ExecMode: execMode,
	}
	return json.Marshal(info)
}

func (g *rpcLinkGateway) loadSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req control.LoadRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.load 参数非法: " + err.Error())
	}
	d, err := g.lookupDesktopSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	b := g.botByID(d.BotID)
	if strings.TrimSpace(d.RPCSessionID) == "" {
		// 桌面端刚建、还没发过消息的会话没有 agent 历史；返回空历史的壳。
		return json.Marshal(control.LoadReply{Session: control.SessionInfo{
			ID: req.SessionID, Title: d.Title, UpdatedAt: d.UpdatedAt, BotID: d.BotID,
			Kind: d.Kind, ExecMode: d.ExecMode,
		}, Reports: g.sessionReports(d.ID)})
	}
	// 优先读桌面 Supervisor 持有该会话的子进程（实时内存事件），读不到再回退网关自己的子进程。
	rep, handled, err := g.s.liveLoadSession(ctx, d.BotID, d.ID, d.RPCSessionID)
	if !handled || err != nil {
		rep, err = b.cli.LoadSession(ctx, d.RPCSessionID, "")
		if err != nil {
			return nil, err
		}
	}
	rep.Session.ID = req.SessionID
	rep.Session.BotID = d.BotID
	rep.Session.Kind = d.Kind
	rep.Session.ExecMode = d.ExecMode
	if d.Title != "" {
		rep.Session.Title = d.Title
	}
	if !d.UpdatedAt.IsZero() {
		rep.Session.UpdatedAt = d.UpdatedAt
	}
	for i := range rep.Updates {
		if rep.Updates[i].SessionID != "" {
			rep.Updates[i].SessionID = req.SessionID
		}
	}
	// 汇报投影（批 F）：桌面判定好的折叠行随历史一次下发，移动端
	// 只读渲染不重算；桌面发起轮次 turn/end 后移动端重拉历史即到。
	rep.Reports = g.sessionReports(d.ID)
	return json.Marshal(rep)
}

// sessionReports 在 UI 线程折会话全部轮次的汇报投影（批 F）。
func (g *rpcLinkGateway) sessionReports(appSessionID int) []control.ReportProjection {
	var out []control.ReportProjection
	_ = g.s.app.OnUI(func() {
		if s := g.s.app.SessionByID(appSessionID); s != nil {
			out = g.s.app.SessionReportProjections(s)
		}
	})
	return out
}

// emitTurnReport 把移动端自己发起的这一轮汇报投影实时推给手机
// （批 F）：收尾后判定已落定，手机不必再重拉历史才看到汇报行。
// 无投影（AGENT 正常轮次）静默不发，与桌面口径一致。
func (g *rpcLinkGateway) emitTurnReport(aggregateKey string, appSessionID, turn int) {
	// 无已鉴权连接不拼投影、不推送(汇报含契约核对与风险)。
	conn := g.authedConn()
	if conn == nil {
		return
	}
	var proj *control.ReportProjection
	_ = g.s.app.OnUI(func() {
		s := g.s.app.SessionByID(appSessionID)
		if s == nil {
			return
		}
		for _, m := range s.Messages {
			if m != nil && m.ID == turn {
				proj = g.s.app.TurnReportProjection(s, m)
				return
			}
		}
	})
	if proj == nil {
		return
	}
	data, err := json.Marshal(proj)
	if err != nil {
		return
	}
	_ = conn.Emit(wire.EventUpdate, control.Update{
		SessionID: aggregateKey, Kind: control.UpdateReportProjection, Data: data,
	})
}

func (g *rpcLinkGateway) promptSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req control.PromptRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.prompt 参数非法: " + err.Error())
	}
	d, err := g.lookupDesktopSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	if d.Running {
		return nil, rpcLinkInvalid("这个会话正在桌面端生成，请等本轮结束后再从手机发送")
	}
	b := g.botByID(d.BotID)
	rpcID, err := g.ensureChildSession(ctx, b, d)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(d.RPCSessionID) != "" {
		// 桌面端发起的会话跑在 Supervisor 的子进程里,网关自己的子进程从没
		// 创建/加载过它,直接 prompt 会被控制层以「会话不存在」拒绝;即便
		// 之前加载过,桌面端后续追加的轮次也不在它的内存快照里。发送前先
		// 关闭再重新 load,让网关子进程按落盘历史恢复出最新状态。
		_ = b.cli.CloseSession(ctx, rpcID)
		if _, err := b.cli.LoadSession(ctx, rpcID, ""); err != nil {
			return nil, err
		}
	}
	var turn int
	if !g.s.app.OnUI(func() { turn = g.s.app.BeginGatewayTurn(d.ID, req.Text) }) {
		return nil, fmt.Errorf("桌面界面线程繁忙，稍后重试")
	}
	if turn <= 0 {
		return nil, rpcLinkInvalid("消息不能为空或会话不存在")
	}
	g.setSessionTurn(d.BotID, rpcID, turn)
	// preamble 与桌面发送同口径:编排/记忆/待消费/机器人契约由
	// BeginGatewayTurn 拼好,这里取走拼到 prompt 前。发送失败时
	// BotTurnFailed 会回滚注入标记,下一轮重注入。
	promptText := req.Text
	if !g.s.app.OnUI(func() {
		if pre := g.s.app.TakePreamble(d.ID); pre != "" {
			promptText = pre + "\n\n" + promptText
		}
	}) {
		_ = g.s.app.OnUI(func() {
			g.s.app.BotTurnFailed(d.BotID, turn, "桌面界面线程繁忙，preamble 未能拼入，本轮未发送")
		})
		return nil, fmt.Errorf("桌面界面线程繁忙，稍后重试")
	}
	// 本轮模式投影(批 1)随 prompt 声明,与桌面发送同口径:移动端
	// 发起的机器人轮次,工具插件同样能经 ada:session.current() 分流。
	var proj app.ModeProjection
	_ = g.s.app.OnUI(func() { proj = g.s.app.TurnModeProjection(d.ID, turn) })
	budget := proj.TurnTokenBudget
	rep, err := b.cli.PromptMode(ctx, rpcID, promptText, proj.ExecMode, proj.Kind, controlBriefInfo(proj.Brief), &budget, req.Images...)
	// 本轮已写进会话落盘历史;桌面 Supervisor 子进程里的同会话快照随之过期,
	// 失效它的缓存,桌面下次发送时按落盘历史重新恢复,不会丢移动端这一轮,
	// 也不会两个进程各写一份 seq。
	g.s.invalidateLiveSession(ctx, d.BotID, d.ID, rpcID)
	if err != nil {
		_ = g.s.app.OnUI(func() {
			g.s.app.BotTurnFailed(d.BotID, turn, "移动端请求失败: "+err.Error())
		})
		g.emitTurnReport(req.SessionID, d.ID, turn)
		return nil, err
	}
	_ = g.s.app.OnUI(func() {
		// 用量先落本轮快照再收尾,汇报成本/按模型汇总与桌面轮次同口径。
		if rep.Usage != nil {
			g.s.app.BotUsage(d.BotID, turn, app.Usage{
				InputTokens: rep.Usage.InputTokens, OutputTokens: rep.Usage.OutputTokens,
				ReasoningTokens: rep.Usage.ReasoningTokens, CacheRead: rep.Usage.CacheRead,
				ContextUsed: rep.Usage.ContextUsed, LastInputTokens: rep.Usage.LastInputTokens,
				LastCacheRead: rep.Usage.LastCacheRead, ContextWindow: rep.Usage.ContextWindow,
				Model: rep.Usage.Model,
			})
		}
		g.s.app.BotTurnDone(d.BotID, turn, rep.Text)
	})
	g.emitTurnReport(req.SessionID, d.ID, turn)
	return json.Marshal(rep)
}

func (g *rpcLinkGateway) injectSession(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var req control.InjectRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, rpcLinkInvalid("session.inject 参数非法: " + err.Error())
	}
	d, err := g.lookupDesktopSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	b := g.botByID(d.BotID)
	rpcID, err := g.ensureChildSession(ctx, b, d)
	if err != nil {
		return nil, err
	}
	// 正在跑的轮次在桌面 Supervisor 的子进程里;网关子进程即使恢复了会话,
	// 它那份也没有进行中的 prompt,注入必须先走活进程(与 cancel 同理)。
	if handled, err := g.s.liveInjectSession(ctx, d.BotID, d.ID, rpcID, req.Text); handled {
		if err != nil {
			return nil, err
		}
		return json.RawMessage("null"), nil
	}
	if err := b.cli.Inject(ctx, rpcID, req.Text); err != nil {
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
	d, err := g.lookupDesktopSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(d.RPCSessionID) == "" {
		return json.Marshal(control.CancelReply{Cancelled: false})
	}
	// 桌面发起的轮次跑在 Supervisor 的子进程里，网关自己的子进程持有不了它的 cancel，必须先走 Supervisor。
	if cancelled, handled, err := g.s.liveCancelSession(ctx, d.BotID, d.ID, d.RPCSessionID); handled && err == nil {
		return json.Marshal(control.CancelReply{Cancelled: cancelled})
	}
	b := g.botByID(d.BotID)
	cancelled, err := b.cli.Cancel(ctx, d.RPCSessionID)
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
	d, err := g.lookupDesktopSession(req.SessionID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(d.RPCSessionID) == "" {
		return json.RawMessage("null"), nil
	}
	b := g.botByID(d.BotID)
	if err := b.cli.CloseSession(ctx, d.RPCSessionID); err != nil {
		return nil, err
	}
	return json.RawMessage("null"), nil
}
