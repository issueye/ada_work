package app

import (
	"strings"
	"testing"
	"time"
)

func sessionIDs(list []TeamSessionOps) []int {
	out := make([]int, 0, len(list))
	for _, s := range list {
		out = append(out, s.ID)
	}
	return out
}

// TestTeamTaskAssignReusesExistingSession 守住显式复用：不新建会话、保留原标题和
// 旧上下文，任务完成后同一会话还能继续接下一个任务，且旧任务不会吞掉新任务结果。
func TestTeamTaskAssignReusesExistingSession(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	existing := &Session{
		ID: a.id(), Title: "登录页排查", Preview: "旧讨论", BotID: member.ID, TeamID: tm.ID,
		Updated: a.now().Add(-time.Minute),
		Messages: []*Message{
			{ID: a.id(), Role: RoleUser, Text: "先看登录页的错误码"},
			{ID: a.id(), Role: RoleAssistant, Text: "已定位到错误码映射"},
		},
	}
	a.Sessions = append(a.Sessions, existing)
	before := len(a.Sessions)

	first, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID,
		"继续修复登录页", "接着之前的工作补测试", "", false, nil, 0, existing.ID)
	if err != nil {
		t.Fatalf("复用已有会话派单失败: %v", err)
	}
	if first.Status != TeamTaskRunning || first.SessionID != existing.ID || first.ReuseSessionID != existing.ID {
		t.Fatalf("任务应直接接在旧会话上: %+v", first)
	}
	if len(a.Sessions) != before {
		t.Fatalf("复用已有会话不应新建会话: %d -> %d", before, len(a.Sessions))
	}
	if existing.TaskID != first.ID || existing.Title != "登录页排查" || existing.TeamID != tm.ID {
		t.Fatalf("复用会话应绑定新任务并保留原标题和团队归属: %+v", existing)
	}
	if len(existing.Messages) != 4 {
		t.Fatalf("旧上下文应保留并追加本轮消息: %d", len(existing.Messages))
	}

	a.BotTurnDone(member.ID, lastTurnID(existing), "登录页修复完成")
	if first.Status != TeamTaskDone {
		t.Fatalf("第一轮应完成: %+v", first)
	}

	second, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID,
		"补回归测试", "在刚才的上下文上补回归", "", false, nil, 0, existing.ID)
	if err != nil {
		t.Fatalf("完成后的旧会话再次复用失败: %v", err)
	}
	if second.ID == first.ID || second.SessionID != existing.ID || existing.TaskID != second.ID {
		t.Fatalf("第二个任务应接在同一会话: first=%+v second=%+v session=%+v", first, second, existing)
	}
	a.BotTurnDone(member.ID, lastTurnID(existing), "回归测试完成")
	if second.Status != TeamTaskDone || second.Result != "回归测试完成" {
		t.Fatalf("同一会话上的第二个任务结果被旧任务吞了: %+v", second)
	}
	if first.Result != "登录页修复完成" {
		t.Fatalf("旧任务结果不应被覆盖: %+v", first)
	}
}

// TestTeamTaskReuseSessionRejectsUnsafeTargets 守住复用边界:不属于目标成员、
// 已归档、正在被未结束任务占用、或根本不存在都不能被悄悄替换成新会话。
func TestTeamTaskReuseSessionRejectsUnsafeTargets(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	memberSession := &Session{ID: a.id(), Title: "成员会话", BotID: member.ID, TeamID: tm.ID, Updated: a.now()}
	archived := &Session{ID: a.id(), Title: "已归档", BotID: member.ID, TeamID: tm.ID, Archived: true}
	leaderSession := &Session{ID: a.id(), Title: "leader 会话", BotID: leader.ID, TeamID: tm.ID}
	a.Sessions = append(a.Sessions, memberSession, archived, leaderSession)

	if _, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID,
		"旧会话", "x", "", false, nil, 0, memberSession.ID); err != nil {
		t.Fatalf("可用的成员会话应能复用: %v", err)
	}
	// 上一条任务仍在跑，同一会话不能再接任务。
	if _, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID,
		"重复占用", "x", "", false, nil, 0, memberSession.ID); err == nil || !strings.Contains(err.Error(), "占用") {
		t.Fatalf("已被任务占用的会话应拒绝: %v", err)
	}
	if _, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID,
		"归档", "x", "", false, nil, 0, archived.ID); err == nil || !strings.Contains(err.Error(), "已归档") {
		t.Fatalf("归档会话应拒绝: %v", err)
	}
	if _, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID,
		"错的人", "x", "", false, nil, 0, leaderSession.ID); err == nil || !strings.Contains(err.Error(), "不属于") {
		t.Fatalf("别人的会话应拒绝: %v", err)
	}
	if _, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID,
		"不存在", "x", "", false, nil, 0, 999999); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("不存在的会话应拒绝: %v", err)
	}
}

// TestTeamTaskReuseSessionReservedWhileQueued 守住排队时也保留“选了哪条旧会话”：
// 任务真正启动前 SessionID 仍是 0，但 ReuseSessionID 已经预约这条会话。
// 机器人等换进程时 startTeamTask 暂缓启动，用它来制造真正的排队。
func TestTeamTaskReuseSessionReservedWhileQueued(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	existing := &Session{ID: a.id(), Title: "待复用会话", BotID: member.ID, TeamID: tm.ID,
		Updated: a.now(), Messages: []*Message{{ID: a.id(), Role: RoleUser, Text: "旧消息"}}}
	a.Sessions = append(a.Sessions, existing)
	a.Bots[1].restartPending = true
	queued, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID, "排队再复用", "x", "", false, nil, 0, existing.ID)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Status != TeamTaskQueued || queued.SessionID != 0 || queued.ReuseSessionID != existing.ID {
		t.Fatalf("机器人等换进程时应排队并保留预约会话: %+v", queued)
	}
	// 排队中也已经预约了这条旧会话，别的任务不能来抢。
	if _, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID, "抢用预约会话", "x", "", false, nil, 0, existing.ID); err == nil ||
		!strings.Contains(err.Error(), "占用") {
		t.Fatalf("排队中预约的会话应被占用校验拒绝: %v", err)
	}
	// 换进程完成后，排队的任务从预约的旧会话启动。
	a.Bots[1].restartPending = false
	a.dispatchBotTasks(member.ID)
	if queued.Status != TeamTaskRunning || queued.SessionID != existing.ID {
		t.Fatalf("换进程后应从排队的旧会话启动: %+v", queued)
	}
	if got := a.SessionByID(existing.ID); got == nil || got.TaskID != queued.ID {
		t.Fatalf("排队的复用会话应在启动时绑定任务: %+v", got)
	}
}

// TestTeamInfoListsReusableSessions 守住模型挑选会话所需的数据：team_info 列出其他
// 成员最近的可复用会话，排除自己的、已归档的和正在被任务占用的。
func TestTeamInfoListsReusableSessions(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	now := a.now()
	older := &Session{ID: a.id(), Title: "老会话", BotID: member.ID, Updated: now.Add(-2 * time.Hour)}
	newer := &Session{ID: a.id(), Title: "新会话", Preview: "最近的上下文", BotID: member.ID, Updated: now.Add(-time.Minute)}
	archived := &Session{ID: a.id(), Title: "已归档", BotID: member.ID, Archived: true, Updated: now}
	mine := &Session{ID: a.id(), Title: "自己的会话", BotID: leader.ID, Updated: now}
	a.Sessions = append(a.Sessions, older, newer, archived, mine)

	info, err := a.TeamInfoForBot(leader.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []TeamSessionOps
	for _, m := range info.Members {
		if m.BotID == member.ID {
			got = m.Sessions
		}
	}
	ids := sessionIDs(got)
	if len(got) != 2 || ids[0] != newer.ID || ids[1] != older.ID {
		t.Fatalf("应只列其他成员最近的可复用会话(新的在前): %v", ids)
	}
	if got[0].Preview != "最近的上下文" || got[0].Title != "新会话" {
		t.Fatalf("会话摘要不对: %+v", got[0])
	}
	if len(info.Self.Sessions) != 0 {
		t.Fatalf("不应把 leader 自己的会话列给模型选: %+v", info.Self.Sessions)
	}

	// 正在执行的会话不能再被列为可复用。
	task, err := a.TeamTaskAssignWithSession(tm.ID, leader.ID, member.ID, "占用新会话", "x", "", false, nil, 0, newer.ID)
	if err != nil {
		t.Fatal(err)
	}
	info, err = a.TeamInfoForBot(leader.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range info.Members {
		if m.BotID != member.ID {
			continue
		}
		for _, s := range m.Sessions {
			if s.ID == newer.ID {
				t.Fatalf("运行中任务占用的会话不应出现在可复用列表: %+v (task %d)", s, task.ID)
			}
		}
	}
}
