package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TestMobileRelayModeSettingsAndConnect 覆盖：我的页切到「中继」→ 字段切换与校验 →
// 保存并连接使用中继配置 → 首页显示中继端点 → 配置持久化并可重新加载。
func TestMobileRelayModeSettingsAndConnect(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "中继会话", UpdatedAt: time.Now()})
	a := newTestApp(t, fake)
	var got connectConfig
	var calls int
	inner := a.factory
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		calls++
		got = cfg
		return inner(cfg, onUpdate)
	}

	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开我的失败: %v", err)
	}
	waitTextUI(t, tt, "保存并连接")
	waitTextUI(t, tt, "服务器地址")
	if tt.HasText("中继地址") {
		t.Fatal("局域网模式不应显示中继字段")
	}

	// 切到中继模式：字段替换为中继地址/房间号。
	if err := tt.Click("中继"); err != nil {
		t.Fatalf("切到中继模式失败: %v", err)
	}
	waitTextUI(t, tt, "中继地址")
	waitTextUI(t, tt, "房间号")
	waitUntil(t, tt, "局域网字段隐藏", func() bool { return !tt.HasText("服务器地址") })

	// 没填中继地址直接连接：应给出校验提示且不触发拨号。
	if err := tt.Click("保存并连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "请先在「我的」里填写中继地址")
	if calls != 0 {
		t.Fatalf("校验失败不应触发连接，实际拨号 %d 次", calls)
	}

	// 填了中继地址但没填房间号：继续校验。
	focusField(t, tt, "中继地址")
	tt.Type("127.0.0.1:17900")
	tt.Frame()
	if err := tt.Click("保存并连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "请先在「我的」里填写房间号")
	if calls != 0 {
		t.Fatalf("校验失败不应触发连接，实际拨号 %d 次", calls)
	}

	// 填房间号与令牌后连接。
	focusField(t, tt, "房间号")
	tt.Type("办公室")
	focusField(t, tt, "访问令牌")
	tt.Type("rtok-1")
	tt.Frame()
	waitTextContaining(t, tt, "ada relay -listen 0.0.0.0:17900")
	shotUI(t, tt, "mobile-me-relay.png")
	if err := tt.Click("保存并连接"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "经中继连接", func() bool {
		return tt.HasText("已连接") && tt.HasText("中继会话")
	})
	if calls != 1 {
		t.Fatalf("应只拨号 1 次，实际 %d", calls)
	}
	if got.Mode != modeNameRelay || got.RelayAddr != "127.0.0.1:17900" || got.Room != "办公室" || got.Token != "rtok-1" {
		t.Fatalf("中继连接配置不符: %+v", got)
	}
	waitTextContaining(t, tt, "中继 · 127.0.0.1:17900")
	shotUI(t, tt, "mobile-home-relay.png")

	// 配置持久化：字段齐全，重新加载回到中继模式。
	raw, err := os.ReadFile(a.configFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"mode": "relay"`, `"relayAddr": "127.0.0.1:17900"`, `"room": "办公室"`, `"token": "rtok-1"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("配置缺少 %s: %s", want, raw)
		}
	}
	a2 := newApp()
	a2.configFile = a.configFile
	if !a2.loadConfig() {
		t.Fatal("应能加载已保存的中继配置")
	}
	if a2.mode.Peek() != modeRelay || a2.relayAddr.Peek() != "127.0.0.1:17900" ||
		a2.room.Peek() != "办公室" || a2.token.Peek() != "rtok-1" {
		t.Fatalf("中继配置重载不符: mode=%d relay=%q room=%q token=%q",
			a2.mode.Peek(), a2.relayAddr.Peek(), a2.room.Peek(), a2.token.Peek())
	}
	if !strings.HasPrefix(a2.endpointText(), "中继 · ") {
		t.Fatalf("端点摘要应体现中继模式: %q", a2.endpointText())
	}
}
