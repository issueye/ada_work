package procplugin

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

func TestServerHelloMethodsDispatchAndEvent(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(ServerInfo{Server: "demo", Version: "0.1.0", Protocol: Protocol, ProcessID: "demo", Extensions: []string{"host.demo"}}, inR, outW)
	if err := srv.HandleMethod(MethodInfo{Name: "echo", Title: "回声", Input: `{"text":"…"}`},
		func(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
			var in struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(params, &in); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]string{"text": in.Text})
		}); err != nil {
		t.Fatal(err)
	}
	// 内部方法不出现在 hello.methods 中，但仍可调用。
	srv.HandleHidden("internal.close", func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":true}`), nil
	})
	go func() { _ = srv.Serve() }()
	defer func() {
		_ = srv.Close()
		_ = inW.Close()
		_ = outR.Close()
	}()

	client := wire.NewConn(context.Background(), outR, inW)
	go func() { _ = client.Serve() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := client.Request(ctx, "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	var hello struct {
		Server  string       `json:"server"`
		Methods []MethodInfo `json:"methods"`
	}
	if err := json.Unmarshal(raw, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Server != "demo" || len(hello.Methods) != 1 || hello.Methods[0].Name != "echo" {
		t.Fatalf("hello 应公布动态方法清单且不含 hidden 方法: %+v", hello)
	}
	raw, err = client.Request(ctx, "echo", map[string]string{"text": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	var echo map[string]string
	if err := json.Unmarshal(raw, &echo); err != nil || echo["text"] != "hi" {
		t.Fatalf("echo 返回不符: %s err=%v", raw, err)
	}
	if _, err := client.Request(ctx, "internal.close", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Request(ctx, "missing", nil); err == nil {
		t.Fatal("未登记的方法应该失败")
	}

	gotEvent := make(chan string, 1)
	client.SetEventHandler(func(event string, payload json.RawMessage) {
		if event == "changed" {
			gotEvent <- string(payload)
		}
	})
	if err := srv.Emit("changed", map[string]bool{"ok": true}); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-gotEvent:
		if payload != `{"ok":true}` {
			t.Fatalf("事件负载不符: %s", payload)
		}
	case <-ctx.Done():
		t.Fatal("事件未收到")
	}
}

// TestServerPingShutdownHiddenAndHookOnce 守住协议 v3 隐藏方法：
// proc.ping/proc.shutdown 不进 hello.methods；shutdown 先跑清理
// 钩子再 ack，重复 shutdown 与随后 EOF 都不重复跑钩子。
func TestServerPingShutdownHiddenAndHookOnce(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(ServerInfo{Server: "demo", Version: "0.1.0", Protocol: Protocol}, inR, outW)
	hookRuns := make(chan struct{}, 4)
	srv.OnShutdown(func() { hookRuns <- struct{}{} })
	served := make(chan error, 1)
	go func() { served <- srv.Serve() }()

	client := wire.NewConn(context.Background(), outR, inW)
	go func() { _ = client.Serve() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	raw, err := client.Request(ctx, "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	var hello HelloInfo
	if err := json.Unmarshal(raw, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Protocol != 3 {
		t.Fatalf("hello.protocol 应为 3，实际 %d", hello.Protocol)
	}
	for _, m := range hello.Methods {
		if m.Name == PingMethod || m.Name == ShutdownMethod {
			t.Fatalf("隐藏方法不应进 hello.methods: %+v", hello.Methods)
		}
	}
	if _, err := client.Request(ctx, PingMethod, nil); err != nil {
		t.Fatalf("proc.ping 应答失败: %v", err)
	}
	if _, err := client.Request(ctx, ShutdownMethod, nil); err != nil {
		t.Fatalf("proc.shutdown 应答失败: %v", err)
	}
	select {
	case <-hookRuns:
	default:
		t.Fatal("shutdown ack 前清理钩子应已跑完")
	}
	// 重复 shutdown 不重复跑钩子。
	if _, err := client.Request(ctx, ShutdownMethod, nil); err != nil {
		t.Fatalf("重复 proc.shutdown 应答失败: %v", err)
	}
	// 关 stdin 让 Serve 返回；EOF 不重复跑钩子。
	_ = inW.Close()
	select {
	case <-served:
	case <-time.After(3 * time.Second):
		t.Fatal("stdin 关闭后 Serve 应返回")
	}
	select {
	case <-hookRuns:
		t.Fatal("清理钩子应只跑一次")
	default:
	}
	_ = outR.Close()
}
