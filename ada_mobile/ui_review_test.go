package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func assertTouchTarget(t *testing.T, tt *ui.Tester, names ...string) {
	t.Helper()
	for _, name := range names {
		ai, ok := accessInfo(tt, name)
		if !ok {
			t.Fatalf("找不到可访问控件 %q", name)
		}
		if ai.Bounds.W < 44 || ai.Bounds.H < 44 {
			t.Errorf("控件 %q 触控区不足 44×44：%.0f×%.0f", name, ai.Bounds.W, ai.Bounds.H)
		}
	}
}

func assertSelectedTab(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	for _, ai := range tt.AccessAll() {
		if ai.Role == ui.RoleTab && ai.Name == name {
			if !ai.Selected {
				t.Fatalf("底部 Tab %q 应暴露 Selected 状态: %+v", name, ai)
			}
			return
		}
	}
	t.Fatalf("找不到底部 Tab %q", name)
}

func accessInfo(tt *ui.Tester, name string) (ui.AccessInfo, bool) {
	for _, ai := range tt.AccessAll() {
		if ai.Name == name {
			return ai, true
		}
	}
	return ui.AccessInfo{}, false
}

// TestMobileUIReviewTouchTargetsAndSelection 是移动端 UI 评审的回归：
// 自绘的高频操作至少 44×44 DIP；触屏没有 hover，主要可点行还要有按下反馈；
// 底部 Tab 与抽屉当前客户端向无障碍树暴露 Selected。UIArc 自己带来的小号
// 分段控件/主题开关（36–38）属于控件库密度，不在此断言，记在评审文档里。
func TestMobileUIReviewTouchTargetsAndSelection(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "旧对话", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	assertTouchTarget(t, tt, "客户端与项目组", "设置")

	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "旧对话")
	assertTouchTarget(t, tt, "和 A哒助手 新建对话", "打开会话 旧对话")
	assertSelectedTab(t, tt, "对话")

	if err := tt.Click("打开会话 旧对话"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "开始对话")
	a.chats["s1"].applyHistory([]control.Update{
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"看看截图"}]}`)},
		{Kind: control.UpdateAssistantReasoning, Data: json.RawMessage(`{"text":"先看代码，再修复。"}`)},
		{Kind: control.UpdateAssistantDelta, Data: json.RawMessage(`{"text":"找到原因了，已修复并跑通测试。"}`)},
	})
	tt.Frame()
	assertTouchTarget(t, tt, "返回", "消息输入", "发送", "展开过程", "复制回复")
	for _, chip := range []string{"快捷指令 总结当前项目", "总结当前项目", "列出工作目录"} {
		if _, ok := tt.Find(chip); ok {
			t.Errorf("快捷对话已移除，不应找到 %q", chip)
		}
	}
	if err := tt.Click("展开过程"); err != nil {
		t.Fatalf("展开过程失败: %v", err)
	}
	waitTextUI(t, tt, "思考过程")
	assertTouchTarget(t, tt, "展开思考过程")
	if err := tt.Click("收起过程"); err != nil {
		t.Fatalf("收起过程失败: %v", err)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if err := tt.Click("能力"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "Agent 能力")
	assertSelectedTab(t, tt, "能力")
	if err := tt.Click("我的"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "连接、外观与关于")
	assertSelectedTab(t, tt, "我的")
	assertTouchTarget(t, tt, "保存并连接", "断开连接")
	tt.Scroll(ui.Point{X: 200, Y: 500}, 0, 700)
	tt.Frame()
	assertTouchTarget(t, tt, "复制说明")

	if err := tt.Click("客户端与项目组"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	assertTouchTarget(t, tt, "收起抽屉", "切换到客户端 本机 Agent", "编辑客户端 本机 Agent")
}

// TestMobileUIReviewSecondPassTouchAndSwitch 覆盖第二轮评审整改：
// 分段控件等宽填满且 ≥44、密码显隐 ≥44、主题开关整行可点且中文读屏名与 Checked 语义正确。
func TestMobileUIReviewSecondPassTouchAndSwitch(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "旧对话", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	assertTouchTarget(t, tt, "刷新", "断开", "对话", "能力", "我的")

	if err := tt.Click("我的"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "保存并连接")
	assertTouchTarget(t, tt, "显示令牌", "保存并连接", "断开连接", "外观 跟随系统", "外观 浅色", "外观 深色", "局域网", "中继")
	lan, ok := accessInfo(tt, "局域网")
	if !ok {
		t.Fatal("缺少局域网选项")
	}
	relay, ok := accessInfo(tt, "中继")
	if !ok {
		t.Fatal("缺少中继选项")
	}
	diff := lan.Bounds.W - relay.Bounds.W
	if diff < -1 || diff > 1 || lan.Bounds.W < 120 {
		t.Fatalf("连接模式分段应等宽填满：局域网 %.1f，中继 %.1f", lan.Bounds.W, relay.Bounds.W)
	}

	// 外观三态：默认跟随系统（测试系统为浅色），点深色立即生效并落盘。
	sw, ok := tt.AccessByRole(ui.RoleRadio, "外观 跟随系统")
	if !ok || !sw.Checked || a.themeMode.Peek() != themeSystem {
		t.Fatalf("外观默认应跟随系统: %+v ok=%v mode=%d", sw, ok, a.themeMode.Peek())
	}
	if err := tt.Click("外观 深色"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "深色生效", func() bool {
		return a.themeMode.Peek() == themeDark && a.appearance.Dark.Peek()
	})
	tt.Frame()
	sw, _ = tt.AccessByRole(ui.RoleRadio, "外观 深色")
	if !sw.Checked {
		t.Fatalf("点选深色后应暴露 Checked: %+v", sw)
	}
	if err := tt.Click("外观 浅色"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "浅色生效", func() bool {
		return a.themeMode.Peek() == themeLight && !a.appearance.Dark.Peek()
	})

	if err := tt.Click("客户端与项目组"); err != nil {
		t.Fatal(err)
	}
	settleUI(tt)
	if err := tt.Click("编辑客户端 本机 Agent"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "客户端设置")
	assertTouchTarget(t, tt, "显示客户端令牌", "局域网直连", "中继配对")
	closeInfo, ok := accessInfo(tt, "显示客户端令牌")
	if !ok || closeInfo.Bounds.W < 44 || closeInfo.Bounds.H < 44 {
		t.Fatalf("密码显隐触控区不足: %+v", closeInfo)
	}
}

// TestMobileCapsEqualTabsSearchAndMeta 覆盖能力页等宽 Tabs、长列表搜索与插件元信息合并。
func TestMobileCapsEqualTabsSearchAndMeta(t *testing.T) {
	fake := newFakeTransport()
	a := newTestApp(t, fake)
	var tools []capTool
	for i := 0; i < 12; i++ {
		tools = append(tools, capTool{
			Name: fmt.Sprintf("tool_%02d", i), Summary: "普通工具说明", Source: "helper", ReadOnly: true,
		})
	}
	tools = append(tools, capTool{Name: "deploy_pay", Summary: "部署支付模块", Source: "deploy-plugin"})
	a.caps.Set(&capsInfo{
		Server: "测试客户端", Tools: tools,
		Plugins: []capPlugin{
			{ID: "p1", Name: "img-helper", Kind: "tool", Description: "图片处理", Tools: []string{"a", "b"}},
		},
	})
	a.screen.Set(int(screenCaps))
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	t0, ok := accessInfo(tt, fmt.Sprintf("工具 %d", len(tools)))
	if !ok {
		t.Fatal("缺少工具分类 Tab")
	}
	t1, ok := accessInfo(tt, "插件 1")
	if !ok {
		t.Fatal("缺少插件分类 Tab")
	}
	if diff := t0.Bounds.W - t1.Bounds.W; diff < -1 || diff > 1 || t0.Bounds.H < 44 {
		t.Fatalf("能力分类 Tab 应等宽且 ≥44：%+v / %+v", t0.Bounds, t1.Bounds)
	}
	waitTextUI(t, tt, "tool_00")
	focusField(t, tt, "搜索工具")
	tt.Type("deploy_pay")
	waitUntil(t, tt, "只保留匹配工具", func() bool {
		return tt.HasText("deploy_pay") && !tt.HasText("tool_00")
	})

	a.capsTab.Set(1)
	tt.Frame()
	waitTextUI(t, tt, "工具插件 · 2 个工具")
	if got := pluginMetaText(capPlugin{Kind: "tool"}); got != "工具插件" {
		t.Fatalf("无工具计数时应只显示类型: %q", got)
	}
	if got := filterCapPlugins([]capPlugin{{ID: "p", Name: "img", Kind: "ui", Caps: []string{"panel"}}}, "面板不存在"); len(got) != 0 {
		t.Fatalf("插件搜索不应误匹配: %+v", got)
	}
}

// TestMobilePendingIsolationAndAskOptionRoles 验证会话间权限隔离及提问选项的读屏角色/选中态。
func TestMobilePendingIsolationAndAskOptionRoles(t *testing.T) {
	fake := newFakeTransport(
		control.SessionInfo{ID: "s1", Title: "当前会话", BotID: 1},
		control.SessionInfo{ID: "s2", Title: "其他会话", BotID: 1},
	)
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "当前会话")

	permS1 := &permissionPrompt{
		req:   control.PermissionRequest{SessionID: "s1", Title: "当前会话权限", Tool: "run_shell"},
		reply: make(chan control.PermissionDecision, 1),
	}
	permS2 := &permissionPrompt{
		req:   control.PermissionRequest{SessionID: "s2", Title: "其他会话权限", Tool: "run_shell"},
		reply: make(chan control.PermissionDecision, 1),
	}
	askOther := &askPrompt{
		sessionID: "s2",
		reply:     make(chan map[string]any, 1),
		questions: []*askQuestionView{{
			ID: "q0", Question: "其他会话提问", AllowFreeText: true,
			picked: ui.NewSignalFunc[[]string](nil, nil), text: ui.NewSignal(""),
		}},
	}
	a.permissions.Set([]*permissionPrompt{permS1, permS2})
	a.asks.Set([]*askPrompt{askOther})
	tt.Frame()

	waitTextUI(t, tt, "当前会话权限")
	if tt.HasText("其他会话权限") || tt.HasText("其他会话提问") {
		t.Fatalf("会话 s1 不应就地渲染会话 s2 的确认控件: %v", tt.Texts())
	}
	assertTouchTarget(t, tt, "处理其他会话的待确认事项")
	settleUI(tt)
	shotUI(t, tt, "mobile-pending-other-session.png")
	if err := tt.Click("处理其他会话的待确认事项"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "切到其他会话", func() bool {
		cur := a.currentChat.Peek()
		return cur != nil && cur.sessionID == "s2" && tt.HasText("其他会话权限") && tt.HasText("其他会话")
	})
	if tt.HasText("当前会话权限") {
		t.Fatal("切到 s2 后不应再显示 s1 的权限卡")
	}

	// 两个会话各自的待处理仍可通过首页全局提示汇总；当前聊天页只处理本页权限与提问。
	a.permissions.Set(nil)
	ask := &askPrompt{
		sessionID: "s2",
		reply:     make(chan map[string]any, 1),
		questions: []*askQuestionView{
			{
				ID: "q1", Question: "选择方案", picked: ui.NewSignalFunc[[]string](nil, nil), text: ui.NewSignal(""),
				Options: []askOptionView{{ID: "a", Label: "方案 A", Description: "先小范围灰度"}, {ID: "b", Label: "方案 B"}},
			},
			{
				ID: "q2", Question: "选择环境", Multiple: true, picked: ui.NewSignalFunc[[]string](nil, nil), text: ui.NewSignal(""),
				Options: []askOptionView{{ID: "dev", Label: "开发环境"}},
			},
		},
	}
	a.asks.Set([]*askPrompt{ask})
	tt.Frame()
	waitTextUI(t, tt, "第 1 / 2 题")
	if r, ok := tt.AccessByRole(ui.RoleRadio, "选项 方案 A"); !ok || r.Checked {
		t.Fatalf("单选项应为未选中的 RoleRadio: %+v ok=%v", r, ok)
	}
	if _, ok := tt.AccessByRole(ui.RoleCheckBox, "选项 开发环境"); !ok {
		t.Fatal("多选项应暴露 RoleCheckBox")
	}
	if submit, ok := accessInfo(tt, "提交"); !ok || !submit.Disabled {
		t.Fatalf("未答完时提交应禁用: %+v ok=%v", submit, ok)
	}
	if err := tt.Click("选项 方案 A"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("选项 开发环境"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if r, _ := tt.AccessByRole(ui.RoleRadio, "选项 方案 A"); !r.Checked {
		t.Fatalf("选中后 RoleRadio.Checked 应为 true: %+v", r)
	}
	if c, _ := tt.AccessByRole(ui.RoleCheckBox, "选项 开发环境"); !c.Checked {
		t.Fatalf("选中后 RoleCheckBox.Checked 应为 true: %+v", c)
	}
	assertTouchTarget(t, tt, "跳过", "提交")
	if submit, _ := accessInfo(tt, "提交"); submit.Disabled {
		t.Fatalf("答完后提交不应禁用: %+v", submit)
	}

	opts := permissionOptions(control.PermissionRequest{Options: []control.PermissionOption{
		{ID: "aa", Kind: control.OptionAllowAlways, Label: "始终允许"},
		{ID: "ra", Kind: control.OptionRejectAlways, Label: "始终拒绝"},
		{ID: "ro", Kind: control.OptionRejectOnce, Label: "拒绝一次"},
		{ID: "ao", Kind: control.OptionAllowOnce, Label: "允许一次"},
	}})
	want := []string{control.OptionAllowOnce, control.OptionRejectOnce, control.OptionAllowAlways, control.OptionRejectAlways}
	for i := range want {
		if opts[i].Kind != want[i] {
			t.Fatalf("权限按钮顺序不符: %+v", opts)
		}
	}
}

func TestMobileFormatToolPayload(t *testing.T) {
	got := formatToolPayload(`{"path":"a.json","n":9007199254740993}`)
	if !strings.Contains(got, "\n  \"path\": \"a.json\"") || !strings.Contains(got, "9007199254740993") {
		t.Fatalf("JSON 应缩进且不丢大整数精度: %s", got)
	}
	for _, raw := range []string{`{"path":"截断`, "FAIL expected 200", ""} {
		if got := formatToolPayload(raw); got != raw {
			t.Fatalf("非完整 JSON 应原样保留: %q -> %q", raw, got)
		}
	}
}

// TestMobileUIReviewNarrow320 在 320×700 窄屏下验证首页/我的/聊天关键操作仍 ≥44 且不超出屏幕。
func TestMobileUIReviewNarrow320(t *testing.T) {
	title := "一个很长很长的会话标题用来验证窄屏省略号与触控区"
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: title, UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 320, 700, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	assertTouchTarget(t, tt, "客户端与项目组", "设置", "连接", "服务器与令牌")
	shotUI(t, tt, "mobile-home-disconnected-320.png")

	if err := tt.Click("服务器与令牌"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "保存并连接")
	lan, _ := accessInfo(tt, "局域网")
	relay, _ := accessInfo(tt, "中继")
	if diff := lan.Bounds.W - relay.Bounds.W; diff < -1 || diff > 1 {
		t.Fatalf("320 宽度下连接模式仍应等宽: %.1f / %.1f", lan.Bounds.W, relay.Bounds.W)
	}
	if err := tt.Click("对话"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	assertTouchTarget(t, tt, "打开会话 "+title, "对话", "能力", "我的")
	shotUI(t, tt, "mobile-home-connected-320.png")

	if err := tt.Click("打开会话 " + title); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "开始对话")
	assertTouchTarget(t, tt, "返回", "消息输入", "发送")
	for _, name := range []string{"返回", "消息输入", "发送"} {
		info, _ := accessInfo(tt, name)
		if info.Bounds.X < -0.5 || info.Bounds.X+info.Bounds.W > 320.5 {
			t.Errorf("320 窄屏下控件 %q 横向越界: %+v", name, info.Bounds)
		}
	}
	shotUI(t, tt, "mobile-chat-narrow-320.png")

	// 窄屏叠加计划与用量悬浮卡：输入框尺寸仍不变，悬浮卡右缘不越界。
	inputBefore, _ := accessInfo(tt, "消息输入")
	st := a.currentChat.Peek()
	m := newChatMessage(8001, false, "窄屏结果", true)
	m.usage.Set(&usageView{Model: "very-long-model-name-flash-preview", Input: 12300, Output: 900, ContextUsed: 500, ContextWindow: 1000})
	m.planShown.Set(true)
	m.planTitle.Set("很长的窄屏任务计划标题用于验证省略与换行表现")
	m.planSteps.Set([]*planStep{{key: "1", content: "步骤一", status: ui.NewSignal("in_progress")}})
	st.appendMessage(m)
	tt.Frame()
	inputAfter, _ := accessInfo(tt, "消息输入")
	if inputAfter.Bounds != inputBefore.Bounds {
		t.Fatalf("320 窄屏悬浮层也不应占用布局空间: %+v -> %+v", inputBefore.Bounds, inputAfter.Bounds)
	}
	planHead, ok := tt.AccessByRole(ui.RoleButton, "收起任务计划")
	if !ok || planHead.Bounds.X+planHead.Bounds.W > 320.5 || planHead.Bounds.Y+planHead.Bounds.H > inputAfter.Bounds.Y {
		t.Fatalf("320 窄屏悬浮计划位置越界: %+v", planHead.Bounds)
	}
	assertTouchTarget(t, tt, "收起任务计划")
	shotUI(t, tt, "mobile-chat-floating-meta-320.png")
}

// TestMobileFloatingPlanAndUsageAboveComposer 验证任务计划与当前会话用量悬浮在输入框上方：
// 1) 不占布局空间（消息输入框与发送键的位置尺寸完全不变）；
// 2) 显示会话最新一条用量，不在历史消息里重复铺用量；
// 3) 计划展开/收起只改变悬浮卡自身高度，且不越过输入框上沿。
func TestMobileFloatingPlanAndUsageAboveComposer(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "悬浮测试", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "悬浮测试")

	inputBefore, ok := accessInfo(tt, "消息输入")
	if !ok {
		t.Fatal("缺少消息输入")
	}
	sendBefore, ok := accessInfo(tt, "发送")
	if !ok {
		t.Fatal("缺少发送按钮")
	}

	st := a.currentChat.Peek()
	m1 := newChatMessage(9001, false, "第一轮回复", true)
	m1.usage.Set(&usageView{Model: "model-a", Input: 100, Output: 50, ContextUsed: 100, ContextWindow: 1000})
	m2 := newChatMessage(9002, false, "第二轮回复", true)
	m2.usage.Set(&usageView{Model: "model-b", Input: 1200, Output: 340, CacheRead: 200, ContextUsed: 200, ContextWindow: 1000})
	m2.planShown.Set(true)
	m2.planTitle.Set("上线任务")
	m2.planSteps.Set([]*planStep{
		{key: "s0", content: "准备灰度", status: ui.NewSignal("completed")},
		{key: "s1", content: "正式发布", status: ui.NewSignal("in_progress")},
	})
	st.appendMessage(m1)
	st.appendMessage(m2)
	tt.Frame()

	usageLine := "model-b · 输入 1.2k · 输出 340 · 缓存 200"
	waitTextUI(t, tt, usageLine)
	waitTextUI(t, tt, "上下文 20%")
	if tt.HasText("model-a · 输入 100") {
		t.Fatalf("应只展示当前会话最新用量，旧消息用量不应重复留在流里: %v", tt.Texts())
	}
	waitTextContaining(t, tt, "任务计划 · 上线任务")
	waitTextUI(t, tt, "准备灰度")
	assertTouchTarget(t, tt, "收起任务计划")

	inputAfter, _ := accessInfo(tt, "消息输入")
	sendAfter, _ := accessInfo(tt, "发送")
	if inputAfter.Bounds != inputBefore.Bounds || sendAfter.Bounds != sendBefore.Bounds {
		t.Fatalf("悬浮计划/用量不应挤压输入区：input %v -> %v, send %v -> %v",
			inputBefore.Bounds, inputAfter.Bounds, sendBefore.Bounds, sendAfter.Bounds)
	}

	planHead, _ := tt.AccessByRole(ui.RoleButton, "收起任务计划")
	usageRect, ok := tt.Find(usageLine)
	if !ok {
		t.Fatal("找不到悬浮用量文本区域")
	}
	if planHead.Bounds.Y+planHead.Bounds.H > inputAfter.Bounds.Y ||
		usageRect.Y+usageRect.H > inputAfter.Bounds.Y {
		t.Fatalf("计划/用量应位于输入框上方：plan=%+v usage=%+v input=%+v", planHead.Bounds, usageRect, inputAfter.Bounds)
	}
	if planHead.Bounds.Y > usageRect.Y {
		t.Fatalf("悬浮顺序应为计划在上、用量紧贴输入框：planY=%.1f usageY=%.1f", planHead.Bounds.Y, usageRect.Y)
	}
	settleUI(tt)
	shotUI(t, tt, "mobile-chat-floating-meta.png")
	a.setThemeMode(themeDark)
	settleUI(tt)
	shotUI(t, tt, "mobile-chat-floating-meta-dark.png")
	a.setThemeMode(themeLight)
	settleUI(tt)

	if err := tt.Click("收起任务计划"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "收起悬浮计划步骤", func() bool {
		return !tt.HasText("准备灰度") && !tt.HasText("正式发布")
	})
	inputCollapsed, _ := accessInfo(tt, "消息输入")
	if inputCollapsed.Bounds != inputBefore.Bounds {
		t.Fatalf("收起悬浮计划也不应改变输入框位置: %+v", inputCollapsed.Bounds)
	}
	assertTouchTarget(t, tt, "展开任务计划")

	// 后续 usage 事件实时更新悬浮条；新一轮尚未回报 usage 时保留最近一次已知用量。
	m2.usage.Set(&usageView{Model: "model-b", Input: 1500, Output: 410, ContextUsed: 450, ContextWindow: 1000})
	st.appendMessage(newChatMessage(9003, false, "第三轮回复", true))
	tt.Frame()
	waitTextUI(t, tt, "上下文 45%")
}

// TestMobileComposerFocusMultilineDraftAndOffline 覆盖输入框专项优化：
// 聚焦描边光环、Enter 换行与 Cmd/Ctrl+Enter 发送、保留代码缩进、5 行封顶内滚、
// 断线草稿保留与去连接入口、生成中草稿提示与实色停止键。
func TestMobileComposerFocusMultilineDraftAndOffline(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "输入框测试", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "输入框测试")
	promptCount := func() int {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.promptSeen)
	}

	inputEmpty, _ := accessInfo(tt, "消息输入")
	ringCount := func() int {
		n := 0
		img := tt.Image()
		for y := int(inputEmpty.Bounds.Y) - 12; y <= int(inputEmpty.Bounds.Y); y++ {
			if pixelRGB(img, 195, y) == "#2A211B" {
				n++
			}
		}
		return n
	}
	beforeRing := ringCount()
	focusField(t, tt, "消息输入")
	if !tt.Focused("消息输入") {
		t.Fatal("点击后消息输入应获得焦点")
	}
	if afterRing := ringCount(); afterRing == 0 || afterRing == beforeRing {
		t.Fatalf("聚焦时胶囊顶部边框应出现墨色描边：未聚焦 %d 像素，聚焦后 %d 像素", beforeRing, afterRing)
	}

	// 普通回车插入换行，不触发发送。
	tt.Type("第一行")
	tt.Key(0, ui.KeyEnter)
	tt.Type("第二行")
	st := a.currentChat.Peek()
	if got := st.draft.Peek(); got != "第一行\n第二行" || promptCount() != 0 {
		t.Fatalf("普通 Enter 应只换行不发送: draft=%q prompts=%d", got, promptCount())
	}
	tt.Type("\n第三行\n第四行\n第五行")
	tt.Frame()
	inputFive, _ := accessInfo(tt, "消息输入")
	if inputFive.Bounds.H <= inputEmpty.Bounds.H || inputFive.Bounds.H > 150 {
		t.Fatalf("多行输入应在 1–5 行区间增长: 单行高 %.1f 当前高 %.1f", inputEmpty.Bounds.H, inputFive.Bounds.H)
	}
	assertTouchTarget(t, tt, "消息输入", "发送")
	settleUI(tt)
	shotUI(t, tt, "mobile-composer-multiline.png")

	// 超过 5 行后高度封顶，文本在输入框内部滚动。
	tt.Type("\n第六行\n第七行")
	tt.Frame()
	inputSeven, _ := accessInfo(tt, "消息输入")
	if inputSeven.Bounds.H > inputFive.Bounds.H+1 {
		t.Fatalf("超过 5 行后输入框不应继续变高: 5 行高 %.1f，7 行高 %.1f", inputFive.Bounds.H, inputSeven.Bounds.H)
	}

	// Cmd/Ctrl+Enter 发送，并保留代码缩进、去掉末尾多余空行。
	st.draft.Set("  if ok {\r\n    run()\r\n  }\r\n\r\n")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	waitUntil(t, tt, "快捷键发送草稿", func() bool { return promptCount() == 1 && st.draft.Peek() == "" })
	fake.mu.Lock()
	sent := fake.promptSeen[len(fake.promptSeen)-1]
	fake.mu.Unlock()
	if !strings.HasSuffix(sent, "|  if ok {\n    run()\n  }") {
		t.Fatalf("发送内容应保留代码缩进并统一换行: %q", sent)
	}

	// 模拟网络异常断开：发送进离线队列（不直发），连上后自动发送。
	st.draft.Set("断线前写了一半的提示")
	a.onTransportClosed(fake)
	tt.Frame()
	waitTextUI(t, tt, "未连接，发送将加入队列")
	assertTouchTarget(t, tt, "去首页连接电脑", "消息输入", "发送")
	focusField(t, tt, "消息输入")
	tt.Key(ui.Cmd, ui.KeyEnter)
	a.send() // 草稿已入队清空，重复 send 不应再入队
	tt.Frame()
	if st.draft.Peek() != "" || promptCount() != 1 || a.queuedFor(st.sessionID) != 1 {
		t.Fatalf("断线发送应只入队一条: draft=%q prompts=%d queued=%d",
			st.draft.Peek(), promptCount(), a.queuedFor(st.sessionID))
	}
	waitTextUI(t, tt, "1 条待发送，连上后自动发送")
	settleUI(tt)
	shotUI(t, tt, "mobile-composer-offline-draft.png")

	if err := tt.Click("去首页连接电脑"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "返回首页连接", func() bool { return a.screen.Peek() == int(screenHome) })
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	// 连上后离线队列自动发送，队列清空。
	waitUntil(t, tt, "离线队列自动发送", func() bool {
		return promptCount() == 2 && a.queuedFor(st.sessionID) == 0
	})
	// 队列轮次在首页完成，该会话标未读；打开后清除。
	if err := tt.Click("打开会话 输入框测试，未读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "回到原会话且未读清除", func() bool {
		return a.screen.Peek() == int(screenChat) && !a.sessionUnread(st.sessionID)
	})
	st.draft.Set("生成中写下一稿")

	// 生成中编辑下一条草稿时显示保留提示与实色停止按钮。
	st.streaming.Set(true)
	tt.Frame()
	waitTextUI(t, tt, "本轮生成中，草稿已保留，结束后可发送")
	assertTouchTarget(t, tt, "停止", "消息输入")
	if _, ok := accessInfo(tt, "发送"); ok {
		t.Fatal("生成中不应同时出现发送按钮")
	}
	settleUI(tt)
	stopInfo, _ := tt.AccessByRole(ui.RoleButton, "停止")
	if got := pixelRGB(tt.Image(), int(stopInfo.Bounds.X+7), int(stopInfo.Bounds.Y+stopInfo.Bounds.H/2)); got != "#B42318" {
		t.Fatalf("停止按钮应稳定在实色警示红 #B42318，实际 %s", got)
	}
	shotUI(t, tt, "mobile-composer-streaming-draft.png")
}

func TestDraftForSend(t *testing.T) {
	if got, ok := draftForSend("  if ok {\r\n    run()\r\n  }\r\n\r\n"); !ok || got != "  if ok {\n    run()\n  }" {
		t.Fatalf("draftForSend 规范化不符: got=%q ok=%v", got, ok)
	}
	if _, ok := draftForSend(" \n\t \r\n"); ok {
		t.Fatal("纯空白草稿不应发送")
	}
}
