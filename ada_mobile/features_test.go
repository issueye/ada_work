package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

type noteRecorder struct {
	ch chan turnNotice
}

func newNoteRecorder() *noteRecorder          { return &noteRecorder{ch: make(chan turnNotice, 16)} }
func (n *noteRecorder) Notify(msg turnNotice) { n.ch <- msg }

func nextNotice(t *testing.T, tt *ui.Tester, ch <-chan turnNotice) turnNotice {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case msg := <-ch:
			return msg
		default:
		}
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(8 * time.Millisecond)
	}
	t.Fatal("等待会话完成通知超时")
	return turnNotice{}
}

func assertNoNotice(t *testing.T, tt *ui.Tester, ch <-chan turnNotice) {
	t.Helper()
	for i := 0; i < 4; i++ {
		tt.Advance(25 * time.Millisecond)
		tt.Frame()
		select {
		case msg := <-ch:
			t.Fatalf("不应出现额外通知: %+v", msg)
		default:
		}
	}
}

type recordingResident struct {
	mu       sync.Mutex
	enabled  bool
	enables  int
	disables int
}

func (r *recordingResident) Enable() {
	r.mu.Lock()
	r.enabled = true
	r.enables++
	r.mu.Unlock()
}

func (r *recordingResident) Disable() {
	r.mu.Lock()
	r.enabled = false
	r.disables++
	r.mu.Unlock()
}

func (r *recordingResident) isEnabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enabled
}

// TestMobileNotifiesOnlyOncePerCompletedTurn 覆盖消息提示：
// 手机发起的轮次在实时 turn/end 与 Prompt 返回值都到达时只提示一次且正文完整；
// 桌面端发起的成功轮次同样提示、重复事件按 turnId 去重；aborted 不提示。
func TestMobileNotifiesOnlyOncePerCompletedTurn(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "周报整理", UpdatedAt: time.Now()})
	fake.promptFn = func(_ context.Context, sid, _ string) (control.TurnResult, error) {
		fake.deltaOn(sid, "第一轮已经整理完成，请查收。")
		fake.pushUpdate(control.Update{SessionID: sid, TurnID: "turn-42", Kind: session.TypeTurnEnd,
			Data: json.RawMessage(`{"id":"turn-42","index":1,"state":"done"}`)})
		return control.TurnResult{ID: "turn-42", Text: "第一轮已经整理完成，请查收。"}, nil
	}
	a := newTestApp(t, fake)
	notes := newNoteRecorder()
	a.notifier = notes
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "周报整理")
	if err := tt.Click("打开会话 周报整理"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "开始对话")
	focusField(t, tt, "消息输入")
	tt.Type("帮我整理周报")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	first := nextNotice(t, tt, notes.ch)
	if first.SessionID != "s1" || !strings.Contains(first.Title, "回复完成") || !strings.Contains(first.Body, "第一轮已经整理完成") {
		t.Fatalf("手机发起轮次的通知内容不符: %+v", first)
	}
	if first.ID != "ada-turn/s1/turn-42" || first.Subtitle != "周报整理" || first.Group != "ada/s1" {
		t.Fatalf("通知幂等键/会话标题/分组不符: %+v", first)
	}
	// Prompt 返回后，实时 turn/end 可能才被投递；同 TurnID 必须幂等。
	fake.pushUpdate(control.Update{SessionID: "s1", TurnID: "turn-42", Kind: session.TypeTurnEnd,
		Data: json.RawMessage(`{"id":"turn-42","state":"done"}`)})
	assertNoNotice(t, tt, notes.ch)

	// 桌面端在同一个已打开会话继续一轮：实时更新是手机唯一完成来源。
	fake.pushUpdate(control.Update{SessionID: "s1", TurnID: "turn-43", Kind: control.UpdateAssistantDelta,
		Data: json.RawMessage(`{"text":"桌面端第二轮已经完成。"}`)})
	fake.pushUpdate(control.Update{SessionID: "s1", TurnID: "turn-43", Kind: session.TypeTurnEnd,
		Data: json.RawMessage(`{"id":"turn-43","state":"done"}`)})
	second := nextNotice(t, tt, notes.ch)
	if second.ID != "ada-turn/s1/turn-43" || !strings.Contains(second.Body, "桌面端第二轮已经完成") {
		t.Fatalf("桌面端实时完成通知不符: %+v", second)
	}
	fake.pushUpdate(control.Update{SessionID: "s1", TurnID: "turn-43", Kind: session.TypeTurnEnd,
		Data: json.RawMessage(`{"id":"turn-43","state":"done"}`)})
	assertNoNotice(t, tt, notes.ch)

	// 用户中止的轮次不算完成，不能发“回复完成”。
	fake.pushUpdate(control.Update{SessionID: "s1", TurnID: "turn-44", Kind: control.UpdateAssistantDelta,
		Data: json.RawMessage(`{"text":"只输出了一半"}`)})
	fake.pushUpdate(control.Update{SessionID: "s1", TurnID: "turn-44", Kind: session.TypeTurnEnd,
		Data: json.RawMessage(`{"id":"turn-44","state":"aborted"}`)})
	assertNoNotice(t, tt, notes.ch)
}

// TestMobileRelayReconnectsIndefinitelyAndKeepsResident 覆盖：中继首次连接遇房间
// 暂无电脑端仍自动重试，连续 5 次失败（超过局域网上限 3）后恢复；已连接后
// 掉线再次自动重连且后台常驻持续；手动断开立即释放常驻并不再拨号。
func TestMobileRelayReconnectsIndefinitelyAndKeepsResident(t *testing.T) {
	oldDelay, oldCap := reconnectDelay, relayReconnectCap
	reconnectDelay = func(int) time.Duration { return 8 * time.Millisecond }
	relayReconnectCap = 20 * time.Millisecond
	defer func() { reconnectDelay, relayReconnectCap = oldDelay, oldCap }()

	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	a.mode.Set(modeRelay)
	a.relayAddr.Set("relay.example.com:17900")
	a.room.Set("办公室")
	a.token.Set("rtok")
	resident := &recordingResident{}
	a.resident = resident

	var mu sync.Mutex
	dials := 0
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		mu.Lock()
		dials++
		n := dials
		mu.Unlock()
		if cfg.Mode != modeNameRelay {
			return nil, control.HelloReply{}, fmt.Errorf("应为中继模式: %+v", cfg)
		}
		if n <= 5 {
			return nil, control.HelloReply{}, errors.New("房间暂时没有在线的电脑端")
		}
		f := newFakeTransport(control.SessionInfo{ID: fmt.Sprintf("relay-session-%d", n), Title: fmt.Sprintf("重连会话 %d", n), UpdatedAt: time.Now()})
		f.mu.Lock()
		f.onUpdate = onUpdate
		f.mu.Unlock()
		return f, testHello(), nil
	}
	getDials := func() int {
		mu.Lock()
		defer mu.Unlock()
		return dials
	}
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "中继第六次拨号恢复", func() bool {
		return getDials() >= 6 && a.currentTransport() != nil && tt.HasText("已连接") && tt.HasText("重连会话 6")
	})
	if !resident.isEnabled() || !a.residentOn.Peek() {
		t.Fatal("中继重试/已连接期间应持有后台常驻")
	}
	firstTransport := a.currentTransport().(*fakeTransport)
	firstTransport.drop()
	waitUntil(t, tt, "中继掉线后再次自动恢复", func() bool {
		cur := a.currentTransport()
		_, ok := cur.(*fakeTransport)
		return ok && cur != firstTransport && getDials() >= 7 && tt.HasText("重连会话 7")
	})
	if !resident.isEnabled() {
		t.Fatal("中继掉线重连期间后台常驻不能释放")
	}

	a.disconnect()
	if resident.isEnabled() || a.residentOn.Peek() {
		t.Fatal("手动断开应释放后台常驻")
	}
	after := getDials()
	time.Sleep(60 * time.Millisecond)
	tt.Advance(30 * time.Millisecond)
	tt.Frame()
	if got := getDials(); got != after {
		t.Fatalf("手动断开后不应继续自动拨号: before=%d after=%d", after, got)
	}
}

func hexRGB(c color.Color) string {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return fmt.Sprintf("#%02X%02X%02X", n.R, n.G, n.B)
}

func styleHex(c s.Color) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

func pixelRGB(img image.Image, x, y int) string {
	return hexRGB(img.At(x, y))
}

// TestMobileBrandPaletteDrawerWidthAndSafeArea 覆盖灰阶令牌与抽屉修复：
// 内容面跟随桌面灰阶+单一靛蓝(UI v2 批4)，头部仍品牌暖纸色带；
// 390 DIP 屏上抽屉不超过 328 DIP，标题等内容整体避开状态栏安全区。
func TestMobileBrandPaletteDrawerWidthAndSafeArea(t *testing.T) {
	light := brandTheme(false)
	dark := brandTheme(true)
	if got := styleHex(light.Background); got != "#F5F5F6" {
		t.Fatalf("浅色背景应为桌面侧栏灰 #F5F5F6，实际 %s", got)
	}
	if got := styleHex(light.Accent); got != "#5E6AD2" {
		t.Fatalf("浅色主色应为单一靛蓝 #5E6AD2，实际 %s", got)
	}
	if got := styleHex(light.AccentText); got != "#FFFFFF" {
		t.Fatalf("靛蓝主按钮文字应为白，实际 %s", got)
	}
	if got := styleHex(dark.Background); got != "#16171A" {
		t.Fatalf("深色背景应为桌面深灰 #16171A，实际 %s", got)
	}
	if got := styleHex(dark.Accent); got != "#828FFF" {
		t.Fatalf("深色主色应为靛蓝亮档 #828FFF，实际 %s", got)
	}
	if got := styleHex(light.Selection); got != "#E2E2E6" {
		t.Fatalf("浅色选中应为中性灰 #E2E2E6，实际 %s", got)
	}
	if got := styleHex(dark.Selection); got != "#2A2C33" {
		t.Fatalf("深色选中应为中性灰 #2A2C33，实际 %s", got)
	}
	if styleHex(light.Accent) == "#7747FF" || styleHex(dark.Accent) == "#A78BFF" {
		t.Fatal("品牌主题不应残留 UIArc 紫罗兰")
	}

	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "品牌会话", UpdatedAt: time.Now()})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	const top, bottom float32 = 36, 24
	tt.SetInsets(top, 0, bottom, 0)
	tt.Frame()
	headerBtn := accessNode(t, tt, "客户端与分组")
	if headerBtn.Bounds.Y < top {
		t.Fatalf("首页品牌头部应位于状态栏安全区内: %+v", headerBtn.Bounds)
	}
	img := tt.Image()
	if got := pixelRGB(img, 4, int(top)+8); got != "#EFE4D2" {
		t.Fatalf("浅色头部背景应为品牌暖砂 #EFE4D2，实际 %s", got)
	}
	if got := pixelRGB(img, 4, 4); got != "#F5F5F6" {
		t.Fatalf("状态栏下透出的窗口底色应为桌面侧栏灰 #F5F5F6，实际 %s", got)
	}
	shotUI(t, tt, "mobile-brand-home.png")

	if err := tt.Click("客户端与分组"); err != nil {
		t.Fatal(err)
	}
	settleUI(tt)
	heading, ok := tt.AccessByRole(ui.RoleHeading, "客户端与分组")
	if !ok {
		t.Fatalf("抽屉缺少标题: %+v", tt.AccessAll())
	}
	if heading.Bounds.Y < top {
		t.Fatalf("抽屉标题不得与系统状态栏重叠: heading=%+v insetTop=%.0f", heading.Bounds, top)
	}
	closeInfo := accessNode(t, tt, "收起抽屉")
	if closeInfo.Bounds.W < 44 || closeInfo.Bounds.H < 44 {
		t.Fatalf("抽屉关闭按钮触控区不足: %+v", closeInfo.Bounds)
	}
	if right := closeInfo.Bounds.X + closeInfo.Bounds.W; right > 328 {
		t.Fatalf("390 DIP 屏抽屉应不超过 328 DIP，关闭按钮右缘 %.1f（旧版 360 宽会超出）", right)
	}
	img = tt.Image()
	// 旧抽屉宽 360 DIP 时 x=340 仍被面板覆盖；新宽度下这里应位于遮罩侧。
	insideDrawer := pixelRGB(img, 310, int(top)+120)
	outsideDrawer := pixelRGB(img, 350, int(top)+120)
	if insideDrawer == outsideDrawer {
		t.Fatalf("x=310 应在抽屉内、x=350 应在遮罩侧，实际同色 %s", insideDrawer)
	}
	shotUI(t, tt, "mobile-brand-drawer.png")

	a.drawerOpen.Set(false)
	settleUI(tt)
	a.setThemeMode(themeDark)
	// 等主题颜色过渡结束再取样，避免截到墨色到米白的中间插值。
	for i := 0; i < 20; i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	img = tt.Image()
	if got := pixelRGB(img, 4, int(top)+8); got != "#2A211B" {
		t.Fatalf("深色头部背景应为品牌深墨褐 #2A211B，实际 %s", got)
	}
	if got := pixelRGB(img, 30, 188); got != "#828FFF" {
		t.Fatalf("深色主按钮应为靛蓝亮档 #828FFF，实际 %s", got)
	}
	shotUI(t, tt, "mobile-brand-home-dark.png")
}
