package ui_test

// 会话回顾行的界面:一轮结束后,助手消息下面要能看出「回顾做了什么」——
// 记住几条、或者为什么没记。没有这一行,模型判定「不值得记」时界面
// 和没启用回顾一模一样,用户会以为功能坏了。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// reviewApp 造一条带回顾结果的助手消息。
func reviewApp(t *testing.T, review *app.ReviewInfo) *mui.Tester {
	t.Helper()
	a := baseApp(t)
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now().Add(-time.Minute),
		Streaming: false, Elapsed: 10 * time.Second,
		Text:   "仓库结构已经看完了。",
		Parts:  []app.Part{{Kind: app.PartText, Text: "仓库结构已经看完了。"}},
		Review: review,
	}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1100, 820)
	tt.Frame()
	return tt
}

// TestReviewRowShowsSkipReason 守住「没记也要有交代」:跳过时显示「未记录」与原因。
func TestReviewRowShowsSkipReason(t *testing.T) {
	tt := reviewApp(t, &app.ReviewInfo{
		Action: "skip",
		Reason: "本轮是仓库技术栈梳理,内容可直接从文件读到,用户没有偏好或约束",
	})
	if _, ok := tt.Find("回顾 · 未记录"); !ok {
		t.Fatalf("跳过时应显示回顾行: %v", tt.Texts())
	}
	if !tt.HasText("内容可直接从文件读到") {
		t.Fatalf("跳过时应显示原因: %v", tt.Texts())
	}
	shot(t, tt, "review-row-skip.png")
}

// TestReviewRowShowsRemembered 守住「记住了什么」:条数与类型都要能读出来。
func TestReviewRowShowsRemembered(t *testing.T) {
	tt := reviewApp(t, &app.ReviewInfo{
		Action: "remember", Written: 2, Kinds: []string{"反思", "总结"},
		Reason: "用户纠正了分析结构,并要求以后照这个结构写",
	})
	row := "回顾 · 记住 2 条 · 反思 / 总结"
	if _, ok := tt.Find(row); !ok {
		t.Fatalf("记住时应显示条数与类型: %v", tt.Texts())
	}
	if !tt.HasText("用户纠正了分析结构") {
		t.Fatalf("记住时应显示理由: %v", tt.Texts())
	}
	shot(t, tt, "review-row-remember.png")
}

// TestReviewRowAbsentWithoutResult 守住反向:没有回顾结果时不多画一行。
func TestReviewRowAbsentWithoutResult(t *testing.T) {
	tt := reviewApp(t, nil)
	if tt.HasText("回顾 ·") {
		t.Fatalf("没有回顾结果时不该有回顾行: %v", tt.Texts())
	}
}
