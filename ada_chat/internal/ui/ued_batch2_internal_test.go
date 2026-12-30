package ui

// UED 批2确认口径守卫:内联确认武装/过期/单槽、丢弃
// 旁聊两段式、审批剩余倒计时与排队横幅。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
)

func TestUEDInlineConfirmArmExpireSingleSlot(t *testing.T) {
	u := uedFixture(t)
	u.armInlineConfirm(regenConfirmKey(1, 2))
	if !u.confirmArmed(regenConfirmKey(1, 2)) {
		t.Fatal("武装后应处于确认态")
	}
	if u.confirmArmed(regenConfirmKey(1, 3)) {
		t.Fatal("确认态不应串到另一条消息")
	}
	// 单槽:武装新键替换旧键。
	u.armInlineConfirm(deleteMsgConfirmKey(1, 2))
	if u.confirmArmed(regenConfirmKey(1, 2)) {
		t.Fatal("武装新动作应替换旧武装")
	}
	// 过期自动解除。
	u.inlineConfirmAt = time.Now().Add(-inlineConfirmWindow - time.Second)
	if u.confirmArmed(deleteMsgConfirmKey(1, 2)) {
		t.Fatal("过期武装不应仍可确认")
	}
	if u.inlineConfirmKey != "" {
		t.Fatal("过期应清除武装态")
	}
}

func TestUEDDiscardSideTwoStep(t *testing.T) {
	u := uedFixture(t)
	side := &app.Session{
		ID: 2, BotID: 1, Title: "旁聊", Kind: app.SessionKindSide,
		Updated: time.Now(),
	}
	u.App.Sessions = append(u.App.Sessions, side)
	if label := u.discardSideLabel(side); label != "丢弃旁聊" {
		t.Fatalf("未武装文案: %q", label)
	}
	// 第一次点只武装,不丢弃。
	if !u.handleSideSessionAction(nil, side, "discard-side") {
		t.Fatal("丢弃动作应被处理")
	}
	if u.App.SessionByID(2) == nil {
		t.Fatal("第一次点击不应丢弃旁聊")
	}
	if label := u.discardSideLabel(side); !strings.Contains(label, "确认丢弃") {
		t.Fatalf("武装后文案应明示确认: %q", label)
	}
	// 第二次点才执行。
	if !u.handleSideSessionAction(nil, side, "discard-side") {
		t.Fatal("确认丢弃应被处理")
	}
	if u.App.SessionByID(2) != nil {
		t.Fatal("确认后旁聊应被丢弃")
	}
}

func TestUEDApprovalRemainingAndQueueBanner(t *testing.T) {
	now := time.Now()
	ap := app.Approval{
		ID: "a1", Timeout: 30 * time.Second,
		ArrivedAt: now.Add(-12 * time.Second),
	}
	if left := approvalRemaining(ap, now); left != 18 {
		t.Fatalf("剩余应为 18 秒,得 %d", left)
	}
	ap.ArrivedAt = now.Add(-time.Minute)
	if left := approvalRemaining(ap, now); left != 0 {
		t.Fatalf("超时剩余应为 0,得 %d", left)
	}
	if left := approvalRemaining(app.Approval{}, now); left != -1 {
		t.Fatalf("无超时不应显示倒计时,得 %d", left)
	}

	u := uedFixture(t)
	if banner := u.approvalQueueBanner(); banner != "" {
		t.Fatalf("无审批不应有横幅: %q", banner)
	}
	u.App.Approvals = []app.Approval{{
		ID: "a1", Timeout: 30 * time.Second, ArrivedAt: time.Now(),
	}}
	banner := u.approvalQueueBanner()
	if !strings.Contains(banner, "1 条审批待处理") ||
		!strings.Contains(banner, "剩余") ||
		!strings.Contains(banner, "超时按拒绝") {
		t.Fatalf("排队横幅应明示条数与倒计时: %q", banner)
	}
}
