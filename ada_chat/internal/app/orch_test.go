package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func newOrchFixture(t *testing.T, bots int) (*App, []*Bot) {
	t.Helper()
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{}
	list := make([]*Bot, 0, bots)
	for id := 1; id <= bots; id++ {
		b := &Bot{ID: id, Name: "bot" + string(rune('a'+id-1)), Workspace: t.TempDir()}
		a.Bots = append(a.Bots, b)
		list = append(list, b)
	}
	return a, list
}

func boolPtr(v bool) *bool { return &v }

func TestSetOrchestrationAndEffectiveWorkspace(t *testing.T) {
	a, bots := newOrchFixture(t, 2)
	ws := t.TempDir()
	orch, err := a.SetOrchestration(bots[0].ID, OrchInput{
		Workspace: ws, Members: []int{bots[1].ID},
		MemberRoles: map[int]string{bots[1].ID: "程序员"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if orch.LeaderID != bots[0].ID || len(orch.Members) != 2 || orch.Members[0].BotID != bots[0].ID {
		t.Fatalf("编排字段不对: %+v", orch)
	}
	if orch.MemberRole(bots[0].ID) != OrchRoleLeader || orch.MemberRole(bots[1].ID) != "程序员" {
		t.Fatalf("角色不对: %+v", orch.Members)
	}
	if !orch.SharePlugins {
		t.Fatal("共享插件应默认开启")
	}
	if orch.Isolation != IsolationCopy {
		t.Fatalf("默认隔离模式应为 copy, got %q", orch.Isolation)
	}
	// 常驻进程用自己的工作区,不被编排基准改写。
	if got := a.EffectiveWorkspace(bots[0]); got != bots[0].Workspace {
		t.Fatalf("leader 常驻应使用自己的工作区: %s", got)
	}
	if got := a.EffectiveWorkspace(bots[1]); got != bots[1].Workspace {
		t.Fatalf("成员常驻应使用自己的工作区: %s", got)
	}
	// 任务克隆用任务工作区。
	clone := *bots[1]
	clone.TaskID = 12
	clone.LeaderID = bots[0].ID
	clone.TaskWorkspace = filepath.Join(ws, "copy")
	if got := a.EffectiveWorkspace(&clone); got != clone.TaskWorkspace {
		t.Fatalf("任务实例应使用任务工作区: %s", got)
	}
	if InstanceKey(&clone) == InstanceKey(bots[1]) {
		t.Fatal("任务实例的 InstanceKey 应带 bot+task 维度")
	}
	if leaders := a.LeadersOf(bots[1].ID); len(leaders) != 1 || leaders[0] != bots[0].ID {
		t.Fatalf("LeadersOf 解析不对: %v", leaders)
	}
	if len(a.LeadersOf(99)) != 0 {
		t.Fatal("不存在的机器人不应有 leader")
	}
}

func TestSetOrchestrationConstraints(t *testing.T) {
	a, bots := newOrchFixture(t, 3)
	ws := t.TempDir()
	if _, err := a.SetOrchestration(bots[0].ID, OrchInput{Workspace: ws, Members: []int{bots[1].ID}}); err != nil {
		t.Fatal(err)
	}
	// 同一个成员可被多 leader 引用;基准工作区可相同/嵌套,不再互斥。
	nested := filepath.Join(ws, "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetOrchestration(bots[2].ID, OrchInput{Workspace: nested, Members: []int{bots[1].ID}}); err != nil {
		t.Fatalf("多 leader 同成员/嵌套基准应允许: %v", err)
	}
	if leaders := a.LeadersOf(bots[1].ID); len(leaders) != 2 {
		t.Fatalf("成员应在两个名单里: %v", leaders)
	}
	// 成员不存在拒绝;leader 不存在拒绝;基准不存在拒绝。
	if _, err := a.SetOrchestration(bots[2].ID, OrchInput{Workspace: ws, Members: []int{99}}); err == nil {
		t.Fatal("不存在的成员应拒绝")
	}
	if _, err := a.SetOrchestration(99, OrchInput{Workspace: ws}); err == nil {
		t.Fatal("不存在的 leader 应拒绝")
	}
	if _, err := a.SetOrchestration(bots[2].ID, OrchInput{Workspace: filepath.Join(ws, "nope")}); err == nil {
		t.Fatal("不存在的基准工作区应拒绝")
	}
	// 更新保留未传的 CopyExclude/Watch/SharePlugins。
	off := false
	if _, err := a.SetOrchestration(bots[0].ID, OrchInput{
		Workspace: ws, Members: []int{bots[1].ID},
		CopyExclude: []string{"coverage"}, CopyExcludeSet: true,
		SharePlugins: &off, Watch: &OrchWatch{IdleMinutes: 9}, WatchSet: true,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := a.SetOrchestration(bots[0].ID, OrchInput{Workspace: ws, Members: []int{bots[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.CopyExclude) != 1 || got.SharePlugins || got.Watch == nil || got.Watch.IdleMinutes != 9 {
		t.Fatalf("更新应保留未传字段: %+v", got)
	}
}

func TestOrchMembership(t *testing.T) {
	a, bots := newOrchFixture(t, 3)
	orch, err := a.SetOrchestration(bots[0].ID, OrchInput{Workspace: t.TempDir(), Members: []int{bots[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.AddOrchMember(orch.LeaderID, bots[2].ID, "研究员"); err != nil {
		t.Fatal(err)
	}
	if !orch.HasMember(bots[2].ID) || orch.MemberRole(bots[2].ID) != "研究员" || len(orch.Members) != 3 {
		t.Fatalf("添加成员失败: %+v", orch.Members)
	}
	if err := a.AddOrchMember(orch.LeaderID, bots[2].ID, ""); err == nil {
		t.Fatal("重复加入应拒绝")
	}
	if err := a.RemoveOrchMember(orch.LeaderID, bots[0].ID); err == nil {
		t.Fatal("不能移出 leader 本人")
	}
	if err := a.RemoveOrchMember(orch.LeaderID, bots[1].ID); err != nil {
		t.Fatal(err)
	}
	if orch.HasMember(bots[1].ID) || len(a.LeadersOf(bots[1].ID)) != 0 {
		t.Fatal("移出后不应还在名单")
	}
	// 成员角色传 leader 会被降为 member。
	if err := a.AddOrchMember(orch.LeaderID, bots[1].ID, OrchRoleLeader); err != nil {
		t.Fatal(err)
	}
	if orch.MemberRole(bots[1].ID) != OrchRoleMember {
		t.Fatalf("成员角色 leader 应降为 member: %q", orch.MemberRole(bots[1].ID))
	}
}

func TestOrchestrationStateRoundTrip(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	withStatePath(t, state)
	a, bots := newOrchFixture(t, 2)
	ws := t.TempDir()
	if _, err := a.SetOrchestration(bots[0].ID, OrchInput{
		Workspace: ws, Members: []int{bots[1].ID},
		MemberRoles: map[int]string{bots[1].ID: "程序员"},
		Isolation:   IsolationShared, SharePlugins: boolPtr(false),
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveState(); err != nil {
		t.Fatal(err)
	}
	b := &App{}
	b.restore()
	got := b.OrchestrationOf(bots[0].ID)
	if got == nil {
		t.Fatal("恢复编排失败")
	}
	if got.Workspace != ws || got.LeaderID != bots[0].ID || len(got.Members) != 2 {
		t.Fatalf("编排字段丢失: %+v", got)
	}
	if got.MemberRole(bots[1].ID) != "程序员" || got.Isolation != IsolationShared || got.SharePlugins {
		t.Fatalf("设置丢失: %+v", got)
	}
	if leaders := b.LeadersOf(bots[1].ID); len(leaders) != 1 || leaders[0] != bots[0].ID {
		t.Fatalf("恢复后 LeadersOf 失败: %v", leaders)
	}
}

func TestDeleteOrchestrationCleansTasksAndSessions(t *testing.T) {
	a, bots := newOrchFixture(t, 2)
	orch, err := a.SetOrchestration(bots[0].ID, OrchInput{Workspace: t.TempDir(), Members: []int{bots[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if !a.OpenLeaderChat(orch.LeaderID) {
		t.Fatal("leader 会话没有创建")
	}
	leaderSession := a.Current()
	taskSession := &Session{ID: 500, BotID: bots[1].ID, TaskID: 77}
	a.Sessions = append(a.Sessions, taskSession)
	a.Tasks = append(a.Tasks, &BotTask{
		ID: 77, LeaderID: bots[0].ID, BotID: bots[1].ID, SessionID: taskSession.ID,
		Title: "任务", Status: BotTaskDone, wait: make(chan struct{}),
	})
	if err := a.DeleteOrchestration(orch.LeaderID); err != nil {
		t.Fatal(err)
	}
	if a.OrchestrationOf(bots[0].ID) != nil || len(a.Tasks) != 0 {
		t.Fatalf("删除清理不完整: tasks=%d", len(a.Tasks))
	}
	if a.SessionByID(taskSession.ID) != nil {
		t.Fatal("任务会话应被清掉")
	}
	if a.SessionByID(leaderSession.ID) == nil {
		t.Fatal("leader 自己的会话不应被删")
	}
}

func TestOrchPreamble(t *testing.T) {
	a, bots := newOrchFixture(t, 2)
	orch, err := a.SetOrchestration(bots[0].ID, OrchInput{Workspace: t.TempDir(), Members: []int{bots[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if !a.OpenLeaderChat(orch.LeaderID) {
		t.Fatal("leader 会话没有创建")
	}
	s := a.Current()
	p := a.OrchPreambleFor(s.ID)
	if !strings.Contains(p, "你是 leader") || !strings.Contains(p, bots[1].Name) ||
		!strings.Contains(p, orch.Workspace) || !strings.Contains(p, "基准工作区") {
		t.Fatalf("leader 前置说明不对:\n%s", p)
	}
	for _, want := range []string{"不要亲自改代码", "bot_task_progress", "bot_task_steer",
		"bot_task_stop_session", "branchFromSessionId", "监控执行",
		"subagent", "bot_send", "bot_task_assign", "三层分工"} {
		if !strings.Contains(p, want) {
			t.Fatalf("leader 说明应包含 %q:\n%s", want, p)
		}
	}
	member := &Session{ID: 99, BotID: bots[1].ID}
	a.Sessions = append(a.Sessions, member)
	pm := a.OrchPreambleFor(member.ID)
	if !strings.Contains(pm, "名单里的成员") || strings.Contains(pm, "你是 leader。") {
		t.Fatalf("成员前置说明不对:\n%s", pm)
	}
	if !strings.Contains(pm, "leader 提示/警告") {
		t.Fatalf("成员说明应要求收到 leader 提示/警告后纠正:\n%s", pm)
	}
	// 不在任何名单的机器人没有前置说明。
	outsider := &Session{ID: 100, BotID: 42}
	a.Sessions = append(a.Sessions, outsider)
	if got := a.OrchPreambleFor(outsider.ID); got != "" {
		t.Fatalf("名单外会话不应有前置说明: %q", got)
	}
	if got := a.OrchPreambleFor(-1); got != "" {
		t.Fatalf("未知会话不应有前置说明: %q", got)
	}
}

// TestOrchHomeLayout 守住编排目录落在 leader 家目录下。
func TestOrchHomeLayout(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a, bots := newOrchFixture(t, 1)
	if _, err := a.SetOrchestration(bots[0].ID, OrchInput{Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(a.HomeRoot(), "bots", strconv.Itoa(bots[0].ID), "orchestration")
	if got := a.OrchHome(bots[0].ID); got != want {
		t.Fatalf("编排目录不对: %q want %q", got, want)
	}
	if got := a.OrchSkillDir(bots[0].ID); got != filepath.Join(want, "skills") {
		t.Fatalf("编排技能目录不对: %q", got)
	}
}
