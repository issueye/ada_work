package bot

// bot/add 的 team 参数要能穿过 RPC 到 App.AddBotByOps。
//
// 这是模型侧唯一入口(bot-helper → invoke("bot.add")),字段名/嵌套形状错了
// 就会变成「参数没生效」——模型以为进组了,实际还是普通机器人。

import (
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestRPCBotAddWithTeam(t *testing.T) {
	a := opsApp(t)
	// 发起方是 leader:bot.add 的 team 参数只有 leader 能用。
	if _, err := a.CreateTeam(app.TeamInput{
		Name: "处方流转项目组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
	}); err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "新组员", "team": "处方流转项目组",
	})
	raw, err := s.rpcBotAdd(r, params)
	if err != nil {
		t.Fatalf("bot.add 失败: %v", err)
	}
	res, ok := raw.(BotAddResultView)
	if !ok {
		t.Fatalf("结果类型不符: %#v", raw)
	}
	if res.Bot.Team != "处方流转项目组" {
		t.Fatalf("team 应穿过 RPC 并回报,得到 %q", res.Bot.Team)
	}
	team := a.TeamByID(a.Teams[0].ID)
	if !team.HasMember(res.Bot.ID) {
		t.Fatal("机器人应真的成为项目组成员")
	}
	// 组员的工作目录由组基准决定。
	if res.Bot.Workspace != team.Workspace {
		t.Fatalf("组员工作目录应报组基准 %q,得到 %q", team.Workspace, res.Bot.Workspace)
	}
}

// TestRPCBotAddTeamUnknownRejected 守住未知项目组不会静默降级。
func TestRPCBotAddTeamUnknownRejected(t *testing.T) {
	a := opsApp(t)
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "想进组", "team": "不存在的组",
	})
	if _, err := s.rpcBotAdd(r, params); err == nil {
		t.Fatal("未知项目组应报错")
	}
}

// TestRPCBotAddTeamNotLeaderRejected 守住扩编权:不是 leader 的机器人给了 team 不会静默
// 降级成普通机器人,也不会真的进组。
func TestRPCBotAddTeamNotLeaderRejected(t *testing.T) {
	a := opsApp(t)
	// 组的 leader 是机器人 2,发起方机器人 1 只是普通成员。
	a.Bots = append(a.Bots, &app.Bot{
		ID: 2, Name: "组长", Workspace: a.BotByID(1).Workspace, Permission: app.PermissionWorkspace,
	})
	if _, err := a.CreateTeam(app.TeamInput{
		Name: "有人带的组", Workspace: t.TempDir(), LeaderID: 2, Members: []int{1, 2},
	}); err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "想扩编", "team": "有人带的组",
	})
	_, err := s.rpcBotAdd(r, params)
	if err == nil || !strings.Contains(err.Error(), "leader 能添加成员") {
		t.Fatalf("非 leader 扩编应拒绝,实际 %v", err)
	}
	if len(a.Bots) != 2 {
		t.Fatalf("被拒绝时不该留下半个机器人: %d 个", len(a.Bots))
	}
}
