package app

import (
	"reflect"
	"testing"
)

// orderEngine 按发生顺序记下引擎被调用的经过,用来断言「先停、再起、后发」。
type orderEngine struct{ calls []string }

func (e *orderEngine) Start(*Bot) error { e.calls = append(e.calls, "start"); return nil }
func (e *orderEngine) Stop(int) error   { e.calls = append(e.calls, "stop"); return nil }
func (e *orderEngine) Send(b *Bot, turn int, text string, sessionID int) error {
	e.calls = append(e.calls, "send")
	return nil
}
func (e *orderEngine) Cancel(int, int) error                   { return nil }
func (e *orderEngine) Approve(int, string, bool, string) error { return nil }
func (e *orderEngine) Close() error                            { return nil }

func restartFixture(t *testing.T) (*App, *Team, *Bot, *Bot, *orderEngine) {
	t.Helper()
	a, leader, member, tm := teamTaskFixture(t)
	eng := &orderEngine{}
	a.Engine = eng
	a.nextID = 100
	return a, tm, leader, member, eng
}

// liveTurn 给机器人造一轮还在跑的普通会话,返回会话与这一轮的 id。
func liveTurn(a *App, botID int) (*Session, int) {
	s := &Session{ID: a.id(), Title: "对话", BotID: botID, Updated: a.now()}
	turn := a.id()
	s.Messages = []*Message{{ID: turn, Role: RoleAssistant, Streaming: true, At: a.now()}}
	a.Sessions = append(a.Sessions, s)
	return s, turn
}

func assertCalls(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("调用顺序不对:\n 得到 %v\n 期望 %v", got, want)
	}
}

// 有轮次在跑就等它结束;这一轮结束才停旧进程、起新进程。
func TestRestartWaitsForLiveTurn(t *testing.T) {
	a, _, _, member, eng := restartFixture(t)
	_, turn := liveTurn(a, member.ID)

	a.restartWhenIdle(member.ID)

	if len(eng.calls) != 0 {
		t.Fatalf("有轮次在跑时不应立刻重启: %v", eng.calls)
	}
	if !a.botRestartPending(member.ID) || member.State != BotRunning {
		t.Fatalf("应处于「等这一轮结束」: pending=%v state=%v", a.botRestartPending(member.ID), member.State)
	}

	a.BotTurnDone(member.ID, turn, "好了")

	assertCalls(t, eng.calls, []string{"stop", "start"})
	if a.botRestartPending(member.ID) {
		t.Fatal("重启之后标记应清掉")
	}
}

// 排队的消息要在新进程里发出:重启排在队列之前。
func TestPendingRestartRunsBeforeQueueDrain(t *testing.T) {
	a, _, _, member, eng := restartFixture(t)
	s, turn := liveTurn(a, member.ID)
	s.Queue = []string{"下一条"}
	s.QueueTags = []int{0}

	a.restartWhenIdle(member.ID)
	a.BotTurnDone(member.ID, turn, "好了")

	assertCalls(t, eng.calls, []string{"stop", "start", "send"})
	if len(s.Queue) != 0 {
		t.Fatalf("排队消息应已发出: %v", s.Queue)
	}
}

// 本来就没在跑的机器人不动:不替用户做「启动」的决定。
func TestRestartSkipsStoppedBot(t *testing.T) {
	a, _, _, member, eng := restartFixture(t)
	member.State = BotStopped

	a.restartWhenIdle(member.ID)

	assertCalls(t, eng.calls, nil)
	if a.botRestartPending(member.ID) || member.State != BotStopped {
		t.Fatalf("停着的机器人不应被重启: pending=%v state=%v", a.botRestartPending(member.ID), member.State)
	}
}

// 机器人自己调 team_create:建组之后它还在这一轮里,进程不能当场停。
// 以前这里直接停进程,这一轮当场中断,工具返回的「下一步」送不到模型。
func TestTeamCreateDefersCallerRestart(t *testing.T) {
	bot := &Bot{ID: 1, Name: "小A", Workspace: t.TempDir(), State: BotRunning}
	a := &App{Bots: []*Bot{bot}, Engine: &orderEngine{}, nextID: 100}
	eng := a.Engine.(*orderEngine)
	_, turn := liveTurn(a, bot.ID)

	if _, err := a.CreateTeamForBot(bot.ID, CreateTeamOps{Name: "新组"}); err != nil {
		t.Fatal(err)
	}

	if len(eng.calls) != 0 || !a.botRestartPending(bot.ID) {
		t.Fatalf("建组不应当场停掉发起方: calls=%v pending=%v", eng.calls, a.botRestartPending(bot.ID))
	}
	// 组已经建好,发起方在同一轮里就能以 leader 的身份继续用工具。
	if a.TeamOfBot(bot.ID) == nil || a.TeamOfBot(bot.ID).LeaderID != bot.ID {
		t.Fatal("发起方应已是 leader")
	}

	a.BotTurnDone(bot.ID, turn, "建好了")

	assertCalls(t, eng.calls, []string{"stop", "start"})
}

// 移出成员后,原本在跑的机器人自动回到自己的目录继续运行;
// 本来就停着的,移出后也不会被顺手拉起。
func TestRemoveMemberRestartsRunningBot(t *testing.T) {
	a, tm, _, member, eng := restartFixture(t)
	other := &Bot{ID: 3, Name: "小C", Workspace: t.TempDir()}
	a.Bots = append(a.Bots, other)
	if err := a.AddTeamMember(tm.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, eng.calls, nil)

	if err := a.RemoveTeamMember(tm.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, eng.calls, []string{"stop", "start"})
	if member.State != BotStarting {
		t.Fatalf("移出后应重新启动: %v", member.State)
	}

	if err := a.RemoveTeamMember(tm.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, eng.calls, []string{"stop", "start"})
	if other.State != BotStopped {
		t.Fatalf("停着的成员移出后不应被启动: %v", other.State)
	}
}

// 成员正等着换进程时派来的任务先不起,换完进程再派。
// shared 模式的派发是循环的,这里同时守住它不会空转。
func TestSharedTaskWaitsForRestart(t *testing.T) {
	a, tm, leader, member, eng := restartFixture(t)
	tm.Isolation = TeamIsolationShared
	_, turn := liveTurn(a, member.ID)
	a.restartWhenIdle(member.ID)

	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TeamTaskQueued || len(eng.calls) != 0 {
		t.Fatalf("换进程之前不该起任务: status=%q calls=%v", task.Status, eng.calls)
	}

	a.BotTurnDone(member.ID, turn, "")

	assertCalls(t, eng.calls, []string{"stop", "start", "send"})
	if task.Status != TeamTaskRunning {
		t.Fatalf("换完进程应把任务派出去: %q", task.Status)
	}
}

// 一次操作里连着登记好几次换进程:每个机器人只换一次,不让空闲的进程起了停、停了起。
func TestBatchRestartsOncePerBot(t *testing.T) {
	a, _, leader, member, eng := restartFixture(t)

	a.BatchRestarts(func() {
		a.restartForTeamChange(member.ID)
		a.restartForTeamChange(member.ID)
		a.restartForTeamChange(leader.ID)
		a.restartForTeamChange(member.ID)
	})
	assertCalls(t, eng.calls, []string{"stop", "start", "stop", "start"})
}

// 攒的过程中提前返回、甚至 panic,都要照样收尾,而且不能把「正在攒」的状态留下来——
// 留下来的话,之后所有换进程都只被记下、永远不执行。
func TestBatchRestartsAlwaysFlushes(t *testing.T) {
	a, _, _, member, eng := restartFixture(t)

	a.BatchRestarts(func() {
		a.restartForTeamChange(member.ID)
		// 保存到一半失败:提前返回。
		return
	})
	assertCalls(t, eng.calls, []string{"stop", "start"})

	func() {
		defer func() { _ = recover() }()
		a.BatchRestarts(func() {
			a.restartForTeamChange(member.ID)
			panic("保存到一半出错")
		})
	}()
	assertCalls(t, eng.calls, []string{"stop", "start", "stop", "start"})

	a.restartForTeamChange(member.ID)
	assertCalls(t, eng.calls, []string{"stop", "start", "stop", "start", "stop", "start"})
}

// 用户点「停止」也是这一轮结束了。停止不走轮次收尾回调(消息当场标成结束,
// 迟到的回调看到已结束就返回),推迟的换进程要在 StopTurn 里接着做——
// 以前漏了这一步,推迟的重启一直挂着,派给这个机器人的任务也跟着一直排队。
func TestStopTurnAppliesPendingRestart(t *testing.T) {
	a, _, _, member, eng := restartFixture(t)
	s, _ := liveTurn(a, member.ID)
	a.restartWhenIdle(member.ID)
	a.ActiveID = s.ID

	if !a.StopTurn() {
		t.Fatal("应停掉这一轮")
	}
	assertCalls(t, eng.calls, []string{"stop", "start"})
	if a.botRestartPending(member.ID) {
		t.Fatal("停止之后标记应清掉")
	}

	// 同一个机器人在别的会话上还有一轮没跑完:先不换进程,等那一轮也结束。
	_, other := liveTurn(a, member.ID)
	third, _ := liveTurn(a, member.ID)
	a.restartWhenIdle(member.ID)
	a.BotTurnDone(member.ID, other, "")
	if len(eng.calls) != 2 {
		t.Fatalf("还有轮次在跑时不应换进程: %v", eng.calls)
	}
	a.ActiveID = third.ID
	if !a.StopTurn() {
		t.Fatal("应停掉另一条会话上的那一轮")
	}
	assertCalls(t, eng.calls, []string{"stop", "start", "stop", "start"})
}

// 删掉一条正在生成的对话:那一轮随对话一起没了去处,收尾回调找不到消息。
// 同理,推迟的换进程要在这里接着做。
func TestDeleteSessionAppliesPendingRestart(t *testing.T) {
	a, _, _, member, eng := restartFixture(t)
	s, _ := liveTurn(a, member.ID)
	a.restartWhenIdle(member.ID)

	if _, ok := a.DeleteSession(s.ID); !ok {
		t.Fatal("应能删除对话")
	}
	assertCalls(t, eng.calls, []string{"stop", "start"})
	if a.botRestartPending(member.ID) {
		t.Fatal("删除之后标记应清掉")
	}
}

// 撤销移除机器人:它身上挂着的「等着换进程」标记要清掉。带着的话,撤销之后
// 派给它的任务会一直排队,直到它随便跑完一轮。
func TestRestoreBotClearsPendingRestart(t *testing.T) {
	a, _, _, member, _ := restartFixture(t)
	liveTurn(a, member.ID)
	a.restartWhenIdle(member.ID)
	if !a.botRestartPending(member.ID) {
		t.Fatal("前置条件:应处于等待换进程")
	}

	rem, ok := a.DeleteBot(member.ID)
	if !ok {
		t.Fatal("应能移除")
	}
	a.RestoreBot(rem)
	if a.botRestartPending(member.ID) {
		t.Fatal("撤销后不该再挂着换进程的标记")
	}
}

// 项目组路径和共享插件开关是进程级输入(技能目录、插件目录跟着路径走,开关决定
// 给不给组的插件目录):改了要换进程才生效。只改名字、介绍不动进程。
func TestUpdateTeamRestartsMembersOnProcessInputs(t *testing.T) {
	a, tm, _, _, eng := restartFixture(t)

	if _, err := a.UpdateTeam(tm.ID, TeamInput{Name: "新名字"}); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, eng.calls, nil)

	home := t.TempDir()
	if _, err := a.UpdateTeam(tm.ID, TeamInput{Name: "新名字", Home: home}); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, eng.calls, []string{"stop", "start", "stop", "start"})

	share := false
	if _, err := a.UpdateTeam(tm.ID, TeamInput{Name: "新名字", Home: home, SharePlugins: &share}); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, eng.calls, []string{"stop", "start", "stop", "start", "stop", "start", "stop", "start"})
}

func TestCopyTaskWaitsForRestart(t *testing.T) {
	a, tm, leader, member, eng := restartFixture(t)
	_, turn := liveTurn(a, member.ID)
	a.restartWhenIdle(member.ID)

	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TeamTaskQueued || len(eng.calls) != 0 {
		t.Fatalf("换进程之前不该起任务: status=%q calls=%v", task.Status, eng.calls)
	}

	a.BotTurnDone(member.ID, turn, "")

	assertCalls(t, eng.calls, []string{"stop", "start", "send"})
	if task.Status != TeamTaskRunning {
		t.Fatalf("换完进程应把任务派出去: %q", task.Status)
	}
}

// botHasLiveTurn:copy 任务在自己的进程里跑,不算常驻进程的在途轮次;
// shared 任务就在常驻进程里,要算。
func TestBotHasLiveTurn(t *testing.T) {
	a, tm, leader, member, _ := restartFixture(t)
	if a.botHasLiveTurn(member.ID) {
		t.Fatal("空闲机器人不应有在途轮次")
	}
	_, running := liveTurn(a, member.ID)
	if !a.botHasLiveTurn(member.ID) {
		t.Fatal("普通会话的在途轮次应算")
	}
	a.BotTurnDone(member.ID, running, "")
	if a.botHasLiveTurn(member.ID) {
		t.Fatal("轮次结束后不应再算在途")
	}

	copyTask, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "copy", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if copyTask.Isolation != TeamIsolationCopy || a.botHasLiveTurn(member.ID) {
		t.Fatalf("copy 任务不应算常驻进程的在途轮次: %v", a.botHasLiveTurn(member.ID))
	}
	a.CancelTeamTask(tm.ID, leader.ID, copyTask.ID)
	a.BotTurnDone(member.ID, lastTurnID(a.SessionByID(copyTask.SessionID)), "")

	tm.Isolation = TeamIsolationShared
	sharedTask, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "shared", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sharedTask.Isolation != TeamIsolationShared || !a.botHasLiveTurn(member.ID) {
		t.Fatal("shared 任务应算常驻进程的在途轮次")
	}
}
