package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// TestP2ImagePreviewZoomAndSave 覆盖图片预览：按钮/捏合缩放钳制、重置、
// 按原始字节保存、平台不支持与无原始数据时明示，页脚按钮 ≥44。
func TestP2ImagePreviewZoomAndSave(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "图片测试", BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "图片测试")

	pngBytes, err := base64.StdEncoding.DecodeString(testImageBase64(t))
	if err != nil {
		t.Fatal(err)
	}
	img := decodeImageResource(base64.StdEncoding.EncodeToString(pngBytes), "image/png")
	if img == nil || len(img.data) != len(pngBytes) || img.mime != "image/png" {
		t.Fatalf("图片解码应保留原始字节与 mime: %+v", img)
	}
	a.previewImage(img)
	tt.Frame()
	waitTextUI(t, tt, "图片预览")
	assertTouchTarget(t, tt, "缩小图片", "放大图片", "重置缩放", "保存图片", "关闭")

	if err := tt.Click("放大图片"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "放大到 150%", func() bool {
		return a.previewScale.Peek() == 1.5 && tt.HasText("150%")
	})
	// 双指捏合继续放大并钳在 4 倍。
	info, ok := tt.AccessByRole(ui.RoleImage, "预览图片，双指捏合可缩放")
	if !ok {
		t.Fatalf("找不到预览图片区: %+v", tt.AccessAll())
	}
	tt.Pinch(info.Bounds.Center(), 2)
	tt.Frame()
	if got := a.previewScale.Peek(); got != 3 {
		t.Fatalf("捏合后应为 3 倍，实际 %v", got)
	}
	tt.Pinch(info.Bounds.Center(), 2)
	tt.Frame()
	if got := a.previewScale.Peek(); got != previewMaxScale {
		t.Fatalf("缩放应钳在 %v 倍，实际 %v", previewMaxScale, got)
	}
	if err := tt.Click("重置缩放"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "重置缩放", func() bool { return a.previewScale.Peek() == 1 && tt.HasText("100%") })

	// 保存：替身记录临时文件内容与建议文件名，应为原始字节。
	origSave := saveImageCopy
	defer func() { saveImageCopy = origSave }()
	var savedName string
	var savedBytes []byte
	saveImageCopy = func(path, name string) (string, error) {
		savedName = name
		savedBytes, _ = os.ReadFile(path)
		return path, nil
	}
	if err := tt.Click("保存图片"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "保存成功 toast", func() bool { return a.lastToast.Peek() == "已保存图片" })
	if !strings.HasSuffix(savedName, ".png") || string(savedBytes) != string(pngBytes) {
		t.Fatalf("保存内容不符: name=%q bytes=%d want %d", savedName, len(savedBytes), len(pngBytes))
	}

	// 平台不支持时明示，不假装成功。
	saveImageCopy = func(string, string) (string, error) { return "", errors.ErrUnsupported }
	if err := tt.Click("保存图片"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "不支持保存 toast", func() bool {
		return a.lastToast.Peek() == "当前平台不支持保存图片"
	})

	// 只有位图、没有原始字节时不放假按钮，明示不支持保存。
	a.previewImage(&toolImage{bmp: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8)))})
	tt.Frame()
	waitTextUI(t, tt, "此图片不支持保存")
	if _, ok := accessInfo(tt, "保存图片"); ok {
		t.Fatal("无原始数据时不应出现保存按钮")
	}
	if a.overlayDepth() > 1 {
		t.Fatal("预览打开时覆盖层深度不应超过 1")
	}
}

// TestP2BubblePercentCapAndFontFloor 覆盖用户气泡宽度百分比上限
// （竖屏不超 82%、横屏随宽度放大而非固定 300）与字号下限 11.5 的
// 源码守卫（全仓 ada_mobile 非测试 Go 文件）。
func TestP2BubblePercentCapAndFontFloor(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "气泡测试", BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "气泡测试")
	st := a.currentChat.Peek()
	long := strings.Repeat("这是一条很长的用户消息用来撑满气泡宽度。", 12)
	st.addUser(long)
	tt.Frame()
	waitTextContaining(t, tt, "撑满气泡宽度")

	bubbleTextWidth := func() float32 {
		var w float32
		for _, info := range tt.AccessAll() {
			if strings.Contains(info.Name, "撑满气泡宽度") && info.Bounds.W > w {
				w = info.Bounds.W
			}
		}
		return w
	}
	// 竖屏：内容区宽 390-28=362，气泡 ≤82%≈297，文本再减左右 padding 28。
	if w := bubbleTextWidth(); w == 0 || w > 0.82*362-28+2 {
		t.Fatalf("竖屏气泡文本宽 %.0f 超过 82%% 上限", w)
	}
	// 横屏：上限随视口放大，文本宽应明显超过固定 300 时的上限（272）。
	tt.Resize(844, 390)
	tt.Frame()
	waitUntil(t, tt, "横屏气泡变宽", func() bool { return bubbleTextWidth() > 300 })
	if w := bubbleTextWidth(); w > 0.82*(844-28)-28+2 {
		t.Fatalf("横屏气泡文本宽 %.0f 超过 82%% 上限", w)
	}
	tt.Resize(390, 844)

	// 字号下限守卫：非测试源码里不许再出现小于 11.5 的 FontSize，
	// 审批术语与桌面端「需要审批」对齐（不许回退「需要你确认」）。
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fontRe := regexp.MustCompile(`FontSize\((\d+(?:\.\d+)?)\)`)
	sawApprovalTerm := false
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range fontRe.FindAllStringSubmatch(string(raw), -1) {
			size, _ := strconv.ParseFloat(m[1], 64)
			if size < 11.5 {
				t.Errorf("%s 出现小于 11.5 的字号 %s", name, m[1])
			}
		}
		if strings.Contains(string(raw), "需要你确认") {
			t.Errorf("%s 审批术语未对齐桌面端「需要审批」", name)
		}
		if strings.Contains(string(raw), "需要审批") {
			sawApprovalTerm = true
		}
	}
	if !sawApprovalTerm {
		t.Fatal("源码中应出现与桌面端对齐的「需要审批」")
	}
}

// TestP2ClearButtonsAndFooter44 覆盖搜索清空叉与页脚按钮触控 ≥44：
// 首页搜索、能力搜索的清空叉自绘 44×44，「我的」页脚「复制说明」补 44。
func TestP2ClearButtonsAndFooter44(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "清空测试", BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "打开会话 清空测试")

	focusField(t, tt, "搜索会话")
	tt.Type("清空")
	tt.Frame()
	assertTouchTarget(t, tt, "清空搜索")
	if err := tt.Click("清空搜索"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "搜索已清空", func() bool { return a.search.Peek() == "" })

	// 能力页搜索清空叉同样 44。
	var tools []capTool
	for i := 0; i < 10; i++ {
		tools = append(tools, capTool{Name: fmt.Sprintf("tool_%d", i), Summary: "说明", Source: "x", ReadOnly: true})
	}
	a.caps.Set(&capsInfo{Server: "测试", Tools: tools})
	a.screen.Set(int(screenCaps))
	tt.Frame()
	focusField(t, tt, "搜索工具")
	tt.Type("tool_1")
	tt.Frame()
	assertTouchTarget(t, tt, "清空工具搜索")
	if err := tt.Click("清空工具搜索"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "工具搜索已清空", func() bool { return a.capToolSearch.Peek() == "" })

	// 「我的」页脚「复制说明」补 44 高。
	a.screen.Set(int(screenMe))
	tt.Frame()
	tt.Scroll(ui.Point{X: 200, Y: 500}, 0, 700)
	tt.Frame()
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	assertTouchTarget(t, tt, "复制说明")
}

// TestP2SearchMatchesBotName 覆盖首页搜索匹配机器人名：搜机器人名看到
// 其名下全部会话、其他机器人会话隐藏；名下无会话的机器人命中时不报空态。
func TestP2SearchMatchesBotName(t *testing.T) {
	fake := newFakeTransport(
		control.SessionInfo{ID: "1:s1", Title: "甲的会话", BotID: 1, UpdatedAt: time.Now()},
		control.SessionInfo{ID: "2:s2", Title: "乙的会话", BotID: 2, UpdatedAt: time.Now()},
	)
	fake.bots = []control.ClientBotInfo{
		{ID: 1, Name: "写作机器人"},
		{ID: 2, Name: "编程机器人"},
		{ID: 3, Name: "空机器人"},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "打开会话 乙的会话")

	focusField(t, tt, "搜索会话")
	tt.Type("编程机器人")
	tt.Frame()
	waitUntil(t, tt, "按机器人名过滤", func() bool {
		return tt.HasText("打开会话 乙的会话") && !tt.HasText("打开会话 甲的会话")
	})

	a.search.Set("空机器人")
	tt.Frame()
	waitUntil(t, tt, "空机器人命中不报空态", func() bool {
		return !tt.HasText("没有匹配的会话或机器人") && tt.HasText("空机器人")
	})

	a.search.Set("不存在的词")
	tt.Frame()
	waitTextUI(t, tt, "没有匹配的会话或机器人")
}

// TestP2HistoryRefreshFailureToast 覆盖历史刷新失败轻提示：已有缓存时
// 只 toast 并保留内容、不挂错误条；无缓存时仍显示加载失败错误。
func TestP2HistoryRefreshFailureToast(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "历史测试", BotID: 1})
	fake.loads["s1"] = control.LoadReply{
		Session: control.SessionInfo{ID: "s1", Title: "历史测试"},
		Updates: []control.Update{
			{SessionID: "s1", Kind: session.TypeUserMessage,
				Data: []byte(`{"role":"user","content":[{"kind":"text","text":"以前的提问"}]}`)},
		},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "打开会话 历史测试")
	if err := tt.Click("打开会话 历史测试"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "以前的提问")
	st := a.currentChat.Peek()

	fake.mu.Lock()
	fake.loadFn = func(context.Context, string) (control.LoadReply, error) {
		return control.LoadReply{}, errors.New("网络抖动")
	}
	fake.mu.Unlock()
	a.loadChatHistory(a.currentTransport(), st)
	waitUntil(t, tt, "历史刷新失败轻提示", func() bool {
		return a.lastToast.Peek() == "历史刷新失败，已保留本地内容"
	})
	if len(st.messages.Peek()) == 0 || st.err.Peek() != "" {
		t.Fatalf("刷新失败应保留缓存且不挂错误条: msgs=%d err=%q", len(st.messages.Peek()), st.err.Peek())
	}
	waitTextUI(t, tt, "以前的提问")

	// 无缓存的新会话加载失败仍走错误条。
	st2 := a.ensureChat("s-empty", "空会话")
	a.loadChatHistory(a.currentTransport(), st2)
	waitUntil(t, tt, "空会话加载失败错误", func() bool {
		return strings.Contains(st2.err.Peek(), "加载历史失败")
	})
}

// TestP2RoomMaskedAndAddressKeyboard 覆盖房间号默认打码点按显示、
// 房间输入默认遮蔽、地址输入 URL 键盘且关纠错/自动大写。
func TestP2RoomMaskedAndAddressKeyboard(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "房间测试", BotID: 1})
	a := newTestApp(t, fake)
	a.mode.Set(modeRelay)
	a.relayAddr.Set("relay.example.com:17900")
	a.room.Set("办公室-电脑")
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	waitTextContaining(t, tt, "房间 ••••")
	if hasTextContaining(tt, "办公室-电脑") {
		t.Fatalf("房间号默认不应明文展示: %v", tt.Texts())
	}
	assertTouchTarget(t, tt, "显示房间号")
	if err := tt.Click("显示房间号"); err != nil {
		t.Fatal(err)
	}
	waitTextContaining(t, tt, "房间 办公室-电脑")
	if err := tt.Click("隐藏房间号"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "房间号重新打码", func() bool {
		return hasTextContaining(tt, "房间 ••••") && !hasTextContaining(tt, "办公室-电脑")
	})

	// 「我的」页：中继地址 URL 键盘关纠错；房间号输入默认遮蔽。
	a.screen.Set(int(screenMe))
	tt.Frame()
	focusField(t, tt, "中继地址")
	tt.Frame()
	tr := tt.TextInputState().Traits
	if tr.Keyboard != ui.KeyboardURL || tr.Capitalize != ui.CapitalizeNone ||
		int(tr.Autocorrect) == 0 || int(tr.Autocorrect) == 1 {
		t.Fatalf("中继地址键盘 traits 不符（应 URL/关纠错/不自动大写）: %+v", tr)
	}
	focusField(t, tt, "房间号")
	tt.Frame()
	if st := tt.TextInputState(); !st.Traits.Secure {
		t.Fatalf("房间号输入默认应遮蔽: %+v", st.Traits)
	}
	assertTouchTarget(t, tt, "显示房间号输入")

	// 局域网服务器地址同样 URL 键盘关纠错。
	a.mode.Set(modeLAN)
	tt.Frame()
	focusField(t, tt, "服务器地址")
	tt.Frame()
	tr = tt.TextInputState().Traits
	if tr.Keyboard != ui.KeyboardURL || int(tr.Autocorrect) == 0 || int(tr.Autocorrect) == 1 {
		t.Fatalf("服务器地址键盘 traits 不符: %+v", tr)
	}
}

// TestP2FirstGuideAndHiddenHint 覆盖首次引导一步式与隐藏入口首次提示：
// 无保存配置时出现、点掉后落盘不再出现；连上后提示长按/抽屉入口一次。
func TestP2FirstGuideAndHiddenHint(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "引导测试", BotID: 1})
	a := newTestApp(t, fake)
	if a.loadConfig() {
		t.Fatal("无保存配置时不应自动连接")
	}
	if a.guideSeen.Peek() || a.hintSeen.Peek() {
		t.Fatal("首次打开应放出引导与隐藏入口提示")
	}
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	waitTextUI(t, tt, "第一次使用，只需一步")
	assertTouchTarget(t, tt, "去填写连接", "知道了")
	if err := tt.Click("知道了"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "引导收起", func() bool {
		return a.guideSeen.Peek() && !tt.HasText("第一次使用，只需一步")
	})

	// 连上后出现隐藏入口提示，点掉后落盘。
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "小提示：长按会话有更多操作，左上角菜单可切换客户端。")
	assertTouchTarget(t, tt, "知道了，不再提示")
	if err := tt.Click("知道了，不再提示"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "提示收起", func() bool {
		return a.hintSeen.Peek() && !hasTextContaining(tt, "小提示：长按会话")
	})

	// 重启（新 app 读同一配置）不再出现引导与提示。
	a2 := newApp()
	a2.configFile = a.configFile
	a2.loadConfig()
	if !a2.guideSeen.Peek() || !a2.hintSeen.Peek() {
		t.Fatalf("引导/提示已看过状态应落盘: guide=%v hint=%v", a2.guideSeen.Peek(), a2.hintSeen.Peek())
	}
}

// TestP2LandscapeAndKeyboardViewport 是横屏/键盘视口回归：横屏下首页与
// 聊天关键操作都在视口内且 ≥44；键盘弹起（底部 inset 320）时输入区与
// 地址字段不被键盘盖住。
func TestP2LandscapeAndKeyboardViewport(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "视口测试", BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "视口测试")
	st := a.currentChat.Peek()
	for i := 0; i < 12; i++ {
		st.addUser(fmt.Sprintf("消息 %d", i))
		st.addAssistant(fmt.Sprintf("回复 %d", i)).done.Set(true)
	}
	tt.Frame()

	within := func(name string, w, h float32) {
		t.Helper()
		info, ok := accessInfo(tt, name)
		if !ok {
			t.Fatalf("找不到控件 %q", name)
		}
		b := info.Bounds
		if b.X < -0.5 || b.Y < -0.5 || b.X+b.W > w+0.5 || b.Y+b.H > h+0.5 {
			t.Fatalf("控件 %q 超出视口 %.0fx%.0f: %+v", name, w, h, b)
		}
	}

	// 横屏聊天：返回/输入/发送都在 844×390 内，发送 ≥44。
	tt.Resize(844, 390)
	tt.Frame()
	waitTextUI(t, tt, "视口测试")
	within("返回", 844, 390)
	within("消息输入", 844, 390)
	within("发送", 844, 390)
	assertTouchTarget(t, tt, "返回", "发送")

	// 横屏首页：底栏 Tab 与刷新在视口内。
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitTextUI(t, tt, "已连接")
	within("对话", 844, 390)
	within("我的", 844, 390)
	within("刷新", 844, 390)
	assertTouchTarget(t, tt, "刷新")

	// 竖屏 + 键盘（底部 inset 320）：聊天输入区整体抬到键盘上方。
	tt.Resize(390, 844)
	tt.Frame()
	if err := tt.Click("打开会话 视口测试"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	focusField(t, tt, "消息输入")
	tt.SetInsets(0, 0, 320, 0)
	tt.Frame()
	for _, name := range []string{"消息输入", "发送"} {
		info, ok := accessInfo(tt, name)
		if !ok {
			t.Fatalf("键盘弹起后找不到 %q", name)
		}
		if bottom := info.Bounds.Y + info.Bounds.H; bottom > 844-320+1 {
			t.Fatalf("键盘弹起后 %q 被盖住: bottom=%.0f want ≤%d", name, bottom, 844-320+1)
		}
	}
	tt.SetInsets(0, 0, 0, 0)
	tt.Frame()

	// 「我的」页地址字段聚焦 + 键盘：字段滚到键盘上方可见。
	a.screen.Set(int(screenMe))
	tt.Frame()
	focusField(t, tt, "服务器地址")
	tt.SetInsets(0, 0, 320, 0)
	tt.Frame()
	info, ok := accessInfo(tt, "服务器地址")
	if !ok {
		t.Fatal("键盘弹起后找不到服务器地址字段")
	}
	if bottom := info.Bounds.Y + info.Bounds.H; bottom > 844-320+1 {
		t.Fatalf("键盘弹起后地址字段被盖住: bottom=%.0f", bottom)
	}
	tt.SetInsets(0, 0, 0, 0)
}
