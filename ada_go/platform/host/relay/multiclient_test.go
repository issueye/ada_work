package relay

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

type rpcPair struct {
	ep *Endpoint
	c  *wire.Conn
}

func dialWireClient(t *testing.T, ctx context.Context, addr, room, token string, onUpdate func(string)) (*rpcPair, *int32) {
	t.Helper()
	ep, err := DialClient(ctx, addr, room, token)
	if err != nil {
		t.Fatalf("客户端接入失败: %v", err)
	}
	c := wire.NewConn(ctx, ep, ep)
	permCount := new(int32)
	c.SetRequestHandler(func(ctx context.Context, m string, p json.RawMessage) (json.RawMessage, error) {
		switch m {
		case "session.permission":
			atomic.AddInt32(permCount, 1)
			return json.Marshal(map[string]any{"optionId": "allow_once"})
		case "ask.request":
			atomic.AddInt32(permCount, 1)
			return json.Marshal(map[string]any{"outcome": "answered"})
		}
		return json.Marshal(map[string]any{"ok": true})
	})
	if onUpdate != nil {
		c.SetEventHandler(func(ev string, payload json.RawMessage) {
			if ev == wire.EventUpdate {
				onUpdate(string(payload))
			}
		})
	}
	go func() { _ = c.Serve() }()
	t.Cleanup(func() {
		_ = c.Close()
		_ = ep.Close()
	})
	return &rpcPair{ep: ep, c: c}, permCount
}

func (p *rpcPair) closeBoth() {
	_ = p.c.Close()
	_ = p.ep.Close()
}

func TestRelayMultipleClientsCoexistAndIsolateResponses(t *testing.T) {
	addr := startTestRelay(t, ServerOptions{Token: "rtok"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	agentEP, err := DialAgent(ctx, addr, "multi", "rtok")
	if err != nil {
		t.Fatalf("电脑端注册失败: %v", err)
	}
	defer agentEP.Close()

	agentConn := wire.NewConn(ctx, agentEP, agentEP)
	defer agentConn.Close()
	agentConn.SetRequestHandler(func(ctx context.Context, m string, p json.RawMessage) (json.RawMessage, error) {
		var body map[string]string
		_ = json.Unmarshal(p, &body)
		return json.Marshal(map[string]string{"echo": body["tag"], "gotMethod": m})
	})
	go func() { _ = agentConn.Serve() }()

	var ev1, ev2 atomic.Int32
	c1, _ := dialWireClient(t, ctx, addr, "multi", "rtok", func(string) { ev1.Add(1) })
	c2, _ := dialWireClient(t, ctx, addr, "multi", "rtok", func(string) { ev2.Add(1) })

	// c2 接入后 c1 不能掉线、不能被顶下线。
	select {
	case <-c1.c.Done():
		t.Fatal("第二个客户端接入后第一个客户端被踢下线")
	case <-time.After(100 * time.Millisecond):
	}

	// 两端并发用同一个本地请求 ID（wire 都生成 c-1）发起请求，响应必须各回各家。
	var r1, r2 map[string]string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		raw, err := c1.c.Request(ctx, "session.list", map[string]string{"tag": "from-c1"})
		if err != nil {
			t.Errorf("c1 请求失败: %v", err)
			return
		}
		_ = json.Unmarshal(raw, &r1)
	}()
	go func() {
		defer wg.Done()
		raw, err := c2.c.Request(ctx, "session.list", map[string]string{"tag": "from-c2"})
		if err != nil {
			t.Errorf("c2 请求失败: %v", err)
			return
		}
		_ = json.Unmarshal(raw, &r2)
	}()
	wg.Wait()
	if r1["echo"] != "from-c1" || r2["echo"] != "from-c2" {
		t.Fatalf("响应串台或丢失: r1=%v r2=%v", r1, r2)
	}

	// 事件广播给两个客户端。
	if err := agentConn.Emit(wire.EventUpdate, map[string]string{"hello": "all"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (ev1.Load() == 0 || ev2.Load() == 0) {
		time.Sleep(10 * time.Millisecond)
	}
	if ev1.Load() == 0 || ev2.Load() == 0 {
		t.Fatalf("事件未广播到所有客户端: ev1=%d ev2=%d", ev1.Load(), ev2.Load())
	}
}

func TestRelayReverseRequestsOnlyGoToInitiatorAndAutoCancelOnClose(t *testing.T) {
	addr := startTestRelay(t, ServerOptions{Token: "rtok"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	agentEP, err := DialAgent(ctx, addr, "rev", "rtok")
	if err != nil {
		t.Fatal(err)
	}
	defer agentEP.Close()

	agentConn := wire.NewConn(ctx, agentEP, agentEP)
	defer agentConn.Close()
	agentConn.SetRequestHandler(func(ctx context.Context, m string, p json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(map[string]any{"ok": true})
	})
	go func() { _ = agentConn.Serve() }()

	c1, perms1 := dialWireClient(t, ctx, addr, "rev", "rtok", nil)
	c2, perms2 := dialWireClient(t, ctx, addr, "rev", "rtok", nil)

	// c2 最后接入（lastJoin=c2）；c1 发起 prompt 后权限请求只发给 c1，c2 收不到。
	if _, err := c1.c.Request(ctx, "session.prompt", map[string]string{"sessionId": "s1", "text": "hi"}); err != nil {
		t.Fatalf("c1 prompt 请求失败: %v", err)
	}
	permRaw, err := agentConn.Request(ctx, "session.permission", map[string]any{"sessionId": "s1", "tool": "run_shell"})
	if err != nil || !strings.Contains(string(permRaw), "allow_once") {
		t.Fatalf("权限请求失败: %s %v", permRaw, err)
	}
	if atomic.LoadInt32(perms1) != 1 || atomic.LoadInt32(perms2) != 0 {
		t.Fatalf("权限请求应只发给发起方 c1: perms1=%d perms2=%d", *perms1, *perms2)
	}

	// c2 发起一轮后，权限请求改投给 c2，不再打扰 c1。
	if _, err := c2.c.Request(ctx, "session.prompt", map[string]string{"sessionId": "s1", "text": "from c2"}); err != nil {
		t.Fatalf("c2 prompt 请求失败: %v", err)
	}
	if _, err := agentConn.Request(ctx, "session.permission", map[string]any{"sessionId": "s1", "tool": "edit_file"}); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(perms1) != 1 || atomic.LoadInt32(perms2) != 1 {
		t.Fatalf("权限请求应改投给 c2: perms1=%d perms2=%d", *perms1, *perms2)
	}

	// 模拟 c2 在不回答权限的情况下掉线：中继应自动回 cancelled，避免 agent 永久卡住。
	c2.c.SetRequestHandler(func(ctx context.Context, m string, p json.RawMessage) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	// 注意 agentConn.Request 的 ctx 用独立超时验证不依赖客户端取消：
	// 这里通过带缓冲结果 channel 等待，避免测试 goroutine 卡住。
	revDone := make(chan string, 1)
	go func() {
		raw, err := agentConn.Request(context.Background(), "session.permission", map[string]any{"sessionId": "s1"})
		if err != nil {
			revDone <- "ERR:" + err.Error()
			return
		}
		revDone <- string(raw)
	}()
	time.Sleep(100 * time.Millisecond)
	c2.closeBoth()
	select {
	case got := <-revDone:
		if !strings.Contains(got, "cancelled") {
			t.Fatalf("掉线自动取消响应不符: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("客户端掉线后权限请求未被自动取消")
	}
}
