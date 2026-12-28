package app

import (
	"strings"
	"testing"
	"time"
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

// 批 E:预算 80/100/200% 分档软反馈——逐档注入模型收敛提示
// (每档一次、过程行可见)+一条里程碑,不停轮;一跳跨多档只报
// 最高档一条不刷屏;旧版无档里程碑键按 100% 认不重复报。
func TestTurnBudgetTiersSoftFeedback(t *testing.T) {
	eng := &budgetEngine{}
	m := &Message{ID: 3, Role: RoleAssistant, Streaming: true}
	s := &Session{ID: 7, BotID: 1, Messages: []*Message{m}}
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "b", TurnTokenBudget: 1000}},
		Sessions: []*Session{s},
		Engine:   eng,
	}
	setUsage := func(total int) {
		s.Usage = &Usage{InputTokens: total}
		a.checkTurnBudget(s, 3)
	}
	setUsage(700) // 70% 未达档:无提醒无注入
	if len(a.Inbox) != 0 || len(eng.texts) != 0 {
		t.Fatalf("未达 80%% 不应提醒: inbox=%v inject=%v", a.Inbox, eng.texts)
	}
	setUsage(850) // 80 档
	setUsage(900) // 同档不重复
	if len(a.Inbox) != 1 || len(eng.texts) != 1 || !strings.Contains(eng.texts[0], "【预算80%】") ||
		!strings.Contains(eng.texts[0], "不停轮") {
		t.Fatalf("80%% 档应注入一次+一条里程碑: inbox=%+v inject=%v", a.Inbox, eng.texts)
	}
	if !strings.Contains(a.Inbox[0].Title, "80%") || !strings.Contains(a.Inbox[0].Detail, "已向模型注入") {
		t.Fatalf("80%% 里程碑应明示分档与已注入: %+v", a.Inbox[0])
	}
	setUsage(1200) // 100 档收敛
	if len(a.Inbox) != 2 || len(eng.texts) != 2 || !strings.Contains(eng.texts[1], "【预算100%】") ||
		!strings.Contains(eng.texts[1], "立即收敛") || a.Inbox[1].Title != "本轮用量超预算阈值" {
		t.Fatalf("100%% 档应注入收敛+里程碑: inbox=%+v inject=%v", a.Inbox, eng.texts)
	}
	setUsage(2500) // 200 档强收敛
	setUsage(3000) // 不再重复
	if len(a.Inbox) != 3 || len(eng.texts) != 3 || !strings.Contains(eng.texts[2], "强收敛") {
		t.Fatalf("200%% 档应强收敛一次: inbox=%+v inject=%v", a.Inbox, eng.texts)
	}
	// 用户可见:过程里三条折叠注入行,来源标签「预算」。
	budgetParts := 0
	for _, part := range m.Parts {
		if part.Kind == PartContext && part.Text == "预算" {
			budgetParts++
		}
	}
	if budgetParts != 3 {
		t.Fatalf("过程应有 3 条预算注入行: %+v", m.Parts)
	}
	// 一跳跨多档:只报最高档一条、只注入一次,不刷屏。
	eng2 := &budgetEngine{}
	m2 := &Message{ID: 5, Role: RoleAssistant, Streaming: true}
	s2 := &Session{ID: 8, BotID: 1, Messages: []*Message{m2}, Usage: &Usage{InputTokens: 2600}}
	a2 := &App{Bots: a.Bots, Sessions: []*Session{s2}, Engine: eng2}
	a2.checkTurnBudget(s2, 5)
	if len(a2.Inbox) != 1 || len(eng2.texts) != 1 || !strings.Contains(a2.Inbox[0].Title, "200%") {
		t.Fatalf("一跳跨档只报最高档: inbox=%+v inject=%v", a2.Inbox, eng2.texts)
	}
	// 旧版无档键按 100% 认:150% 不重复报,升到 200% 才报。
	a2.Inbox = []*InboxEntry{{Key: "budget:8:5", Kind: InboxBudget}}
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
	// 注入通道不可用:里程碑明示未注入;退避窗口内用量更新
	// 不重试不烧次数(批3),退避后重试(不永久放弃该档),
	// 通道恢复后补注入且里程碑口径更新。重试带同一幂等键。
	eng3 := &budgetEngine{err: errInjectClosed}
	m3 := &Message{ID: 9, Role: RoleAssistant, Streaming: true}
	s3 := &Session{ID: 10, BotID: 1, Messages: []*Message{m3}, Usage: &Usage{InputTokens: 1100}}
	a3 := &App{Bots: a.Bots, Sessions: []*Session{s3}, Engine: eng3}
	clock := time.Now()
	a3.nowFn = func() time.Time { return clock }
	a3.checkTurnBudget(s3, 9)
	s3.Usage = &Usage{InputTokens: 1300}
	a3.checkTurnBudget(s3, 9)
	if len(eng3.texts) != 1 || len(a3.Inbox) != 1 ||
		!strings.Contains(a3.Inbox[0].Detail, "未注入模型") {
		t.Fatalf("退避窗口内不应重试烧次数: inject=%v inbox=%+v", eng3.texts, a3.Inbox)
	}
	clock = clock.Add(6 * time.Second)
	a3.checkTurnBudget(s3, 9)
	if len(eng3.texts) != 2 || eng3.keys[0] == "" || eng3.keys[0] != eng3.keys[1] {
		t.Fatalf("退避后应同幂等键重试: inject=%v keys=%v", eng3.texts, eng3.keys)
	}
	eng3.err = nil
	clock = clock.Add(16 * time.Second)
	s3.Usage = &Usage{InputTokens: 1400}
	a3.checkTurnBudget(s3, 9)
	if len(eng3.texts) != 3 || len(a3.Inbox) != 1 ||
		!strings.Contains(a3.Inbox[0].Detail, "补注入") ||
		strings.Contains(a3.Inbox[0].Detail, "未注入模型") {
		t.Fatalf("通道恢复应补注入且里程碑更新: inject=%v inbox=%+v", eng3.texts, a3.Inbox)
	}
	// 补注入后同档不再重复注入。
	s3.Usage = &Usage{InputTokens: 1500}
	a3.checkTurnBudget(s3, 9)
	if len(eng3.texts) != 3 {
		t.Fatalf("已注入同档不应重复: inject=%v", eng3.texts)
	}
	// 本轮不在生成中(迟到用量):不注入,里程碑明示。
	m3.Streaming = false
	s3.Usage = &Usage{InputTokens: 2200}
	a3.checkTurnBudget(s3, 9)
	if len(eng3.texts) != 3 || len(a3.Inbox) != 2 {
		t.Fatalf("非生成中只记里程碑不注入: inject=%v inbox=%+v", eng3.texts, a3.Inbox)
	}
}

// 批 E:预算 preamble(配了才注入+上轮占比)与汇报成本行预算占比。
func TestBudgetPreambleAndCostSuffix(t *testing.T) {
	bot := &Bot{ID: 1, TurnTokenBudget: 1000}
	prev := &Message{ID: 1, Role: RoleAssistant, Usage: &Usage{InputTokens: 900, OutputTokens: 300}}
	cur := &Message{ID: 2, Role: RoleAssistant, Streaming: true}
	s := &Session{ID: 7, BotID: 1, Messages: []*Message{prev, cur}}
	pre := budgetPreambleFor(&TurnContext{Bot: bot, Session: s, Message: cur})
	for _, want := range []string{"【单轮预算】", "80%/100%/200%", "不停轮", "上一轮已用 1200 token(预算 120%)"} {
		if !strings.Contains(pre, want) {
			t.Fatalf("预算 preamble 应含 %q: %s", want, pre)
		}
	}
	// 上轮未达 80% 不提上轮;未配预算整段不注入。
	prev.Usage = &Usage{InputTokens: 100}
	if pre := budgetPreambleFor(&TurnContext{Bot: bot, Session: s, Message: cur}); strings.Contains(pre, "上一轮") {
		t.Fatalf("上轮未达档不应提: %s", pre)
	}
	if pre := budgetPreambleFor(&TurnContext{Bot: &Bot{ID: 1}, Session: s, Message: cur}); pre != "" {
		t.Fatalf("未配预算不应注入: %s", pre)
	}
	a := &App{Bots: []*Bot{bot}}
	cur.Usage = &Usage{InputTokens: 1500}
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
