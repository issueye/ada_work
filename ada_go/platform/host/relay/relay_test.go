package relay

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func startTestRelay(t *testing.T, opts ServerOptions) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ServeTCP(ctx, ln, opts)
	}()
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
		<-done
	})
	return ln.Addr().String()
}

func readLineEP(t *testing.T, ep *Endpoint, br *bufio.Reader) string {
	t.Helper()
	_ = ep.SetDeadline(time.Now().Add(3 * time.Second))
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("读取中继帧失败: %v", err)
	}
	_ = ep.SetDeadline(time.Time{})
	return strings.TrimRight(line, "\r\n")
}

func TestRelayPairsForwardsAndAllowsReconnect(t *testing.T) {
	addr := startTestRelay(t, ServerOptions{Token: "rtok"})
	ctx := context.Background()

	agent, err := DialAgent(ctx, addr, "room-1", "rtok")
	if err != nil {
		t.Fatalf("电脑端注册失败: %v", err)
	}
	defer agent.Close()
	ar := bufio.NewReader(agent)

	client, err := DialClient(ctx, addr, "room-1", "rtok")
	if err != nil {
		t.Fatalf("手机端接入失败: %v", err)
	}
	if _, err := client.Write([]byte("hello-from-phone\n")); err != nil {
		t.Fatal(err)
	}
	if got := readLineEP(t, agent, ar); got != "hello-from-phone" {
		t.Fatalf("电脑端收到 %q", got)
	}
	if _, err := agent.Write([]byte("reply-from-pc\n")); err != nil {
		t.Fatal(err)
	}
	cr := bufio.NewReader(client)
	if got := readLineEP(t, client, cr); got != "reply-from-pc" {
		t.Fatalf("手机端收到 %q", got)
	}

	// 手机断开后电脑端保持在线，新手机可重新接入。
	_ = client.Close()
	deadline := time.Now().Add(3 * time.Second)
	var client2 *Endpoint
	for {
		client2, err = DialClient(ctx, addr, "room-1", "rtok")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("手机端重连失败: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer client2.Close()
	if _, err := client2.Write([]byte("second-session\n")); err != nil {
		t.Fatal(err)
	}
	if got := readLineEP(t, agent, ar); got != "second-session" {
		t.Fatalf("电脑端第二次收到 %q", got)
	}
}

func TestRelayRejectsBadHandshakes(t *testing.T) {
	addr := startTestRelay(t, ServerOptions{Token: "rtok"})
	ctx := context.Background()

	// 错误令牌。
	if _, err := DialAgent(ctx, addr, "room-x", "wrong"); !isCode(err, CodeBadToken) {
		t.Fatalf("电脑端令牌错误应返回 bad_token，实际 %v", err)
	}
	// 空房间号。
	if _, err := DialAgent(ctx, addr, "  ", "rtok"); !isCode(err, CodeBadRequest) {
		t.Fatalf("空房间应返回 bad_request，实际 %v", err)
	}
	// 房间没有电脑端。
	if _, err := DialClient(ctx, addr, "ghost", "rtok"); !isCode(err, CodeRoomNotFound) {
		t.Fatalf("无电脑端应返回 room_not_found，实际 %v", err)
	}
	// 手机端令牌错误。
	agent, err := DialAgent(ctx, addr, "room-y", "rtok")
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	if _, err := DialClient(ctx, addr, "room-y", "bad"); !isCode(err, CodeBadToken) {
		t.Fatalf("手机端令牌错误应返回 bad_token，实际 %v", err)
	}
	// 同一房间新电脑端上线会顶掉旧连接。
	agent2, err := DialAgent(ctx, addr, "room-y", "rtok")
	if err != nil {
		t.Fatalf("同房间重新注册失败: %v", err)
	}
	defer agent2.Close()
	_ = agent.SetDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 16)
	if _, err := agent.Read(buf); err == nil {
		t.Fatal("旧电脑端连接应被关闭")
	}
	// 房间数上限。
	addr2 := startTestRelay(t, ServerOptions{Token: "t", MaxRooms: 1})
	a1, err := DialAgent(ctx, addr2, "only", "t")
	if err != nil {
		t.Fatal(err)
	}
	defer a1.Close()
	if _, err := DialAgent(ctx, addr2, "second", "t"); !isCode(err, CodeRoomLimit) {
		t.Fatalf("超出房间数应返回 room_limit，实际 %v", err)
	}
	// 地址归一：省略端口补 17900。
	if got, err := NormalizeAddr("relay.example.com"); err != nil || got != "relay.example.com:17900" {
		t.Fatalf("NormalizeAddr 不符: %q %v", got, err)
	}
	if got, _ := NormalizeAddr("127.0.0.1:18000"); got != "127.0.0.1:18000" {
		t.Fatalf("带端口地址被改写: %q", got)
	}
}

func isCode(err error, code string) bool {
	var re *Error
	return errors.As(err, &re) && re.Code == code
}

// TestRunAgentServesAcrossClientReconnects 验证 RunAgent 在手机多次接入之间保持房间在线。
func TestRunAgentServesAcrossClientReconnects(t *testing.T) {
	addr := startTestRelay(t, ServerOptions{Token: "rtok"})
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{}, 4)
	runErr := make(chan error, 1)
	go func() {
		runErr <- RunAgent(ctx, AgentOptions{Addr: addr, Room: "desk", Token: "rtok"}, func(conn io.ReadWriteCloser) error {
			served <- struct{}{}
			defer conn.Close()
			r := bufio.NewReader(conn)
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return nil
				}
				if _, err := conn.Write([]byte("echo:" + line)); err != nil {
					return nil
				}
			}
		})
	}()
	defer func() {
		cancel()
		select {
		case <-runErr:
		case <-time.After(3 * time.Second):
			t.Fatal("RunAgent 未随 ctx 退出")
		}
	}()

	dial := func() *Endpoint {
		deadline := time.Now().Add(4 * time.Second)
		for {
			ep, err := DialClient(context.Background(), addr, "desk", "rtok")
			if err == nil {
				return ep
			}
			if time.Now().After(deadline) {
				t.Fatalf("等待电脑端上线超时: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	c1 := dial()
	if _, err := c1.Write([]byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if got := readLineEP(t, c1, bufio.NewReader(c1)); got != "echo:one" {
		t.Fatalf("第一次转发不符: %q", got)
	}
	_ = c1.Close()

	// 手机断开后再次接入，房间仍在线且无需电脑端重启。
	time.Sleep(50 * time.Millisecond)
	c2 := dial()
	defer c2.Close()
	if _, err := c2.Write([]byte("two\n")); err != nil {
		t.Fatal(err)
	}
	if got := readLineEP(t, c2, bufio.NewReader(c2)); got != "echo:two" {
		t.Fatalf("第二次转发不符: %q", got)
	}
	select {
	case <-served:
	default:
		t.Fatal("RunAgent 应调用过 serve")
	}
}

func TestRunAgentReturnsOnRejectedToken(t *testing.T) {
	addr := startTestRelay(t, ServerOptions{Token: "good"})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := RunAgent(ctx, AgentOptions{Addr: addr, Room: "desk", Token: "bad"}, func(io.ReadWriteCloser) error {
		t.Error("被拒绝时不应调用 serve")
		return nil
	})
	var re *Error
	if !errors.As(err, &re) || re.Code != CodeBadToken {
		t.Fatalf("应返回 bad_token 错误，实际 %v", err)
	}
}
