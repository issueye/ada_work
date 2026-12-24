package tts

// 纯标准库 RFC 6455 WebSocket 客户端：供 Edge TTS 使用，避免为单一协议
// 引入额外第三方依赖。客户端发送帧一律按规范掩码；支持分片重组、ping/pong
// 与 close 帧；ctx 取消时直接关闭底层连接打断阻塞读取。

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type wsClient struct {
	conn net.Conn
	r    *bufio.Reader
	wmu  sync.Mutex
}

// dialWS 建立 WebSocket 连接；握手被拒绝时返回 HTTP 状态码、响应头（供时钟偏差校准）与错误。
func dialWS(ctx context.Context, rawURL string, headers map[string]string, timeout time.Duration) (*wsClient, int, http.Header, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, 0, nil, err
	}
	secure := u.Scheme == "wss"
	if !secure && u.Scheme != "ws" {
		return nil, 0, nil, fmt.Errorf("不支持的 WebSocket 协议: %s", u.Scheme)
	}
	port := u.Port()
	if port == "" {
		if secure {
			port = "443"
		} else {
			port = "80"
		}
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	d := net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	// 国内 5G IPv6 访问微软语音节点常被链路重置，优先走 IPv4（tcp4），
	// IPv4 不可达（如纯 IPv6 网络）再回退双栈 tcp。TLS 握手用 HandshakeContext
	// 支持 ctx 取消，避免 Stop 后仍卡在握手里。
	dialNet := func(network string) (net.Conn, error) {
		if !secure {
			return d.DialContext(ctx, network, addr)
		}
		raw, derr := d.DialContext(ctx, network, addr)
		if derr != nil {
			return nil, derr
		}
		_ = raw.SetDeadline(time.Now().Add(timeout))
		tconn := tls.Client(raw, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12})
		if herr := tconn.HandshakeContext(ctx); herr != nil {
			_ = raw.Close()
			return nil, herr
		}
		_ = raw.SetDeadline(time.Time{})
		return tconn, nil
	}
	var nc net.Conn
	nc, err = dialNet("tcp4")
	if err != nil && ctx.Err() == nil {
		nc, err = dialNet("tcp")
	}
	if err != nil {
		return nil, 0, nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(deadline)
	} else {
		_ = nc.SetDeadline(time.Now().Add(timeout))
	}

	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)
	path := u.RequestURI()
	var req strings.Builder
	req.WriteString("GET " + path + " HTTP/1.1\r\n")
	req.WriteString("Host: " + u.Host + "\r\n")
	req.WriteString("Upgrade: websocket\r\nConnection: Upgrade\r\n")
	req.WriteString("Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + wsKey + "\r\n")
	for k, v := range headers {
		// 由本函数托管的握手头不允许外部覆盖，防重复头导致 400。
		lk := strings.ToLower(k)
		if lk == "host" || lk == "upgrade" || lk == "connection" || lk == "sec-websocket-key" || lk == "sec-websocket-version" {
			continue
		}
		req.WriteString(k + ": " + v + "\r\n")
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(nc, req.String()); err != nil {
		_ = nc.Close()
		return nil, 0, nil, err
	}
	br := bufio.NewReader(nc)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = nc.Close()
		return nil, 0, nil, fmt.Errorf("WebSocket 握手读取失败: %w", err)
	}
	parts := strings.SplitN(strings.TrimSpace(statusLine), " ", 3)
	if len(parts) < 2 {
		_ = nc.Close()
		return nil, 0, nil, fmt.Errorf("WebSocket 响应格式异常: %q", statusLine)
	}
	code, _ := strconv.Atoi(parts[1])
	respHeader := http.Header{}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = nc.Close()
			return nil, 0, nil, fmt.Errorf("WebSocket 响应头读取失败: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			respHeader.Add(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	if code != http.StatusSwitchingProtocols {
		// 读取少量错误体，失败不影响返回状态码。
		if n, _ := strconv.Atoi(respHeader.Get("Content-Length")); n > 0 && n < 8192 {
			_, _ = io.CopyN(io.Discard, br, int64(n))
		}
		_ = nc.Close()
		return nil, code, respHeader, fmt.Errorf("WebSocket 握手被拒绝（HTTP %d）", code)
	}
	wantAccept := func() string {
		h := sha1.Sum([]byte(wsKey + wsGUID))
		return base64.StdEncoding.EncodeToString(h[:])
	}()
	if got := respHeader.Get("Sec-WebSocket-Accept"); got != "" && got != wantAccept {
		_ = nc.Close()
		return nil, 0, nil, errors.New("WebSocket Sec-WebSocket-Accept 校验失败")
	}
	_ = nc.SetDeadline(time.Time{})
	return &wsClient{conn: nc, r: br}, code, respHeader, nil
}

func (w *wsClient) SetReadDeadline(t time.Time) error { return w.conn.SetReadDeadline(t) }

func (w *wsClient) Close() error {
	_ = w.writeFrame(0x8, []byte{0x03, 0xe8})
	return w.conn.Close()
}

func (w *wsClient) WriteText(text string) error { return w.writeFrame(0x1, []byte(text)) }

func (w *wsClient) writeFrame(opcode byte, payload []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	n := len(payload)
	hdr := make([]byte, 0, 14)
	hdr = append(hdr, 0x80|(opcode&0x0f))
	switch {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(hdr, ext[:]...)
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	hdr = append(hdr, mask[:]...)
	masked := make([]byte, n)
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	_, err := w.conn.Write(append(hdr, masked...))
	return err
}

// readMessage 读取一条完整数据消息（自动处理 ping/pong 与分片重组）；关闭帧返回 io.EOF。
func (w *wsClient) readMessage(maxBytes int) (byte, []byte, error) {
	var msgOpcode byte
	var buf []byte
	started := false
	for {
		h := make([]byte, 2)
		if _, err := io.ReadFull(w.r, h); err != nil {
			return 0, nil, err
		}
		fin := h[0]&0x80 != 0
		opcode := h[0] & 0x0f
		masked := h[1]&0x80 != 0
		length := uint64(h[1] & 0x7f)
		switch length {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(w.r, b[:]); err != nil {
				return 0, nil, err
			}
			length = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(w.r, b[:]); err != nil {
				return 0, nil, err
			}
			length = binary.BigEndian.Uint64(b[:])
		}
		if length > uint64(maxBytes) || uint64(len(buf))+length > uint64(maxBytes) {
			return 0, nil, errors.New("WebSocket 消息超过大小上限")
		}
		var maskKey [4]byte
		if masked {
			if _, err := io.ReadFull(w.r, maskKey[:]); err != nil {
				return 0, nil, err
			}
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(w.r, payload); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= maskKey[i%4]
			}
		}
		switch opcode {
		case 0x8: // close
			_ = w.writeFrame(0x8, payload)
			return 0, nil, io.EOF
		case 0x9: // ping
			_ = w.writeFrame(0xa, payload)
			continue
		case 0xa: // pong
			continue
		case 0x0: // continuation
			if !started {
				return 0, nil, errors.New("收到无起始帧的分片")
			}
			buf = append(buf, payload...)
		case 0x1, 0x2:
			if started {
				return 0, nil, errors.New("分片未完成又收到新消息")
			}
			started = true
			msgOpcode = opcode
			buf = append(buf, payload...)
		default:
			return 0, nil, fmt.Errorf("未知 WebSocket 操作码: %d", opcode)
		}
		if fin && started {
			return msgOpcode, buf, nil
		}
	}
}
