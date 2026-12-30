package ui

// 记忆查看页:列表、筛选、删除确认。

import (
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/memory"
)

// memoryPageFixture 造一个带三条记忆的页面。
func memoryPageFixture(t *testing.T) (*UI, *app.App) {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	a := &app.App{Prefs: app.Prefs{Onboarded: true}}
	a.SetMemoryStore(memory.NewLocal(filepath.Join(dir, "memory.json"), nil))
	m := a.Memory()
	if _, _, err := m.Write(memory.Global, "用户偏好中文回答", []string{"preference"}, 4, "user"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Write(memory.BotScope(1), "项目代号是凤凰", []string{"project"}, 3, "agent"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Write(memory.LeaderScope(2), "组约定:先写测试", nil, 3, "host"); err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openMemoryPage()
	return u, a
}

// TestMemoryPageListsAndFilters 守住列表与筛选:三条都在,按作用域与关键词能缩小。
func TestMemoryPageListsAndFilters(t *testing.T) {
	u, _ := memoryPageFixture(t)
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	for _, want := range []string{"记忆", "3 条", "用户偏好中文回答", "项目代号是凤凰", "组约定:先写测试"} {
		if !tt.HasText(want) {
			t.Fatalf("记忆页缺少 %q: %v", want, tt.Texts())
		}
	}
	shotOnboard(t, tt, "memory-page.png")

	// 按作用域筛选:只留 bot:1。
	u.memScope = "bot"
	tt.Frame()
	if !tt.HasText("项目代号是凤凰") || tt.HasText("用户偏好中文回答") {
		t.Fatalf("bot 筛选不对: %v", tt.Texts())
	}
	// 关键词筛选。
	u.memScope = ""
	u.memQuery = "中文"
	tt.Frame()
	if !tt.HasText("用户偏好中文回答") || tt.HasText("项目代号是凤凰") {
		t.Fatalf("关键词筛选不对: %v", tt.Texts())
	}
	// 清空筛选回到全部。
	u.memQuery = ""
	tt.Frame()
	if !tt.HasText("3 条") {
		t.Fatalf("清空筛选后应回到全部: %v", tt.Texts())
	}
}

// TestMemoryPageDelete 守住删除:点垃圾桶 → 确认 → 记录消失、统计更新。
func TestMemoryPageDelete(t *testing.T) {
	u, a := memoryPageFixture(t)
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()

	// 第一条(按更新时间倒序,最新是组记忆)删除。
	if err := tt.Click("删除这条记忆"); err != nil {
		t.Fatalf("点删除失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("确认删除失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()

	if _, total, err := a.Memory().List("", 0, 0); err != nil || total != 2 {
		t.Fatalf("删除后应剩 2 条: total=%d err=%v", total, err)
	}
	if tt.HasText("组约定:先写测试") {
		t.Fatalf("被删记录仍在页面上: %v", tt.Texts())
	}
	if !tt.HasText("2 条") {
		t.Fatalf("统计应更新为 2 条: %v", tt.Texts())
	}
}

// TestMemoryPageOpenFromMenu 守住入口:用户菜单里的「记忆」能打开整页。
func TestMemoryPageOpenFromMenu(t *testing.T) {
	u, _ := memoryPageFixture(t)
	u.memoryPage = false
	u.userMenu = true
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	if err := tt.Click("记忆"); err != nil {
		t.Fatalf("点记忆入口失败: %v", err)
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if !u.memoryPage {
		t.Fatal("应打开记忆页")
	}
	if err := tt.Click("← 返回会话"); err != nil {
		t.Fatalf("点返回失败: %v", err)
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if u.memoryPage {
		t.Fatal("返回后应关闭记忆页")
	}
}
