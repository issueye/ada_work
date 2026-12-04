package plugins

// 提问表单插件的端到端验证:ACP 提问 → 事件 → 组件绘制 → 点选/提交 → 回答回到引擎。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// askEngine 只记录回传的回答,不真的起机器人进程。
type askEngine struct {
	answers [][]app.ItemAnswer
}

func (e *askEngine) Start(*app.Bot) error                    { return nil }
func (e *askEngine) Stop(int) error                          { return nil }
func (e *askEngine) Send(*app.Bot, int, string, int) error   { return nil }
func (e *askEngine) Cancel(int, int) error                   { return nil }
func (e *askEngine) Approve(int, string, bool, string) error { return nil }
func (e *askEngine) Close() error                            { return nil }
func (e *askEngine) Answer(_ int, _ string, answers []app.ItemAnswer) error {
	e.answers = append(e.answers, answers)
	return nil
}

// askTestApp 造一份带提问引擎的最小状态。
func askTestApp() (*app.App, *askEngine) {
	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{{ID: 1, Name: "bot"}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1, Title: "提问"}}
	eng := &askEngine{}
	a.Engine = eng
	return a, eng
}

// waitText 反复出帧,直到界面里出现目标文本。
func waitText(t *testing.T, tt *mui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if _, ok := tt.Find(want); ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("界面没有出现 %q: %v", want, tt.Texts())
}

// askView 找到提问表单的插件视图。
func askView(t *testing.T, h *Host) string {
	t.Helper()
	for _, v := range h.adat.SlotViews(SlotDialogLayer) {
		if v.Plugin == askPluginID {
			return v.ID
		}
	}
	t.Fatal("提问表单未挂载到 dialog.layer")
	return ""
}

// click 点击文本并等待条件成立:插件事件在 JS loop 上处理,一次点击不一定
// 在同一帧生效,所以按「点击 → 出帧 → 检查」重试。
func click(t *testing.T, tt *mui.Tester, label string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if done() {
			return
		}
		if err := tt.Click(label); err != nil {
			tt.Frame()
			time.Sleep(10 * time.Millisecond)
			continue
		}
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if !done() {
		t.Fatalf("点 %q 后条件没有成立: %v", label, tt.Texts())
	}
}

// TestAskFormPluginAnswers 覆盖单题:点选项、提交,回答回到引擎且提问出队。
func TestAskFormPluginAnswers(t *testing.T) {
	a, eng := askTestApp()
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	h.Start()

	a.BotQuestion(1, 1, app.Question{
		ID: "ask-plugin", Items: []app.QuestionItem{{
			ID: "q1", Question: "要继续吗?",
			Options:       []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}},
			AllowFreeText: true,
		}},
		Timeout: 2 * time.Minute,
	})
	h.Publish(a)
	h.SyncAsk()

	tt := mui.NewTester(func(c *mui.Context) { h.embed.Draw(c, askView(t, h)) }, 560, 420)
	waitText(t, tt, "要继续吗?")

	click(t, tt, "停止", func() bool {
		_, ok := tt.Find("✓ 停止")
		return ok
	})
	click(t, tt, "提交回答", func() bool { return len(eng.answers) > 0 })

	if len(eng.answers) != 1 || len(eng.answers[0]) != 1 || eng.answers[0][0].OptionID != "no" {
		t.Fatalf("选项没有回传: %+v", eng.answers)
	}
	if len(a.Questions) != 0 {
		t.Fatalf("回答后提问应出队: %+v", a.Questions)
	}
}

// TestAskFormPluginWizard 覆盖多题:下一题与最终提交。
func TestAskFormPluginWizard(t *testing.T) {
	a, eng := askTestApp()
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	h.Start()

	a.BotQuestion(1, 1, app.Question{
		ID: "ask-multi", Items: []app.QuestionItem{
			{ID: "q1", Question: "要继续吗?", Options: []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}}},
			{ID: "q2", Question: "要通知谁?", Options: []app.QuestionOption{{ID: "team", Label: "团队"}, {ID: "none", Label: "不通知"}}},
		},
		Timeout: 2 * time.Minute,
	})
	h.Publish(a)
	h.SyncAsk()

	tt := mui.NewTester(func(c *mui.Context) { h.embed.Draw(c, askView(t, h)) }, 560, 420)
	waitText(t, tt, "要继续吗?")

	click(t, tt, "继续", func() bool {
		_, ok := tt.Find("✓ 继续")
		return ok
	})
	// 第二题出现即说明「下一题」生效。
	click(t, tt, "下一题", func() bool {
		_, ok := tt.Find("要通知谁?")
		return ok
	})
	// 上一题回到第一题,已选项保留;再前进不丢状态。
	click(t, tt, "上一题", func() bool {
		_, ok := tt.Find("要继续吗?")
		return ok
	})
	if _, ok := tt.Find("✓ 继续"); !ok {
		t.Fatalf("翻回上一题后应保留已选项: %v", tt.Texts())
	}
	click(t, tt, "下一题", func() bool {
		_, ok := tt.Find("要通知谁?")
		return ok
	})
	click(t, tt, "团队", func() bool {
		_, ok := tt.Find("✓ 团队")
		return ok
	})
	click(t, tt, "提交回答", func() bool { return len(eng.answers) > 0 })

	if len(eng.answers) != 1 || len(eng.answers[0]) != 2 {
		t.Fatalf("多题回答没有回传: %+v", eng.answers)
	}
	if eng.answers[0][0].OptionID != "yes" || eng.answers[0][1].OptionID != "team" {
		t.Fatalf("多题选项不对: %+v", eng.answers[0])
	}
}

// TestAskFormPluginCancelOnClose 点遮罩关闭弹窗按取消处理:回答为空且提问出队。
func TestAskFormPluginCancelOnClose(t *testing.T) {
	a, eng := askTestApp()
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	h.Start()

	a.BotQuestion(1, 1, app.Question{
		ID: "ask-close", Items: []app.QuestionItem{{
			ID: "q1", Question: "要继续吗?",
			Options: []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}},
		}},
		Timeout: 2 * time.Minute,
	})
	h.Publish(a)
	h.SyncAsk()

	tt := mui.NewTester(func(c *mui.Context) { h.embed.Draw(c, askView(t, h)) }, 560, 420)
	waitText(t, tt, "要继续吗?")

	// 点遮罩(面板之外)关闭弹窗。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(eng.answers) == 0 {
		tt.ClickAt(5, 5)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if len(eng.answers) != 1 {
		t.Fatalf("关闭弹窗应按取消回传: %+v", eng.answers)
	}
	if len(eng.answers[0]) != 0 {
		t.Fatalf("取消时不应带回答: %+v", eng.answers[0])
	}
	if len(a.Questions) != 0 {
		t.Fatalf("取消后提问应出队: %+v", a.Questions)
	}
}
