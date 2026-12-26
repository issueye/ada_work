package app

import (
	"strings"
	"testing"
)

func TestCostLineAndBudget(t *testing.T) {
	a := &App{}
	a.Prefs.Providers = []Provider{{ID: "p", Models: []ModelSpec{
		{ID: "m1", PriceInputPerM: 1, PriceOutputPerM: 2, PriceCacheReadPerM: 0.1},
		{ID: "m2"},
	}}}
	s := &Session{Usage: &Usage{Model: "m1", InputTokens: 1000000, OutputTokens: 100000, CacheRead: 900000}}
	line := a.CostLine(s)
	// fresh 100k*1 + cache 900k*0.1 + out 100k*2 = 0.1+0.09+0.2=0.39
	if !strings.Contains(line, "缓存命中 90%") || !strings.Contains(line, "$0.3900") {
		t.Fatalf("成本行: %s", line)
	}
	s.Usage.Model = "m2"
	if line := a.CostLine(s); !strings.Contains(line, "未配模型单价") {
		t.Fatalf("未配单价不编金额: %s", line)
	}
	// 超预算只记里程碑去重,不停轮(无状态副作用可断言)。
	bot := &Bot{ID: 1, Name: "b", TurnTokenBudget: 100}
	a.Bots = []*Bot{bot}
	s.BotID = 1
	s.ID = 7
	s.Usage = &Usage{Model: "m2", InputTokens: 150}
	a.checkTurnBudget(s, 3)
	a.checkTurnBudget(s, 3)
	if len(a.Inbox) != 1 || a.Inbox[0].Kind != InboxBudget {
		t.Fatalf("超预算里程碑应去重一条: %+v", a.Inbox)
	}
	bot.TurnTokenBudget = 0
	a.checkTurnBudget(s, 4)
	if len(a.Inbox) != 1 {
		t.Fatal("不限预算不应记")
	}
}
