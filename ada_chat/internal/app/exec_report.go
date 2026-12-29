package app

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// robotAckFallback 是机器人模式先回复的宿主兜底:AI 首段文本到达前
// 先按任务契约确认目标/交付物/验收,模型直奔工具未产出文本时也留它,
// 不空白等待,也不写模板承诺。
func robotAckFallback(s *Session, text string) string {
	if b := inheritBrief(s, text); b != nil {
		return briefAck(b)
	}
	return briefAck(newTaskBrief(text))
}

// robotPreamble 是机器人模式拼进模型上下文的要求:先按契约确认,
// 主轮只管任务管理与派发(长任务派子代理先给计划和方向,主轮
// 据此回复用户;简单问答/短任务直答),最后逐项汇报。快速派发
// 纪律与转后台软闸由 agent 层 policy/robot-dispatch 统一注入,
// 这里只留形态。契约全文由 briefPreamble 追加。
//
// 工具面段按三插件实际装载投影(robotPreambleFor,批2):收窄与
// declare_short_task 只在 policy/robot-tool-face 装载时才存在,
// 未装载/停用时如实明示降级、未知时条件式表述,不向模型宣称
// 不存在的收窄面。robotPreamble 常量是全装载形态。
const robotPreambleHead = "【机器人模式】像同事接活一样:先用一两句话简单回复用户——按任务契约确认目标/交付物/验收" +
	"(用自己的话,不要模板承诺具体时长),这段先回复必须是任何工具调用之前的纯文本;" +
	"主轮只做任务管理与派发,不自己执行长任务:简单问答/短任务直接答,长任务派子代理后台执行" +
	"(要求它先给出计划和方向;派发后不要等计划,先回复已派发就结束本轮,计划异步回送),过程用户默认不看;" +
	"派发前最多 2 个只读工具摸现状,超过即派发;摸不清就把未知写进派发 prompt 让子代理摸," +
	"探索本身就是子代理的活,不要在主轮把现状摸透了才派发;"

const robotPreambleTail = "最后汇报:最终正文先给一句话结论(不要加「结论」标题),有待办单独一行写「待办 …」逐项列," +
	"其余按契约逐项核对组织:契约核对 / 改动 / 产物 / 验证 / 未完成 / 风险" +
	"(没有内容的段直接省略,不要写「无」或「无记录」,没有改动不要编改动段;" +
	"同一内容只写一处,不要在结论、契约核对、验证三段重复)," +
	"结论用自己的话组织,不要贴错误码、堆栈或中止原文;不要把过程流水账写进汇报。" +
	"子任务失败时先用已收集的内容汇报,未完成项明示,不要整轮放弃。需要用户拍板时照常 ask_user,不要自行猜测。"

// robotFacePreamblePresent 是 robot-tool-face 装载时的工具面段。
const robotFacePreamblePresent = "主轮默认工具面只有派发/计划/问答汇报/只读速查,写文件/shell/tool_exec 不在默认面;" +
	"短任务直做先调 declare_short_task 声明展开本轮工具面(reason 写清为什么短、还剩几步),展开只限本轮、界面明示「本轮已展开直做」;"

// robotPreamble 是三插件全装载形态(与下沉前逐字一致)。
const robotPreamble = robotPreambleHead + robotFacePreamblePresent + robotPreambleTail

// robotPreambleFor 按三插件实际装载投影 preamble(批2):
//   - 工具面在场:全装载形态不变(缓存口径不漂移);
//   - 工具面缺失/停用:明示未收窄、没有 declare_short_task,
//     短任务直做改走正文说明,不让模型去调不存在的工具;
//   - 工具面未知(进程未报告且 preset 不可读):条件式表述,
//     以实际工具列表为准,不宣称收窄也不断言降级;
//   - 派发/核对插件确认缺失时各加一句降级明示(没有转后台
//     软提醒/不会自动附加【完成核对】),未知时不提——preamble
//     本就不宣称这两件,无假事实要纠正。
func robotPreambleFor(st RobotPolicyStatus) string {
	var sb strings.Builder
	sb.WriteString(robotPreambleHead)
	switch st.ToolFace {
	case RobotPolicyPresent:
		sb.WriteString(robotFacePreamblePresent)
	case RobotPolicyMissing:
		sb.WriteString("主轮工具面未收窄(robot-tool-face 未装载/已停用,机器人模式降级,界面已明示):" +
			"写文件/shell/tool_exec 都在默认面、没有 declare_short_task,不要调用不存在的工具;" +
			"短任务直做前先在正文说明为什么短、还剩几步;不要因为工具面未收窄就在主轮长跑,长任务照常派发;")
	default:
		sb.WriteString("主轮工具面以实际工具列表为准:若默认工具面只有派发/计划/问答汇报/只读速查、" +
			"写文件/shell/tool_exec 不在默认面,短任务直做先调 declare_short_task 声明展开本轮工具面" +
			"(reason 写清为什么短、还剩几步),展开只限本轮、界面明示「本轮已展开直做」;" +
			"若工具面未收窄或没有 declare_short_task,不要调用不存在的工具,短任务直做前在正文说明为什么短、还剩几步;")
	}
	if st.Dispatch == RobotPolicyMissing {
		sb.WriteString("派发纪律插件 robot-dispatch 未装载/已停用:本轮没有快速派发纪律注入、转后台软提醒、轮内软注入与模型分工提示," +
			"靠自觉遵守上面的派发纪律、不要在主轮长跑占着会话;")
	}
	if st.ToolDiscipline == RobotPolicyMissing {
		sb.WriteString("工具纪律插件 tool-discipline 未装载/已停用:本轮没有按模式注入的工具纪律," +
			"靠自觉遵守 plan/验证/证据口径;存量 Instruction 里的旧纪律段仍在系统提示里以原文生效;")
	}
	if st.TurnBudget == RobotPolicyMissing {
		sb.WriteString("单轮预算插件 turn-budget 未装载/已停用:本轮没有预算口径与 80%/100%/200% 分档收敛提示注入," +
			"靠自觉控制步数与探索范围,接近预算先落盘阶段结论;里程碑仍由宿主记录;")
	}
	if st.Plan == RobotPolicyMissing {
		sb.WriteString("会话计划插件 plan 未装载/已停用:没有 plan_set/plan_update/plan_show/brief_amend 工具," +
			"当前计划也不会注入请求,不要调用不存在的工具;靠正文列步骤与证据推进,契约修订无法落盘时在汇报明示;")
	}
	if st.ValidationGuide == RobotPolicyMissing {
		sb.WriteString("验证闭环插件 validation-guide 未装载/已停用:本轮没有按标记文件发现的验证命令与【验证闭环】注入," +
			"有写入时自己找项目既有验证方式跑一遍,汇报验证段引用真实命令与结果,确实没有可跑的验证明示「无验证记录」;")
	}
	if st.ToolExposure == RobotPolicyMissing {
		sb.WriteString("工具暴露插件 tool-exposure 未装载/已停用:本轮全部工具 schema 直接暴露(全暴露降级,界面已明示)," +
			"没有工具索引分层;工具照常可用,不要假设常用/隐藏分工;")
	}
	if st.CompletionAudit == RobotPolicyMissing {
		sb.WriteString("完成核对插件 completion-audit 未装载/已停用:收尾不会自动附加【完成核对】小结," +
			"汇报时自己逐项核对改动/验证/未完成,不要假设系统会补;")
	}
	// 种子三件之外的登记件(下沉批0 自声明):通用句明示失去
	// 什么,不假设该能力存在;全在场/未知时不加,preamble 与
	// 旧版逐字等价。
	for _, pl := range st.GenericMissing() {
		sb.WriteString("插件 " + pl.ID + " 未装载/已停用(机器人模式降级,界面已明示):失去" +
			pl.Loss + ",不要假设该能力存在;")
	}
	sb.WriteString(robotPreambleTail)
	return sb.String()
}

// 工具语义 tag(批 4):与 seam/tools 的 TagWrite/TagValidation 同值,
// 宿主不 import agent 实现,只认线形状字符串。工具注册时声明
// tags:["write"|"validation"],随 tool/call 事件快照到卡片,汇报
// 据此判定改动/验证段——第三方工具声明后同口径进段。
//
// validation 声明是插件自报(评审修复):只让汇报把该次调用标
// 来源列进验证段,不单独判契约验证条目完成、不抑制「有写入无
// 验证」风险、也不清掉先前的验证失败——否则任何插件声明一个
// validation 工具跑出 ok 就能伪造「已验证」。宿主核对只认自己
// 观察到的验证:未声明 tag 的内置 shell 跑已知验证命令(命令与
// 结局都在宿主记录里)。自报失败仍保守记风险/未完成:伪造失败
// 只会让汇报更保守,不冒充达成。
const (
	toolTagWrite      = "write"
	toolTagValidation = "validation"
	// 身份 tag(下沉批B):与 seam/tools 的 TagPlan/TagShell/
	// TagSubagent 同值。身份 tag 不改变宿主汇报口径:shell 仍
	// 按命令结构做观察验证/写入识别,plan/subagent 不进改动段
	// 与未知副作用集。
	toolTagPlan     = "plan"
	toolTagShell    = "shell"
	toolTagSubagent = "subagent"
)

// planEvidencePrefix 标验证段里来自 plan 步 evidence 的行:
// 模型自报,未经宿主核对,折叠计数/通过判定不认(批5)。
const planEvidencePrefix = "plan 自报证据（未经宿主核对）："

// isPlanEvidenceLine 认 plan 自报证据行。
func isPlanEvidenceLine(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), planEvidencePrefix)
}

// builtinWriteToolNames 是内置写入工具的默认 tag 兜底:只对未声明
// 任何 tag 的调用生效(旧 agent/旧记录/未声明的内置工具)。声明了
// tag 的工具以声明为准,不再按名字猜——声明 validation 的工具即使
// 叫 edit_* 也不进改动段,反之亦然。
var builtinWriteToolNames = map[string]bool{
	"edit_file": true, "write_file": true, "create_file": true,
	"apply_patch": true, "delete_file": true, "move_file": true,
}

func toolHasTag(c *ToolCall, want string) bool {
	for _, tag := range c.Tags {
		if strings.EqualFold(strings.TrimSpace(tag), want) {
			return true
		}
	}
	return false
}

// isWriteTool 判定改动段:声明 write tag,或未声明 tag 且是内置
// 写入工具默认名单。未声明的第三方工具不猜,不进改动段。
func isWriteTool(c *ToolCall) bool {
	if c == nil {
		return false
	}
	if len(c.Tags) > 0 {
		return toolHasTag(c, toolTagWrite)
	}
	return builtinWriteToolNames[strings.ToLower(c.Name)]
}

// captureRobotAck 把机器人模式下 AI 在首个工具调用前产出的首段文本
// 收为先回复,替换宿主模板兜底。工具已开始后的文本不再改 Ack。
func captureRobotAck(m *Message) {
	if m == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot || len(m.Tools) > 0 {
		return
	}
	text := strings.TrimSpace(m.Text)
	if i := strings.Index(text, "\n\n"); i > 0 {
		text = strings.TrimSpace(text[:i])
	}
	if text == "" {
		return
	}
	m.Ack = Clip(text, 300)
	m.AckFallback = false
}

// isValidationTool 判定验证段展示:声明 validation tag 的进段
// (自报口径,标来源,见 declaredValidation);声明了 tag 但没有
// validation 的不算(声明为准)。未声明 tag 时只走一条内置兜底:
// shell 工具跑结构化识别的已知验证命令(见 classifyValidation:
// 按段首程序+子命令/脚本白名单认,不做子串匹配,echo "go test"
// 与 npm run deploy 不算),这条是宿主观察到的验证,契约核对与
// 无验证风险只认它。名字含 test/check 的未声明工具不再猜——
// 声明 tag 才是通道。
func isValidationTool(c *ToolCall) bool {
	_, ok := classifyValidation(c)
	return ok
}

// declaredValidation 报告这次验证是不是插件自报(声明了
// validation tag)。自报验证只标来源展示,不作契约完成证据、
// 不抑制无验证风险、不清先前失败;宿主观察验证(内置 shell
// 已知验证命令,未声明 tag)才作数。
func declaredValidation(c *ToolCall) bool {
	return c != nil && len(c.Tags) > 0 && toolHasTag(c, toolTagValidation)
}

// selfReportedValidationLabel 给自报验证拼来源后缀:来源取工具
// 所属插件快照,未声明明示未声明,不伪造出处。
func selfReportedValidationLabel(c *ToolCall) string {
	src := Clip(c.Source, 60)
	if src == "" {
		src = "来源未声明"
	}
	return "（插件自报·来源 " + src + "，未经宿主核对）"
}

// buildExecReport 在回合收尾时拼产物化汇报。结论取最终正文首段;
// 改动/diff 取写入类工具的真实参数;产物取改动中的交付文件与正文
// 链接;验证取验证类工具的真实命令与结果、plan 证据;契约逐项核对
// 只认关联 plan 步 evidence 与真实工具记录,无证据明示未核对/未完成。
// 全部来自已有记录,不额外调模型,无改动不伪造改动段。
func buildExecReport(s *Session, m *Message, failReason string) *ExecReport {
	return buildExecReportIn(s, m, failReason, "")
}

// buildExecReportIn 同 buildExecReport,workspace 是工作区锚点:
// 验证结局与覆盖判定靠它区分本仓绝对路径与外部 checkout
// 的同名路径(见 anchorModule)。
func buildExecReportIn(s *Session, m *Message, failReason, workspace string) *ExecReport {
	if m == nil {
		return nil
	}
	r := &ExecReport{}
	text := strings.TrimSpace(m.Text)
	// 先回复不重复进汇报结论:正文以 AI 先回复开头时剥掉那一段。
	if ack := strings.TrimSpace(m.Ack); ack != "" && !m.AckFallback && strings.HasPrefix(text, ack) {
		text = strings.TrimSpace(strings.TrimPrefix(text, ack))
	}
	if text != "" {
		r.Conclusion = reportConclusion(text)
	}
	seen := map[string]bool{}
	add := func(dst *[]string, v string) {
		v = Clip(v, 240)
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		*dst = append(*dst, v)
	}
	// 子任务已收集的结论:子代理失败/到限回的阶段结论也算已收集,
	// 汇报保底靠它——子任务全失败也不能零回答。
	var gathered []string
	changedFiles := map[string]bool{}
	added, removed, diffKnown := 0, 0, false
	// 验证结局按模块记录(批 B)走 turnValidationOutcomes,与
	// AGENT 轻核对同一份口径(见 agent_check.go)。
	for _, c := range m.Tools {
		if c == nil {
			continue
		}
		if strings.ToLower(c.Name) == "subagent" {
			if res := subagentStageConclusion(c); res != "" {
				gathered = append(gathered, res)
			}
			if c.State == ToolFailed {
				add(&r.Unfinished, "子任务未完成："+subagentLabel(c))
			}
		}
		if isWriteTool(c) && c.State == ToolDone {
			for _, f := range toolChangedFiles(c) {
				if !changedFiles[f] {
					changedFiles[f] = true
					add(&r.Changes, f)
					if isArtifactPath(f) {
						// 产物与改动同名也要进产物段,不走跨段去重。
						r.Artifacts = append(r.Artifacts, Clip(f, 240))
					}
				}
			}
			if a, d, ok := toolDiffLines(c); ok {
				added, removed, diffKnown = added+a, removed+d, true
			}
		}
		if sw := shellWritesOf(c); len(sw.Files) > 0 || sw.Unknown {
			// shell 真改了文件:目标可识别的逐个进改动段,
			// 识别不全的记 ShellWrites,定性不报未改文件。
			for _, f := range sw.Files {
				if !changedFiles[f] {
					changedFiles[f] = true
					add(&r.Changes, f)
					if isArtifactPath(f) {
						r.Artifacts = append(r.Artifacts, Clip(f, 240))
					}
				}
			}
			if sw.Unknown {
				r.ShellWrites = true
			}
		}
		if isValidationTool(c) && c.State != ToolRunning {
			label := validationLabel(c)
			if declaredValidation(c) {
				label += selfReportedValidationLabel(c)
			}
			add(&r.Validation, label)
		}
	}
	if len(r.Changes) > 0 && diffKnown {
		r.DiffStat = fmt.Sprintf("%d 个文件，+%d −%d（按写入工具参数计）", len(r.Changes), added, removed)
	}
	for _, link := range artifactLinks(text) {
		add(&r.Artifacts, link)
	}
	// 按模块结局收敛成契约核对口径:任一模块失败即整体未通过
	// (失败标签逐模块列),无失败且有宿主通过才记通过证据。
	outcomes := turnValidationOutcomesIn(m, workspace)
	selfReportedPassed := outcomes.SelfReportedPassed
	validationFailed := strings.Join(outcomes.Failed, "；")
	// 未覆盖改动(写入后无同模块宿主验证)存在时,异模块/写入前
	// 的通过不作契约验证完成证据,也不抑制无验证风险。
	uncovered := uncoveredWriteFilesIn(m, workspace)
	validationPassed := ""
	if len(outcomes.Failed) == 0 && len(uncovered) == 0 {
		validationPassed = strings.Join(outcomes.Passed, "；")
	}
	// plan 只认本轮更新过的步:上一轮的完成/未完成步不进本轮汇报。
	// planEvidence 记验证段里来自 plan 的行与其 evidence 原文:
	// 同一 evidence 若已进契约核对,验证段不再重复存一份。
	planEvidence := map[string]string{}
	for _, step := range reportTodoSteps(s, m) {
		if step.Status == "completed" && strings.TrimSpace(step.Evidence) != "" {
			// plan evidence 是模型自报,不是宿主验证事实:标明
			// 来源进验证段,折叠计数不认它(批5),否则自报
			// 「go test（通过）」会冒充宿主验证通过。
			line := Clip(planEvidencePrefix+step.Content+"："+step.Evidence, 240)
			add(&r.Validation, line)
			planEvidence[line] = strings.TrimSpace(step.Evidence)
		}
		if step.Status != "completed" {
			label := step.Content
			if step.Status == "blocked" {
				label += "（阻塞）"
				add(&r.Risks, "计划步阻塞："+step.Content)
			}
			add(&r.Unfinished, label)
		}
	}
	if validationFailed != "" {
		add(&r.Risks, "验证失败："+validationFailed)
	}
	// 后台验证未回(批5):标未完成+风险,不以「进行中」收尾,
	// 契约验证条目不认未回结果;完成回送后下一轮补报回写。
	for _, pending := range pendingBackgroundValidations(m) {
		add(&r.Unfinished, "验证未回：后台任务 "+pending+" 结果未回,契约验证未完成")
		add(&r.Risks, "验证未回：后台验证结果未回就汇报,完成将经下一轮上下文补报并回写 plan/契约")
	}
	if len(uncovered) > 0 {
		// 有未覆盖写入:明示风险(plan evidence、插件自报、写入前
		// /异模块通过、掩盖退出码的完成都不算验证),不让汇报
		// 看起来像已验证。与另一模块验证失败可并存。
		switch {
		case selfReportedPassed != "" && len(outcomes.Passed) == 0:
			add(&r.Risks, "有写入但无验证记录：仅有插件自报验证，未经宿主核对，改动未经测试确认")
		case len(outcomes.Untrusted) > 0:
			add(&r.Risks, "有写入但无验证记录：验证未确认（退出码被掩盖或归属/作用域不确定），完成不证明通过，改动未经测试确认")
		default:
			add(&r.Risks, "有写入但无验证记录：写入后未跑对应模块验证命令，改动未经测试确认")
		}
	}
	if strings.TrimSpace(failReason) != "" {
		// 未完成段只写人话原因,错误原文留在过程回看里,不进汇报。
		add(&r.Unfinished, humanFailReason(failReason))
		// 失败轮正文常是「机器人没有回答/已中止」占位,不是结论:
		// 用已收集的子任务阶段结论拼汇报,已收集+未完成都明示,不零回答,
		// 也不把中止原文塞进结论段。
		if isPlaceholderConclusion(r.Conclusion) {
			r.Conclusion = "这轮没能做完，先把已收集到的汇报给你，剩下的列在未完成里，可以一键继续。"
			if len(gathered) > 0 {
				r.Conclusion += "已收集：" + Clip(strings.Join(gathered, "；"), 900)
			}
		}
	}
	// 契约逐项核对:证据只认关联 plan 步与真实工具记录。
	if m.Brief != nil {
		r.Checks = checkBrief(m.Brief, s, m, r, checkEvidence{
			validationPassed: validationPassed, validationFailed: validationFailed,
			failed: strings.TrimSpace(failReason) != "",
		})
		for _, ck := range r.Checks {
			if ck.State == "unfinished" {
				add(&r.Unfinished, "契约未完成 "+ck.ID+"："+ck.Text)
			}
		}
		// 未核对不再另写一条风险与契约核对同源重复:Checks 的
		// unverified 状态本身就是明示,界面折叠行以琥珀点+计数
		// 呈现,不冒充完成、不进未完成触发一键继续。
		for _, d := range m.Brief.Decisions {
			add(&r.Risks, "需拍板："+d)
		}
		// 本轮被拒的契约修订尝试明示进风险（批 G）：删改验收/
		// 取代不存在条目等不静默吞掉，契约口径未变也说清。
		for _, a := range m.Brief.Amendments {
			if a.Rejected != "" && a.RunID == m.ID {
				add(&r.Risks, "契约修订被拒（口径未变）："+a.Rejected)
			}
		}
		// plan 步 briefRefs 悬空(契约里没有这条)进风险:核对不会
		// 认它,不静默消失;只看本轮更新过的步,旧步不重复报。
		briefIDs := map[string]bool{}
		supersededBy := map[string]string{}
		for _, it := range m.Brief.items() {
			briefIDs[strings.ToUpper(it.ID)] = true
			if it.SupersededBy != "" {
				supersededBy[strings.ToUpper(it.ID)] = it.SupersededBy
			}
		}
		for _, step := range reportTodoSteps(s, m) {
			for _, rawRef := range step.BriefRefs {
				// 旧落盘步可能带 A01 形态:归一后再查悬空/取代,
				// 只大写会把 A01 误报不存在(批5 A01 残处)。
				ref := strings.ToUpper(rawRef)
				if canon, ok := canonicalBriefRef(rawRef); ok {
					ref = canon
				}
				if by, ok := supersededBy[ref]; ok {
					// plan 还关联已被取代的旧条目：核对认新条目，
					// 明示改关联，不拿旧口径证据冒充新条目完成。
					stepRef := "plan 步「" + Clip(step.Content, 40) + "」"
					if step.ID != "" {
						stepRef = "plan 步 " + step.ID + "「" + Clip(step.Content, 40) + "」"
					}
					add(&r.Risks, stepRef+"的 briefRefs 关联已被取代的契约条目 "+ref+"，核对以 "+by+" 为准，请改关联 "+by)
					continue
				}
				if !briefIDs[ref] {
					stepRef := "plan 步「" + Clip(step.Content, 40) + "」"
					if step.ID != "" {
						stepRef = "plan 步 " + step.ID + "「" + Clip(step.Content, 40) + "」"
					}
					add(&r.Risks, stepRef+"的 briefRefs 引用不存在的契约条目 "+ref+"，核对不会认它")
				}
			}
		}
	}
	// 任务图校验进风险(重复 taskId/悬空依赖与 briefRefs/环/阻塞):
	// 只明示不硬拦,briefRefs 悬空对照本轮契约判定。批 E 按会话
	// 合并图判定:跨轮引用上轮 taskId 不报未声明,只报与本轮有关
	// 的问题,旧问题不每轮重复刷风险;无会话上下文退回单轮口径。
	graphProblems := TaskGraphProblems(TaskGraph(m), m.Brief)
	if s != nil {
		graphProblems = SessionTaskGraphProblems(s, m)
	}
	for _, prob := range graphProblems {
		add(&r.Risks, prob)
	}
	dedupReportSections(r, text, planEvidence, failReason)
	r.Models = reportModelUsage(s, m)
	// 空段不占位:没有改动/产物/验证/未完成/风险就不展示该段。
	return r
}

// reportSectionLabels 是最终正文里可能出现的段名;结论提取与待办
// 抽取共用,段名本身不进汇报内容。
var reportSectionLabels = []string{
	"结论", "汇报", "总结", "契约核对", "改动", "产物", "验证",
	"未完成", "风险", "待办", "待处理", "后续",
}

// stripReportLabel 去掉一行开头的 markdown 标记与段名标签:
// "## 结论"、"**结论**：xxx"、"结论:xxx" 都归一;返回去标签后
// 的正文与命中的段名(无标签时段名为空)。
func stripReportLabel(line string) (body, label string) {
	line = strings.TrimSpace(line)
	line = strings.TrimLeft(line, "#>*-•· \t")
	line = strings.TrimSpace(strings.Trim(line, "*"))
	for _, lb := range reportSectionLabels {
		if line == lb {
			return "", lb
		}
		for _, sep := range []string{"：", ":"} {
			if strings.HasPrefix(line, lb+sep) {
				return strings.TrimSpace(strings.TrimPrefix(line, lb+sep)), lb
			}
		}
		// "**结论** xxx" 这类标签后直接跟正文:只认结论/汇报/总结,
		// 避免把以「验证」开头的正常句子误剥。
		if (lb == "结论" || lb == "汇报" || lb == "总结") &&
			strings.HasPrefix(line, lb+" ") {
			return strings.TrimSpace(strings.TrimPrefix(line, lb)), lb
		}
	}
	return line, ""
}

// reportConclusion 从最终正文取一句话结论:跳过段名标题行、剥
// 「结论」标签,只留首句——细节在过程回看的最终正文里,不与
// 契约核对/验证段同内容反复占屏。正文以非结论段开头时无结论,
// 不拿核对/验证段冒充。
func reportConclusion(text string) string {
	for _, para := range strings.Split(text, "\n\n") {
		var kept []string
		for _, line := range strings.Split(para, "\n") {
			body, label := stripReportLabel(line)
			if label != "" && label != "结论" && label != "汇报" && label != "总结" {
				if len(kept) == 0 {
					return ""
				}
				break
			}
			if body != "" {
				kept = append(kept, body)
			}
		}
		if len(kept) == 0 {
			continue
		}
		joined := strings.Join(kept, " ")
		return Clip(firstReportSentence(joined), 300)
	}
	return ""
}

// firstReportSentence 取首句(。！？结尾);无句末标点返回全文。
func firstReportSentence(s string) string {
	for i, r := range s {
		if r == '。' || r == '！' || r == '？' {
			return strings.TrimSpace(s[:i+len(string(r))])
		}
	}
	return strings.TrimSpace(s)
}

// normalizeReportText 归一化后比对同源文本:只留字母/数字/CJK,
// 标点、空格、markdown 差异不算不同内容。
func normalizeReportText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sameReportText 判断两段文本是否同源重复:归一化后一方包含
// 另一方且较短一方足够长(短词包含不算重复)。
func sameReportText(a, b string) bool {
	na, nb := normalizeReportText(a), normalizeReportText(b)
	la, lb := len([]rune(na)), len([]rune(nb))
	if la < 8 || lb < 8 {
		// 短条目只认相等或近等包含（如「真机验」与
		// 「真机验（阻塞）」），不拿短词吞长句。
		if na == "" || nb == "" {
			return false
		}
		short, long := la, lb
		if short > long {
			short, long = long, short
		}
		return short >= 3 && long-short <= 4 &&
			(strings.Contains(na, nb) || strings.Contains(nb, na))
	}
	return strings.Contains(na, nb) || strings.Contains(nb, na)
}

var reportTodoMarker = regexp.MustCompile(`(?:待办|待处理|后续待办|未完成)\s*[:：]\s*`)

// isTodoListLine 报告一行是不是列表条目行(项目符号/编号开头)。
// 编号判定与契约列表同口径(stripBriefListMarker):小数与
// 时刻不是编号,「3.5倍提升」「12:30前复测」不剥正文数字
// (复核残余批4 低项)。
func isTodoListLine(line string) bool {
	_, ok := stripBriefListMarker(line)
	return ok
}

// todoMarkerItems 取行内待办标记后的内容:标记必须在行首或
// 句界(。；;)之后,且不在引号内——引用别人的「待办：x」
// 或上一段句子中间提到的待办不抽,不串段。
func todoMarkerItems(line string) (string, bool) {
	locs := reportTodoMarker.FindAllStringIndex(line, -1)
	for idx, loc := range locs {
		prefix := strings.TrimSpace(line[:loc[0]])
		prefix = strings.TrimLeft(prefix, "#>*-•· \t")
		if prefix != "" && !strings.HasSuffix(prefix, "。") &&
			!strings.HasSuffix(prefix, "；") && !strings.HasSuffix(prefix, ";") &&
			!strings.HasSuffix(prefix, "：") && !strings.HasSuffix(prefix, ":") {
			continue
		}
		// 引号未闭合:标记在引用内,不抽。
		if strings.Count(line[:loc[0]], "「") > strings.Count(line[:loc[0]], "」") ||
			strings.Count(line[:loc[0]], "“") > strings.Count(line[:loc[0]], "”") {
			continue
		}
		rest := line[loc[1]:]
		if idx+1 < len(locs) {
			rest = line[loc[1]:locs[idx+1][0]]
		}
		if i := strings.Index(rest, "。"); i >= 0 {
			rest = rest[:i]
		}
		return rest, true
	}
	return "", false
}

// extractReportTodos 从最终正文抽待办:「待办 …」行、未完成/待办
// 段下的条目行,按、·；;拆项。只抽模型明写的待办,不猜。
// 段边界:空行、任意标题行、其它段名都结束待办段;列表条目
// 或纯段落首行之后,普通段落行视为下一段正文,不串进待办。
func extractReportTodos(text string) []string {
	var out []string
	inTodoSection := false
	sectionHasList := false
	sectionParaDone := false
	sectionStartItems := 0
	addItems := func(raw string) {
		raw = strings.TrimSpace(strings.Trim(raw, "。)）"))
		for _, item := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == '、' || r == '·' || r == '；' || r == ';'
		}) {
			if stripped, ok := stripBriefListMarker(item); ok {
				item = stripped
			} else {
				item = strings.TrimSpace(item)
			}
			item = strings.TrimSpace(strings.Trim(item, "*"))
			if item == "" || item == "无" || item == "无记录" || item == "暂无" ||
				len([]rune(item)) < 2 {
				continue
			}
			out = append(out, Clip(item, 60))
		}
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			// 空行结束已抽到条目的待办段;段名后紧跟空行再
			// 列条目的写法不误杀(还没抽到条目时保持段内)。
			if len(out) > sectionStartItems {
				inTodoSection, sectionHasList, sectionParaDone = false, false, false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			// 任意 markdown 标题都结束上一段;标题本身是待办
			// 段名时由下面 label 分支重新开段。
			inTodoSection, sectionHasList, sectionParaDone = false, false, false
		}
		body, label := stripReportLabel(trimmed)
		switch label {
		case "待办", "待处理", "未完成", "后续":
			inTodoSection, sectionHasList = true, false
			sectionParaDone = body != ""
			sectionStartItems = len(out)
			if body != "" {
				addItems(body)
			}
			continue
		case "":
			// 无标签行:段内条目或行内待办标记。
		default:
			inTodoSection, sectionHasList, sectionParaDone = false, false, false
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "待办 "); ok {
			addItems(rest)
			continue
		}
		if rest, ok := todoMarkerItems(trimmed); ok {
			addItems(rest)
			continue
		}
		if inTodoSection {
			if isTodoListLine(trimmed) {
				sectionHasList = true
				addItems(trimmed)
			} else if !sectionHasList && !sectionParaDone {
				// 纯段落待办只取首行:后续段落行是正文
				// 说明,整段串进待办是误报(批4 低项)。
				sectionParaDone = true
				addItems(trimmed)
			} else {
				// 列表/首段之后的普通段落是下一段正文,不串段。
				inTodoSection, sectionHasList, sectionParaDone = false, false, false
			}
		}
	}
	return out
}

// dedupReportSections 生成侧去重+定性+待办合并:
//   - 验证段与结论/契约核对同源的行去掉(plan evidence 已进
//     核对证据时只留核对一份);
//   - 风险段与结论/待办同源的行去掉;
//   - 待办 = 正文抽取 + 宿主未完成(去契约前缀)去重合并,
//     失败原因的人话句不算待办;
//   - 定性按真实改动记录:未完成/改动 N 个文件/未改文件。
//
// 判定字段本身(Checks 状态、验证结局)不在此改动。
// bestValidationLine 从验证行里挑最能代表结局的一行:失败 >
// 未确认(退出码被掩盖/归属作用域不确定) > 首行。去重保留与折叠兜底共用。
func bestValidationLine(lines []string) string {
	for _, line := range lines {
		if !isPlanEvidenceLine(line) && strings.Contains(line, "（失败）") {
			return line
		}
	}
	for _, line := range lines {
		if !isPlanEvidenceLine(line) && isUntrustedValidationLine(line) {
			return line
		}
	}
	if len(lines) > 0 {
		return lines[0]
	}
	return ""
}

func dedupReportSections(r *ExecReport, text string, planEvidence map[string]string, failReason string) {
	// 待办合并:宿主未完成是判定事实,排在正文抽取之前,不被
	// 正文待办挤出上限;超限明示省略数,不静默丢。
	failLine := ""
	if strings.TrimSpace(failReason) != "" {
		failLine = humanFailReason(failReason)
	}
	type todoItem struct {
		text string
		host bool
	}
	var merged []todoItem
	for _, it := range r.Unfinished {
		if it == failLine {
			continue
		}
		// 「契约未完成 A1：xxx」在待办行只留 xxx,条目 id 在
		// 契约核对折叠展开里可追溯,不重复占行。
		if strings.HasPrefix(it, "契约未完成 ") {
			if i := strings.Index(it, "："); i > 0 {
				it = it[i+len("："):]
			}
		}
		merged = append(merged, todoItem{Clip(it, 80), true})
	}
	for _, td := range extractReportTodos(text) {
		merged = append(merged, todoItem{td, false})
	}
	var keptTodos []string
	omitted := 0
	for _, td := range merged {
		// 正文待办与结论同源不重复;宿主项是判定事实,即使与
		// 结论同文也不被去重吞掉。
		dup := !td.host && sameReportText(td.text, r.Conclusion)
		for _, kept := range keptTodos {
			if sameReportText(td.text, kept) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		if len(keptTodos) >= 8 {
			omitted++
			continue
		}
		keptTodos = append(keptTodos, td.text)
	}
	if omitted > 0 {
		keptTodos = append(keptTodos,
			"另有 "+itoa(omitted)+" 项待办省略（见未完成段）")
	}
	r.Todos = keptTodos

	var keptValidation []string
	for _, line := range r.Validation {
		// 验证失败/未确认行是判定事实,不因与结论同源被去重掉:
		// 折叠行与风险抑制都以它为准,删掉会变成「无验证记录」。
		dup := !strings.Contains(line, "（失败）") &&
			!isUntrustedValidationLine(line) &&
			sameReportText(line, r.Conclusion)
		if ev, ok := planEvidence[line]; ok && !dup {
			for _, ck := range r.Checks {
				if ev != "" && strings.Contains(ck.Evidence, ev) {
					dup = true
					break
				}
			}
		}
		if !dup {
			keptValidation = append(keptValidation, line)
		}
	}
	if len(keptValidation) == 0 && len(r.Validation) > 0 {
		// 同源去重不能把验证段删空:删空后折叠行会误报无验证
		// 记录,与真实结局矛盾。保留一行事实(失败优先)。
		keptValidation = []string{bestValidationLine(r.Validation)}
	}
	r.Validation = keptValidation

	var keptRisks []string
	for _, line := range r.Risks {
		// 验证失败/无验证风险是宿主判定,不因与结论/待办同源
		// 被去重抑制:结论里写了不等于风险段可删。
		if strings.HasPrefix(line, "验证失败：") ||
			strings.HasPrefix(line, "有写入但无验证记录") {
			keptRisks = append(keptRisks, line)
			continue
		}
		dup := sameReportText(line, r.Conclusion)
		for _, td := range r.Todos {
			if sameReportText(line, td) {
				dup = true
				break
			}
		}
		if !dup {
			keptRisks = append(keptRisks, line)
		}
	}
	r.Risks = keptRisks

	changeText := ""
	switch {
	case len(r.Changes) > 0 && r.ShellWrites:
		changeText = fmt.Sprintf("改动 %d 个文件 · 另有 shell 写入未逐文件统计", len(r.Changes))
	case len(r.Changes) > 0:
		changeText = fmt.Sprintf("改动 %d 个文件", len(r.Changes))
	case r.ShellWrites:
		// shell 写了文件但目标识别不全:明示经 shell 改动,
		// 不报「未改文件」冒充只读轮。
		changeText = "经 shell 改动文件（未逐文件统计）"
	}
	switch {
	case strings.TrimSpace(failReason) != "" && changeText != "":
		r.Qualifier = "未完成 · " + changeText
	case strings.TrimSpace(failReason) != "":
		r.Qualifier = "未完成"
	case changeText != "":
		r.Qualifier = changeText
	default:
		r.Qualifier = "未改文件"
	}
}

type checkEvidence struct {
	// validationPassed 只含宿主观察验证(自报不进);validationFailed
	// 含自报失败(保守)。契约验证条目完成只认前者。
	validationPassed string
	validationFailed string
	failed           bool
}

// checkBrief 逐项核对契约。判定顺序:验证类条目先看按模块记录的验证
// 结局(失败优先,不被 plan 自报掩盖)→ 本轮关联 plan 步(完成+
// evidence+工具佐证=完成,有关联未完成=未完成,evidence 无佐证=
// 未核对)→ 宿主客观证据(改动文件/验证通过/结论本身)→ 本轮失败
// 则未完成 → 否则未核对,不冒充完成。plan 只认本轮更新过的步,
// 上一轮的完成步不冒充本轮证据。
func checkBrief(b *TaskBrief, s *Session, m *Message, r *ExecReport, ev checkEvidence) []BriefCheck {
	steps := reportTodoSteps(s, m)
	var checks []BriefCheck
	for _, it := range b.items() {
		ck := BriefCheck{ID: it.ID, Text: it.Text, State: "unverified",
			Acceptance: it.Text, Evidence: "无关联 plan 证据，未核对",
			Amendment: briefAmendmentNote(b, it.ID, m.ID)}
		if it.SupersededBy != "" {
			// 被取代旧条目（批 G）：原文留痕，核对口径明示以新
			// 条目为准，不按本条判定、不计完成/未完成、不触发
			// 一键继续——降门槛修订在汇报里一眼可见。
			ck.State = "superseded"
			ck.Evidence = "已被 " + it.SupersededBy + " 取代，核对以 " + it.SupersededBy + " 为准，不再按本条判定"
			ck.Amendment = ""
			for _, a := range b.Amendments {
				if a.Rejected == "" && strings.EqualFold(a.ID, it.SupersededBy) {
					ck.Amendment = "修订取代（原因：" + Clip(a.Reason, 80) + "）"
					break
				}
			}
			checks = append(checks, ck)
			continue
		}
		kind := briefItemKind(it)
		isValidation := kind == BriefItemValidation
		// 验收口径先收集:关联步的步级 acceptance 拼接,都没写则
		// 以契约条目本身为验收(带 briefRefs 可省略 acceptance)。
		// 验证失败提前收尾的条目也带同一口径呈现对照。
		var acceptances []string
		for _, step := range steps {
			if containsRef(step.BriefRefs, it.ID) {
				if acc := strings.TrimSpace(step.Acceptance); acc != "" {
					acceptances = append(acceptances, acc)
				}
			}
		}
		if len(acceptances) > 0 {
			ck.Acceptance = Clip(strings.Join(acceptances, "；"), 200)
		}
		if isValidation && ev.validationFailed != "" {
			ck.State = "unfinished"
			ck.Evidence = "验证失败（按模块记录）：" + ev.validationFailed
			checks = append(checks, ck)
			continue
		}
		// 关联 plan 步:全部关联步都完成、带 evidence 且有工具记录
		// 佐证才算有据——任一步完成不能掩盖其它关联步未完成
		// (评审低 12);有关联未完成记未完成,evidence 无佐证只记
		// 未核对(不等于没做,不冒充完成)。
		linked, linkedDoneCount, linkedUnfinished := 0, 0, 0
		var doneEvidence []string
		uncorroborated := ""
		for _, step := range steps {
			if !containsRef(step.BriefRefs, it.ID) {
				continue
			}
			linked++
			if step.Status == "completed" && strings.TrimSpace(step.Evidence) != "" {
				// 验证条目只认宿主观察验证通过:plan evidence +
				// 自报 validation 工具完成不算佐证,防自报伪造。
				if evidenceCorroborated(step.Evidence, m, r, ev) &&
					(!isValidation || ev.validationPassed != "") {
					linkedDoneCount++
					stepRef := "plan「" + Clip(step.Content, 60) + "」"
					if step.ID != "" {
						stepRef = "plan " + step.ID + "「" + Clip(step.Content, 60) + "」"
					}
					doneEvidence = append(doneEvidence, stepRef+"证据："+Clip(step.Evidence, 160))
					continue
				}
				if uncorroborated == "" {
					uncorroborated = step.Evidence
				}
				continue
			}
			linkedUnfinished++
		}
		if linked > 0 && linkedDoneCount == linked {
			ck.State, ck.Done = "done", true
			ck.Evidence = Clip(strings.Join(doneEvidence, "；"), 240)
			checks = append(checks, ck)
			continue
		}
		if linked > 0 {
			switch {
			case linkedUnfinished > 0:
				ck.State = "unfinished"
				ck.Evidence = fmt.Sprintf("关联 plan 步 %d/%d 已完成，仍有 %d 步未完成或无 evidence",
					linkedDoneCount, linked, linkedUnfinished)
			case uncorroborated != "":
				ck.State = "unverified"
				ck.Evidence = "plan evidence 无工具记录佐证，未核对：" + Clip(uncorroborated, 120)
			default:
				ck.State = "unfinished"
				ck.Evidence = "关联 plan 步未完成或无 evidence"
			}
			checks = append(checks, ck)
			continue
		}
		if ck.Done {
			checks = append(checks, ck)
			continue
		}
		// 宿主客观证据按结构化 Kind 判定(批 4),不认文案子串:
		// 改模板措辞不再静默失效,自定义条目(custom)不走这里,
		// 只认上面的关联 plan 步证据。
		switch {
		case kind == BriefItemChange && len(r.Changes) > 0:
			ck.State, ck.Done = "done", true
			ck.Evidence = "改动文件：" + Clip(strings.Join(r.Changes, "、"), 160)
		case isValidation && ev.validationPassed != "":
			ck.State, ck.Done = "done", true
			ck.Evidence = ev.validationPassed
		case kind == BriefItemConclusion &&
			r.Conclusion != "" && !isPlaceholderConclusion(r.Conclusion):
			ck.State, ck.Done = "done", true
			ck.Evidence = "汇报结论段"
		case kind == BriefItemDisclosure:
			ck.State, ck.Done = "done", true
			ck.Evidence = "本汇报契约核对/未完成/风险段"
		case ev.failed:
			ck.State = "unfinished"
			ck.Evidence = "本轮未完成，无完成证据"
		}
		checks = append(checks, ck)
	}
	return checks
}

// evidenceCorroborated 判断 plan evidence 有没有本轮真实工具记录
// 佐证:evidence 是模型自报,单独不算完成证据。按 evidence 声称的
// 类别找对应工具:验证类要各模块无失败且有宿主通过,提交/推送要 shell
// 真跑过 git,文件/改动类要有写入工具改动,真机/实测类宿主无从
// 佐证(明示未核对,不冒充),其余要至少一个完成的工具记录。
func evidenceCorroborated(evidence string, m *Message, r *ExecReport, ev checkEvidence) bool {
	text := strings.ToLower(evidence)
	containsAny := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, w) {
				return true
			}
		}
		return false
	}
	if containsAny("真机", "实测", "手动验证", "人工验证") {
		return false
	}
	if containsAny("go test", "go vet", "go build", "npm test", "npm run ", "pytest", "cargo test",
		"单测", "测试", "验证", "vet", "lint", "typecheck", "全量自检", "自检绿") {
		return ev.validationPassed != ""
	}
	if m == nil {
		return false
	}
	if containsAny("提交", "推送", "commit", "push") {
		// 只认 shell 段首真跑 git(echo "git push" 不算佐证)。
		for _, c := range m.Tools {
			if c == nil || c.State != ToolDone {
				continue
			}
			segments, _ := splitShellSegments(shellCommandText(c))
			for _, seg := range segments {
				for len(seg) > 0 && isEnvAssignment(seg[0]) {
					seg = seg[1:]
				}
				if len(seg) > 0 && shellProgramName(seg[0]) == "git" {
					return true
				}
			}
		}
		return false
	}
	if containsAny("改动", "落盘", "写入", "文件", ".go", ".ts", ".md", ".json") {
		return len(r.Changes) > 0
	}
	for _, c := range m.Tools {
		if c != nil && c.State == ToolDone {
			return true
		}
	}
	return false
}

func containsRef(refs []string, id string) bool {
	want, _ := canonicalBriefRef(id)
	for _, r := range refs {
		if got, ok := canonicalBriefRef(r); ok && want != "" && got == want {
			return true
		}
		if strings.EqualFold(strings.TrimSpace(r), id) {
			return true
		}
	}
	return false
}

// toolArgsMap 解析工具参数 JSON;非 JSON 返回 nil。
func toolArgsMap(c *ToolCall) map[string]any {
	var args map[string]any
	raw := strings.TrimSpace(strings.TrimPrefix(c.Args, "\ufeff"))
	if raw == "" || json.Unmarshal([]byte(raw), &args) != nil {
		return nil
	}
	return args
}

func argString(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// TurnWriteRecord 折算一轮的真实写入记录(产出弹窗
// 轮次坐标,批7):写入工具已完成的目标文件 + shell 写入可
// 识别目标,去重保序,与 buildExecReport 改动段同一口径;
// unknown 表示有 shell 写入但目标未逐个识别。汇报还没拼
// (执行中/AGENT 轮/旧记录无汇报)时界面靠它把产出文件归
// 到这一轮,不等汇报、不猜轮次。
func TurnWriteRecord(m *Message) (files []string, unknown bool) {
	if m == nil {
		return nil, false
	}
	seen := map[string]bool{}
	add := func(f string) {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			return
		}
		seen[f] = true
		files = append(files, f)
	}
	for _, c := range m.Tools {
		if c == nil {
			continue
		}
		if isWriteTool(c) && c.State == ToolDone {
			for _, f := range toolChangedFiles(c) {
				add(f)
			}
		}
		if sw := shellWritesOf(c); len(sw.Files) > 0 || sw.Unknown {
			for _, f := range sw.Files {
				add(f)
			}
			if sw.Unknown {
				unknown = true
			}
		}
	}
	return files, unknown
}

// toolChangedFiles 从写入工具真实参数取改动文件;参数不是 JSON 时
// 短参数按路径处理(旧记录),长参数不猜。
func toolChangedFiles(c *ToolCall) []string {
	args := toolArgsMap(c)
	if args == nil {
		if p := strings.TrimSpace(c.Args); p != "" && len([]rune(p)) <= 200 && !strings.Contains(p, " ") {
			return []string{p}
		}
		return nil
	}
	var out []string
	if p := argString(args, "path", "file", "filePath", "to", "target"); p != "" {
		out = append(out, strings.TrimSpace(p))
	}
	if strings.ToLower(c.Name) == "apply_patch" {
		patch := argString(args, "patch", "input", "content")
		for _, line := range strings.Split(patch, "\n") {
			line = strings.TrimSpace(line)
			for _, pre := range []string{"*** Update File: ", "*** Add File: ", "*** Delete File: ", "diff --git a/"} {
				if strings.HasPrefix(line, pre) {
					f := strings.TrimSpace(strings.TrimPrefix(line, pre))
					if i := strings.Index(f, " b/"); i > 0 {
						f = f[:i]
					}
					if f != "" {
						out = append(out, f)
					}
				}
			}
		}
	}
	return out
}

// toolDiffLines 按写入参数计增删行:write_file 记内容行数,edit_file
// 记 old/new 的行多重集差。参数不全时 ok=false,不编 diff stat。
func toolDiffLines(c *ToolCall) (added, removed int, ok bool) {
	args := toolArgsMap(c)
	if args == nil {
		return 0, 0, false
	}
	switch strings.ToLower(c.Name) {
	case "write_file", "create_file":
		content, has := args["content"].(string)
		if !has {
			content, has = args["text"].(string)
		}
		if !has {
			return 0, 0, false
		}
		return len(textLines(content)), 0, true
	case "edit_file":
		oldText, hasOld := args["old"].(string)
		newText, hasNew := args["new"].(string)
		if !hasOld || !hasNew {
			return 0, 0, false
		}
		count := map[string]int{}
		for _, l := range textLines(oldText) {
			count[l]++
		}
		for _, l := range textLines(newText) {
			if count[l] > 0 {
				count[l]--
			} else {
				added++
			}
		}
		for _, n := range count {
			removed += n
		}
		return added, removed, true
	}
	return 0, 0, false
}

func textLines(s string) []string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// isArtifactPath 判断改动文件是不是交付产物(可执行/文档/压缩包或
// 交付目录),普通源码只进改动段不重复进产物段。
func isArtifactPath(p string) bool {
	lower := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	if strings.Contains(lower, "your_files/") || strings.Contains(lower, "/dist/") {
		return true
	}
	for _, ext := range []string{".exe", ".zip", ".pdf", ".png", ".jpg", ".dmg", ".msi", ".apk"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

var artifactLinkRe = regexp.MustCompile(`https?://[^\s)）】"']+`)

// artifactLinks 取正文里的产物链接(发布/下载地址),限 5 条。
func artifactLinks(text string) []string {
	var out []string
	for _, link := range artifactLinkRe.FindAllString(text, -1) {
		out = append(out, strings.TrimRight(link, ".,;，。；"))
		if len(out) >= 5 {
			break
		}
	}
	return out
}

// validationLabel 拼验证证据:真实命令 + 通过/失败 + 结果首行,
// 结论可追溯到命令结果,不只写工具名。
func validationLabel(c *ToolCall) string {
	cmd := ""
	if args := toolArgsMap(c); args != nil {
		cmd = argString(args, "command", "cmd", "script")
	}
	if cmd == "" {
		cmd = strings.TrimSpace(c.Args)
	}
	state := "通过"
	if c.State == ToolFailed {
		state = "失败"
	} else if vc, ok := classifyValidation(c); ok && !vc.Declared {
		switch {
		case !vc.TrustedPass:
			// || true / ; echo / 管道掩盖退出码:工具完成不证明
			// 验证通过,标签明示未确认,不冒充通过(结局也不记通过)。
			state = "未确认·退出码被掩盖"
		default:
			for _, e := range vc.Entries {
				if !e.KnownDir || e.ScopeUnknown {
					// 归属/作用域不确定的通过同样未确认:不知道
					// 它验证的是哪个模块,不冒充本仓已验证。
					state = "未确认·归属或作用域不确定"
					break
				}
			}
		}
	}
	label := c.Name
	if cmd != "" {
		label += " " + Clip(cmd, 120)
	}
	label += "（" + state + "）"
	for _, line := range strings.Split(c.Result, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && line != "(无输出)" {
			label += "：" + Clip(line, 100)
			break
		}
	}
	return label
}

// isUntrustedValidationLine 认验证证据行里的未确认标记
// (退出码被掩盖或归属/作用域不确定):折叠计数与去重保留
// 共用,不把未确认行当通过或被同源去重吞掉。
func isUntrustedValidationLine(line string) bool {
	return strings.Contains(line, "未确认·")
}

// isPlaceholderConclusion 判断结论是不是宿主占位/中止原文而非机器人组织的话。
func isPlaceholderConclusion(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" ||
		strings.HasPrefix(s, "（机器人没有回答") ||
		strings.HasPrefix(s, "（本轮已中止") ||
		strings.HasPrefix(s, "(本轮已中止") ||
		strings.Contains(s, "保护机制触发") ||
		strings.Contains(s, "ELIMIT")
}

// humanFailReason 把失败原文翻成人话一句;原文留在过程回看,不进汇报。
func humanFailReason(reason string) string {
	upper := strings.ToUpper(reason)
	switch {
	case strings.Contains(reason, "用户停止"):
		return "你中途停止了本轮"
	case strings.Contains(reason, "保护机制") || strings.Contains(upper, "ELIMIT"):
		return "子任务连续失败触发保护，本轮先停在这里"
	case strings.Contains(reason, "已达单轮") || strings.Contains(upper, "DEADLINE") || strings.Contains(reason, "超时"):
		return "本轮用时到上限，先收尾汇报"
	case strings.Contains(upper, "RPC") || strings.Contains(upper, "ECANCELED") || strings.Contains(upper, "EUNAVAILABLE"):
		return "与机器人进程的连接中断"
	case strings.Contains(reason, "400") || strings.Contains(upper, "EINVALID"):
		return "模型端点拒绝了请求"
	default:
		return "执行中断，未能完成"
	}
}

// subagentStageConclusion 取子任务已收集的阶段结论:优先读结构化
// Details.subagent.stageConclusion(批 4,schema 见 seam/subagent
// Result 与 subagent-helper details);旧记录没有结构化字段时才走
// cleanGathered 的文本标记清洗兜底。文本标记(【阶段结论】/ELIMIT)
// 是退役口径:新生产者一律写结构化字段,清洗只服务旧记录与旧
// agent,不得再新增依赖标记的判定。
func subagentStageConclusion(c *ToolCall) string {
	var d subagentCardDetails
	if json.Unmarshal([]byte(c.Details), &d) == nil {
		if stage := strings.TrimSpace(d.Subagent.StageConclusion); stage != "" {
			return Clip(stage, 400)
		}
	}
	return cleanGathered(c.Result)
}

// subagentConclusionText 取子任务完整结论原文(完成汇报
// 展示用):成功认 Summary/阶段结论,失败认阶段结论/真实
// 原因;都没有时退回 Result 剥掉首行机器标记([ok] 标签
// 行)。不截断,截断口径由展示方定。
func subagentConclusionText(c *ToolCall) string {
	if c == nil {
		return ""
	}
	var d subagentCardDetails
	if json.Unmarshal([]byte(c.Details), &d) == nil {
		if c.State == ToolFailed {
			if t := firstNonEmptyStr(d.Subagent.StageConclusion,
				d.Subagent.Error, d.Subagent.Summary); t != "" {
				return strings.TrimSpace(t)
			}
		} else if t := firstNonEmptyStr(d.Subagent.Summary,
			d.Subagent.StageConclusion); t != "" {
			return strings.TrimSpace(t)
		}
	}
	text := strings.TrimSpace(c.Result)
	if strings.HasPrefix(text, "[") {
		if idx := strings.Index(text, "\n"); idx >= 0 {
			text = strings.TrimSpace(text[idx+1:])
		} else {
			return ""
		}
	}
	return text
}

// conclusionHead 取结论首句+关键结果一行:剥标题/段名行,
// 前几行非空内容单行拼接到 limit;全文在任务弹窗看。
func conclusionHead(text string, limit int) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(
			strings.TrimSpace(line), "#>*-•· \t"))
		line = strings.TrimSpace(strings.Trim(line, "*"))
		if line == "" {
			// 首段为止,不把后文清单全塞进一行;但首段只是
			// 短标题(如「T8 完成汇报」)时继续取下一段结论。
			joined := strings.Join(kept, " ")
			if len(kept) > 0 && (len([]rune(joined)) > 40 ||
				strings.ContainsAny(joined, "。！？")) {
				break
			}
			continue
		}
		if body, label := stripReportLabel(line); label != "" {
			if body == "" {
				continue
			}
			if label == "结论" && len(kept) > 0 &&
				len([]rune(strings.Join(kept, " "))) <= 40 {
				kept = nil // 标题行让位给结论段
			}
			line = body
		}
		kept = append(kept, line)
		if len([]rune(strings.Join(kept, " "))) >= limit {
			break
		}
	}
	return Clip(strings.Join(kept, " "), limit)
}

// cleanGathered 清掉子任务结果里的机器标记([error] 行、阶段结论标签、
// ELIMIT 括号),只留阶段结论本身进汇报。旧记录兜底,见
// subagentStageConclusion 的退役口径。
func cleanGathered(res string) string {
	var kept []string
	for _, line := range strings.Split(res, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "【阶段结论】")
		line = strings.TrimPrefix(line, "【续跑快照】")
		line = strings.TrimPrefix(line, "【续聊】")
		if line == "" || strings.HasPrefix(line, "[error]") ||
			strings.HasPrefix(line, "【步数到限】") || strings.Contains(line, "ELIMIT") {
			continue
		}
		kept = append(kept, line)
	}
	return Clip(strings.Join(kept, " "), 400)
}

// subagentLabel 从 subagent 工具参数里取人话标签(描述优先,其次档案名),
// 不把原始 JSON 参数贴进汇报。
func subagentLabel(c *ToolCall) string {
	var args struct {
		Agent       string `json:"agent"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal([]byte(c.Args), &args)
	if d := strings.TrimSpace(args.Description); d != "" {
		return Clip(d, 80)
	}
	if a := strings.TrimSpace(args.Agent); a != "" {
		return a + " 子任务"
	}
	return "子任务"
}

// subagentChildID 取工具卡片 details 里的子会话 id(续派入口)。
func subagentChildID(c *ToolCall) string {
	var d subagentCardDetails
	if json.Unmarshal([]byte(c.Details), &d) != nil {
		return ""
	}
	return strings.TrimSpace(d.Subagent.ChildSessionID)
}

// ContinueUnfinishedText 生成「一键继续」要发的话:带上未完成项与
// 失败子任务的子会话 id,让机器人续派同一子会话带上下文继续,
// 而不是从头再来。无未完成时返回空。
func ContinueUnfinishedText(m *Message) string {
	if m == nil || m.Report == nil || len(m.Report.Unfinished) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("继续上一轮未完成的部分。先用已收集的内容收敛,不要从头重做。")
	if m.Brief != nil {
		b.WriteString("沿用同一任务契约,目标:" + m.Brief.Goal + "。")
	}
	b.WriteString("未完成项:\n")
	for _, it := range m.Report.Unfinished {
		b.WriteString("- " + it + "\n")
	}
	var children []string
	for _, c := range m.Tools {
		if c != nil && strings.ToLower(c.Name) == "subagent" && c.State == ToolFailed {
			if id := subagentChildID(c); id != "" {
				children = append(children, subagentLabel(c)+"（childSessionId="+id+"）")
			}
		}
	}
	if len(children) > 0 {
		b.WriteString("失败的子任务用 childSessionId 续派同一子会话带上下文继续:" +
			strings.Join(children, "；") + "。\n")
	}
	b.WriteString("做完按契约逐项核对汇报。")
	return b.String()
}

// finalizeExecReport 给机器人模式轮次落汇报;AGENT 轮次不生成。
// reportTodoSteps 取汇报认的 plan 步:优先本轮收尾快照
// (Message.PlanSteps),旧消息无快照退回时间窗判定。
func reportTodoSteps(s *Session, m *Message) []TodoStep {
	if m != nil && len(m.PlanSteps) > 0 {
		return m.PlanSteps
	}
	return turnTodoStepsFor(s, m)
}

func (a *App) finalizeExecReport(s *Session, m *Message, failReason string) {
	if m == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return
	}
	// 收尾冻结本轮 plan 步快照,之后重建汇报不串后续轮 plan。
	if steps := turnTodoStepsFor(s, m); len(steps) > 0 {
		m.PlanSteps = append([]TodoStep(nil), steps...)
	}
	m.Report = buildExecReportIn(s, m, failReason, a.validationWorkspace(s))
	if m.Report != nil && s != nil {
		// 插件汇报段(批 3)按轮归集后并入 Extra,排在宿主判定段
		// 之后;判定字段仍只由宿主拼装,插件写不进去。
		m.Report.Extra = a.takePendingReportSections(s.ID, m.ID)
	}
	if m.Report != nil {
		// 成本认本轮用量快照冻结值,不读会话最近一轮用量:
		// 本轮没报用量就空着,不串上一轮数字。配了单轮预算时
		// 补预算占比(批 E),超软预算在汇报里直接可见。
		m.Report.Cost = a.TurnCostLine(m)
		if m.Report.Cost != "" {
			m.Report.Cost += a.budgetCostSuffix(s, m)
		}
	}
	// 契约核对追加进工作台 deliverable.md（批 D，按消息 id 去重），
	// 并刷新 task 记忆块进度；AGENT 轮次不生成汇报也不动工作台。
	a.appendWorkbenchDeliverable(s, m)
}

// failReasonForReport 从旧汇报未完成里的人话失败句反推原始
// 失败原因类别，供汇报重建时保持同一人话口径（原始错误文本
// 不落汇报，只能认这几句宿主自己写的人话；认不出返回空）。
func failReasonForReport(old *ExecReport) string {
	if old == nil {
		return ""
	}
	for _, it := range old.Unfinished {
		switch strings.TrimSpace(it) {
		case "你中途停止了本轮":
			return "用户停止生成"
		case "子任务连续失败触发保护，本轮先停在这里":
			return "保护机制触发"
		case "本轮用时到上限，先收尾汇报":
			return "已达单轮时长上限"
		case "与机器人进程的连接中断":
			return "RPC 连接中断"
		case "模型端点拒绝了请求":
			return "400"
		case "执行中断，未能完成":
			return "执行中断"
		}
	}
	return ""
}

// rebuildExecReport 在工具卡片状态变化后（如弹窗续聊成功，
// 失败子任务转完成）按当前记录重建本轮汇报：未完成/契约核对/
// 验证/结论已收集都现算，不再留「子任务未完成」的过期口径，
// 统一继续解析器据此自动降层或消失。插件 Extra 与成本冻结值
// 沿用旧汇报（重建不伪造插件段、不串新用量）；AGENT 轮无
// 汇报不重建。工作台 deliverable 按消息 id 去重已追加过，
// 不重复追加。
func (a *App) rebuildExecReport(s *Session, m *Message) {
	if m == nil || m.Report == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return
	}
	old := m.Report
	r := buildExecReportIn(s, m, failReasonForReport(old), a.validationWorkspace(s))
	if r == nil {
		return
	}
	r.Extra = old.Extra
	r.Cost = old.Cost
	// 用量认收尾冻结值:重建时会话用量可能已是后续轮的,
	// 不能串进旧轮汇报(评审低 12);旧汇报无 Models 就保持无。
	r.Models = old.Models
	m.Report = r
}
