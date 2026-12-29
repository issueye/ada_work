package app

// 批2 降级明示回归:三插件缺失/只停用 face/全装载三种状态下,
// 宿主核对、preamble 投影与明示文案同口径——不向模型宣称不存在
// 的收窄面与 declare_short_task,用户能逐项看到失去什么。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func robotPolicyAllPresent() RobotPolicyStatus {
	return RobotPolicyStatus{
		Dispatch: RobotPolicyPresent, ToolFace: RobotPolicyPresent,
		CompletionAudit: RobotPolicyPresent, Source: "caps",
	}
}

// 全装载:preamble 与下沉前逐字一致,不带降级明示。
func TestRobotPreambleAllPresentUnchanged(t *testing.T) {
	pre := robotPreambleFor(robotPolicyAllPresent())
	if pre != robotPreamble {
		t.Fatalf("全装载 preamble 应与常量逐字一致:\n%s", pre)
	}
	if strings.Contains(pre, "降级") || strings.Contains(pre, "未装载") {
		t.Fatalf("全装载不应带降级明示:%s", pre)
	}
	if robotPolicyAllPresent().Degraded() || robotPolicyAllPresent().NoticeText() != "" {
		t.Fatal("全装载不应报降级")
	}
}

// 只停用 face:preamble 明示未收窄/没有 declare,不宣称默认面
// 收窄;派发与核对在场不误报。
func TestRobotPreambleOnlyFaceMissing(t *testing.T) {
	st := robotPolicyAllPresent()
	st.ToolFace = RobotPolicyMissing
	pre := robotPreambleFor(st)
	for _, want := range []string{
		"工具面未收窄", "robot-tool-face 未装载/已停用", "没有 declare_short_task",
		"不要调用不存在的工具", "短任务直做前先在正文说明",
	} {
		if !strings.Contains(pre, want) {
			t.Fatalf("只缺 face 的 preamble 缺 %q:%s", want, pre)
		}
	}
	for _, banned := range []string{
		"默认工具面只有派发/计划/问答汇报/只读速查",
		"写文件/shell/tool_exec 不在默认面",
		"短任务直做先调 declare_short_task",
		"robot-dispatch 未装载", "completion-audit 未装载",
	} {
		if strings.Contains(pre, banned) {
			t.Fatalf("只缺 face 的 preamble 不应含 %q:%s", banned, pre)
		}
	}
	notice := st.NoticeText()
	if !strings.Contains(notice, "robot-tool-face") ||
		!strings.Contains(notice, "主轮工具面收窄与 declare_short_task 展开") ||
		strings.Contains(notice, "robot-dispatch（") {
		t.Fatalf("只缺 face 的明示应只点名 face 与其损失:%s", notice)
	}
}

// 三插件整体缺失(旧 preset/旧 plugins):逐项明示失去什么,
// preamble 三处降级都带。
func TestRobotPreambleAllMissing(t *testing.T) {
	st := RobotPolicyStatus{
		Dispatch: RobotPolicyMissing, ToolFace: RobotPolicyMissing,
		CompletionAudit: RobotPolicyMissing, Source: "caps",
	}
	pre := robotPreambleFor(st)
	for _, want := range []string{
		"工具面未收窄", "没有 declare_short_task",
		"robot-dispatch 未装载/已停用", "没有快速派发纪律注入、转后台软提醒、轮内软注入与模型分工提示",
		"completion-audit 未装载/已停用", "不会自动附加【完成核对】小结",
	} {
		if !strings.Contains(pre, want) {
			t.Fatalf("全缺失 preamble 缺 %q:%s", want, pre)
		}
	}
	if strings.Contains(pre, "短任务直做先调 declare_short_task") {
		t.Fatalf("全缺失不应要求调 declare:%s", pre)
	}
	notice := st.NoticeText()
	for _, want := range []string{
		"机器人模式降级", "robot-dispatch（机器人派发）未装载/已停用，失去快速派发纪律注入、转后台软提醒、轮内软注入与模型分工提示",
		"robot-tool-face（机器人工具面）未装载/已停用，失去主轮工具面收窄与 declare_short_task 展开",
		"completion-audit（回合核对）未装载/已停用，失去回合完成核对小结【完成核对】、同类失败换策略提示与续跑快照",
		"换新到同批",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("全缺失明示缺 %q:%s", want, notice)
		}
	}
	if len(st.Missing()) != 3 {
		t.Fatalf("全缺失应逐项三件:%+v", st.Missing())
	}
}

// 未知(进程未报告且 preset 不可读):条件式表述,不宣称收窄、
// 也不断言降级。
func TestRobotPreambleUnknownConditional(t *testing.T) {
	pre := robotPreambleFor(RobotPolicyStatus{Source: "unknown"})
	for _, want := range []string{
		"工具面以实际工具列表为准", "若默认工具面只有派发/计划/问答汇报/只读速查",
		"若工具面未收窄或没有 declare_short_task,不要调用不存在的工具",
	} {
		if !strings.Contains(pre, want) {
			t.Fatalf("未知投影缺条件式 %q:%s", want, pre)
		}
	}
	if strings.Contains(pre, "机器人模式降级") {
		t.Fatalf("未知不应断言降级:%s", pre)
	}
}

// tool-discipline 缺失:preamble 明示没有按模式注入的工具
// 纪律、存量旧段仍以原文生效;未知时不提(不宣称不存在的
// 注入,也不断言降级)。
func TestToolDisciplineMissingProjection(t *testing.T) {
	pre := robotPreambleFor(RobotPolicyStatus{
		Dispatch: RobotPolicyPresent, ToolFace: RobotPolicyPresent,
		CompletionAudit: RobotPolicyPresent, ToolDiscipline: RobotPolicyMissing,
		Source: "caps",
	})
	if !strings.Contains(pre, "tool-discipline 未装载/已停用") ||
		!strings.Contains(pre, "旧纪律段仍在系统提示里以原文生效") {
		t.Fatalf("纪律缺失投影不对:%s", pre)
	}
	unknown := robotPreambleFor(RobotPolicyStatus{Source: "unknown"})
	if strings.Contains(unknown, "tool-discipline 未装载") {
		t.Fatalf("未知不应断言纪律降级:%s", unknown)
	}
	budgetPre := robotPreambleFor(RobotPolicyStatus{TurnBudget: RobotPolicyMissing, Source: "caps"})
	if !strings.Contains(budgetPre, "turn-budget 未装载") ||
		!strings.Contains(budgetPre, "没有预算口径与 80%/100%/200%") {
		t.Fatalf("预算缺失投影不对:%s", budgetPre)
	}
	if strings.Contains(unknown, "turn-budget 未装载") {
		t.Fatalf("未知不应断言预算降级:%s", unknown)
	}
	planPre := robotPreambleFor(RobotPolicyStatus{Plan: RobotPolicyMissing, Source: "caps"})
	if !strings.Contains(planPre, "plan 未装载/已停用") ||
		!strings.Contains(planPre, "当前计划也不会注入请求") {
		t.Fatalf("plan 缺失投影不对:%s", planPre)
	}
	if strings.Contains(unknown, "plan 未装载") {
		t.Fatalf("未知不应断言 plan 降级:%s", unknown)
	}
	guidePre := robotPreambleFor(RobotPolicyStatus{ValidationGuide: RobotPolicyMissing, Source: "caps"})
	if !strings.Contains(guidePre, "validation-guide 未装载/已停用") ||
		!strings.Contains(guidePre, "没有按标记文件发现的验证命令") {
		t.Fatalf("validation-guide 缺失投影不对:%s", guidePre)
	}
	if strings.Contains(unknown, "validation-guide 未装载") {
		t.Fatalf("未知不应断言 validation-guide 降级:%s", unknown)
	}
	planNotice := RobotPolicyStatus{Plan: RobotPolicyMissing, Source: "caps"}.NoticeText()
	if !strings.Contains(planNotice, "plan（会话计划）未装载/已停用，失去plan_set") {
		t.Fatalf("plan 缺失明示不对:%s", planNotice)
	}
	expPre := robotPreambleFor(RobotPolicyStatus{ToolExposure: RobotPolicyMissing, Source: "caps"})
	if !strings.Contains(expPre, "tool-exposure 未装载/已停用") ||
		!strings.Contains(expPre, "全部工具 schema 直接暴露") {
		t.Fatalf("tool-exposure 缺失投影不对:%s", expPre)
	}
	if strings.Contains(unknown, "tool-exposure 未装载") {
		t.Fatalf("未知不应断言 tool-exposure 降级:%s", unknown)
	}
	expNotice := RobotPolicyStatus{ToolExposure: RobotPolicyMissing, Source: "caps"}.NoticeText()
	if !strings.Contains(expNotice, "tool-exposure（工具暴露）未装载/已停用，失去工具暴露裁剪") {
		t.Fatalf("tool-exposure 缺失明示不对:%s", expNotice)
	}
	notice := RobotPolicyStatus{ToolDiscipline: RobotPolicyMissing, Source: "caps"}.NoticeText()
	if !strings.Contains(notice, "tool-discipline（工具纪律）未装载/已停用，失去工具纪律注入") {
		t.Fatalf("纪律缺失明示不对:%s", notice)
	}
}

// 核对来源一:Caps 实际报告为准(运行中进程装配清单)。
func TestRobotPolicyStatusFromCaps(t *testing.T) {
	a := &App{}
	bot := &Bot{ID: 1, Caps: &Capabilities{Plugins: []string{
		"agent-loop", RobotDispatchPluginID, CompletionAuditPluginID, ToolDisciplinePluginID,
	}}}
	st := a.RobotPolicyStatusFor(bot)
	if st.Source != "caps" || st.Dispatch != RobotPolicyPresent ||
		st.ToolFace != RobotPolicyMissing || st.CompletionAudit != RobotPolicyPresent {
		t.Fatalf("Caps 核对应只缺 face:%+v", st)
	}
	// 旧运行时不报告登记件:全缺失,不静默当在场。
	bot.Caps = &Capabilities{Plugins: []string{"agent-loop"}}
	st = a.RobotPolicyStatusFor(bot)
	if len(st.Missing()) != 8 {
		t.Fatalf("Caps 无登记件应全缺失:%+v", st)
	}
	// 全装载。
	bot.Caps = &Capabilities{Plugins: []string{
		RobotDispatchPluginID, RobotToolFacePluginID, CompletionAuditPluginID, ToolDisciplinePluginID, TurnBudgetPluginID, PlanPluginID, ValidationGuidePluginID, ToolExposurePluginID,
	}}
	if a.RobotPolicyStatusFor(bot).Degraded() {
		t.Fatal("Caps 全装载不应降级")
	}
}

// 核对来源二:进程未启动时按 preset 预测——enable 白名单式旧
// preset(没有三者)判全缺失;新 preset + 清单齐全判在场;
// 清单缺失(旧 plugins)判缺失;只停用 face 判只缺 face。
func TestRobotPolicyStatusFromPreset(t *testing.T) {
	dir := t.TempDir()
	pluginsDir := filepath.Join(dir, "plugins")
	for _, id := range []string{RobotDispatchPluginID, RobotToolFacePluginID, CompletionAuditPluginID, ToolDisciplinePluginID, TurnBudgetPluginID, PlanPluginID, ValidationGuidePluginID, ToolExposurePluginID} {
		if err := os.MkdirAll(filepath.Join(pluginsDir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pluginsDir, id, "plugin.json"),
			[]byte(`{"id":"`+id+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writePreset := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// 旧 enable 白名单:三者不在名单。
	a := &App{}
	a.Prefs.AgentPreset = writePreset("old.preset.json",
		`{"name":"old","plugins":["plugins"],"enable":["agent-loop","plan"]}`)
	st := a.RobotPolicyStatusFor(&Bot{ID: 1})
	if st.Source != "preset" || len(st.Missing()) != 7 {
		t.Fatalf("旧白名单 preset 应预计除 plan 外全缺失:%+v", st)
	}
	if !strings.Contains(st.NoticeText(), "预计降级") {
		t.Fatalf("preset 预测明示应标预计:%s", st.NoticeText())
	}

	// 新 preset(disable 式,三者不在 disable)+ 清单齐全:在场。
	a.Prefs.AgentPreset = writePreset("new.preset.json",
		`{"name":"new","plugins":["plugins"],"disable":["llm-openai"]}`)
	st = a.RobotPolicyStatusFor(&Bot{ID: 1})
	if st.Degraded() || st.ToolFace != RobotPolicyPresent {
		t.Fatalf("新 preset+清单齐全应预计在场:%+v", st)
	}

	// 只停用 face(全局停用):只缺 face。
	a.Prefs.DisabledPlugins = []string{RobotToolFacePluginID}
	st = a.RobotPolicyStatusFor(&Bot{ID: 1})
	if st.ToolFace != RobotPolicyMissing || st.Dispatch != RobotPolicyPresent ||
		st.CompletionAudit != RobotPolicyPresent {
		t.Fatalf("只停用 face 应只缺 face:%+v", st)
	}
	// 机器人显式开覆盖全局关:恢复在场。
	bot := &Bot{ID: 1, PluginOverrides: map[string]bool{RobotToolFacePluginID: true}}
	if st := a.RobotPolicyStatusFor(bot); st.ToolFace != RobotPolicyPresent {
		t.Fatalf("显式开应覆盖全局停用:%+v", st)
	}
	a.Prefs.DisabledPlugins = nil

	// 旧 plugins:删掉 face 清单目录,preset 再新也装不上。
	if err := os.RemoveAll(filepath.Join(pluginsDir, RobotToolFacePluginID)); err != nil {
		t.Fatal(err)
	}
	// preset 文件未变但清单变了:缓存按 preset mtime 失效,
	// 这里改 preset 内容触发重扫(真实场景换 plugins 必伴随
	// 换 preset 或重启桌面,进程起来后以 Caps 为准)。
	a.Prefs.AgentPreset = writePreset("new2.preset.json",
		`{"name":"new2","plugins":["plugins"],"disable":[]}`)
	st = a.RobotPolicyStatusFor(&Bot{ID: 1})
	if st.ToolFace != RobotPolicyMissing || st.Dispatch != RobotPolicyPresent {
		t.Fatalf("清单缺失应判 face 缺失:%+v", st)
	}

	// preset 不可读且无停用意图:未知,不猜。
	a.Prefs.AgentPreset = filepath.Join(dir, "不存在.preset.json")
	st = a.RobotPolicyStatusFor(&Bot{ID: 1})
	if st.Source != "unknown" || st.Degraded() || st.ToolFace != RobotPolicyUnknown {
		t.Fatalf("preset 不可读应未知:%+v", st)
	}
	// preset 不可读但停用意图明确:仍判缺失。
	a.Prefs.DisabledPlugins = []string{RobotDispatchPluginID}
	st = a.RobotPolicyStatusFor(&Bot{ID: 1})
	if st.Dispatch != RobotPolicyMissing {
		t.Fatalf("停用意图明确应判缺失:%+v", st)
	}
}

// 下沉批0 登记表数据驱动:新 policy 插件只在清单 degradation
// 自声明(group=robot-mode)即进登记表——preset 预测缺失、
// Caps 缺失、停用三态都逐项明示;全在场不报降级;其它组
// 声明不混进机器人模式。种子三件在新声明并存时口径不变。
func TestDegradationRegistryDataDriven(t *testing.T) {
	dir := t.TempDir()
	pluginsDir := filepath.Join(dir, "plugins")
	writeManifest := func(id, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(pluginsDir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pluginsDir, id, "plugin.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{RobotDispatchPluginID, RobotToolFacePluginID, CompletionAuditPluginID, ToolDisciplinePluginID, TurnBudgetPluginID, PlanPluginID, ValidationGuidePluginID, ToolExposurePluginID} {
		writeManifest(id, `{"id":"`+id+`","kind":"go"}`)
	}
	writeManifest("robot-extra", `{"id":"robot-extra","kind":"go","degradation":{"group":"robot-mode","name":"额外策略","loss":"额外纪律注入","order":45}}`)
	writeManifest("other-group", `{"id":"other-group","kind":"go","degradation":{"group":"agent-mode","name":"别组","loss":"别组能力","order":5}}`)
	presetPath := filepath.Join(dir, "p.preset.json")
	if err := os.WriteFile(presetPath,
		[]byte(`{"name":"p","plugins":["plugins"],"disable":["robot-extra"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.Prefs.AgentPreset = presetPath

	// preset 预测:robot-extra 在 disable 里判缺失并明示,种子
	// 三件在场,别组不进表。
	st := a.RobotPolicyStatusFor(&Bot{ID: 1})
	if st.StateOf("robot-extra") != RobotPolicyMissing ||
		st.StateOf("other-group") != RobotPolicyUnknown ||
		st.Dispatch != RobotPolicyPresent || len(st.Missing()) != 1 {
		t.Fatalf("preset 登记表折算不对:%+v", st.Entries)
	}
	if !strings.Contains(st.NoticeText(), "robot-extra（额外策略）未装载/已停用，失去额外纪律注入") {
		t.Fatalf("通用登记件应进明示:%s", st.NoticeText())
	}
	if pre := robotPreambleFor(st); !strings.Contains(pre, "插件 robot-extra 未装载/已停用") ||
		!strings.Contains(pre, "失去额外纪律注入") {
		t.Fatalf("通用登记件缺失应进 preamble:%s", pre)
	}

	// Caps 实际报告:声明件在场则不降级;不在场判缺失(声明
	// 从 preset 清单合并,不靠 Caps 自报)。
	bot := &Bot{ID: 1, Caps: &Capabilities{Plugins: []string{
		RobotDispatchPluginID, RobotToolFacePluginID, CompletionAuditPluginID, ToolDisciplinePluginID, TurnBudgetPluginID, PlanPluginID, ValidationGuidePluginID, ToolExposurePluginID, "robot-extra",
	}}}
	if st := a.RobotPolicyStatusFor(bot); st.Degraded() {
		t.Fatalf("登记件全在场不应降级:%+v", st.Entries)
	}
	bot.Caps.Plugins = bot.Caps.Plugins[:8]
	if st := a.RobotPolicyStatusFor(bot); st.StateOf("robot-extra") != RobotPolicyMissing {
		t.Fatalf("Caps 无 robot-extra 应判缺失:%+v", st.Entries)
	}

	// Caps 自带声明(preset 无此清单时):在场登记进表。
	a.Prefs.AgentPreset = filepath.Join(dir, "不存在.preset.json")
	bot.Caps = &Capabilities{PluginDetails: []CapPlugin{{
		ID: "caps-only",
		Degradation: &CapPluginDegradation{
			Group: "robot-mode", Name: "Caps 策略", Loss: "Caps 纪律", Order: 50,
		},
	}}}
	st = a.RobotPolicyStatusFor(bot)
	if st.StateOf("caps-only") != RobotPolicyPresent ||
		st.StateOf(RobotDispatchPluginID) != RobotPolicyMissing {
		t.Fatalf("Caps 声明应进登记表、种子仍兜底:%+v", st.Entries)
	}
}
