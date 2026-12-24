// Package relay 实现「电脑端与手机端都主动连中继」的 RPC 透传。
//
// 它只负责把两端的 RPC 帧按行转发，不解析控制协议：
//
//	电脑端 ada rpc --relay 地址 --room 房间 -token 令牌
//	            │ 主动 TCP 连接，发送 {"relay":"agent","room":…,"token":…}
//	            ▼
//	      中继服务 ada relay -listen 地址 -token 令牌
//	            ▲ 手机主动 TCP 连接，发送 {"relay":"client","room":…,"token":…}
//	手机 ada_mobile「中继模式」
//
// 中继先按一行 JSON 完成注册/配对握手，之后进入逐行转发。电脑端连接在手机断开后保持在线；
// 同一房间只保留最新的一台电脑，但允许多个手机/网页客户端同时在线：客户端请求 ID 经中继
// 改写路由（响应只回给发起方），事件广播给所有客户端，权限/提问反向请求交给发起方客户端。
package relay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// 握手里的角色名。
const (
	RoleAgent  = "agent"
	RoleClient = "client"
)

// 中继回应的状态。
const (
	ReplyOK     = "ok"
	ReplyPaired = "paired"
	ReplyError  = "error"
)

// 错误码。
const (
	CodeBadRequest   = "bad_request"
	CodeBadToken     = "bad_token"
	CodeRoomNotFound = "room_not_found"
	CodeRoomLimit    = "room_limit"
)

const (
	// DefaultPort 是中继服务默认端口（中继地址省略端口时补它）。
	DefaultPort = "17900"
	// MaxHandshakeBytes 是握手单行上限。
	MaxHandshakeBytes = 8 << 10
	// MaxFrameBytes 是透传单行上限，与 control-rpc 的 8 MiB 帧上限一致。
	MaxFrameBytes = 8 << 20
	// MaxRoomRunes 是房间号最大长度。
	MaxRoomRunes = 64

	dialTimeout      = 6 * time.Second
	handshakeTimeout = 8 * time.Second
)

// Error 是中继在握手阶段返回的拒绝原因（令牌错误、房间不存在等）。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// IsRejected 报告错误是否来自中继的明确拒绝（重试无意义，如令牌错误）。
func IsRejected(err error) bool {
	var re *Error
	return errors.As(err, &re)
}

// hello 是客户端/电脑端发给中继的注册帧。
type hello struct {
	Relay string `json:"relay"`
	Room  string `json:"room,omitempty"`
	Token string `json:"token,omitempty"`
}

// Reply 是中继的握手回应。
type Reply struct {
	Relay   string `json:"relay"`
	Room    string `json:"room,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// Endpoint 是握手完成后的连接：读走 bufio 缓冲（避免握手时多读的字节丢失），
// 写直接落到 TCP 连接。
type Endpoint struct {
	conn net.Conn
	r    *bufio.Reader
}

func (e *Endpoint) Read(p []byte) (int, error)  { return e.r.Read(p) }
func (e *Endpoint) Write(p []byte) (int, error) { return e.conn.Write(p) }
func (e *Endpoint) Close() error                { return e.conn.Close() }

// SetDeadline 设置读写超时；测试用来模拟对端失联。
func (e *Endpoint) SetDeadline(t time.Time) error { return e.conn.SetDeadline(t) }

// NormalizeAddr 把中继地址归一成 [tcp://|tls://]host:port：省略端口补 DefaultPort，
// 裸 tcp:// 会去掉，tls:// 保留在结果里供拨号端启用 TLS。
func NormalizeAddr(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	scheme := ""
	if strings.HasPrefix(raw, "tls://") {
		scheme = "tls://"
		raw = strings.TrimPrefix(raw, "tls://")
	} else {
		raw = strings.TrimPrefix(raw, "tcp://")
	}
	if raw == "" {
		return "", errors.New("中继地址不能为空")
	}
	normalized := func(addr string) (string, error) {
		if scheme == "tls://" {
			return scheme + addr, nil
		}
		return addr, nil
	}
	if _, _, err := net.SplitHostPort(raw); err == nil {
		return normalized(raw)
	}
	if !strings.Contains(raw, ":") {
		return normalized(net.JoinHostPort(raw, DefaultPort))
	}
	if ip := net.ParseIP(strings.Trim(raw, "[]")); ip != nil {
		return normalized(net.JoinHostPort(strings.Trim(raw, "[]"), DefaultPort))
	}
	return "", fmt.Errorf("中继地址格式应为 host:port（收到 %q）", raw)
}

// ValidRoom 判断房间号是否合法：1–64 个字符、不含换行/控制字符。
func ValidRoom(room string) bool {
	room = strings.TrimSpace(room)
	if room == "" || len([]rune(room)) > MaxRoomRunes {
		return false
	}
	return !strings.ContainsAny(room, "\r\n\x00")
}

func tokenMatches(want, got string) bool {
	if want == "" {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// DialAgent 连接中继并以「电脑端」身份注册房间；被中继拒绝时返回 *Error。
func DialAgent(ctx context.Context, addr, room, token string) (*Endpoint, error) {
	return dialRole(ctx, addr, RoleAgent, room, token)
}

// DialClient 连接中继并以「手机端」身份请求接入房间；被中继拒绝时返回 *Error。
func DialClient(ctx context.Context, addr, room, token string) (*Endpoint, error) {
	return dialRole(ctx, addr, RoleClient, room, token)
}

func dialRole(ctx context.Context, addr, role, room, token string) (*Endpoint, error) {
	return dialRoleTLS(ctx, addr, role, room, token, nil)
}

// dialRoleTLS 的 tlsConfig 仅用于测试注入受信任的根证书；线上始终走系统根证书。
func dialRoleTLS(ctx context.Context, addr, role, room, token string, tlsConfig *tls.Config) (*Endpoint, error) {
	room = strings.TrimSpace(room)
	if !ValidRoom(room) {
		return nil, &Error{Code: CodeBadRequest, Message: "房间号需为 1–64 个字符，且不能包含换行"}
	}
	target, err := NormalizeAddr(addr)
	if err != nil {
		return nil, err
	}
	secure := strings.HasPrefix(target, "tls://")
	hostPort := strings.TrimPrefix(target, "tls://")
	d := net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	nc, err := d.DialContext(ctx, "tcp", hostPort)
	if err != nil {
		return nil, err
	}
	if tc, ok := nc.(*net.TCPConn); ok {
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}
	_ = nc.SetDeadline(time.Now().Add(handshakeTimeout))
	if secure {
		host, _, splitErr := net.SplitHostPort(hostPort)
		if splitErr != nil {
			_ = nc.Close()
			return nil, splitErr
		}
		cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		if tlsConfig != nil {
			cfg = tlsConfig.Clone()
			cfg.ServerName = host
			if cfg.MinVersion == 0 {
				cfg.MinVersion = tls.VersionTLS12
			}
		}
		tc := tls.Client(nc, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = nc.Close()
			return nil, fmt.Errorf("中继 TLS 握手失败: %w", err)
		}
		nc = tc
	}
	line, err := encodeHello(role, room, token)
	if err != nil {
		_ = nc.Close()
		return nil, err
	}
	if _, err := nc.Write(line); err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("发送中继握手失败: %w", err)
	}
	r := bufio.NewReaderSize(nc, 16<<10)
	repLine, err := readLimitedLine(r, MaxHandshakeBytes)
	if err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("读取中继回应失败: %w", err)
	}
	var rep Reply
	if err := json.Unmarshal(repLine, &rep); err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("中继回应格式非法: %w", err)
	}
	want := ReplyOK
	if role == RoleClient {
		want = ReplyPaired
	}
	if rep.Relay == ReplyError {
		_ = nc.Close()
		return nil, &Error{Code: rep.Code, Message: rep.Message}
	}
	if rep.Relay != want {
		_ = nc.Close()
		return nil, fmt.Errorf("中继回应意外: %q", rep.Relay)
	}
	_ = nc.SetDeadline(time.Time{})
	return &Endpoint{conn: nc, r: r}, nil
}

func encodeHello(role, room, token string) ([]byte, error) {
	raw, err := json.Marshal(hello{Relay: role, Room: room, Token: token})
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// readLimitedLine 读一行（去掉行尾换行），超过 limit 字节返回错误。
func readLimitedLine(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > limit+1 {
			return nil, fmt.Errorf("单行超过上限 %d 字节", limit)
		}
		switch err {
		case nil:
			return bytes.TrimRight(buf, "\r\n"), nil
		case bufio.ErrBufferFull:
			continue
		default:
			if errors.Is(err, io.EOF) && len(buf) > 0 {
				return bytes.TrimRight(buf, "\r\n"), nil
			}
			return nil, err
		}
	}
}

func writeReply(w io.Writer, rep Reply) error {
	raw, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	_, err = w.Write(append(raw, '\n'))
	return err
}

func errorReply(code, msg string) Reply {
	return Reply{Relay: ReplyError, Code: code, Message: msg}
}
