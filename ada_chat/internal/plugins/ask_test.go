package plugins

// 提问表单插件的端到端验证:RPC 提问 → 事件 → 组件绘制 → 点选/提交 → 回答回到引擎。

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

// askEngine 只记录回传的回答,不真的起机器人进程。
//
// 回答由 UI 派发闭包（插件运行时 loop goroutine）写入，而用例在测试 goroutine
// 上轮询/断言，所以读写都要过锁：这是测试夹具的线程边界，不是产品代码的语义。
type askEngine struct {
	mu      sync.Mutex
	answers [][]app.ItemAnswer
}

func (e *askEngine) Start(*app.Bot) error                    { return nil }
func (e *askEngine) Stop(int) error                          { return nil }
func (e *askEngine) Send(*app.Bot, int, string, int) error   { return nil }
func (e *askEngine) Cancel(int, int) error                   { return nil }
func (e *askEngine) Approve(int, string, bool, string) error { return nil }
func (e *askEngine) Close() error                            { return nil }
func (e *askEngine) Answer(_ int, _ string, answers []app.ItemAnswer) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answers = append(e.answers, answers)
	return nil
}

// Answers 返回回答快照；用例不要直接读字段，避免与运行时线程竞争。
func (e *askEngine) Answers() [][]app.ItemAnswer {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([][]app.ItemAnswer(nil), e.answers...)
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
func waitText(t *testing.T, tt *hostui.Tester, want string) {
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
	for _, v := range h.slotViews(SlotDialogLayer) {
		if v.Plugin == askPluginID {
			return v.ID
		}
	}
	t.Fatal("提问表单未挂载到 dialog.layer")
	return ""
}

// clickFlow 反复执行一串点击,直到条件成立:插件事件在 JS loop 上处理,
// 一次点击不一定在同一帧生效,所以整串重试(丢掉的那次点击会被下一次补上)。
func clickFlow(t *testing.T, tt *hostui.Tester, labels []string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if done() {
			return
		}
		for _, label := range labels {
			_ = tt.Click(label)
			tt.Frame()
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !done() {
		t.Fatalf("点 %v 后条件没有成立: %v", labels, tt.Texts())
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

	tt := hostui.NewTester(hostui.Root{Build: func(c *hostui.Context) { h.DrawRetained(SlotDialogLayer) }}, 560, 420)
	waitText(t, tt, "要继续吗?")

	clickFlow(t, tt, []string{"停止", "提交回答"}, func() bool { return len(eng.Answers()) > 0 })

	got := eng.Answers()
	if len(got) != 1 || len(got[0]) != 1 || got[0][0].OptionID != "no" {
		t.Fatalf("选项没有回传: %+v", got)
	}
	if len(a.Questions) != 0 {
		t.Fatalf("回答后提问应出队: %+v", a.Questions)
	}
}

// TestAskFormPluginWizard 覆盖多题:下一题、上一题回退保留选项与最终提交。
func TestAskFormPluginWizard(t *testing.T) {
	a, eng := askTestApp()
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()

	a.BotQuestion(1, 1, app.Question{
		ID: "ask-multi", Items: []app.QuestionItem{
			{ID: "q1", Question: "要继续吗?", Options: []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}}},
			{ID: "q2", Question: "要通知谁?", Options: []app.QuestionOption{{ID: "roster", Label: "名单成员"}, {ID: "none", Label: "不通知"}}},
		},
		Timeout: 2 * time.Minute,
	})
	h.Publish(a)
	h.SyncAsk()

	tt := hostui.NewTester(hostui.Root{Build: func(c *hostui.Context) { h.DrawRetained(SlotDialogLayer) }}, 560, 420)
	waitText(t, tt, "要继续吗?")

	clickFlow(t, tt, []string{"继续", "下一题"}, func() bool {
		_, ok := tt.Find("要通知谁?")
		return ok
	})
	// 回退到第一题再前进:第一题的选择没丢,才能过校验。
	clickFlow(t, tt, []string{"上一题"}, func() bool {
		_, ok := tt.Find("要继续吗?")
		return ok
	})
	clickFlow(t, tt, []string{"下一题"}, func() bool {
		_, ok := tt.Find("要通知谁?")
		return ok
	})
	clickFlow(t, tt, []string{"名单成员", "提交回答"}, func() bool { return len(eng.Answers()) > 0 })

	got := eng.Answers()
	if len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("多题回答没有回传: %+v", got)
	}
	if got[0][0].OptionID != "yes" || got[0][1].OptionID != "roster" {
		t.Fatalf("多题选项不对: %+v", got[0])
	}
}

// TestAskFormPluginMultiSelect 覆盖多选:勾选多项后提交,回传 optionIds。
func TestAskFormPluginMultiSelect(t *testing.T) {
	a, eng := askTestApp()
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()

	a.BotQuestion(1, 1, app.Question{
		ID: "ask-multi-select", Items: []app.QuestionItem{{
			ID: "q1", Question: "要开哪些检查?",
			Options: []app.QuestionOption{
				{ID: "unit", Label: "单元测试"},
				{ID: "it", Label: "集成测试"},
				{ID: "lint", Label: "静态检查"},
			},
			Multiple: true,
		}},
		Timeout: 2 * time.Minute,
	})
	h.Publish(a)
	h.SyncAsk()

	tt := hostui.NewTester(hostui.Root{Build: func(c *hostui.Context) { h.DrawRetained(SlotDialogLayer) }}, 560, 420)
	waitText(t, tt, "要开哪些检查?")
	// 多选的提示要真的出现:模板里的 a-if 分支与 state.multi 都接通了。
	waitText(t, tt, "可多选:勾选多项后提交")

	// 多选是「再点一次取消」,所以整串(两次勾选 + 提交)一起重试:
	// 每次重试把勾选翻回去,下一次又勾回来,最终必然落在「两项都勾」的提交上。
	clickFlow(t, tt, []string{"单元测试", "集成测试", "提交回答"}, func() bool { return len(eng.Answers()) > 0 })

	all := eng.Answers()
	if len(all) != 1 || len(all[0]) != 1 {
		t.Fatalf("多选回答没有回传: %+v", all)
	}
	got := all[0][0].OptionIDs
	if len(got) != 2 || got[0] != "unit" || got[1] != "it" {
		t.Fatalf("勾选的两项没有回传: %+v", all[0][0])
	}
	if len(a.Questions) != 0 {
		t.Fatalf("回答后提问应出队: %+v", a.Questions)
	}
}

// TestAskFormPluginThemeFollowsHost 明暗切换后表单立即按新令牌重渲染,
// 不停在打开时的配色(宿主 SetTheme 会触发一次插件重渲染)。
func TestAskFormPluginThemeFollowsHost(t *testing.T) {
	a, _ := askTestApp()
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()

	a.BotQuestion(1, 1, app.Question{
		ID: "ask-theme", Items: []app.QuestionItem{{
			ID: "q1", Question: "要继续吗?",
			Options: []app.QuestionOption{{ID: "yes", Label: "继续"}},
		}},
		Timeout: 2 * time.Minute,
	})
	h.Publish(a)
	h.SyncAsk()
	_ = askView(t, h)

	// 先下发浅色令牌等面板按浅色画,再切深色。期望值来自宿主实际下发的
	// Onevra 令牌,不在测试里写死旧的 Lobe #ffffff/#1a1a1a。ada_tsx 插件
	// 没有 embed 树可 dump,改扫 Tester 渲染像素里有没有面板底色。
	lightBg, _ := tokensOf(design.Config().Tokens(false))["elevated"].(string)
	darkBg, _ := tokensOf(design.Config().Tokens(true))["elevated"].(string)
	if lightBg == "" || darkBg == "" || lightBg == darkBg {
		t.Fatalf("宿主主题令牌异常: light=%q dark=%q", lightBg, darkBg)
	}
	tt := hostui.NewTester(hostui.Root{Build: func(c *hostui.Context) { h.DrawRetained(SlotDialogLayer) }}, 560, 420)
	waitText(t, tt, "要继续吗?")
	hasColor := func(hex string) bool {
		var r, g, b uint8
		if _, err := fmt.Sscanf(strings.TrimPrefix(hex, "#"), "%02x%02x%02x", &r, &g, &b); err != nil {
			return false
		}
		img := tt.Image()
		if img == nil {
			return false
		}
		bounds := img.Bounds()
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				c := img.RGBAAt(x, y)
				if c.R == r && c.G == g && c.B == b {
					return true
				}
			}
		}
		return false
	}
	waitColor := func(hex string) bool {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if hasColor(hex) {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	h.SyncTheme(design.Config().Tokens(false))
	if !waitColor(lightBg) {
		t.Fatalf("浅色令牌下发后表单没有按浅色面板底 %s 渲染", lightBg)
	}
	h.SyncTheme(design.Config().Tokens(true))
	if !waitColor(darkBg) {
		t.Fatalf("切深色后表单没有重渲染为深色面板底 %s", darkBg)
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

	a.BotQuestion(1, 1, app.Question{
		ID: "ask-close", Items: []app.QuestionItem{{
			ID: "q1", Question: "要继续吗?",
			Options: []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}},
		}},
		Timeout: 2 * time.Minute,
	})
	h.Publish(a)
	h.SyncAsk()

	tt := hostui.NewTester(hostui.Root{Build: func(c *hostui.Context) { h.DrawRetained(SlotDialogLayer) }}, 560, 420)
	waitText(t, tt, "要继续吗?")
	// Onevra Dialog 用 180ms 淡入;等入场动画结束再点遮罩,与真实用户看到弹窗后
	// 点击的节奏一致(首帧透明时遮罩尚未参与命中)。
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 点遮罩(面板之外)关闭弹窗。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(eng.Answers()) == 0 {
		tt.ClickAt(5, 5)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	all := eng.Answers()
	if len(all) != 1 {
		t.Fatalf("关闭弹窗应按取消回传: %+v", all)
	}
	if len(all[0]) != 0 {
		t.Fatalf("取消时不应带回答: %+v", all[0])
	}
	if len(a.Questions) != 0 {
		t.Fatalf("取消后提问应出队: %+v", a.Questions)
	}
}
