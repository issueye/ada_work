package ui

import (
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"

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
	errs, warns := countLogSeverities(got)
	if errs != 2 || warns != 1 {
		t.Fatalf("级别计数 = %d 错误 / %d 警告, want 2 / 1", errs, warns)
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
	tt := mui.NewTester(u.Root, 980, 900)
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
