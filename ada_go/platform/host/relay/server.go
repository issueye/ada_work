package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// maxClientsPerRoom 是同一房间允许同时在线的客户端（手机/网页）数量上限。
const maxClientsPerRoom = 32

// methodSessionPrompt 是发起一轮提问的控制方法名；发起方优先收该轮的权限/提问请求。
const methodSessionPrompt = "session.prompt"

// ServerOptions 是中继服务的设置。
type ServerOptions struct {
	// Token 是中继访问令牌：非空时电脑端与手机端注册都必须带匹配的 token。
	Token string
	// MaxRooms 是同时保留的房间数上限（默认 256）。
	MaxRooms int
	// Logf 是诊断日志输出（可为 nil）。
	Logf func(format string, args ...any)
	// OnServerCreated 可选：ServeTCP 创建内部 Server 实例后回调，用于挂载房间/连接监控接口。
	OnServerCreated func(*Server)
}

// Server 是中继服务：按房间把一台电脑端与多台客户端配对，并逐行透传 RPC 帧。
// 多台客户端同时接入同一房间时不会互相顶下线：客户端请求改写 ID 后转发给电脑端，
// 响应只路由回发起请求的客户端；事件广播给所有客户端；权限/提问等反向请求只发给
// 发起该轮 prompt 的客户端（未发起过 prompt 时发给最近接入的客户端），避免多客户端抢答。
type Server struct {
	opts      ServerOptions
	mu        sync.Mutex
	rooms     map[string]*room
	closed    bool
	clientSeq uint64
	startedAt time.Time
}

type room struct {
	name     string
	agent    *agentSide
	clients  map[*clientSide]struct{}
	active   *clientSide // 最近发起 session.prompt 的客户端
	lastJoin *clientSide // 最近接入的客户端
	revSeq   uint64
	upReqs   map[string]*upRoute  // 重写后的上游请求 ID -> 来源客户端与原 ID
	revReqs  map[string]*revRoute // 下发给某客户端的重写反向请求 ID -> agent 原始 ID 与归属
}

type upRoute struct {
	c      *clientSide
	origID string
}

type revRoute struct {
	c       *clientSide
	agentID string
	method  string
}

// rpcFrame 与 control-rpc/wire.Message 线格式一致；ID 必须是字符串。
type rpcFrame struct {
	V  int             `json:"v"`
	EV string          `json:"ev,omitempty"`
	ID string          `json:"id,omitempty"`
	M  string          `json:"m,omitempty"`
	P  json.RawMessage `json:"p,omitempty"`
	R  json.RawMessage `json:"r,omitempty"`
	E  *rpcFrameError  `json:"e,omitempty"`
}

type rpcFrameError struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
}

type agentSide struct {
	conn        net.Conn
	r           *bufio.Reader
	mu          sync.Mutex
	connectedAt time.Time
	lastActive  atomic.Int64 // UnixNano
	inFrames    atomic.Int64 // 电脑端发给中继的帧数
	outFrames   atomic.Int64 // 中继发给电脑端的帧数
}

type clientSide struct {
	conn        net.Conn
	r           *bufio.Reader
	mu          sync.Mutex
	seq         uint64
	connectedAt time.Time
	lastActive  atomic.Int64 // UnixNano
	inFrames    atomic.Int64 // 客户端发给中继的帧数
	outFrames   atomic.Int64 // 中继发给客户端的帧数
}

func (a *agentSide) writeLine(line []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.conn.Write(append(append([]byte(nil), line...), '\n'))
	if err == nil {
		a.outFrames.Add(1)
	}
	return err
}

func (a *agentSide) writeReply(rep Reply) error {
	raw, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	return a.writeLine(raw)
}

func (a *agentSide) close() { _ = a.conn.Close() }

func (c *clientSide) writeLine(line []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.conn.Write(append(append([]byte(nil), line...), '\n'))
	if err == nil {
		c.outFrames.Add(1)
	}
	return err
}

func (c *clientSide) writeReply(rep Reply) error {
	raw, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	return c.writeLine(raw)
}

func (c *clientSide) close() { _ = c.conn.Close() }

// NewServer 构造中继服务。
func NewServer(opts ServerOptions) *Server {
	return &Server{opts: opts, rooms: map[string]*room{}, startedAt: time.Now()}
}

func (s *Server) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

func (s *Server) maxRooms() int {
	if s.opts.MaxRooms > 0 {
		return s.opts.MaxRooms
	}
	return 256
}

// ServeTCP 在 listener 上跑中继服务，直到 ctx 取消或 listener 关闭。
func ServeTCP(ctx context.Context, ln net.Listener, opts ServerOptions) error {
	s := NewServer(opts)
	if opts.OnServerCreated != nil {
		opts.OnServerCreated(s)
	}
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
		case <-stop:
		}
	}()
	defer close(stop)
	defer s.closeAll()
	for {
		nc, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if tc, ok := nc.(*net.TCPConn); ok {
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(30 * time.Second)
		}
		go s.serveConn(nc)
	}
}

// ServeConn 处理一条新连接：先握手判定角色，再进入对应的转发循环。
func (s *Server) ServeConn(nc net.Conn) { s.serveConn(nc) }

func (s *Server) serveConn(nc net.Conn) {
	_ = nc.SetReadDeadline(time.Now().Add(handshakeTimeout))
	r := bufio.NewReaderSize(nc, 16<<10)
	line, err := readLimitedLine(r, MaxHandshakeBytes)
	if err != nil {
		_ = writeReply(nc, errorReply(CodeBadRequest, "握手读取失败: "+err.Error()))
		_ = nc.Close()
		return
	}
	var h hello
	if err := json.Unmarshal(line, &h); err != nil {
		_ = writeReply(nc, errorReply(CodeBadRequest, "握手格式非法"))
		_ = nc.Close()
		return
	}
	_ = nc.SetReadDeadline(time.Time{})
	switch h.Relay {
	case RoleAgent:
		s.serveAgent(nc, r, h)
	case RoleClient:
		s.serveClient(nc, r, h)
	default:
		_ = writeReply(nc, errorReply(CodeBadRequest, "未知的 relay 角色"))
		_ = nc.Close()
	}
}

func (s *Server) serveAgent(nc net.Conn, r *bufio.Reader, h hello) {
	roomName := strings.TrimSpace(h.Room)
	if !ValidRoom(roomName) {
		_ = writeReply(nc, errorReply(CodeBadRequest, "房间号需为 1–64 个字符，且不能包含换行"))
		_ = nc.Close()
		return
	}
	if !tokenMatches(s.opts.Token, h.Token) {
		_ = writeReply(nc, errorReply(CodeBadToken, "中继令牌不正确"))
		_ = nc.Close()
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = nc.Close()
		return
	}
	rm := s.rooms[roomName]
	if rm == nil {
		if len(s.rooms) >= s.maxRooms() {
			s.mu.Unlock()
			_ = writeReply(nc, errorReply(CodeRoomLimit, "中继房间数已达上限"))
			_ = nc.Close()
			return
		}
		rm = &room{name: roomName}
		s.rooms[roomName] = rm
	}
	if rm.clients == nil {
		rm.clients = map[*clientSide]struct{}{}
	}
	if rm.upReqs == nil {
		rm.upReqs = map[string]*upRoute{}
	}
	if rm.revReqs == nil {
		rm.revReqs = map[string]*revRoute{}
	}
	old := rm.agent
	now := time.Now()
	a := &agentSide{conn: nc, r: r, connectedAt: now}
	a.lastActive.Store(now.UnixNano())
	rm.agent = a
	// 电脑端切换/重连：旧电脑端未完成请求不会再有回包，给对应客户端回明确错误让其退出等待；
	// 旧电脑端的反向请求路由作废（新电脑端不认识这些 id）。
	var abandoned []*upRoute
	for _, rt := range rm.upReqs {
		abandoned = append(abandoned, rt)
	}
	rm.upReqs = map[string]*upRoute{}
	rm.revReqs = map[string]*revRoute{}
	s.mu.Unlock()

	// 同一房间电脑端重新上线：关掉旧电脑端连接，由旧连接的读循环自行收尾（不误删新连接）。
	if old != nil {
		old.close()
	}
	for _, rt := range abandoned {
		_ = sendRPCError(rt.c, rt.origID, "EUNAVAILABLE", "电脑端已切换或重连，请重新发送")
	}
	if err := a.writeReply(Reply{Relay: ReplyOK, Room: roomName}); err != nil {
		s.unregisterAgent(rm, a)
		return
	}
	s.logf("房间 %s：电脑端已上线", roomName)
	defer s.unregisterAgent(rm, a)
	for {
		line, err := readLimitedLine(a.r, MaxFrameBytes)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.logf("房间 %s：读取电脑端失败: %v", roomName, err)
			}
			return
		}
		if len(line) == 0 {
			continue
		}
		a.inFrames.Add(1)
		a.lastActive.Store(time.Now().UnixNano())
		s.deliverAgentFrame(rm, line)
	}
}

func sendRPCError(c *clientSide, id, code, msg string) error {
	raw, err := json.Marshal(&rpcFrame{V: 1, ID: id, E: &rpcFrameError{Code: code, Msg: msg}})
	if err != nil {
		return err
	}
	return c.writeLine(raw)
}

func (s *Server) clientSnapshotLocked(rm *room) []*clientSide {
	out := make([]*clientSide, 0, len(rm.clients))
	for c := range rm.clients {
		out = append(out, c)
	}
	return out
}

// targetClientLocked 选择接收反向请求的客户端：优先最近发起 prompt 的客户端，
// 其次最近接入的客户端；必须在持有 s.mu 时调用。
func (s *Server) targetClientLocked(rm *room) *clientSide {
	if rm.active != nil {
		if _, ok := rm.clients[rm.active]; ok {
			return rm.active
		}
	}
	if rm.lastJoin != nil {
		if _, ok := rm.clients[rm.lastJoin]; ok {
			return rm.lastJoin
		}
	}
	for c := range rm.clients {
		return c
	}
	return nil
}

// deliverAgentFrame 处理电脑端下行的一行：
//   - 事件 / 非 RPC 文本：广播给所有客户端；
//   - 反向请求（带 m 和 id）：只发给目标客户端并改写 id，记录回程路由；
//   - RPC 响应（无 m、有 id）：只发回发起该请求的客户端并还原原 id。
func (s *Server) deliverAgentFrame(rm *room, line []byte) {
	var f rpcFrame
	if err := json.Unmarshal(line, &f); err != nil || (f.M == "" && f.EV == "" && f.ID == "") {
		s.broadcastToClients(rm, line)
		return
	}
	if f.EV != "" {
		s.broadcastToClients(rm, line)
		return
	}
	if f.M != "" {
		s.mu.Lock()
		target := s.targetClientLocked(rm)
		if target == nil {
			s.mu.Unlock()
			return
		}
		out := line
		if f.ID != "" {
			rm.revSeq++
			newID := fmt.Sprintf("p%d-%s", rm.revSeq, f.ID)
			rm.revReqs[newID] = &revRoute{c: target, agentID: f.ID, method: f.M}
			f.ID = newID
			if raw, err := json.Marshal(&f); err == nil {
				out = raw
			}
		}
		s.mu.Unlock()
		if err := target.writeLine(out); err != nil {
			target.close()
		}
		return
	}
	// RPC 响应帧：只回给请求发起方，其它客户端收不到别人的响应。
	s.mu.Lock()
	rt, ok := rm.upReqs[f.ID]
	if ok {
		delete(rm.upReqs, f.ID)
	}
	if !ok || rt.c == nil {
		s.mu.Unlock()
		return
	}
	if _, alive := rm.clients[rt.c]; !alive {
		s.mu.Unlock()
		return
	}
	target := rt.c
	f.ID = rt.origID
	out := line
	if raw, err := json.Marshal(&f); err == nil {
		out = raw
	}
	s.mu.Unlock()
	if err := target.writeLine(out); err != nil {
		target.close()
	}
}

func (s *Server) broadcastToClients(rm *room, line []byte) {
	s.mu.Lock()
	targets := s.clientSnapshotLocked(rm)
	s.mu.Unlock()
	for _, c := range targets {
		if err := c.writeLine(line); err != nil {
			c.close()
		}
	}
}

func (s *Server) unregisterAgent(rm *room, a *agentSide) {
	var drop []*clientSide
	current := false
	s.mu.Lock()
	if rm.agent == a {
		current = true
		rm.agent = nil
		for c := range rm.clients {
			drop = append(drop, c)
		}
		rm.clients = map[*clientSide]struct{}{}
		rm.active = nil
		rm.lastJoin = nil
		rm.upReqs = map[string]*upRoute{}
		rm.revReqs = map[string]*revRoute{}
	}
	if rm.agent == nil && len(rm.clients) == 0 {
		if s.rooms[rm.name] == rm {
			delete(s.rooms, rm.name)
		}
	}
	s.mu.Unlock()
	a.close()
	for _, c := range drop {
		c.close()
	}
	if current {
		s.logf("房间 %s：电脑端已离线", rm.name)
	}
}

func (s *Server) serveClient(nc net.Conn, r *bufio.Reader, h hello) {
	roomName := strings.TrimSpace(h.Room)
	if !ValidRoom(roomName) {
		_ = writeReply(nc, errorReply(CodeBadRequest, "房间号需为 1–64 个字符，且不能包含换行"))
		_ = nc.Close()
		return
	}
	if !tokenMatches(s.opts.Token, h.Token) {
		_ = writeReply(nc, errorReply(CodeBadToken, "中继令牌不正确"))
		_ = nc.Close()
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = nc.Close()
		return
	}
	rm := s.rooms[roomName]
	if rm == nil || rm.agent == nil {
		s.mu.Unlock()
		_ = writeReply(nc, errorReply(CodeRoomNotFound,
			fmt.Sprintf("房间「%s」没有在线的电脑端，请先在电脑上启动 ada rpc --relay", roomName)))
		_ = nc.Close()
		return
	}
	if len(rm.clients) >= maxClientsPerRoom {
		s.mu.Unlock()
		_ = writeReply(nc, errorReply(CodeRoomLimit, "该房间同时连接的客户端数已达上限"))
		_ = nc.Close()
		return
	}
	if rm.clients == nil {
		rm.clients = map[*clientSide]struct{}{}
	}
	s.clientSeq++
	now := time.Now()
	c := &clientSide{conn: nc, r: r, seq: s.clientSeq, connectedAt: now}
	c.lastActive.Store(now.UnixNano())
	rm.clients[c] = struct{}{}
	rm.lastJoin = c
	online := len(rm.clients)
	s.mu.Unlock()

	if err := c.writeReply(Reply{Relay: ReplyPaired, Room: roomName}); err != nil {
		s.unregisterClient(rm, c)
		return
	}
	s.logf("房间 %s：客户端 #%d 已接入（当前共 %d 个在线）", roomName, c.seq, online)
	defer s.unregisterClient(rm, c)
	for {
		line, err := readLimitedLine(c.r, MaxFrameBytes)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.logf("房间 %s：读取客户端 #%d 失败: %v", roomName, c.seq, err)
			}
			return
		}
		if len(line) == 0 {
			continue
		}
		c.inFrames.Add(1)
		c.lastActive.Store(time.Now().UnixNano())
		if !s.forwardClientLine(rm, c, line) {
			return
		}
	}
}

// forwardClientLine 把客户端上行的一行按请求/响应类型路由给电脑端；返回 false 表示应断开该客户端。
func (s *Server) forwardClientLine(rm *room, c *clientSide, line []byte) bool {
	var f rpcFrame
	isJSON := json.Unmarshal(line, &f) == nil

	s.mu.Lock()
	a := rm.agent
	if a == nil {
		s.mu.Unlock()
		return false
	}
	if !isJSON || (f.M == "" && f.ID == "") {
		// 非 RPC 文本等：兼容旧版透明转发。
		s.mu.Unlock()
		return s.writeAgent(a, line)
	}
	if f.M != "" {
		// 客户端请求：改写为唯一 ID，确保多客户端并发请求互不串响应。
		out := line
		if f.ID != "" {
			upID := fmt.Sprintf("r%d-%s", c.seq, f.ID)
			rm.upReqs[upID] = &upRoute{c: c, origID: f.ID}
			f.ID = upID
			if raw, err := json.Marshal(&f); err == nil {
				out = raw
			}
		}
		if f.M == methodSessionPrompt {
			// 谁在发起提问，本轮后续的权限确认/提问表单就优先交给谁。
			rm.active = c
		}
		s.mu.Unlock()
		return s.writeAgent(a, out)
	}
	// 客户端响应（答复反向请求）：只放行路由到该客户端且尚未应答的请求，避免重复应答。
	rv, ok := rm.revReqs[f.ID]
	if ok {
		delete(rm.revReqs, f.ID)
	}
	if !ok || rv.c != c {
		s.mu.Unlock()
		return true // 迟到或重复应答直接吞掉，不影响连接
	}
	f.ID = rv.agentID
	out := line
	if raw, err := json.Marshal(&f); err == nil {
		out = raw
	}
	s.mu.Unlock()
	return s.writeAgent(a, out)
}

func (s *Server) writeAgent(a *agentSide, line []byte) bool {
	if err := a.writeLine(line); err != nil {
		a.close()
		return false
	}
	return true
}

func (s *Server) unregisterClient(rm *room, c *clientSide) {
	var cancels [][]byte
	var a *agentSide
	remaining := 0
	s.mu.Lock()
	if _, ok := rm.clients[c]; ok {
		delete(rm.clients, c)
	}
	if rm.active == c {
		rm.active = nil
	}
	// 该客户端尚未答复的反向请求要回取消结果给电脑端，避免 agent 一直卡在权限/提问上。
	for id, rv := range rm.revReqs {
		if rv.c != c {
			continue
		}
		delete(rm.revReqs, id)
		var body string
		switch rv.method {
		case "session.permission":
			body = `{"cancelled":true}`
		case "ask.request":
			body = `{"outcome":"cancelled"}`
		}
		if body != "" {
			if raw, err := json.Marshal(&rpcFrame{V: 1, ID: rv.agentID, R: json.RawMessage(body)}); err == nil {
				cancels = append(cancels, raw)
			}
		}
	}
	remaining = len(rm.clients)
	a = rm.agent
	if a == nil && remaining == 0 {
		if s.rooms[rm.name] == rm {
			delete(s.rooms, rm.name)
		}
	}
	s.mu.Unlock()
	c.close()
	if a != nil {
		for _, fr := range cancels {
			_ = a.writeLine(fr)
		}
	}
	s.logf("房间 %s：客户端 #%d 已断开（剩余 %d 个客户端，电脑端保持在线）", rm.name, c.seq, remaining)
}

func (s *Server) closeAll() {
	s.mu.Lock()
	s.closed = true
	var agents []*agentSide
	var clients []*clientSide
	for _, rm := range s.rooms {
		if rm.agent != nil {
			agents = append(agents, rm.agent)
		}
		for c := range rm.clients {
			clients = append(clients, c)
		}
	}
	s.rooms = map[string]*room{}
	s.mu.Unlock()
	for _, a := range agents {
		a.close()
	}
	for _, c := range clients {
		c.close()
	}
}
