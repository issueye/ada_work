package app

import (
	"path/filepath"
	"testing"
	"time"
)

// stubEngine 记录进程启停与取消,用来验证「移除机器人」先停手、再摘数据。
type stubEngine struct {
	started  []int
	stopped  []int
	canceled []int
}

func (e *stubEngine) Start(b *Bot) error                { e.started = append(e.started, b.ID); return nil }
func (e *stubEngine) Stop(id int) error                 { e.stopped = append(e.stopped, id); return nil }
func (e *stubEngine) Send(*Bot, int, string, int) error { return nil }
func (e *stubEngine) Cancel(botID, _ int) error {
	e.canceled = append(e.canceled, botID)
	return nil
}
func (e *stubEngine) Approve(int, string, bool, string) error { return nil }
func (e *stubEngine) Close() error                            { return nil }

// TestDeleteBotRemovesBotAndSessions 守住移除的数据面:机器人与其会话一起离开工作台,
// 当前会话被删掉时落到剩下的一条;撤销把机器人与会话按原位放回。
func TestDeleteBotRemovesBotAndSessions(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))

	app := New()
	first, err := app.AddBot(Bot{Name: "甲", Workspace: dir})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	second, err := app.AddBot(Bot{Name: "乙", Workspace: dir})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	at := 0
	for i, b := range app.Bots {
		if b.ID == first.ID {
			at = i
		}
	}
	// 两个机器人各开一条会话,当前停在「甲」的会话上。
	own, err := app.NewBotSession(first.ID)
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	other, err := app.NewBotSession(second.ID)
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	app.SelectSession(own.ID)

	rem, ok := app.DeleteBot(first.ID)
	if !ok {
		t.Fatalf("机器人存在,应移除成功")
	}
	if rem.At != at || rem.ActiveID != own.ID {
		t.Fatalf("撤销现场不对: at=%d want %d, active=%d want %d", rem.At, at, rem.ActiveID, own.ID)
	}
	if len(rem.Sessions) != 1 || rem.Sessions[0].ID != own.ID {
		t.Fatalf("应记录该机器人的 1 条会话,实际 %d", len(rem.Sessions))
	}
	if len(app.Bots) != 1 || app.Bots[0].ID != second.ID {
		t.Fatalf("侧栏只应剩「乙」,实际 %d 个机器人", len(app.Bots))
	}
	for _, s := range app.Sessions {
		if s.BotID == first.ID {
			t.Fatalf("会话 #%d 仍属于已移除的机器人", s.ID)
		}
	}
	if app.ActiveID != other.ID {
		t.Fatalf("当前会话被移除后应切到剩下的 #%d,实际 #%d", other.ID, app.ActiveID)
	}

	// 落盘里也不该再有它:重启后只剩「乙」和它的一条会话。
	restored := New()
	if len(restored.Bots) != 1 || restored.Bots[0].ID != second.ID {
		t.Fatalf("重启后应只剩一个机器人,实际 %d 个", len(restored.Bots))
	}
	if len(restored.Sessions) != 1 || restored.Sessions[0].ID != other.ID {
		t.Fatalf("重启后应只剩一条会话,实际 %d 条", len(restored.Sessions))
	}

	// 撤销:按原位置放回机器人,会话回到当前会话,且进程保持停止。
	app.RestoreBot(rem)
	if len(app.Bots) != 2 || app.Bots[at].ID != first.ID {
		t.Fatalf("撤销后机器人没有回到原位置")
	}
	if len(app.Sessions) != 2 {
		t.Fatalf("撤销后应有 2 条会话,实际 %d 条", len(app.Sessions))
	}
	if app.ActiveID != own.ID {
		t.Fatalf("撤销后应回到原当前会话 #%d,实际 #%d", own.ID, app.ActiveID)
	}
	if bot := app.BotByID(first.ID); bot == nil || bot.State != BotStopped {
		t.Fatalf("撤销回来的机器人应是停止状态")
	}
}

// TestDeleteBotStopsRunningProcess 守住移除的运行面:先把正在生成的回合收尾,
// 再摘掉进程成员;撤销时按原状态重新启动。
func TestDeleteBotStopsRunningProcess(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))

	app := New()
	eng := &stubEngine{}
	app.Engine = eng
	bot, err := app.AddBot(Bot{Name: "甲", Workspace: dir})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	// 模拟已跑起来且有一轮正在生成:AddBot 之后的进程状态由引擎异步回写,
	// 这里直接置成运行态,避免测试依赖真实子进程。
	bot.State = BotRunning
	// AddBot 自己也会启动一次;清掉这条记录,只看「撤销」有没有重新启动。
	eng.started = nil
	s, err := app.NewBotSession(bot.ID)
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	s.Messages = []*Message{{ID: 900, Role: RoleAssistant, At: time.Now(), Streaming: true}}
	app.SelectSession(s.ID)

	rem, ok := app.DeleteBot(bot.ID)
	if !ok {
		t.Fatalf("机器人存在,应移除成功")
	}
	if len(eng.canceled) != 1 || eng.canceled[0] != bot.ID {
		t.Fatalf("移除前应取消这一轮,实际 %v", eng.canceled)
	}
	if len(eng.stopped) != 1 || eng.stopped[0] != bot.ID {
		t.Fatalf("移除时应停掉进程成员,实际 %v", eng.stopped)
	}
	if !rem.WasRunning {
		t.Fatalf("撤销现场应记下「移除前在跑」")
	}

	app.RestoreBot(rem)
	if len(eng.started) != 1 || eng.started[0] != bot.ID {
		t.Fatalf("撤销应把运行中的机器人重新拉起来,实际 %v", eng.started)
	}
	if got := app.BotByID(bot.ID).State; got != BotStarting {
		t.Fatalf("重新启动后应处于启动中,实际 %v", got)
	}
}
