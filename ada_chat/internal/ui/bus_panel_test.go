package ui_test

// 消息总线面板的入口与最小交互:插件抽屉 → open 事件 → 弹窗;
// 面板自己订阅、取消订阅都走 host.bus.* 服务。

import (
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/ui"
)

// TestPluginTrayOpensBusPanel 守住「面板有入口、点得开、订阅生效」。
// 这条用例是之前缺口的回归:bus-panel 只画在 dialog.layer 上,托盘
// 不给 dialog-only 插件发 open 事件时点图标只会落到插件详情页,
// 用户永远打不开面板。现口径:dialog-only 统一发 open。
//
// 不建机器人:机器人行 tooltip 每帧读 broker 计数,而测试里的 dispatch 是
// 同 goroutine 直调,订阅写入与逐帧绘制会落在两个 goroutine 上;没有机器人行
// 就没有这条读取路径,测试仍覆盖面板本身。
func TestPluginTrayOpensBusPanel(t *testing.T) {
	a := baseApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()

	openPluginFromTray(t, tt, "消息总线")
	waitText(t, tt, "订阅（本面板）")
	waitText(t, tt, "最近消息（全总线）")
	shot(t, tt, "bus-panel.png")

	// 默认过滤器 topic/#，点一次就建面板自己的订阅；订阅行由 host.bus.list 回读。
	if err := tt.Click("订阅（本面板）"); err != nil {
		t.Fatalf("点订阅失败: %v", err)
	}
	waitText(t, tt, "插件 bus-panel·topic/#")

	// 发一条总线消息（走宿主服务，模拟另一个参与者）：最近消息区出现正文，
	// 订阅了 topic/# 的面板实时消息区经 bus.event + bus.poll 收到同一条。
	// 无头画布点不到输入框的占位文本，所以这里不做键盘输入，只验证事件链路。
	if _, err := a.BusPublishPlugin("bus-panel", "topic/ui", "来自面板的实时消息", nil); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	waitText(t, tt, "来自面板的实时消息")

	// 批2:取消订阅先内联武装确认(丢队列),确认后才真取消。
	if err := tt.Click("取消订阅"); err != nil {
		t.Fatalf("点取消订阅失败: %v", err)
	}
	waitText(t, tt, "确认取消（丢队列）")
	if err := tt.Click("确认取消（丢队列）"); err != nil {
		t.Fatalf("确认取消订阅失败: %v", err)
	}
	waitNoText(t, tt, "插件 bus-panel·topic/#")
}
