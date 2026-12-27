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

// robotPreamble 是机器人模式拼进模型上下文的要求:先按契约确认再执行、
// 最后逐项汇报。过程照常执行,收尾保底不受影响。契约全文由
// briefPreamble 追加。
const robotPreamble = "【机器人模式】像同事接活一样:先用一两句话简单回复用户——按任务契约确认目标/交付物/验收" +
	"(用自己的话,不要模板承诺具体时长),这段先回复必须是任何工具调用之前的纯文本;" +
	"然后开始任务后台执行,过程用户默认不看;" +
	"最后汇报:最终正文按契约逐项核对组织:结论 / 契约核对 / 改动 / 产物 / 验证 / 未完成 / 风险" +
	"(没有内容的段直接省略,不要写「无」或「无记录」,没有改动不要编改动段)," +
	"结论用自己的话组织,不要贴错误码、堆栈或中止原文;不要把过程流水账写进汇报。" +
	"子任务失败时先用已收集的内容汇报,未完成项明示,不要整轮放弃。需要用户拍板时照常 ask_user,不要自行猜测。"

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
)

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
// shell 工具跑已知验证命令(run_shell 本身是通用执行,不能无条
// 件声明 validation,命令级判定只保留在这一条并明示),这条是
// 宿主观察到的验证,契约核对与无验证风险只认它。名字含
// test/check 的未声明工具不再猜——声明 tag 才是通道。
func isValidationTool(c *ToolCall) bool {
	if c == nil {
		return false
	}
	if len(c.Tags) > 0 {
		return toolHasTag(c, toolTagValidation)
	}
	name := strings.ToLower(c.Name)
	if name == "run_shell" || name == "shell" || name == "exec" {
		args := strings.ToLower(c.Args + " " + c.Details)
		for _, kw := range []string{"go test", "go vet", "go build", "npm test", "pytest", "cargo test", "tsc", "ada check"} {
			if strings.Contains(args, kw) {
				return true
			}
		}
	}
	return false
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
		first := text
		if i := strings.Index(first, "\n\n"); i > 0 {
			first = first[:i]
		}
		r.Conclusion = Clip(first, 600)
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
	// validationPassed 只记宿主观察验证的通过;自报通过只记
	// selfReportedPassed 供风险文案明示,不抑制风险不判完成。
	validationPassed, validationFailed, selfReportedPassed := "", "", ""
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
		if isValidationTool(c) && c.State != ToolRunning {
			label := validationLabel(c)
			if declaredValidation(c) {
				label += selfReportedValidationLabel(c)
			}
			add(&r.Validation, label)
			// 结局口径:任何验证失败(宿主观察或自报)都保守记
			// 失败并清先前通过;只有宿主观察验证通过才清失败、
			// 记通过。自报通过不清失败、不记通过——插件不能
			// 靠声明 validation 伪造「已验证」。
			switch {
			case c.State == ToolFailed:
				validationFailed, validationPassed = label, ""
			case declaredValidation(c):
				selfReportedPassed = label
			default:
				validationPassed, validationFailed = label, ""
			}
		}
	}
	if len(r.Changes) > 0 && diffKnown {
		r.DiffStat = fmt.Sprintf("%d 个文件，+%d −%d（按写入工具参数计）", len(r.Changes), added, removed)
	}
	for _, link := range artifactLinks(text) {
		add(&r.Artifacts, link)
	}
	// plan 只认本轮更新过的步:上一轮的完成/未完成步不进本轮汇报。
	for _, step := range turnTodoSteps(s, m.At) {
		if step.Status == "completed" && strings.TrimSpace(step.Evidence) != "" {
			add(&r.Validation, step.Content+"："+step.Evidence)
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
	if len(r.Changes) > 0 && validationPassed == "" && validationFailed == "" {
		// 有写入无宿主观察验证:明示风险(plan evidence 与插件
		// 自报 validation 都不算验证),不让汇报看起来像已验证。
		if selfReportedPassed != "" {
			add(&r.Risks, "有写入但无验证记录：仅有插件自报验证，未经宿主核对，改动未经测试确认")
		} else {
			add(&r.Risks, "有写入但无验证记录：未跑项目验证命令，改动未经测试确认")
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
		unverified := 0
		for _, ck := range r.Checks {
			switch ck.State {
			case "unfinished":
				add(&r.Unfinished, "契约未完成 "+ck.ID+"："+ck.Text)
			case "unverified":
				unverified++
			}
		}
		if unverified > 0 {
			add(&r.Risks, fmt.Sprintf("%d 项契约无可追溯证据，未核对（plan 步未关联 briefRefs 或无 evidence）", unverified))
		}
		for _, d := range m.Brief.Decisions {
			add(&r.Risks, "需拍板："+d)
		}
	}
	for _, prob := range TaskGraphProblems(TaskGraph(m)) {
		add(&r.Risks, prob)
	}
	r.Models = reportModelUsage(s, m)
	// 空段不占位:没有改动/产物/验证/未完成/风险就不展示该段。
	return r
}

type checkEvidence struct {
	// validationPassed 只含宿主观察验证(自报不进);validationFailed
	// 含自报失败(保守)。契约验证条目完成只认前者。
	validationPassed string
	validationFailed string
	failed           bool
}

// checkBrief 逐项核对契约。判定顺序:验证类条目先看最后一次验证
// 结局(失败优先,不被 plan 自报掩盖)→ 本轮关联 plan 步(完成+
// evidence+工具佐证=完成,有关联未完成=未完成,evidence 无佐证=
// 未核对)→ 宿主客观证据(改动文件/验证通过/结论本身)→ 本轮失败
// 则未完成 → 否则未核对,不冒充完成。plan 只认本轮更新过的步,
// 上一轮的完成步不冒充本轮证据。
func checkBrief(b *TaskBrief, s *Session, m *Message, r *ExecReport, ev checkEvidence) []BriefCheck {
	steps := turnTodoSteps(s, m.At)
	var checks []BriefCheck
	for _, it := range b.items() {
		ck := BriefCheck{ID: it.ID, Text: it.Text, State: "unverified",
			Evidence: "无关联 plan 证据，未核对"}
		kind := briefItemKind(it)
		isValidation := kind == BriefItemValidation
		if isValidation && ev.validationFailed != "" {
			ck.State = "unfinished"
			ck.Evidence = "最后一次验证失败：" + ev.validationFailed
			checks = append(checks, ck)
			continue
		}
		// 关联 plan 步:任一步本轮完成、带 evidence 且有工具记录
		// 佐证即有据;有关联但未完成记未完成,不被客观证据掩盖;
		// evidence 无佐证只记未核对(不等于没做,不冒充完成)。
		linked, linkedDone, uncorroborated := false, false, ""
		for _, step := range steps {
			if !containsRef(step.BriefRefs, it.ID) {
				continue
			}
			linked = true
			if step.Status == "completed" && strings.TrimSpace(step.Evidence) != "" {
				// 验证条目只认宿主观察验证通过:plan evidence +
				// 自报 validation 工具完成不算佐证,防自报伪造。
				if evidenceCorroborated(step.Evidence, m, r, ev) &&
					(!isValidation || ev.validationPassed != "") {
					linkedDone = true
					ck.State, ck.Done = "done", true
					ck.Evidence = "plan「" + Clip(step.Content, 60) + "」证据：" + Clip(step.Evidence, 160)
					break
				}
				uncorroborated = step.Evidence
			}
		}
		if linked && !linkedDone {
			if uncorroborated != "" {
				ck.State = "unverified"
				ck.Evidence = "plan evidence 无工具记录佐证，未核对：" + Clip(uncorroborated, 120)
			} else {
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
// 类别找对应工具:验证类要最后一次验证通过,提交/推送要 shell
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
	if containsAny("go test", "go vet", "go build", "npm test", "pytest", "cargo test",
		"单测", "测试", "验证", "vet", "lint", "typecheck", "全量自检", "自检绿") {
		return ev.validationPassed != ""
	}
	if m == nil {
		return false
	}
	if containsAny("提交", "推送", "commit", "push") {
		for _, c := range m.Tools {
			if c != nil && c.State == ToolDone &&
				strings.Contains(strings.ToLower(c.Args+" "+c.Details), "git ") {
				return true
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
	for _, r := range refs {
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

// cleanGathered 清掉子任务结果里的机器标记([error] 行、阶段结论标签、
// ELIMIT 括号),只留阶段结论本身进汇报。旧记录兜底,见
// subagentStageConclusion 的退役口径。
func cleanGathered(res string) string {
	var kept []string
	for _, line := range strings.Split(res, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "【阶段结论】")
		line = strings.TrimPrefix(line, "【续跑快照】")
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
func (a *App) finalizeExecReport(s *Session, m *Message, failReason string) {
	if m == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return
	}
	m.Report = buildExecReport(s, m, failReason)
	if m.Report != nil && s != nil {
		// 插件汇报段(批 3)按轮归集后并入 Extra,排在宿主判定段
		// 之后;判定字段仍只由宿主拼装,插件写不进去。
		m.Report.Extra = a.takePendingReportSections(s.ID, m.ID)
	}
	if m.Report != nil {
		// 成本认本轮用量快照冻结值,不读会话最近一轮用量:
		// 本轮没报用量就空着,不串上一轮数字。
		m.Report.Cost = a.TurnCostLine(m)
	}
	// 契约核对追加进工作台 deliverable.md（批 D，按消息 id 去重），
	// 并刷新 task 记忆块进度；AGENT 轮次不生成汇报也不动工作台。
	a.appendWorkbenchDeliverable(s, m)
}
