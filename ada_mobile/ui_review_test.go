package main

import (
	"encoding/json"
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
	assertTouchTarget(t, tt, "返回", "消息输入", "发送",
		"快捷指令 总结当前项目", "展开过程", "复制回复")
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
