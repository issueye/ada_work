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

type budgetEngine struct {
	recordingBotEngine
	texts []string
	keys  []string
	err   error
}

func (e *budgetEngine) InjectContext(sessionID int, text string) error {
	e.texts = append(e.texts, text)
	return e.err
}

func (e *budgetEngine) InjectContextForTurn(sessionID, turn int, text, key string) error {
	e.texts = append(e.texts, text)
	e.keys = append(e.keys, key)
	return e.err
}

// 下沉批B:预算 80/100/200% 分档注入迁 policy/turn-budget,
// 宿主只记里程碑去重落盘并明示注入归属三态(在场将注入/缺失
// 未注入/未知不断言);一跳跨多档只报最高档,旧无档键按 100% 认。
func TestTurnBudgetMilestoneTiersAndStates(t *testing.T) {
	mk := func(caps *Capabilities) (*App, *Session) {
		bot := &Bot{ID: 1, Name: "b", TurnTokenBudget: 1000, Caps: caps}
		s := &Session{ID: 7, BotID: 1}
		return &App{Bots: []*Bot{bot}, Sessions: []*Session{s}}, s
	}
	// 在场:逐档里程碑、去重、信号明示插件将注入。
	a, s := mk(&Capabilities{Plugins: []string{"turn-budget"}})
	setUsage := func(total int) {
		s.Usage = &Usage{InputTokens: total}
		a.checkTurnBudget(s, 3)
	}
	setUsage(700)
	if len(a.Inbox) != 0 {
		t.Fatalf("未达 80%% 不应记里程碑: %+v", a.Inbox)
	}
	setUsage(850)
	setUsage(900)
	if len(a.Inbox) != 1 || !strings.Contains(a.Inbox[0].Title, "80%") ||
		!strings.Contains(a.Inbox[0].Detail, "turn-budget 插件将在下一次模型请求注入预算软提醒") {
		t.Fatalf("80%% 档里程碑应在场明示: %+v", a.Inbox)
	}
	setUsage(1200)
	if len(a.Inbox) != 2 || a.Inbox[1].Title != "本轮用量超预算阈值" ||
		!strings.Contains(a.Inbox[1].Detail, "注入收敛软提示") {
		t.Fatalf("100%% 档里程碑: %+v", a.Inbox)
	}
	setUsage(2500)
	setUsage(3000)
	if len(a.Inbox) != 3 || !strings.Contains(a.Inbox[2].Title, "200%") {
		t.Fatalf("200%% 档里程碑去重: %+v", a.Inbox)
	}
	// 一跳跨多档只报最高档;旧无档键按 100% 去重、200% 才报。
	a2, s2 := mk(&Capabilities{Plugins: []string{"turn-budget"}})
	s2.Usage = &Usage{InputTokens: 2600}
	a2.checkTurnBudget(s2, 5)
	if len(a2.Inbox) != 1 || !strings.Contains(a2.Inbox[0].Title, "200%") {
		t.Fatalf("一跳跨档只报最高档: %+v", a2.Inbox)
	}
	a2.Inbox = []*InboxEntry{{Key: "budget:7:5", Kind: InboxBudget}}
	s2.Usage = &Usage{InputTokens: 1500}
	a2.checkTurnBudget(s2, 5)
	if len(a2.Inbox) != 1 {
		t.Fatalf("旧键应按 100%% 档去重: %+v", a2.Inbox)
	}
	s2.Usage = &Usage{InputTokens: 2100}
	a2.checkTurnBudget(s2, 5)
	if len(a2.Inbox) != 2 || !strings.Contains(a2.Inbox[1].Key, ":200") {
		t.Fatalf("旧键之后 200%% 档应报: %+v", a2.Inbox)
	}
	// 缺失:里程碑明示未注入,不假装已注入。
	a3, s3 := mk(&Capabilities{Plugins: []string{"robot-dispatch"}})
	s3.Usage = &Usage{InputTokens: 1100}
	a3.checkTurnBudget(s3, 9)
	if len(a3.Inbox) != 1 || !strings.Contains(a3.Inbox[0].Detail, "turn-budget 插件未装载/已停用,未注入模型") {
		t.Fatalf("缺失态里程碑应明示未注入: %+v", a3.Inbox)
	}
	// 未知:无 Caps 无 preset，不断言注入与否。
	a4, s4 := mk(nil)
	s4.Usage = &Usage{InputTokens: 1100}
	a4.checkTurnBudget(s4, 9)
	if len(a4.Inbox) != 1 || !strings.Contains(a4.Inbox[0].Detail, "装载状态未知,无法确认") {
		t.Fatalf("未知态里程碑应不断言: %+v", a4.Inbox)
	}
}

// 汇报成本行预算占比留宿主聚合(下沉批B):超/未超明示。
func TestBudgetCostSuffix(t *testing.T) {
	bot := &Bot{ID: 1, TurnTokenBudget: 1000}
	cur := &Message{ID: 2, Role: RoleAssistant, Usage: &Usage{InputTokens: 1500}}
	s := &Session{ID: 7, BotID: 1, Messages: []*Message{cur}}
	a := &App{Bots: []*Bot{bot}}
	if suffix := a.budgetCostSuffix(s, cur); !strings.Contains(suffix, "单轮预算 150%") ||
		!strings.Contains(suffix, "已超软预算") {
		t.Fatalf("汇报成本行应带预算占比与超限明示: %s", suffix)
	}
	cur.Usage = &Usage{InputTokens: 500}
	if suffix := a.budgetCostSuffix(s, cur); !strings.Contains(suffix, "单轮预算 50%") ||
		strings.Contains(suffix, "已超") {
		t.Fatalf("未超预算只报占比: %s", suffix)
	}
}
