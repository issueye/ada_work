package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"testing"
	"time"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
)

type relayProbe struct {
	ep *hostrelay.Endpoint
	r  *bufio.Reader
}

func (p *relayProbe) call(t *testing.T, id, method string, params any) map[string]json.RawMessage {
	t.Helper()
	frame := map[string]any{"v": 1, "id": id, "m": method}
	if params != nil {
		frame["p"] = params
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.ep.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := p.ep.Write(append(raw, '\n')); err != nil {
		t.Fatalf("经中继写帧失败: %v", err)
	}
	for {
		line, err := p.r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("经中继读响应失败: %v", err)
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		var gotID string
		if json.Unmarshal(m["id"], &gotID) == nil && gotID == id {
			return m
		}
	}
}

// TestRelayModeEndToEnd 走真实中继:ada relay 启动中继服务,ada rpc --relay 注册房间,
// 手机端经 relay.DialClient 配对后发 RPC hello/会话方法;手机断开重连后电脑端仍在线。
func TestRelayModeEndToEnd(t *testing.T) {
	// 参数校验快速失败。
	if code := cmdRPCContext(context.Background(), []string{
		"-preset", "examples/rpc/rpc.preset.json", "-listen", "127.0.0.1:0", "-relay", "127.0.0.1:1", "-room", "x",
	}, nil, &syncBuffer{}, &syncBuffer{}); code != 2 {
		t.Fatalf("-listen 与 -relay 同时使用应退出 2，实际 %d", code)
	}
	if code := cmdRPCContext(context.Background(), []string{
		"-preset", "examples/rpc/rpc.preset.json", "-relay", "127.0.0.1:1",
	}, nil, &syncBuffer{}, &syncBuffer{}); code != 2 {
		t.Fatalf("缺少 -room 应退出 2，实际 %d", code)
	}
	if code := cmdRelayContext(context.Background(), []string{"-token", "x"}, &syncBuffer{}, &syncBuffer{}); code != 2 {
		t.Fatalf("relay 缺少 -listen 应退出 2，实际 %d", code)
	}
	if code := cmdRelayContext(context.Background(), []string{"-listen", "0.0.0.0:17900"}, &syncBuffer{}, &syncBuffer{}); code != 2 {
		t.Fatalf("relay 对外监听无令牌应退出 2，实际 %d", code)
	}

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

	relayOut, relayErr := &syncBuffer{}, &syncBuffer{}
	relayDone := make(chan int, 1)
	go func() {
		relayDone <- cmdRelayContext(ctx, []string{"-listen", "127.0.0.1:0", "-token", "rtok"}, relayOut, relayErr)
	}()
	re := regexp.MustCompile(`tcp://([^\s]+)`)
	var relayAddr string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if m := re.FindStringSubmatch(relayOut.String()); len(m) == 2 {
			relayAddr = m[1]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if relayAddr == "" {
		t.Fatalf("中继没有启动: out=%q err=%q", relayOut.String(), relayErr.String())
	}

	agentOut, agentErr := &syncBuffer{}, &syncBuffer{}
	agentDone := make(chan int, 1)
	go func() {
		agentDone <- cmdRPCContext(ctx, []string{
			"-preset", "examples/rpc/rpc.preset.json",
			"-relay", relayAddr, "-room", "desk-1", "-token", "rtok",
		}, nil, agentOut, agentErr)
	}()

	// 等电脑端注册到中继，再以手机端身份配对。
	var ep *hostrelay.Endpoint
	deadline = time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		ep, err = hostrelay.DialClient(context.Background(), relayAddr, "desk-1", "rtok")
		if err == nil {
			break
		}
		select {
		case code := <-agentDone:
			t.Fatalf("电脑端提前退出 code=%d out=%q err=%q", code, agentOut.String(), agentErr.String())
		default:
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("手机端始终无法配对电脑端: %v; agentErr=%s", err, agentErr.String())
	}
	probe := &relayProbe{ep: ep, r: bufio.NewReader(ep)}

	// RPC 层的 hello 令牌错误仍应被拒。
	bad := probe.call(t, "h0", "hello", map[string]any{"clientName": "probe", "token": "wrong"})
	var e struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(bad["e"], &e); err != nil || e.Code != "EAUTH" {
		t.Fatalf("hello 错误令牌应返回 EAUTH，实际: %s", bad)
	}
	// 正确令牌:hello 成功，并能创建/列出会话。
	hello := probe.call(t, "h1", "hello", map[string]any{"clientName": "probe", "token": "rtok"})
	var rep struct {
		Server string `json:"server"`
	}
	if err := json.Unmarshal(hello["r"], &rep); err != nil || rep.Server != "ada" {
		t.Fatalf("hello 响应不符: %s", hello)
	}
	created := probe.call(t, "c1", "session.create", map[string]any{"title": "中继对话"})
	var info struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(created["r"], &info); err != nil || info.ID == "" || info.Title != "中继对话" {
		t.Fatalf("session.create 不符: %s", created)
	}
	list := probe.call(t, "l1", "session.list", map[string]any{})
	if !json.Valid(list["r"]) {
		t.Fatalf("session.list 响应非法: %s", list)
	}
	_ = ep.Close()

	// 手机断开后电脑端保持在线；重新配对仍能正常请求。
	deadline = time.Now().Add(10 * time.Second)
	for {
		ep2, derr := hostrelay.DialClient(context.Background(), relayAddr, "desk-1", "rtok")
		if derr == nil {
			probe2 := &relayProbe{ep: ep2, r: bufio.NewReader(ep2)}
			hello2 := probe2.call(t, "h2", "hello", map[string]any{"clientName": "probe", "token": "rtok"})
			if err := json.Unmarshal(hello2["r"], &rep); err != nil || rep.Server != "ada" {
				t.Fatalf("重连后 hello 不符: %s", hello2)
			}
			_ = ep2.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("手机重连配对失败: %v", derr)
		}
		time.Sleep(50 * time.Millisecond)
	}

	cancel()
	for name, ch := range map[string]chan int{"relay": relayDone, "rpc": agentDone} {
		select {
		case code := <-ch:
			if code != 0 {
				t.Fatalf("%s 退出码应为 0，实际 %d（relayErr=%s agentErr=%s）", name, code, relayErr.String(), agentErr.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s 未随 ctx 退出", name)
		}
	}
}
