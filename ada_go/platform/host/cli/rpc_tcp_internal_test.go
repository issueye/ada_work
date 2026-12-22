package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

type rpcProbe struct {
	conn net.Conn
	r    *bufio.Reader
}

func dialProbe(t *testing.T, addr string) *rpcProbe {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("连接 %s 失败: %v", addr, err)
	}
	return &rpcProbe{conn: c, r: bufio.NewReaderSize(c, 1<<20)}
}

func (p *rpcProbe) call(t *testing.T, id, method string, params any) map[string]json.RawMessage {
	t.Helper()
	frame := map[string]any{"v": 1, "id": id, "m": method}
	if params != nil {
		frame["p"] = params
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := p.conn.Write(append(raw, '\n')); err != nil {
		t.Fatalf("写帧失败: %v", err)
	}
	for {
		line, err := p.r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("读响应失败: %v", err)
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(line, &m) != nil {
			continue // 忽略无关事件帧
		}
		var gotID string
		if json.Unmarshal(m["id"], &gotID) == nil && gotID == id {
			return m
		}
	}
}

func (p *rpcProbe) close() { _ = p.conn.Close() }

// TestRPCListenTCPAuthAndSession 走真实 TCP 监听的完整链路:无令牌 hello 被拒,
// 带令牌 hello 成功后可创建/列出会话;取消上下文后监听退出。
func TestRPCListenTCPAuthAndSession(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("../../.."); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(cwd) }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, errOut := &syncBuffer{}, &syncBuffer{}
	done := make(chan int, 1)
	go func() {
		done <- cmdRPCContext(ctx, []string{
			"-preset", "examples/rpc/rpc.preset.json",
			"-listen", "127.0.0.1:0", "-token", "s3cret",
		}, nil, out, errOut)
	}()

	re := regexp.MustCompile(`tcp://([^\s]+)`)
	var addr string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if m := re.FindStringSubmatch(out.String()); len(m) == 2 {
			addr = m[1]
			break
		}
		select {
		case code := <-done:
			t.Fatalf("服务提前退出 code=%d err=%s", code, errOut.String())
		default:
		}
		time.Sleep(30 * time.Millisecond)
	}
	if addr == "" {
		t.Fatalf("没有等到监听地址: out=%q err=%q", out.String(), errOut.String())
	}

	// 1) 无令牌 hello 必须返回认证错误。
	bad := dialProbe(t, addr)
	resp := bad.call(t, "h1", "hello", map[string]any{"clientName": "probe"})
	var e struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(resp["e"], &e); err != nil || e.Code != "EAUTH" {
		bad.close()
		t.Fatalf("无令牌 hello 应返回 EAUTH, 实际: %s", resp)
	}
	bad.close()

	// 2) 单连接模型:等上一个连接释放后重试,直到带令牌 hello 成功。
	var ok *rpcProbe
	for time.Now().Before(time.Now().Add(5 * time.Second)) {
		p := dialProbe(t, addr)
		r := p.call(t, "h2", "hello", map[string]any{"clientName": "probe", "token": "s3cret"})
		var reply struct {
			Server string `json:"server"`
		}
		if json.Unmarshal(r["r"], &reply) == nil && reply.Server == "ada" {
			ok = p
			break
		}
		p.close()
		time.Sleep(60 * time.Millisecond)
	}
	if ok == nil {
		t.Fatalf("带令牌 hello 未成功: err=%s", errOut.String())
	}
	defer ok.close()

	created := ok.call(t, "c1", "session.create", map[string]any{"title": "mobile"})
	var sess struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created["r"], &sess); err != nil || sess.ID == "" {
		t.Fatalf("session.create 失败: %s", created)
	}
	list := ok.call(t, "l1", "session.list", map[string]any{})
	if !strings.Contains(string(list["r"]), sess.ID) {
		t.Fatalf("session.list 应包含新会话: %s", list["r"])
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("取消后退出码应为 0, 实际 %d err=%s", code, errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("取消上下文后监听没有退出")
	}
}

func TestRPCListenRemoteRequiresToken(t *testing.T) {
	if err := requireTokenForRemote("0.0.0.0:17890", ""); err == nil {
		t.Fatal("监听所有网卡无令牌应拒绝")
	}
	if err := requireTokenForRemote("192.168.1.5:17890", ""); err == nil {
		t.Fatal("监听局域网地址无令牌应拒绝")
	}
	if err := requireTokenForRemote("127.0.0.1:17890", ""); err != nil {
		t.Fatalf("回环地址可无令牌: %v", err)
	}
	if err := requireTokenForRemote("0.0.0.0:17890", "x"); err != nil {
		t.Fatalf("带令牌可监听所有网卡: %v", err)
	}
}
