package ui

// 「← 返回会话」统一入口回归:任务/记忆/插件列表/队列
// 四处共用 returnSessionButton 与同一返回目标口径——
// 回进入前的会话,整页互跳不覆盖来源,无来源/来源已删
// 回主会话;文案与组件单一出处。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/memory"
)

// returnSessionFixture:机器人 1 主会话 10、旁聊 11(来源)、
// 机器人 2 主会话 20(漂移干扰),当前停在旁聊 11。
func returnSessionFixture(t *testing.T) (*UI, *app.App) {
	t.Helper()
	isolateStatePath(t)
	now := time.Date(2026, 12, 30, 22, 0, 0, 0, time.Local)
	a := taskFixtureApp(t, now)
	a.SetMemoryStore(memory.NewLocal(
		filepath.Join(t.TempDir(), "memory.json"), nil))
	a.Sessions = append(a.Sessions, &app.Session{
		ID: 11, BotID: 1, Title: "旁聊", Kind: app.SessionKindSide,
		ExecMode: app.ExecModeRobot, Updated: now,
	})
	a.ActiveID = 11
	return New(a), a
}

func TestReturnSessionAllPages(t *testing.T) {
	pages := []struct {
		name string
		open func(u *UI)
		back func(u *UI)
		isUp func(u *UI) bool
	}{
		{"任务", func(u *UI) { u.openTaskPage() },
			func(u *UI) { u.backToReturnSession() },
			func(u *UI) bool { return u.taskPage }},
		{"记忆", func(u *UI) { u.openMemoryPage() },
			func(u *UI) { u.backToReturnSession() },
			func(u *UI) bool { return u.memoryPage }},
		{"插件列表", func(u *UI) { u.openPluginList() },
			func(u *UI) { u.closePluginList(nil) },
			func(u *UI) bool { return u.pluginListPage }},
		{"队列弹窗", func(u *UI) { u.openQueueModal() },
			func(u *UI) {
				u.queueModalUp = false
				u.backToReturnSession()
			},
			func(u *UI) bool { return u.queueModalUp }},
	}
	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			u, a := returnSessionFixture(t)
			p.open(u)
			if !p.isUp(u) || u.pageReturnSessionID != 11 {
				t.Fatalf("打开应记来源 11: up=%v return=%d",
					p.isUp(u), u.pageReturnSessionID)
			}
			// 页内 ActiveID 漂移不改返回目标。
			a.ActiveID = 20
			p.back(u)
			if p.isUp(u) || a.ActiveID != 11 {
				t.Fatalf("返回应回来源会话 11: up=%v active=%d",
					p.isUp(u), a.ActiveID)
			}
		})
	}
}

// 整页互跳:任务页再开记忆页,来源仍是最初的会话。
func TestReturnSessionPageToPageKeepsSource(t *testing.T) {
	u, a := returnSessionFixture(t)
	u.openTaskPage()
	a.ActiveID = 20
	u.openMemoryPage()
	if u.pageReturnSessionID != 11 {
		t.Fatalf("整页互跳不应覆盖来源: %d", u.pageReturnSessionID)
	}
	u.backToReturnSession()
	if u.memoryPage || u.taskPage || a.ActiveID != 11 {
		t.Fatalf("返回应回来源 11 且关整页: mem=%v task=%v active=%d",
			u.memoryPage, u.taskPage, a.ActiveID)
	}
}

// 无来源/来源已删:回当前机器人主会话,不停在已删会话。
func TestReturnSessionFallbackMain(t *testing.T) {
	u, a := returnSessionFixture(t)
	u.memoryPage = true
	u.pageReturnSessionID = 0
	u.backToReturnSession()
	if u.memoryPage || a.ActiveID != 10 {
		t.Fatalf("无来源应回主会话 10: mem=%v active=%d",
			u.memoryPage, a.ActiveID)
	}

	a.ActiveID = 11
	u.openPluginList()
	kept := a.Sessions[:0]
	for _, s := range a.Sessions {
		if s.ID != 11 {
			kept = append(kept, s)
		}
	}
	a.Sessions = kept
	u.closePluginList(nil)
	if u.pluginListPage || a.ActiveID != 10 {
		t.Fatalf("来源已删应回主会话 10: list=%v active=%d",
			u.pluginListPage, a.ActiveID)
	}
}

// 界面实点:记忆页与队列弹窗的返回键同文案、真回会话。
func TestReturnSessionButtonClick(t *testing.T) {
	u, a := returnSessionFixture(t)
	u.openMemoryPage()
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click(returnSessionLabel); err != nil {
		t.Fatalf("点记忆页返回键: %v", err)
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if u.memoryPage || a.ActiveID != 11 {
		t.Fatalf("记忆页返回应回 11: mem=%v active=%d",
			u.memoryPage, a.ActiveID)
	}

	u.openQueueModal()
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click(returnSessionLabel); err != nil {
		t.Fatalf("点队列弹窗返回键: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if u.queueModalUp || a.ActiveID != 11 {
		t.Fatalf("队列返回应关弹窗回 11: up=%v active=%d",
			u.queueModalUp, a.ActiveID)
	}
}

// 单一出处:文案字面量只在 return_session.go,四处接入
// 都走 returnSessionButton,不再各写「返回对话」按钮。
func TestReturnSessionSingleSource(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	wired := map[string]bool{
		"task_list.go": false, "memory_page_retained.go": false,
		"plugin_list_retained.go": false, "queue_modal.go": false,
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") ||
			strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		if name != "return_session.go" &&
			strings.Contains(src, `"`+returnSessionLabel+`"`) {
			t.Errorf("%s 不应自写返回文案,走 returnSessionButton", name)
		}
		if _, ok := wired[name]; ok {
			wired[name] = strings.Contains(src, "returnSessionButton(")
			if strings.Contains(src, `"返回对话"`) {
				t.Errorf("%s 仍有旧「返回对话」按钮", name)
			}
		}
	}
	for name, ok := range wired {
		if !ok {
			t.Errorf("%s 未接入 returnSessionButton", name)
		}
	}
}

// Esc 与返回键同路:记忆页 Esc 回来源会话;队列弹窗
// 开着时 Esc 归弹窗(只关弹窗,不跳会话)。
func TestReturnSessionEscape(t *testing.T) {
	u, a := returnSessionFixture(t)
	u.openMemoryPage()
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if u.memoryPage || a.ActiveID != 11 {
		t.Fatalf("记忆页 Esc 应回来源 11: mem=%v active=%d",
			u.memoryPage, a.ActiveID)
	}

	u.openTaskPage()
	u.openQueueModal()
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if u.queueModalUp || !u.taskPage {
		t.Fatalf("队列 Esc 应只关弹窗留在任务页: queue=%v task=%v",
			u.queueModalUp, u.taskPage)
	}
}
