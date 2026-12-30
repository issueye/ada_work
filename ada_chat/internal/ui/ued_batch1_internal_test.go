package ui

// UED 批1止血守卫:H1 能力弹窗记忆块漏关、快捷键守卫
// 漏会话三弹窗、任务弹窗草稿跨子代理串话、执行中状态
// 条去暖黄(中性色调)。

import (
	"testing"
	"time"

	"ada_chat/internal/app"
)

func uedFixture(t *testing.T) *UI {
	t.Helper()
	isolateStatePath(t)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: time.Now(),
		}},
	}
	a.Prefs.Onboarded = true
	return New(a)
}

func TestUEDMemoryPageClosesCapsModal(t *testing.T) {
	u := uedFixture(t)
	u.capsUp, u.outputsUp, u.turnDetailUp = true, true, true
	u.openMemoryPageForBot(1)
	if u.capsUp || u.outputsUp || u.turnDetailUp {
		t.Fatalf("打开记忆页应先关会话三弹窗: caps=%v outputs=%v turn=%v",
			u.capsUp, u.outputsUp, u.turnDetailUp)
	}
	if !u.memoryPage {
		t.Fatal("记忆页应打开")
	}
}

func TestUEDOverlayOpenCoversSessionModals(t *testing.T) {
	if uedFixture(t).overlayOpen() {
		t.Fatal("无弹窗时 overlayOpen 应为 false")
	}
	for name, set := range map[string]func(*UI){
		"turnDetail":   func(u *UI) { u.turnDetailUp = true },
		"outputs":      func(u *UI) { u.outputsUp = true },
		"caps":         func(u *UI) { u.capsUp = true },
		"skillAudit":   func(u *UI) { u.skillAuditUp = true },
		"confirmDel":   func(u *UI) { u.confirmDel = true },
		"providerEdit": func(u *UI) { u.providerEditor = true },
		"modelEdit":    func(u *UI) { u.modelEditor = true },
		"compDialog":   func(u *UI) { u.compDialogUp = true },
	} {
		u := uedFixture(t)
		set(u)
		if !u.overlayOpen() {
			t.Fatalf("%s 开着时全局快捷键应被守卫挡住", name)
		}
	}
}

func TestUEDTaskModalDraftClearedOnSubjectSwitch(t *testing.T) {
	u := uedFixture(t)
	u.taskModalDraft = "给 A 的话"
	u.taskModalConclusionOpen = true
	g := &taskSubGroup{SessionID: 1, TurnID: 2, CallID: "b", Current: false}
	u.locateTaskStep(g, taskStepSnap{Key: "b:0"}, 0)
	if u.taskModalDraft != "" {
		t.Fatalf("切子代理应清草稿,残留 %q", u.taskModalDraft)
	}
	if u.taskModalConclusionOpen {
		t.Fatal("切子代理应重置结论展开态")
	}
	// 同主体定位不清草稿。
	u.taskModalDraft = "继续给 B"
	u.locateTaskStep(&taskSubGroup{Current: true}, taskStepSnap{Key: "b:1", ProcIdx: 0}, 1)
	if u.taskModalDraft != "继续给 B" {
		t.Fatalf("同主体定位不应清草稿: %q", u.taskModalDraft)
	}
}

func TestUEDStatusBarRunningNeutralTone(t *testing.T) {
	u := uedFixture(t)
	now := time.Now()
	sess := u.App.Sessions[0]
	sess.Messages = []*app.Message{{
		ID: 2, Role: app.RoleAssistant, Streaming: true,
		ExecMode: app.ExecModeRobot, At: now,
	}}
	bar := u.statusBarSnapshotOf(sess, now)
	if bar == nil || !bar.Running {
		t.Fatalf("执行中状态条应存在: %+v", bar)
	}
	if bar.Tone != 0 {
		t.Fatalf("执行中应中性色调(去暖黄),Tone=%d", bar.Tone)
	}
}
