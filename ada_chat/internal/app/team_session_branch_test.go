package app

import (
	"strings"
	"testing"
)

// TestTeamTasksSameBotParallelInDifferentSessions 守住同一机器人可以同时跑多个
// 任务：默认新开的不同会话互不阻塞，各自的结果仍映射回各自的任务。
func TestTeamTasksSameBotParallelInDifferentSessions(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	first, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务一", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务二", "y", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != TeamTaskRunning || second.Status != TeamTaskRunning {
		t.Fatalf("同机器人的两个独立任务应同时运行: first=%s second=%s", first.Status, second.Status)
	}
	if first.SessionID == 0 || second.SessionID == 0 || first.SessionID == second.SessionID {
		t.Fatalf("同机器人多任务必须用不同会话: %d %d", first.SessionID, second.SessionID)
	}
	if first.Turn == second.Turn {
		t.Fatalf("两个任务的当前回合不应相同: %d", first.Turn)
	}
	if n := a.ActiveTaskCount(member.ID); n != 2 {
		t.Fatalf("进行中的任务数应为 2: %d", n)
	}

	a.BotTurnDone(member.ID, first.Turn, "第一份结果")
	if first.Status != TeamTaskDone || second.Status != TeamTaskRunning {
		t.Fatalf("完成第一个任务不应结束第二个: first=%s second=%s", first.Status, second.Status)
	}
	if s := a.SessionByID(second.SessionID); s == nil || !s.Running() {
		t.Fatal("第二个任务的会话应仍在生成")
	}
	a.BotTurnDone(member.ID, second.Turn, "第二份结果")
	if second.Status != TeamTaskDone || second.Result != "第二份结果" || first.Result != "第一份结果" {
		t.Fatalf("两个任务的结果应对应各自会话: first=%+v second=%+v", first, second)
	}
}

// TestTeamSharedSameBotDistinctWritesRunParallel 守住 shared 组里的同一机器人：
// 写集不相交的写任务可并行；重叠写集仍会排队，由写集调度而不是 bot 串行决定。
func TestTeamSharedSameBotDistinctWritesRunParallel(t *testing.T) {
	a, tm, _, _ := sharedTaskFixture(t)
	first, err := a.TeamTaskAssign(tm.ID, 1, 2, "写 A", "x", "", false, []string{"src/a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.TeamTaskAssign(tm.ID, 1, 2, "写 B", "x", "", false, []string{"src/b.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != TeamTaskRunning || second.Status != TeamTaskRunning {
		t.Fatalf("同机器人的不相交写集应并行: %s %s", first.Status, second.Status)
	}
	conflict, err := a.TeamTaskAssign(tm.ID, 1, 2, "再写 A", "x", "", false, []string{"src/a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if conflict.Status != TeamTaskQueued {
		t.Fatalf("同一写集仍要按写集调度排队: %s", conflict.Status)
	}
}

// TestBranchSessionCopiesContextIndependently 守住会话分支：复制消息与上下文、
// 保留来源，但分支和来源是两条独立会话（消息 id 不碰撞，改分支不影响来源）。
func TestBranchSessionCopiesContextIndependently(t *testing.T) {
	a, _, member, tm := teamTaskFixture(t)
	source := &Session{
		ID: a.id(), Title: "登录页分析", Preview: "已有结论", BotID: member.ID, TeamID: tm.ID,
		Updated: a.now(), RPCSessionID: "old-rpc-session",
		Messages: []*Message{
			{ID: a.id(), Role: RoleUser, Text: "先分析登录页"},
			{ID: a.id(), Role: RoleAssistant, Text: "已定位到错误码映射", Tools: []*ToolCall{
				{ID: "t1", Name: "read_file", Args: `{"path":"auth.ts"}`, State: ToolDone},
			}},
		},
	}
	a.Sessions = append(a.Sessions, source)
	before := len(a.Sessions)

	branch, err := a.BranchSession(source.ID)
	if err != nil {
		t.Fatalf("创建分支失败: %v", err)
	}
	if len(a.Sessions) != before+1 || branch.ID == source.ID || a.ActiveID != branch.ID {
		t.Fatalf("应新建并选中一条分支会话: %+v active=%d", branch, a.ActiveID)
	}
	if branch.BotID != source.BotID || branch.TeamID != source.TeamID || branch.BranchFromSessionID != source.ID {
		t.Fatalf("分支应继承成员/项目组并记下来源: %+v", branch)
	}
	if branch.Title != "登录页分析（分支）" || branch.TaskID != 0 || branch.RPCSessionID != "" {
		t.Fatalf("分支标题/托管状态/新 agent 会话不对: %+v", branch)
	}
	if len(branch.Messages) != len(source.Messages) || branch.Messages[0].Text != source.Messages[0].Text ||
		branch.Messages[1].Text != source.Messages[1].Text {
		t.Fatalf("分支应复制来源消息: %+v", branch.Messages)
	}
	if branch.Messages[0].ID == source.Messages[0].ID || branch.Messages[1].ID == source.Messages[1].ID {
		t.Fatal("分支消息 id 应重新分配，避免按 id 查错会话")
	}
	branch.Messages[0].Text = "改分支"
	branch.Messages[1].Tools[0].Name = "write_file"
	if source.Messages[0].Text != "先分析登录页" || source.Messages[1].Tools[0].Name != "read_file" {
		t.Fatal("改分支的消息/工具不能反向修改来源")
	}
	if source.TaskID != 0 || source.BranchFromSessionID != 0 {
		t.Fatal("来源会话不应被分支标记成任务或分支")
	}
}

// TestTeamAssignBranchFromSameSession 守住从同一条分析会话反复分支派任务：
// 原会话保持不动，每个任务用自己的分支会话并保留上下文，可以并行。
func TestTeamAssignBranchFromSameSession(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	source := &Session{
		ID: a.id(), Title: "登录页分析", Preview: "已有结论", BotID: member.ID, TeamID: tm.ID,
		Updated: a.now(),
		Messages: []*Message{
			{ID: a.id(), Role: RoleUser, Text: "先看登录页"},
			{ID: a.id(), Role: RoleAssistant, Text: "已分析：问题在 auth.ts 的错误码映射"},
		},
	}
	a.Sessions = append(a.Sessions, source)
	beforeMsgs := len(source.Messages)

	first, err := a.TeamTaskAssignWithOptions(tm.ID, leader.ID, member.ID,
		"按分析修错误码", "沿用已有分析", "", false, nil, 0, 0, source.ID)
	if err != nil {
		t.Fatalf("从会话分支派任务失败: %v", err)
	}
	if first.Status != TeamTaskRunning || first.SessionID == 0 || first.SessionID == source.ID {
		t.Fatalf("分支任务应在自己的新会话跑: %+v", first)
	}
	if first.BranchFromSessionID != source.ID || first.ReuseSessionID != first.SessionID {
		t.Fatalf("分支任务应记录来源并绑定新分支: %+v", first)
	}
	if len(source.Messages) != beforeMsgs || source.TaskID != 0 {
		t.Fatalf("源会话应保持原样: %+v", source)
	}
	b1 := a.SessionByID(first.SessionID)
	if b1 == nil || b1.BranchFromSessionID != source.ID || b1.TaskID != first.ID {
		t.Fatalf("分支会话应记下来源并绑定任务: %+v", b1)
	}
	if !strings.Contains(b1.PendingHistory, "已分析：问题在 auth.ts 的错误码映射") {
		t.Fatalf("分支会话切到新 agent 会话时应把旧分析作为上下文: %q", b1.PendingHistory)
	}

	second, err := a.TeamTaskAssignWithOptions(tm.ID, leader.ID, member.ID,
		"补错误码测试", "沿用同一分析", "", false, nil, 0, 0, source.ID)
	if err != nil {
		t.Fatalf("从同一来源再次分支派任务失败: %v", err)
	}
	if second.Status != TeamTaskRunning || second.SessionID == first.SessionID ||
		second.SessionID == source.ID || second.BranchFromSessionID != source.ID {
		t.Fatalf("第二次分支应独立于第一次且同源: %+v", second)
	}
	if len(source.Messages) != beforeMsgs {
		t.Fatal("重复分支不能修改来源会话的消息")
	}
}

// TestTeamAssignBranchRejectsUnsafeSources 守住分支的边界和参数互斥，被拒绝不能
// 留下新分支会话或任务。
func TestTeamAssignBranchRejectsUnsafeSources(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	idle := &Session{ID: a.id(), Title: "分析", BotID: member.ID, TeamID: tm.ID, Updated: a.now()}
	running := &Session{ID: a.id(), Title: "生成中", BotID: member.ID, TeamID: tm.ID,
		Messages: []*Message{{ID: a.id(), Role: RoleAssistant, Streaming: true}}}
	archived := &Session{ID: a.id(), Title: "归档", BotID: member.ID, TeamID: tm.ID, Archived: true}
	mine := &Session{ID: a.id(), Title: "leader", BotID: leader.ID, TeamID: tm.ID}
	a.Sessions = append(a.Sessions, idle, running, archived, mine)
	before := len(a.Sessions)
	beforeTasks := len(a.Tasks)

	cases := []struct {
		id   int
		want string
	}{
		{running.ID, "正在生成"},
		{archived.ID, "已归档"},
		{mine.ID, "不属于目标成员"},
		{999999, "不存在"},
	}
	for _, tc := range cases {
		if _, err := a.TeamTaskAssignWithOptions(tm.ID, leader.ID, member.ID, "分支", "x", "", false, nil, 0, 0, tc.id); err == nil ||
			!strings.Contains(err.Error(), tc.want) {
			t.Fatalf("来源 #%d 应被拒绝并提示 %q: %v", tc.id, tc.want, err)
		}
	}
	if _, err := a.TeamTaskAssignWithOptions(tm.ID, leader.ID, member.ID, "二者都填", "x", "", false, nil, 0, idle.ID, idle.ID); err == nil ||
		!strings.Contains(err.Error(), "只能选一个") {
		t.Fatalf("reuseSessionId 与 branchFromSessionId 应互斥: %v", err)
	}
	if len(a.Sessions) != before || len(a.Tasks) != beforeTasks {
		t.Fatal("被拒绝的分支不应多出会话或任务")
	}
	if _, err := a.BranchSession(running.ID); err == nil || !strings.Contains(err.Error(), "正在生成") {
		t.Fatalf("正在生成的会话不能被分支: %v", err)
	}
}
