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
	"time"
)

// ServerOptions 是中继服务的设置。
type ServerOptions struct {
	// Token 是中继访问令牌：非空时电脑端与手机端注册都必须带匹配的 token。
	Token string
	// MaxRooms 是同时保留的房间数上限（默认 256）。
	MaxRooms int
	// Logf 是诊断日志输出（可为 nil）。
	Logf func(format string, args ...any)
}

// Server 是中继服务：按房间配对一个电脑端与一个手机端，并逐行透传 RPC 帧。
type Server struct {
	opts   ServerOptions
	mu     sync.Mutex
	rooms  map[string]*room
	closed bool
}

type room struct {
	name   string
	agent  *agentSide
	client *clientSide
}

type agentSide struct {
	conn net.Conn
	r    *bufio.Reader
	mu   sync.Mutex
}

type clientSide struct {
	conn net.Conn
	r    *bufio.Reader
	mu   sync.Mutex
}

func (a *agentSide) writeLine(line []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.conn.Write(append(line, '\n'))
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
	_, err := c.conn.Write(append(line, '\n'))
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
	return &Server{opts: opts, rooms: map[string]*room{}}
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
	old := rm.agent
	a := &agentSide{conn: nc, r: r}
	rm.agent = a
	s.mu.Unlock()
	// 同一房间重新上线：关掉旧电脑端连接，由旧连接的读循环自行收尾（不误删新连接）。
	if old != nil {
		old.close()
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
		s.deliverToClient(rm, line)
	}
}

func (s *Server) deliverToClient(rm *room, line []byte) {
	s.mu.Lock()
	c := rm.client
	s.mu.Unlock()
	if c == nil {
		return // 手机没连上时电脑端的下行帧直接丢弃；RPC 只在请求后回复，不会丢状态
	}
	if err := c.writeLine(line); err != nil {
		c.close()
	}
}

func (s *Server) unregisterAgent(rm *room, a *agentSide) {
	var drop *clientSide
	current := false
	s.mu.Lock()
	if rm.agent == a {
		current = true
		rm.agent = nil
		drop = rm.client
		rm.client = nil
	}
	if rm.agent == nil && rm.client == nil {
		if s.rooms[rm.name] == rm {
			delete(s.rooms, rm.name)
		}
	}
	s.mu.Unlock()
	a.close()
	if drop != nil {
		drop.close()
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
	old := rm.client
	c := &clientSide{conn: nc, r: r}
	rm.client = c
	s.mu.Unlock()
	if old != nil {
		old.close()
	}
	if err := c.writeReply(Reply{Relay: ReplyPaired, Room: roomName}); err != nil {
		s.unregisterClient(rm, c)
		return
	}
	s.logf("房间 %s：手机端已接入", roomName)
	defer s.unregisterClient(rm, c)
	for {
		line, err := readLimitedLine(c.r, MaxFrameBytes)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.logf("房间 %s：读取手机端失败: %v", roomName, err)
			}
			return
		}
		if len(line) == 0 {
			continue
		}
		s.mu.Lock()
		a := rm.agent
		s.mu.Unlock()
		if a == nil {
			return
		}
		if err := a.writeLine(line); err != nil {
			a.close()
			return
		}
	}
}

func (s *Server) unregisterClient(rm *room, c *clientSide) {
	current := false
	s.mu.Lock()
	if rm.client == c {
		current = true
		rm.client = nil
	}
	if rm.agent == nil && rm.client == nil {
		if s.rooms[rm.name] == rm {
			delete(s.rooms, rm.name)
		}
	}
	s.mu.Unlock()
	c.close()
	if current {
		s.logf("房间 %s：手机端已断开（电脑端保持在线）", rm.name)
	}
}

func (s *Server) closeAll() {
	s.mu.Lock()
	s.closed = true
	agents := make([]*agentSide, 0, len(s.rooms))
	clients := make([]*clientSide, 0, len(s.rooms))
	for _, rm := range s.rooms {
		if rm.agent != nil {
			agents = append(agents, rm.agent)
		}
		if rm.client != nil {
			clients = append(clients, rm.client)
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
