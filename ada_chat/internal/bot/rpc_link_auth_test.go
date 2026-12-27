package bot

// 赵云静态评审高 severity 1 回归:网关未鉴权出站/反向通道。
// hello 通过前连接不发布:update/汇报不推送、反向请求
// fail-closed;错误令牌不发布且摘掉旧信任;断开即清。

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/plugins"
)

func TestRPCLinkGatewayAuthGate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := &rpcLinkGateway{
		cfg:          plugins.RPCLinkConfig{Token: "s3cret"},
		ctx:          ctx,
		cancel:       cancel,
		sessionKeys:  map[string]string{},
		sessionTurns: map[string]int{},
	}
	g.rememberSessionKey(1, "raw-1", "1:9")

	server, client := net.Pipe()
	serveDone := make(chan error, 1)
	go func() { serveDone <- g.serveConn(server) }()

	events := make(chan control.Update, 8)
	cli := wire.NewConn(ctx, client, client)
	cli.SetEventHandler(func(ev string, payload json.RawMessage) {
		var u control.Update
		if json.Unmarshal(payload, &u) == nil {
			events <- u
		}
	})
	go func() { _ = cli.Serve() }()
	defer cli.Close()

	// 未 hello:连接不发布,update 不推送,反向 fail-closed,
	// 汇报不推送(emitTurnReport 在拼投影前即返回,不碰 App)。
	if g.authedConn() != nil {
		t.Fatal("未 hello 连接不应发布")
	}
	g.forwardUpdate(1, control.Update{SessionID: "raw-1", Kind: "message", Data: json.RawMessage(`{}`)})
	g.emitTurnReport("1:9", 9, 1)
	if _, err := g.forwardReverse(ctx, 1, control.MethodSessionPermission,
		json.RawMessage(`{"sessionId":"raw-1"}`)); err == nil {
		t.Fatal("未鉴权反向请求应 fail-closed 报错")
	}
	select {
	case u := <-events:
		t.Fatalf("未鉴权不应收到推送: %+v", u)
	case <-time.After(150 * time.Millisecond):
	}

	// 错误令牌 hello:拒绝且仍不发布。
	if _, err := cli.Request(ctx, control.MethodHello,
		control.HelloRequest{ClientName: "test", Token: "wrong"}); err == nil {
		t.Fatal("错误令牌 hello 应被拒")
	}
	if g.authedConn() != nil {
		t.Fatal("错误令牌后连接不应发布")
	}
	g.forwardUpdate(1, control.Update{SessionID: "raw-1", Kind: "message", Data: json.RawMessage(`{}`)})
	select {
	case u := <-events:
		t.Fatalf("错误令牌后不应收到推送: %+v", u)
	case <-time.After(150 * time.Millisecond):
	}
	// 未鉴权调用其它方法同样被拒。
	if _, err := cli.Request(ctx, control.MethodClientBotsList, nil); err == nil {
		t.Fatal("未鉴权方法调用应被拒")
	}

	// 正确令牌 hello:发布连接,update 正常推送。
	if _, err := cli.Request(ctx, control.MethodHello,
		control.HelloRequest{ClientName: "test", Token: "s3cret"}); err != nil {
		t.Fatalf("正确令牌 hello 应通过: %v", err)
	}
	if g.authedConn() == nil {
		t.Fatal("hello 通过后连接应发布")
	}
	g.forwardUpdate(1, control.Update{SessionID: "raw-1", Kind: "message", Data: json.RawMessage(`{}`)})
	select {
	case u := <-events:
		if u.SessionID != "1:9" {
			t.Fatalf("推送会话键不对: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("鉴权后应收到推送")
	}

	// 已鉴权连接再报错误令牌:摘掉发布,不保留旧信任。
	if _, err := cli.Request(ctx, control.MethodHello,
		control.HelloRequest{ClientName: "test", Token: "wrong"}); err == nil {
		t.Fatal("错误令牌 hello 应被拒")
	}
	if g.authedConn() != nil {
		t.Fatal("错误令牌应摘掉已发布连接")
	}
	// 重新正确 hello 恢复发布。
	if _, err := cli.Request(ctx, control.MethodHello,
		control.HelloRequest{ClientName: "test", Token: "s3cret"}); err != nil {
		t.Fatalf("重新 hello 应通过: %v", err)
	}
	if g.authedConn() == nil {
		t.Fatal("重新 hello 后连接应发布")
	}

	// 断开即清:serveConn 返回后无已发布连接,反向 fail-closed。
	_ = client.Close()
	select {
	case <-serveDone:
	case <-time.After(2 * time.Second):
		t.Fatal("断开后 serveConn 应返回")
	}
	if g.authedConn() != nil {
		t.Fatal("断开后连接应清除")
	}
	if _, err := g.forwardReverse(ctx, 1, control.MethodSessionPermission,
		json.RawMessage(`{"sessionId":"raw-1"}`)); err == nil {
		t.Fatal("断开后反向请求应 fail-closed 报错")
	}
}

// 无令牌配置也要先 hello 才发布/可用,不连上即信任。
func TestRPCLinkGatewayNoTokenStillNeedsHello(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := &rpcLinkGateway{
		ctx: ctx, cancel: cancel,
		sessionKeys: map[string]string{}, sessionTurns: map[string]int{},
	}
	server, client := net.Pipe()
	serveDone := make(chan error, 1)
	go func() { serveDone <- g.serveConn(server) }()
	cli := wire.NewConn(ctx, client, client)
	go func() { _ = cli.Serve() }()
	defer cli.Close()

	if g.authedConn() != nil {
		t.Fatal("无令牌未 hello 也不应发布")
	}
	if _, err := cli.Request(ctx, control.MethodClientBotsList, nil); err == nil {
		t.Fatal("无令牌未 hello 方法调用应被拒")
	}
	if _, err := cli.Request(ctx, control.MethodHello,
		control.HelloRequest{ClientName: "test"}); err != nil {
		t.Fatalf("无令牌 hello 应通过: %v", err)
	}
	if g.authedConn() == nil {
		t.Fatal("hello 后连接应发布")
	}
	_ = client.Close()
	select {
	case <-serveDone:
	case <-time.After(2 * time.Second):
		t.Fatal("断开后 serveConn 应返回")
	}
}
