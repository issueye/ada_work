package bot

// bot/add 的 orchestration 参数要能穿过 RPC 到 App.AddBotByOps。
// 这是模型侧唯一入口(bot-helper → invoke("bot.add")),字段名错了就会
// 变成「参数没生效」——模型以为进名单了,实际还是普通机器人。

import (
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestRPCBotAddWithOrchestration(t *testing.T) {
	a := opsApp(t)
	a.Bots[0].ID = 10
	if _, err := a.SetOrchestration(10, app.OrchInput{Workspace: t.TempDir(), Members: []int{10}}); err != nil {
		t.Fatalf("建编排失败: %v", err)
	}
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 10}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "新成员", "orchestration": true, "role": "程序员",
	})
	raw, err := s.rpcBotAdd(r, params)
	if err != nil {
		t.Fatalf("bot.add 失败: %v", err)
	}
	res, ok := raw.(BotAddResultView)
	if !ok {
		t.Fatalf("结果类型不符: %#v", raw)
	}
	if len(res.Bot.Leaders) != 1 || res.Bot.Leaders[0] != 10 {
		t.Fatalf("orchestration 应穿过 RPC 并回报名单,得到 %v", res.Bot.Leaders)
	}
	orch := a.OrchestrationOf(10)
	if !orch.HasMember(res.Bot.ID) || orch.MemberRole(res.Bot.ID) != "程序员" {
		t.Fatal("机器人应真的成为名单成员并带角色")
	}
	// 常驻工作区默认取编排基准。
	if res.Bot.Workspace != orch.Workspace {
		t.Fatalf("新成员工作目录应报编排基准 %q,得到 %q", orch.Workspace, res.Bot.Workspace)
	}
}

// TestRPCBotAddOrchestrationWithoutOrchRejected 守住:发起方没有编排时
// orchestration=true 明确报错,不静默降级成普通机器人。
func TestRPCBotAddOrchestrationWithoutOrchRejected(t *testing.T) {
	a := opsApp(t)
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "想进名单", "orchestration": true,
	})
	_, err := s.rpcBotAdd(r, params)
	if err == nil || !strings.Contains(err.Error(), "还没有编排") {
		t.Fatalf("没有编排应报错,实际 %v", err)
	}
	if len(a.Bots) != 1 {
		t.Fatalf("被拒绝时不该留下半个机器人: %d 个", len(a.Bots))
	}
}
