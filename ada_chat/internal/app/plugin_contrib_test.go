package app

// 批 3 回归:汇报 Extra 段归集/限长/标来源/判定不可写/旧日志
// 兼容;preamble 插件段注册/模式过滤/顺序带/失败不阻断/缓存
// 角色(尾部 user 段,内置段之后)。

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func contribApp(mode string) (*App, *Session, *Message) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "程序员", State: BotRunning}}, nextID: 100}
	s := &Session{ID: 10, BotID: 1, Title: "主会话", Kind: SessionKindMain, ExecMode: mode}
	m := &Message{ID: 42, Role: RoleAssistant, Streaming: true, ExecMode: mode,
		Text: "已完成。", Brief: newTaskBrief("修托盘退出")}
	s.Messages = []*Message{{ID: 41, Role: RoleUser, Text: "修托盘退出"}, m}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	return a, s, m
}

func TestPluginReportSectionCollectAndFinalize(t *testing.T) {
	a, s, m := contribApp(ExecModeRobot)
	res, err := a.RecordPluginReportSection(PluginReportInput{
		PluginID: "export-tool", Title: "导出明细", SessionID: s.ID,
		Lines: []string{"共 3 个文件", " ", "耗时 2 秒"},
	})
	if err != nil || !res.Recorded || res.Turn != m.ID {
		t.Fatalf("提交应归集到本轮: %+v err=%v", res, err)
	}
	// 同插件同标题重交是更新,不叠加。
	if _, err := a.RecordPluginReportSection(PluginReportInput{
		PluginID: "export-tool", Title: "导出明细", SessionID: s.ID,
		Lines: []string{"共 4 个文件"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RecordPluginReportSection(PluginReportInput{
		PluginID: "lint-tool", Title: "静态检查", SessionID: s.ID, Lines: []string{"0 警告"},
	}); err != nil {
		t.Fatal(err)
	}
	a.finalizeExecReport(s, m, "")
	if m.Report == nil || len(m.Report.Extra) != 2 {
		t.Fatalf("汇报应带 2 段 Extra: %+v", m.Report)
	}
	if m.Report.Extra[0].PluginID != "export-tool" || m.Report.Extra[0].Lines[0] != "共 4 个文件" {
		t.Fatalf("更新应替换旧段且标来源: %+v", m.Report.Extra[0])
	}
	// 判定字段仍由宿主拼装,插件段不进 Checks/Validation。
	for _, ck := range m.Report.Checks {
		if strings.Contains(ck.Text+ck.Evidence, "导出明细") {
			t.Fatalf("插件段不应进契约核对: %+v", ck)
		}
	}
	// 收尾后不能再补(turn-end 前提交)。
	m.Streaming = false
	if _, err := a.RecordPluginReportSection(PluginReportInput{
		PluginID: "export-tool", Title: "迟到", SessionID: s.ID, Lines: []string{"x"},
	}); err == nil || !strings.Contains(err.Error(), "turn-end") {
		t.Fatalf("收尾后提交应明示拒绝: %v", err)
	}
}

func TestPluginReportSectionLimitsAndReserved(t *testing.T) {
	a, s, _ := contribApp(ExecModeRobot)
	bad := []PluginReportInput{
		{PluginID: "Bad_ID", Title: "x", Lines: []string{"y"}, SessionID: s.ID},
		{PluginID: "demo", Title: "", Lines: []string{"y"}, SessionID: s.ID},
		{PluginID: "demo", Title: strings.Repeat("题", PluginReportTitleMaxRunes+1), Lines: []string{"y"}, SessionID: s.ID},
		{PluginID: "demo", Title: "契约核对", Lines: []string{"全部完成"}, SessionID: s.ID},
		{PluginID: "demo", Title: "验证", Lines: []string{"通过"}, SessionID: s.ID},
		{PluginID: "demo", Title: "空段", Lines: []string{" ", ""}, SessionID: s.ID},
		{PluginID: "demo", Title: "行数", Lines: make([]string, PluginReportMaxLines+1), SessionID: s.ID},
		{PluginID: "demo", Title: "行长", Lines: []string{strings.Repeat("字", PluginReportLineMaxRunes+1)}, SessionID: s.ID},
		{PluginID: "demo", Title: "无会话", Lines: []string{"y"}, SessionID: 999},
	}
	for i := range bad[6].Lines {
		bad[6].Lines[i] = "行"
	}
	for _, in := range bad {
		if _, err := a.RecordPluginReportSection(in); err == nil {
			t.Errorf("非法提交应明示拒绝: %+v", in)
		}
	}
	// 每插件段数上限。
	for i := 0; i < PluginReportMaxPerPlugin; i++ {
		if _, err := a.RecordPluginReportSection(PluginReportInput{
			PluginID: "demo", Title: "段" + string(rune('a'+i)), Lines: []string{"y"}, SessionID: s.ID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.RecordPluginReportSection(PluginReportInput{
		PluginID: "demo", Title: "超额", Lines: []string{"y"}, SessionID: s.ID,
	}); err == nil || !strings.Contains(err.Error(), "每插件上限") {
		t.Fatalf("每插件超额应拒绝: %v", err)
	}
	// AGENT 轮不生成汇报,提交明示拒绝。
	a2, s2, _ := contribApp(ExecModeAgent)
	if _, err := a2.RecordPluginReportSection(PluginReportInput{
		PluginID: "demo", Title: "段", Lines: []string{"y"}, SessionID: s2.ID,
	}); err == nil || !strings.Contains(err.Error(), "AGENT") {
		t.Fatalf("AGENT 轮应拒绝: %v", err)
	}
}

func TestExecReportExtraSnapshotCompat(t *testing.T) {
	// 旧日志无 Extra:照常解码,Extra 为空。
	var old ExecReport
	if err := json.Unmarshal([]byte(`{"conclusion":"完成","checks":[]}`), &old); err != nil {
		t.Fatal(err)
	}
	if len(old.Extra) != 0 || old.Conclusion != "完成" {
		t.Fatalf("旧汇报应兼容: %+v", old)
	}
	// 新汇报 Extra 往返 + cloneReport 深拷贝(快照/对账同口径)。
	r := &ExecReport{Conclusion: "完成", Extra: []ReportSection{
		{PluginID: "demo", Title: "明细", Lines: []string{"一行"}},
	}}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back ExecReport
	if err := json.Unmarshal(raw, &back); err != nil || len(back.Extra) != 1 || back.Extra[0].PluginID != "demo" {
		t.Fatalf("Extra 应往返: %s err=%v", raw, err)
	}
	cp := cloneReport(r)
	cp.Extra[0].Lines[0] = "改"
	if r.Extra[0].Lines[0] != "一行" {
		t.Fatal("cloneReport 应深拷贝 Extra")
	}
}

func TestPluginPreambleRegisterSetAndOrder(t *testing.T) {
	a, s, _ := contribApp(ExecModeRobot)
	// 未注册先提交:明示拒绝。
	if err := a.SetPluginPreambleText("demo", "ctx", 0, "文本"); err == nil ||
		!strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册提交应拒绝: %v", err)
	}
	// 顺序带/模式非法:拒绝(插不到判定段之前)。
	for _, decl := range []PluginPreambleDecl{
		{PluginID: "demo", Name: "ctx", Band: "head", Modes: "both"},
		{PluginID: "demo", Name: "ctx", Band: "before-brief", Modes: "both"},
		{PluginID: "demo", Name: "ctx", Band: PreambleBandContext, Modes: "all"},
		{PluginID: "demo", Name: "Bad Name", Band: PreambleBandContext, Modes: "both"},
	} {
		if err := a.RegisterPluginPreambleSection(decl); err == nil {
			t.Errorf("非法声明应拒绝: %+v", decl)
		}
	}
	if err := a.RegisterPluginPreambleSection(PluginPreambleDecl{
		PluginID: "demo", Name: "project-ctx", Band: PreambleBandContext, Modes: ExecModeRobot,
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterPluginPreambleSection(PluginPreambleDecl{
		PluginID: "demo", Name: "live-status", Band: PreambleBandTail, Modes: PreambleModesBoth,
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterPluginPreambleSection(PluginPreambleDecl{
		PluginID: "other", Name: "agent-only", Band: PreambleBandContext, Modes: ExecModeAgent,
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginPreambleText("demo", "project-ctx", 0, "项目约定:提交前跑全量测试"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginPreambleText("demo", "live-status", s.ID, "构建队列:空闲"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginPreambleText("other", "agent-only", 0, "只给 AGENT"); err != nil {
		t.Fatal(err)
	}
	// 超限文本拒绝不截断。
	if err := a.SetPluginPreambleText("demo", "project-ctx", 0,
		strings.Repeat("字", PluginPreambleTextMaxRunes+1)); err == nil {
		t.Fatal("超限文本应拒绝")
	}

	ctx := &TurnContext{App: a, Session: s, Bot: a.Bots[0],
		Message: &Message{ID: 50, ExecMode: ExecModeRobot, Brief: newTaskBrief("修托盘退出")},
		Text:    "修托盘退出"}
	pre := ctx.Preamble()
	// 内置段在前(契约段),插件段之后;context 带先于 tail 带;
	// agent-only 段被模式过滤;每段标来源。
	briefAt := strings.Index(pre, "任务契约")
	ctxAt := strings.Index(pre, "【插件上下文 · project-ctx（插件 demo）】")
	tailAt := strings.Index(pre, "【插件上下文 · live-status（插件 demo）】")
	if briefAt < 0 || ctxAt < briefAt || tailAt < ctxAt {
		t.Fatalf("插件段应在契约段之后、context 先于 tail: brief=%d ctx=%d tail=%d\n%s", briefAt, ctxAt, tailAt, pre)
	}
	if strings.Contains(pre, "只给 AGENT") {
		t.Fatalf("robot 轮不应注入 agent 段:\n%s", pre)
	}
	if !strings.Contains(pre, "构建队列:空闲") {
		t.Fatalf("会话专属文本应注入:\n%s", pre)
	}
	// AGENT 轮:robot 段过滤,both/agent 段在。
	ctx.Message = &Message{ID: 51, ExecMode: ExecModeAgent}
	pre = ctx.Preamble()
	if strings.Contains(pre, "项目约定") || !strings.Contains(pre, "只给 AGENT") ||
		!strings.Contains(pre, "构建队列:空闲") {
		t.Fatalf("AGENT 轮模式过滤不对:\n%s", pre)
	}
	// 撤回后不再注入。
	if err := a.SetPluginPreambleText("demo", "live-status", s.ID, ""); err != nil {
		t.Fatal(err)
	}
	if pre = ctx.Preamble(); strings.Contains(pre, "构建队列") {
		t.Fatalf("撤回后不应注入:\n%s", pre)
	}
	// 卸载回收登记。
	a.RemovePluginContributions("demo")
	if pre = ctx.Preamble(); strings.Contains(pre, "插件 demo") {
		t.Fatalf("卸载后不应残留注入:\n%s", pre)
	}
}

func TestPluginPreambleProviderFailureNotBlocking(t *testing.T) {
	a, s, _ := contribApp(ExecModeRobot)
	// provider 收到只读 Turn 摘要(模式投影+契约)。
	var got TurnSummary
	if err := a.registerPluginPreamble(PluginPreambleDecl{
		PluginID: "demo", Name: "ok", Band: PreambleBandContext, Modes: PreambleModesBoth,
	}, func(sum TurnSummary) (string, error) {
		got = sum
		return "摘要驱动文本", nil
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := a.registerPluginPreamble(PluginPreambleDecl{
		PluginID: "demo", Name: "broken", Band: PreambleBandTail, Modes: PreambleModesBoth,
	}, func(TurnSummary) (string, error) { return "", errors.New("上游不可用") }, 0); err != nil {
		t.Fatal(err)
	}
	if err := a.registerPluginPreamble(PluginPreambleDecl{
		PluginID: "demo", Name: "slow", Band: PreambleBandTail, Modes: PreambleModesBoth, Order: 1,
	}, func(TurnSummary) (string, error) {
		time.Sleep(2 * time.Second)
		return "太晚", nil
	}, 0); err != nil {
		t.Fatal(err)
	}
	ctx := &TurnContext{App: a, Session: s, Bot: a.Bots[0],
		Message: &Message{ID: 60, ExecMode: ExecModeRobot, Brief: newTaskBrief("修托盘退出")},
		Text:    "修托盘退出"}
	start := time.Now()
	pre := ctx.Preamble()
	if time.Since(start) > time.Second {
		t.Fatalf("慢 provider 不应拖住轮次: %s", time.Since(start))
	}
	if got.ExecMode != ExecModeRobot || got.Kind != SessionKindMain || got.Brief == nil ||
		got.Brief.Goal != "修托盘退出" || got.SessionID != s.ID {
		t.Fatalf("Turn 摘要应带模式投影: %+v", got)
	}
	for _, want := range []string{"摘要驱动文本", "获取失败", "上游不可用", "获取超时"} {
		if !strings.Contains(pre, want) {
			t.Fatalf("preamble 应含 %q(失败明示不静默):\n%s", want, pre)
		}
	}
	if strings.Contains(pre, "太晚") {
		t.Fatalf("超时文本不应注入:\n%s", pre)
	}
	// 内置注册表不变:插件段不进 turnPreambleSections。
	if names := preambleSectionNames(); len(names) != 7 || names[4] != "brief" {
		t.Fatalf("内置 7 段顺序不应变(模型分工/单轮预算/验证闭环已下沉): %v", names)
	}
}

// preamble.set 的 sessionId 校验:负数/不存在拒绝,agent 侧只许
// 自己机器人名下会话;每段文本作用域有上限。
func TestPluginPreambleSessionValidationAndTextCap(t *testing.T) {
	a, s, _ := contribApp(ExecModeRobot)
	a.Bots = append(a.Bots, &Bot{ID: 2, Name: "别人"})
	a.Sessions = append(a.Sessions, &Session{ID: 20, BotID: 2, Kind: SessionKindMain})
	decl := PluginPreambleDecl{PluginID: "demo", Name: "ctx", Band: PreambleBandContext, Modes: PreambleModesBoth}
	if err := a.RegisterPluginPreambleSectionForBot(decl, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginPreambleText("demo", "ctx", -1, "x"); err == nil {
		t.Fatal("负 sessionId 应拒绝")
	}
	if err := a.SetPluginPreambleText("demo", "ctx", 999, "x"); err == nil ||
		!strings.Contains(err.Error(), "不存在") {
		t.Fatalf("不存在会话应拒绝: %v", err)
	}
	if err := a.SetPluginPreambleTextForBot("demo", "ctx", 20, 1, "串机器人"); err == nil ||
		!strings.Contains(err.Error(), "不一致") {
		t.Fatalf("agent 侧跨机器人会话应拒绝: %v", err)
	}
	if err := a.SetPluginPreambleTextForBot("demo", "ctx", 0, 1, "全局"); err == nil {
		t.Fatal("agent 侧不应写全局段")
	}
	if err := a.SetPluginPreambleTextForBot("demo", "ctx", s.ID, 1, "本机器人"); err != nil {
		t.Fatalf("本机器人会话应放行: %v", err)
	}
	// 作用域上限:塞满后新 sessionId 拒绝,更新已有放行。
	for i := 0; i < PluginPreambleMaxTextsPerSection; i++ {
		sid := 1000 + i
		a.Sessions = append(a.Sessions, &Session{ID: sid, BotID: 1})
		if err := a.SetPluginPreambleText("demo", "ctx", sid, "文本"); err != nil {
			if i == PluginPreambleMaxTextsPerSection-1 {
				break // 已有 s.ID 一份,最后一个名额可能已满
			}
			t.Fatalf("上限内作用域应放行(i=%d): %v", i, err)
		}
	}
	a.Sessions = append(a.Sessions, &Session{ID: 2000, BotID: 1})
	if err := a.SetPluginPreambleText("demo", "ctx", 2000, "超额"); err == nil ||
		!strings.Contains(err.Error(), "上限") {
		t.Fatalf("作用域超上限应拒绝: %v", err)
	}
	if err := a.SetPluginPreambleText("demo", "ctx", s.ID, "更新"); err != nil {
		t.Fatalf("更新已有作用域不应受上限挡: %v", err)
	}
}

// agent 段登记回收:进程退出(按机器人)/配置停用(全局与每机器
// 人)后不残留注入;桌面与 agent 双来源互不误杀。
func TestPluginPreambleAgentReclaim(t *testing.T) {
	a, s, _ := contribApp(ExecModeRobot)
	decl := PluginPreambleDecl{PluginID: "demo", Name: "ctx", Band: PreambleBandContext, Modes: PreambleModesBoth}
	preamble := func() string {
		ctx := &TurnContext{App: a, Session: s, Bot: a.Bots[0],
			Message: &Message{ID: 70, ExecMode: ExecModeRobot}, Text: "继续"}
		return ctx.Preamble()
	}
	// agent 注册+提交,进程退出回收后消失。
	if err := a.RegisterPluginPreambleSectionForBot(decl, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginPreambleTextForBot("demo", "ctx", s.ID, 1, "agent 文本"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preamble(), "agent 文本") {
		t.Fatal("回收前应注入")
	}
	a.RemoveAgentPreambleForBot(1)
	if strings.Contains(preamble(), "agent 文本") {
		t.Fatal("进程退出回收后不应残留注入")
	}
	if err := a.SetPluginPreambleTextForBot("demo", "ctx", s.ID, 1, "复活"); err == nil {
		t.Fatal("回收后未重新注册不应能提交")
	}

	// 双来源:桌面卸载不误杀 agent,agent 回收不误杀桌面。
	if err := a.RegisterPluginPreambleSection(decl); err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterPluginPreambleSectionForBot(decl, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginPreambleText("demo", "ctx", 0, "桌面文本"); err != nil {
		t.Fatal(err)
	}
	a.RemoveUIPreambleContributions("demo")
	if strings.Contains(preamble(), "桌面文本") {
		t.Fatal("桌面来源文本应随卸载回收")
	}
	if err := a.SetPluginPreambleTextForBot("demo", "ctx", s.ID, 1, "agent 还在"); err != nil {
		t.Fatalf("agent 来源不应被桌面卸载误杀: %v", err)
	}
	if !strings.Contains(preamble(), "agent 还在") {
		t.Fatal("agent 文本应继续注入")
	}
	// 每机器人停用回收该机器人登记。
	a.RemoveBotPluginPreamble(1, "demo")
	if strings.Contains(preamble(), "agent 还在") {
		t.Fatal("每机器人停用回收后不应残留")
	}
}

// 配置停用路径回收:全局停用摘桌面+有效停用机器人的 agent 登
// 记,显式开的机器人保留;每机器人显式关摘自己的。
func TestPluginPreambleReclaimOnDisableConfig(t *testing.T) {
	a, s, _ := contribApp(ExecModeRobot)
	restore := SetStatePath(t.TempDir() + "/state.json")
	defer restore()
	decl := PluginPreambleDecl{PluginID: "demo", Name: "ctx", Band: PreambleBandContext, Modes: PreambleModesBoth}
	if err := a.RegisterPluginPreambleSectionForBot(decl, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginPreambleTextForBot("demo", "ctx", s.ID, 1, "文本"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetBotPluginOverride(1, "demo", OverrideOff); err != nil {
		t.Fatal(err)
	}
	ctx := &TurnContext{App: a, Session: s, Bot: a.Bots[0],
		Message: &Message{ID: 71, ExecMode: ExecModeRobot}, Text: "继续"}
	if strings.Contains(ctx.Preamble(), "【插件上下文 · ctx") {
		t.Fatal("每机器人显式关后不应残留注入")
	}
}
