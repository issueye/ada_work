package ui

import (
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// 编辑机器人回填分工/预算,保存不静默清空;switch 模式重启恢复;
// 菜单带模式;弹窗成本认冻结值;单价编辑回填/保存。
func TestRobotStopgapUI(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(),
			PlannerModel: "strong", ExecutorModel: "fast", TurnTokenBudget: 500000}},
	}
	a.Prefs.CreateExecMode = app.ExecModeAgent
	u := New(a)
	if u.createExecMode() != app.ExecModeAgent {
		t.Fatal("switch 应恢复记住的 AGENT 模式")
	}
	u.openBotEdit(a.Bots[0])
	if u.botDraft.PlannerModel != "strong" || u.botDraft.ExecutorModel != "fast" ||
		u.botDraft.TurnTokenBudget != 500000 {
		t.Fatalf("编辑应回填分工/预算: %+v", u.botDraft)
	}
	// 菜单带模式:主会话新建旁聊标注 switch 当前模式。
	main := &app.Session{ID: 9, BotID: 1, Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot}
	items := u.sideSessionMenuItems(main)
	if len(items) != 1 || !strings.Contains(items[0].Label, "AGENT 模式") {
		t.Fatalf("新建旁聊菜单应带模式: %+v", items)
	}
	// 弹窗成本冻结:旧轮次认汇报成本,不串会话最近用量。
	s := &app.Session{ID: 9, BotID: 1, Usage: &app.Usage{Model: "m1", InputTokens: 999}}
	m := &app.Message{Report: &app.ExecReport{Cost: "输入 100 · 输出 10 token"}}
	if got := u.bgExecCost(s, m); !strings.Contains(got, "输入 100") {
		t.Fatalf("弹窗成本应冻结: %s", got)
	}
	m2 := &app.Message{Usage: &app.Usage{Model: "m1", InputTokens: 100, OutputTokens: 10}}
	if got := u.bgExecCost(s, m2); !strings.Contains(got, "输入 100") {
		t.Fatalf("弹窗成本应认本轮快照: %s", got)
	}
	// 单价回填/保存:编辑模型不丢价格字段,非法单价报错。
	u.providerList = []app.Provider{{ID: "p", Models: []app.ModelSpec{
		{ID: "m1", PriceInputPerM: 0.5, PriceOutputPerM: 1.5, PriceCacheReadPerM: 0.05}}}}
	u.providerIdx = 0
	u.openModelEditor(0)
	if u.modelPriceIn != "0.5" || u.modelPriceOut != "1.5" || u.modelPriceCache != "0.05" {
		t.Fatalf("单价应回填: %q %q %q", u.modelPriceIn, u.modelPriceOut, u.modelPriceCache)
	}
	u.modelPriceIn = "0.6"
	if !u.commitModel(&u.providerList[0]) {
		t.Fatalf("保存模型失败: %s", u.modelErr)
	}
	got := u.providerList[0].Models[0]
	if got.PriceInputPerM != 0.6 || got.PriceOutputPerM != 1.5 || got.PriceCacheReadPerM != 0.05 {
		t.Fatalf("单价应保存不丢: %+v", got)
	}
	u.openModelEditor(0)
	u.modelPriceOut = "-1"
	if u.commitModel(&u.providerList[0]) || !strings.Contains(u.modelErr, "输出单价") {
		t.Fatalf("非法单价应报错: %s", u.modelErr)
	}
	if summary := modelSummary(got); !strings.Contains(summary, "单价") {
		t.Fatalf("模型摘要应显示单价: %s", summary)
	}
}
