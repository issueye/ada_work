package ui

import (
	"github.com/egoist/mygo/ui"
	"strings"
	"testing"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

	"ada_chat/internal/design"
	"ada_chat/internal/memory"
)

// TestClassifyLogLinesKeepsStackTraceWithIssue 守住日志级别启发式：普通装配行
// 不染色；错误/警告识别明显关键词，错误后的 at/缩进堆栈行继承级别。
func TestClassifyLogLinesKeepsStackTraceWithIssue(t *testing.T) {
	lines := []string{
		"[js] compaction-basic(ts) 装配完成",
		"[warn] 缓存目录不可用，重试一次",
		"jsrt: JS 异常: Error: 目录被拒绝",
		"    at plugin.ts:46:9",
		"后续装配完成",
	}
	got := classifyLogLines(lines)
	want := []logSeverity{logInfo, logWarning, logError, logError, logInfo}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d severity = %v, want %v (%q)", i, got[i], want[i], lines[i])
		}
	}
	errs, warns := countLogSeverities(lines, got)
	if errs != 1 || warns != 1 {
		t.Fatalf("级别计数 = %d 错误 / %d 警告, want 1 / 1(堆栈延续不重复计数)", errs, warns)
	}
	// 关键词匹配不区分大小写且要求全部命中。
	filtered, kinds := filterLogLines(lines, got, "JS ERROR", 0)
	if len(filtered) != 1 || filtered[0] != lines[2] || kinds[0] != logError {
		t.Fatalf("关键词筛选结果不对: %#v %#v", filtered, kinds)
	}
	filtered, _ = filterLogLines(lines, got, "", 1)
	if len(filtered) != 3 {
		t.Fatalf("仅问题应保留错误+堆栈+警告共 3 行, got %#v", filtered)
	}
}

// TestClassifyLogLinesStructuredLevel 守住截图同款日志:level=WARN 行含
// 「失败/超时」仍是警告;带缩进的普通装配行不继承上一条问题级别
// (曾把 196 行误报成 47 错误、0 警告)。
func TestClassifyLogLinesStructuredLevel(t *testing.T) {
	lines := []string{
		"  [js] 回顾:写入 2 条 归纳/总结",
		`time=2026-12-26T09:54:08+08:00 level=WARN msg=事件监听失败 event=agent/turn-end err="ETIMEOUT: 监听器超时(2s)"`,
		"  [js] 回顾:跳过(本轮已中止)",
		"  [js] memory-helper 装配完成(source=host.memory)",
		"time=2026-12-26T09:55:00+08:00 level=INFO msg=装配完成 err=none",
	}
	got := classifyLogLines(lines)
	want := []logSeverity{logInfo, logWarning, logInfo, logInfo, logInfo}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d severity = %v, want %v (%q)", i, got[i], want[i], lines[i])
		}
	}
	errs, warns := countLogSeverities(lines, got)
	if errs != 0 || warns != 1 {
		t.Fatalf("级别计数 = %d 错误 / %d 警告, want 0 / 1", errs, warns)
	}
}

// TestMemoryPageCollapsesAndExpandsLongRecord 守住长记忆的渐进披露：默认只画
// 四行摘要并给出展开入口，展开后完整显示且可再次收起；原文始终没有改写。
func TestMemoryPageCollapsesAndExpandsLongRecord(t *testing.T) {
	u, a := memoryPageFixture(t)
	long := strings.Repeat("这是一条需要完整保留的项目约束，", 16)
	rec, _, err := a.Memory().Write(memory.Global, long, []string{"long"}, 3, "user")
	if err != nil {
		t.Fatal(err)
	}
	u.memScope, u.memQuery = "", ""
	u.loadMemories()
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("展开全文"); !ok {
		t.Fatalf("长记忆默认应显示展开全文入口: %v", tt.Texts())
	}
	if u.memExpanded[rec.ID] {
		t.Fatal("默认不应处于展开状态")
	}
	shotOnboard(t, tt, "memory-long-collapsed.png")
	if err := tt.Click("展开全文"); err != nil {
		t.Fatalf("点展开全文失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !u.memExpanded[rec.ID] {
		t.Fatal("点击后应记住该条展开状态")
	}
	if _, ok := tt.Find("收起全文"); !ok {
		t.Fatalf("展开后应显示收起全文: %v", tt.Texts())
	}
	shotOnboard(t, tt, "memory-long-expanded.png")
	if err := tt.Click("收起全文"); err != nil {
		t.Fatalf("点收起全文失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if u.memExpanded[rec.ID] {
		t.Fatal("再次点击应收起")
	}
	if _, total, err := a.Memory().List("", 0, 0); err != nil || total != 4 {
		t.Fatalf("展开/收起不应增删记忆: total=%d err=%v", total, err)
	}
}

// TestSettingsLargeWindowCentersBoundedPanel 守住宽屏常规设置的限宽：1192 宽
// 时原生 Settings 面板最宽 1000 并水平居中，导航与输入不再贴满超长整行；
// 背景仍由整页暖白 Surface 铺满。980 及以下窄窗继续由原有整页测试守护。
func TestSettingsLargeWindowCentersBoundedPanel(t *testing.T) {
	u, _, _ := settingsApp(t)
	u.settingsTab = settingsTabProfile
	u.onboardActive = false
	tt := hostui.NewTester(u.Root(), 1192, 870)
	tt.Frame()
	tt.Frame()
	search, ok := tt.Access("搜索设置")
	if !ok {
		t.Fatalf("宽屏设置页缺少搜索设置: %v", tt.AccessAll())
	}
	// 面板左缘=(1192-1000)/2=96；原生导航内搜索框再内缩 12，约在 x=108。
	if search.Bounds.X < 100 || search.Bounds.X > 120 {
		t.Fatalf("1192 宽时 Settings 应居中限宽 1000（搜索框 X≈108），得到 %.2f", search.Bounds.X)
	}
	// 居中留白不能是突兀的空白条：左缘延续原生导航叠层，右边与 Surface 同色。
	tk := design.ConfigForSkin("terracotta", "onevra").Tokens(false)
	nav := theme.Mix(tk.BgContainer, tk.Text, 0.035)
	if got := tt.Image().RGBAAt(4, 420); got.R != nav.R || got.G != nav.G || got.B != nav.B {
		t.Fatalf("1192 宽设置页最左缘应延续导航叠层 %v, got %v", nav, got)
	}
	if search.Bounds.X+192 > 1000+96 {
		t.Fatalf("导航不应越过限宽面板右缘: %+v", search.Bounds)
	}
	shotOnboard(t, tt, "settings-wide-centered.png")
	edit, ok := tt.AccessByRole(ui.RoleTextField, "显示名称")
	if !ok {
		t.Fatalf("宽屏个人资料页缺少显示名称输入: %v", tt.AccessAll())
	}
	if edit.Bounds.W > 365 {
		t.Fatalf("显示名称输入应保持紧凑宽度约 360，不被拉满整个右栏: %.2f", edit.Bounds.W)
	}
}
