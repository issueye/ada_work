package app

// bot_add 带 orchestration=true:新机器人直接加进发起方自己的编排名单。
// 发起方没有编排时明确报错,不静默降级成普通机器人。

import (
	"path/filepath"
	"strings"
	"testing"
)

// orchAddApp 造一份编排:发起方是 leader,另有一名普通成员。
func orchAddApp(t *testing.T) (*App, *Orchestration) {
	t.Helper()
	a := &App{
		Bots: []*Bot{
			{ID: 1, Name: "发起方", Workspace: t.TempDir(), Permission: PermissionFull},
			{ID: 2, Name: "老成员", Workspace: t.TempDir()},
		},
	}
	a.nextID = 10
	orch, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatalf("建编排失败: %v", err)
	}
	return a, orch
}

// TestAddBotByOpsJoinsOrchestration 守住主路径:orchestration=true 就进名单,
// 常驻工作区默认取编排基准,角色可指定。
func TestAddBotByOpsJoinsOrchestration(t *testing.T) {
	a, orch := orchAddApp(t)

	info, err := a.AddBotByOps(1, BotCreateInput{Name: "新成员", Orchestration: true, Role: "程序员"})
	if err != nil {
		t.Fatalf("建成员失败: %v", err)
	}
	if len(info.Leaders) != 1 || info.Leaders[0] != 1 {
		t.Fatalf("结果应回报所在名单 leader,得到 %v", info.Leaders)
	}
	bot := a.BotByID(info.ID)
	if bot == nil {
		t.Fatal("机器人应已创建")
	}
	if !a.OrchestrationOf(1).HasMember(bot.ID) {
		t.Fatal("应成为名单成员")
	}
	// 常驻工作区默认编排基准;EffectiveWorkspace 用自己的目录。
	if bot.Workspace != orch.Workspace {
		t.Fatalf("新成员常驻工作区默认应为编排基准 %q,得到 %q", orch.Workspace, bot.Workspace)
	}
	if got := a.EffectiveWorkspace(bot); got != bot.Workspace {
		t.Fatalf("常驻进程应使用自己的工作区,得到 %q", got)
	}
	if role := a.OrchestrationOf(1).MemberRole(bot.ID); role != "程序员" {
		t.Fatalf("角色应写回名单,得到 %q", role)
	}
}

// TestAddBotByOpsOrchestrationRequiresOwnOrch 守住:没有编排的发起方不能
// 带 orchestration=true 建人(成员名单归 leader 本人管)。
func TestAddBotByOpsOrchestrationRequiresOwnOrch(t *testing.T) {
	a, _ := orchAddApp(t)
	a.Bots = append(a.Bots, &Bot{ID: 3, Name: "组外机器人", Workspace: t.TempDir(), Permission: PermissionFull})
	before := len(a.Bots)
	for _, from := range []int{2, 3} {
		_, err := a.AddBotByOps(from, BotCreateInput{Name: "新成员", Orchestration: true})
		if err == nil || !strings.Contains(err.Error(), "还没有编排") {
			t.Fatalf("机器人 %d 没有编排,应被拒绝,实际 %v", from, err)
		}
	}
	if len(a.Bots) != before {
		t.Fatal("被拒绝时不该留下半个机器人")
	}
}

// TestAddBotByOpsOrchestrationExplicitWorkspace 守住:显式给了 workspace
// 就用给的(常驻目录与编排基准不再绑死)。
func TestAddBotByOpsOrchestrationExplicitWorkspace(t *testing.T) {
	a, _ := orchAddApp(t)
	other := t.TempDir()
	info, err := a.AddBotByOps(1, BotCreateInput{
		Name: "带目录的成员", Orchestration: true, Workspace: other,
	})
	if err != nil {
		t.Fatalf("显式 workspace 应允许: %v", err)
	}
	if got := a.BotByID(info.ID).Workspace; got != other {
		t.Fatalf("常驻工作区应为显式给的 %q,得到 %q", other, got)
	}
}

// TestAddBotByOpsOrchestrationPermissionCeiling 守住门禁不被 orchestration 绕过。
func TestAddBotByOpsOrchestrationPermissionCeiling(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "只读发起方", Workspace: t.TempDir(), Permission: PermissionReadOnly}},
	}
	a.nextID = 10
	if _, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1}}); err != nil {
		t.Fatal(err)
	}
	_, err := a.AddBotByOps(1, BotCreateInput{
		Name: "越权成员", Orchestration: true, Permission: PermissionFull,
	})
	if err == nil || !strings.Contains(err.Error(), "不能高于") {
		t.Fatalf("成员的权限也不能高于发起方,实际 %v", err)
	}
}

// TestAddBotByOpsOrchMemberCap 守住名单上限:满时明确报错且不建机器人。
func TestAddBotByOpsOrchMemberCap(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "发起方", Workspace: t.TempDir(), Permission: PermissionFull}},
	}
	a.nextID = 10
	if _, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxOrchMembers-1; i++ {
		b, err := a.newBot(Bot{Name: "成员" + string(rune('A'+i)), Workspace: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.AddOrchMember(1, b.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	before := len(a.Bots)
	_, err := a.AddBotByOps(1, BotCreateInput{Name: "挤不进去", Orchestration: true})
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("名单满时应收敛为错误,实际 %v", err)
	}
	if len(a.Bots) != before {
		t.Fatal("名单满失败时不该留下半个机器人")
	}
}

// TestAddBotByOpsPlainStillWorks 守住:不带 orchestration 仍是普通机器人。
func TestAddBotByOpsPlainStillWorks(t *testing.T) {
	a, _ := orchAddApp(t)
	info, err := a.AddBotByOps(1, BotCreateInput{Name: "普通机器人", Workspace: filepath.Join(t.TempDir())})
	if err != nil {
		t.Fatalf("普通机器人不该受影响: %v", err)
	}
	if len(info.Leaders) != 0 || info.HasOrchestration {
		t.Fatalf("普通机器人不该报编排,得到 %+v", info)
	}
}
