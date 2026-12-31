package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"os"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestSidebarSearchExplainsMatchAndEmptyResult 守住第一轮 UI 评审后的搜索反馈：
// 正文命中时结果行给出带关键词的上下文片段，而不是只显示无关标题；零命中时
// 给出解释与「清除搜索」恢复动作，不再留下空白侧栏。
func TestSidebarSearchExplainsMatchAndEmptyResult(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	a.Sessions = append(a.Sessions, &app.Session{
		ID: 2, BotID: 1, Title: "项目计划", Updated: time.Now().Add(-time.Hour),
		Preview: "下周准备发布新版本，请确认时间和负责人。",
	})
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 700)
	tt.Frame()
	mods, key := hotkey(t, "mod+k")
	tt.Key(mods, key)
	tt.Frame()
	tt.Type("发布")
	tt.Frame()
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	if !tt.HasText("项目计划") {
		t.Fatalf("正文命中的会话应出现在结果中: %v", tt.Texts())
	}
	if !strings.Contains(joined, "下周准备发布新版本") {
		t.Fatalf("结果行应展示包含关键词的上下文片段，而不只是标题: %v", tt.Texts())
	}
	shot(t, tt, "sidebar-search-snippet.png")
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "你好"); ok {
		t.Fatalf("未命中的会话不应出现在侧栏结果中: %v", tt.Texts())
	}

	// Esc 清词后输入一个不可能命中的词：空态应说明原因并可一键恢复。
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	tt.Frame()
	tt.Key(mods, key)
	tt.Frame()
	tt.Type("绝无此词的查询")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有找到相关对话") {
		t.Fatalf("零命中时应给出明确空态: %v", tt.Texts())
	}
	shot(t, tt, "sidebar-search-empty.png")
	if err := tt.Click("清除搜索"); err != nil {
		t.Fatalf("空态应提供可点击的清除搜索: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if info, ok := tt.Access("搜索对话"); !ok || info.Value != "" {
		t.Fatalf("清除搜索应恢复空关键词: ok=%v value=%q", ok, info.Value)
	}
	if !tt.HasText("机器人") || !tt.HasText("小A") {
		t.Fatalf("清除后应恢复正常的机器人侧栏: %v", tt.Texts())
	}
}

// TestCapsDrawerFiltersByHumanPurposeOrIdentifier 守住能力抽屉的即时检索：
// 工具可按用途/名称过滤，切到技能页后仍沿用同一关键词，只留下匹配项。
func TestCapsDrawerFiltersByHumanPurposeOrIdentifier(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)
	if _, ok := tt.Access("搜索能力"); !ok {
		t.Fatalf("能力抽屉应提供可访问的搜索框: %v", tt.AccessAll())
	}
	if err := tt.Click("搜索能力"); err != nil {
		t.Fatalf("聚焦能力搜索失败: %v", err)
	}
	tt.Type("执行 shell")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("shell_exec") {
		t.Fatalf("按用途关键词应保留匹配工具: %v", tt.Texts())
	}
	if tt.HasText("read_file") || tt.HasText("skill_list") {
		t.Fatalf("不匹配的工具应被过滤: %v", tt.Texts())
	}
	if !tt.HasText("1 / 3 个工具") {
		t.Fatalf("搜索时应同时显示命中数与总数: %v", tt.Texts())
	}
	shot(t, tt, "caps-search-filtered.png")

	// 同一关键词切到技能页：两项技能都不匹配，应显示解释空态而不是原来的技能。
	clickCapsTab(t, tt, "技能")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有匹配") || !tt.HasText("0 / 2 个技能") {
		t.Fatalf("当前类目无匹配时应显示空态说明: %v", tt.Texts())
	}
	if tt.HasText("GitHub Trending") || tt.HasText("天气查询") {
		t.Fatalf("技能页不应绕过搜索条件展示全部技能: %v", tt.Texts())
	}
}

// TestLogPanelNarrowsByKeywordAndSeverity 守住长日志的第二轮可读性优化：
// 关键词只保留命中行；「仅问题」保留错误及其堆栈延续行、隐藏普通装配行；
// 叠加后没有命中时给出解释而不是一块无法判断的空白。
func TestLogPanelNarrowsByKeywordAndSeverity(t *testing.T) {
	_, tt := logsApp(t)
	if !tt.HasText("===== 启动 agent") || !tt.HasText("jsrt: JS 异常") {
		t.Fatalf("筛选前应显示完整日志: %v", tt.Texts())
	}
	// 仅问题：错误行与紧随其后的 at 堆栈行都保留，普通启动行隐藏。
	if err := tt.Click("仅问题"); err != nil {
		t.Fatalf("切到仅问题失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("jsrt: JS 异常") || !tt.HasText("at plugin.ts") {
		t.Fatalf("仅问题应保留错误及堆栈: %v", tt.Texts())
	}
	if tt.HasText("===== 启动 agent") {
		t.Fatalf("仅问题不应显示普通启动行: %v", tt.Texts())
	}
	// 在错误行里再搜一个不存在的词：空态应说明是筛选无结果。
	if err := tt.Click("搜索日志"); err != nil {
		t.Fatalf("聚焦日志搜索失败: %v", err)
	}
	tt.Type("绝不会命中的词")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有匹配的日志行") {
		t.Fatalf("关键词与级别叠加无命中时应显示空态: %v", tt.Texts())
	}
	if tt.HasText("jsrt: JS 异常") {
		t.Fatalf("不匹配的日志行不应保留: %v", tt.Texts())
	}

	// 重新打开面板恢复全部；仅用关键词即可命中错误行并隐藏无关启动行。
	_, tt = logsApp(t)
	if err := tt.Click("搜索日志"); err != nil {
		t.Fatalf("聚焦日志搜索失败: %v", err)
	}
	tt.Type("列目录")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("jsrt: JS 异常") {
		t.Fatalf("关键词应保留命中行: %v", tt.Texts())
	}
	if tt.HasText("===== 启动 agent") || tt.HasText("at plugin.ts") {
		t.Fatalf("关键词应过滤不匹配的普通行与堆栈行: %v", tt.Texts())
	}
	shot(t, tt, "log-panel-filtered.png")
}

// TestPluginListShowsFriendlyNamesAndCollapsesTechDetails 守住插件信息层级：
// 早期只有英文 slug 的内置插件显示中文用途名，原始 ID 仍可核对；槽位与能力
// 等技术契约默认收起，按行展开，不再占满每张卡的常驻第二行。
func TestPluginListShowsFriendlyNamesAndCollapsesTechDetails(t *testing.T) {
	_, tt := pluginPageApp(t)
	openPluginListPage(t, tt)
	if !tt.HasText("MCP 服务器") || !tt.HasText("定时任务") {
		t.Fatalf("技术 slug 插件应显示可读的用途名: %v", tt.Texts())
	}
	if !tt.HasText("#mcp-client") || !tt.HasText("#schedule-helper") {
		t.Fatalf("原始插件 ID 仍应保留供核对: %v", tt.Texts())
	}
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, "槽位 ") || strings.Contains(joined, "能力 host.") {
		t.Fatalf("技术详情默认应收起，不占满常驻卡片: %v", tt.Texts())
	}
	// A2UI 界面改为对话内联渲染后无槽位行,逐个展开「技术详情」直到看到槽位明细。
	for i := 0; i < 4; i++ {
		if err := tt.Click("技术详情"); err != nil {
			t.Fatalf("应有可展开技术详情的入口: %v", err)
		}
		tt.Frame()
		tt.Frame()
		if strings.Contains(strings.Join(tt.Texts(), "\n"), "槽位 ") {
			break
		}
	}
	joined = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "槽位 ") {
		t.Fatalf("展开后应显示槽位等技术详情: %v", tt.Texts())
	}
	if _, ok := tt.Find("收起详情"); !ok {
		t.Fatalf("展开后应提供收起入口: %v", tt.Texts())
	}
	shot(t, tt, "plugin-list-details-expanded.png")
}

// TestLogClearRequiresDangerConfirmation 守住不可恢复的清空动作：第一次点
// 垃圾桶只打开危险确认，不直接改文件；取消保留原日志，明确确认后才清空。
func TestLogClearRequiresDangerConfirmation(t *testing.T) {
	_, tt := logsApp(t)
	path, err := app.BotLogPath(4)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || len(strings.TrimSpace(string(data))) == 0 {
		t.Fatalf("清空确认前日志应有内容: len=%d err=%v", len(data), err)
	}
	if err := tt.Click("清空这个日志"); err != nil {
		t.Fatalf("点清空日志失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("清空这个日志？") {
		t.Fatalf("清空日志前应弹二次确认: %v", tt.Texts())
	}
	if data, _ := os.ReadFile(path); len(strings.TrimSpace(string(data))) == 0 {
		t.Fatal("仅打开确认框不得清空文件")
	}
	shot(t, tt, "log-clear-confirm.png")
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点取消清空失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if data, _ := os.ReadFile(path); len(strings.TrimSpace(string(data))) == 0 {
		t.Fatal("取消后应保留原日志")
	}
	if err := tt.Click("清空这个日志"); err != nil {
		t.Fatalf("再次点清空日志失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("清空"); err != nil {
		t.Fatalf("确认清空失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if data, err := os.ReadFile(path); err != nil || len(strings.TrimSpace(string(data))) != 0 {
		t.Fatalf("确认后日志应被清空: len=%d err=%v", len(data), err)
	}
	if tt.HasText("jsrt: JS 异常") {
		t.Fatalf("清空后旧日志行不应残留: %v", tt.Texts())
	}
}

// TestShortcutsAfterCapsModalClose 守住能力弹窗模态语义：
// 弹窗开着时不抢侧栏焦点,关闭后 Ctrl/⌘+K 恢复聚焦搜索。
func TestShortcutsAfterCapsModalClose(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)
	if err := tt.Click("关闭能力"); err != nil {
		t.Fatalf("关闭能力弹窗失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	mods, key := hotkey(t, "mod+k")
	tt.Key(mods, key)
	tt.Frame()
	if !tt.Focused("搜索对话") {
		t.Fatal("关闭弹窗后 Ctrl/⌘+K 应聚焦侧栏搜索")
	}
}

// TestCapsModalOnWideWindow 守住能力弹窗承载：宽窗居中
// 880 弹窗列出能力,关闭后对话输入仍可用;普通宽度同理。
func TestCapsModalOnWideWindow(t *testing.T) {
	_, tt := capsAppAt(t, 1600, 900)
	expandCaps(t, tt)
	search, ok := tt.Access("搜索能力")
	if !ok {
		t.Fatalf("能力弹窗缺少搜索框: %v", tt.AccessAll())
	}
	// 弹窗宽 880 居中:内容左缘约 (1600-880)/2=360 起。
	if search.Bounds.X < 300 || search.Bounds.X > 500 {
		t.Fatalf("1600 宽时能力弹窗应居中,搜索框 x=%.2f", search.Bounds.X)
	}
	if search.Bounds.W < 600 {
		t.Fatalf("弹窗内搜索框应占满可读宽度,得到 %.2f", search.Bounds.W)
	}
	if !tt.HasText("read_file") || !tt.HasText("shell_exec") {
		t.Fatalf("弹窗应正常列出能力: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "关闭能力"); !ok {
		t.Fatal("能力弹窗应提供关闭入口")
	}
	shot(t, tt, "caps-modal-wide.png")
	if err := tt.Click("关闭能力"); err != nil {
		t.Fatalf("关闭能力弹窗失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Access("搜索能力"); ok {
		t.Fatalf("关闭后不应残留能力搜索框: %v", tt.AccessAll())
	}
	if !hasSendButton(tt) {
		t.Fatal("关闭后对话输入应仍可用")
	}

	// 普通 1180 宽同为弹窗:能力可达,关闭后发送可用。
	_, sheet := capsAppAt(t, 1180, 820)
	expandCaps(t, sheet)
	if _, ok := sheet.Access("搜索能力"); !ok {
		t.Fatalf("普通宽度能力弹窗缺少搜索框: %v", sheet.AccessAll())
	}
	if err := sheet.Click("关闭能力"); err != nil {
		t.Fatal(err)
	}
	sheet.Advance(250 * time.Millisecond)
	sheet.Frame()
	if !hasSendButton(sheet) {
		t.Fatal("普通宽度关闭后发送按钮缺失")
	}
}
