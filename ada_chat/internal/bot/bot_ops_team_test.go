package bot

// bot/add 的 team 参数要能穿过 RPC 到 App.AddBotByOps。
//
// 这是模型侧唯一入口(bot-helper → invoke("bot.add")),字段名/嵌套形状错了
// 就会变成「参数没生效」——模型以为进组了,实际还是普通机器人。

import (
	"encoding/json"
	"testing"

	"ada_chat/internal/app"
)

func TestRPCBotAddWithTeam(t *testing.T) {
	a := opsApp(t)
	if _, err := a.CreateTeam(app.TeamInput{
		Name: "处方流转项目组", Workspace: t.TempDir(),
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
