package ui_test

// 宠物伙伴插件：点击小宠展开面板 → 选择机器人 → 输入并发送 → 面板显示对话内容。

import (
	mygoui "github.com/egoist/mygo/ui"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// petEngine 在 Send 里同步写回一条简单回复，模拟机器人一句话回答；
// 这样不需要等轮询定时器，也不会在测试线程外并发修改会话。
type petEngine struct {
	a     *app.App
	botID int
	send  []string
}

func (e *petEngine) Start(*app.Bot) error { return nil }
func (e *petEngine) Stop(int) error       { return nil }
func (e *petEngine) Send(_ *app.Bot, turn int, text string, _ int) error {
	e.send = append(e.send, text)
	e.a.BotDelta(e.botID, turn, "喵～我听到啦")
	e.a.BotTurnDone(e.botID, turn, "喵～我听到啦")
	return nil
}
func (e *petEngine) Cancel(int, int) error                   { return nil }
func (e *petEngine) Approve(int, string, bool, string) error { return nil }
func (e *petEngine) Close() error                            { return nil }

func TestPetBuddyClickChooseBotAndChat(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{
		{ID: 1, Name: "小橘", State: app.BotRunning},
		{ID: 2, Name: "小蓝", State: app.BotRunning},
	}
	a.Sessions[0].BotID = 2
	eng := &petEngine{a: a, botID: 2}
	a.Engine = eng

	h := todoHost(t, a)
	h.Publish(a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1100, 820)
	tt.Frame()

	// 折叠态在对话区右上角；点小宠展开面板。
	waitText(t, tt, "小宠")
	shot(t, tt, "pet-buddy-collapsed.png")
	if err := tt.Click("小宠"); err != nil {
		t.Fatalf("点小宠失败: %v", err)
	}
	waitText(t, tt, "选一个机器人")
	for _, name := range []string{"和小橘聊天", "和小蓝聊天", "发送"} {
		waitText(t, tt, name)
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "小猫，当前形象"); !ok {
		t.Fatalf("形象选项应有 button + 当前形象语义: %+v", tt.AccessAll())
	}

	// 选择宠物形象：点击「小狗」后写回宿主偏好。
	if err := tt.Click("小狗"); err != nil {
		t.Fatalf("选择宠物形象失败: %v", err)
	}
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	if a.Prefs.PetStyle != "dog" {
		t.Fatalf("选择形象后偏好应为 dog，实际 %q", a.Prefs.PetStyle)
	}

	// 选择机器人：默认选中列表第一个，再改选「小蓝」。
	if err := tt.Click("和小蓝聊天"); err != nil {
		t.Fatalf("选择机器人失败: %v", err)
	}
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "想和「小蓝」聊点什么？")

	// 在宠物输入框里输入并发送。
	var field mygoui.AccessInfo
	foundField := false
	for _, ai := range tt.AccessAll() {
		if ai.Role == mygoui.RoleTextField && ai.Placeholder == "对小宠说点什么…" {
			field, foundField = ai, true
			break
		}
	}
	if !foundField {
		t.Fatalf("找不到宠物输入框: %v", tt.Texts())
	}
	tt.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	tt.Type("你好小宠")
	tt.Frame()
	var sendBtn mygoui.AccessInfo
	foundSend := false
	for _, ai := range tt.AccessAll() {
		if ai.Role == mygoui.RoleButton && ai.Name == "发送" &&
			ai.Bounds.Y > field.Bounds.Y-10 && ai.Bounds.Y < field.Bounds.Y+field.Bounds.H {
			sendBtn, foundSend = ai, true
			break
		}
	}
	if !foundSend {
		t.Fatalf("找不到宠物发送按钮: %v", tt.Texts())
	}
	tt.ClickAt(sendBtn.Bounds.X+sendBtn.Bounds.W/2, sendBtn.Bounds.Y+sendBtn.Bounds.H/2)
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(eng.send) == 0 {
		tt.Advance(30 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if len(eng.send) != 1 || eng.send[0] != "你好小宠" {
		t.Fatalf("消息没有送到所选机器人: %v", eng.send)
	}

	// 面板里出现用户消息与机器人回复，小宠气泡也更新为回复。
	waitText(t, tt, "我")
	waitText(t, tt, "喵～我听到啦")
	for _, ai := range tt.AccessAll() {
		if ai.Role == mygoui.RoleTextField && ai.Placeholder == "对小宠说点什么…" && ai.Value != "" {
			t.Fatalf("发送后输入框应清空，实际 %q", ai.Value)
		}
	}
	for i := 0; i < 5; i++ {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	shot(t, tt, "pet-buddy.png")

	// 收起后回到小气泡，气泡仍显示最后一句回复。
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("点收起失败: %v", err)
	}
	waitText(t, tt, "小宠")
	waitNoText(t, tt, "选一个机器人")
}

// TestPetBuddyAllSessionsAndPushWhenClosed 守住「机器人下所有会话结果都推给宠物」：
// 面板里同时出现多个会话的答复并标明来源；收起后没有轮询时，其它会话的一轮结束
// 仍通过 host 的 chat.result 事件更新小宠气泡。
func TestPetBuddyAllSessionsAndPushWhenClosed(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小橘", State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Title = "会话一"
	a.Sessions[0].Messages = []*app.Message{
		{ID: 101, Role: app.RoleAssistant, Text: "会话一结果", At: time.Now().Add(-2 * time.Minute)},
	}
	a.Sessions = append(a.Sessions, &app.Session{
		ID: 2, BotID: 1, Title: "会话二", Updated: time.Now().Add(-time.Minute),
		Messages: []*app.Message{{ID: 102, Role: app.RoleAssistant, Text: "会话二结果", At: time.Now().Add(-time.Minute)}},
	})
	h := todoHost(t, a)
	h.Publish(a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1100, 820)
	tt.Frame()
	waitText(t, tt, "小宠")
	if err := tt.Click("小宠"); err != nil {
		t.Fatalf("点小宠失败: %v", err)
	}
	waitText(t, tt, "选一个机器人")
	// 默认选中小橘：两条来自不同会话的答复应同时可见，来源标题由合并读取带回。
	for _, want := range []string{"会话一结果", "会话二结果", "会话二"} {
		waitText(t, tt, want)
	}
	shot(t, tt, "pet-buddy-all-sessions.png")
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("点收起失败: %v", err)
	}
	waitNoText(t, tt, "选一个机器人")

	// 面板已收起、轮询已停：只靠 chat.result 推送更新气泡。
	s2 := a.SessionByID(2)
	turn := 9001
	s2.Messages = append(s2.Messages, &app.Message{
		ID: turn, Role: app.RoleAssistant, Streaming: true, At: time.Now(),
	})
	s2.Updated = time.Now()
	a.BotDelta(1, turn, "关着也收到的新结果")
	a.BotTurnDone(1, turn, "关着也收到的新结果")
	deadline := time.Now().Add(3 * time.Second)
	found := false
	for time.Now().Before(deadline) && !found {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
		for _, ai := range tt.AccessAll() {
			if ai.Role == mygoui.RoleButton && strings.Contains(ai.Name, "关着也收到的新结果") {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("面板关着时其它会话的结果没有推送到小宠气泡: %v", tt.Texts())
	}
}
