package app

// 汇报折叠行纯逻辑（批 F 下沉）：定性/结论/待办/契约核对与验证
// 折叠摘要/改动产物风险/用量一行，桌面汇报卡与移动端汇报投影
// 共用同一份判定，不两处各算一份漂移。渲染（颜色/展开状态）仍
// 在各端 UI 层，这里只产文本与色调档位。

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 折叠行状态点色调:灰=无异常,琥珀=未核对/无验证,红=验证失败。
const (
	ReportToneMuted = iota
	ReportToneAmber
	ReportToneError
)

// ReportQualifierText 汇报头定性:新汇报认落盘值,旧汇报按改动
// 记录推导(有改动报文件数,无改动未改文件)。
func ReportQualifierText(r *ExecReport) string {
	if r == nil {
		return ""
	}
	if q := strings.TrimSpace(r.Qualifier); q != "" {
		return q
	}
	if len(r.Changes) > 0 {
		return fmt.Sprintf("改动 %d 个文件", len(r.Changes))
	}
	return "未改文件"
}

// ReportConclusionText 结论渲染文本:剥旧汇报可能带的「结论」
// 标题/标签,正文直接一段,不再套大标题式段名。
func ReportConclusionText(r *ExecReport) string {
	if r == nil {
		return ""
	}
	text := strings.TrimSpace(r.Conclusion)
	for {
		line, rest, _ := strings.Cut(text, "\n")
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>*-•· \t"))
		trimmed = strings.TrimSpace(strings.Trim(trimmed, "*"))
		if trimmed == "结论" || trimmed == "汇报" || trimmed == "总结" {
			text = strings.TrimSpace(rest)
			continue
		}
		for _, lb := range []string{"结论", "汇报", "总结"} {
			for _, sep := range []string{"：", ":"} {
				if strings.HasPrefix(trimmed, lb+sep) {
					return strings.TrimSpace(strings.TrimPrefix(trimmed, lb+sep) +
						func() string {
							if rest == "" {
								return ""
							}
							return "\n" + rest
						}())
				}
			}
		}
		return text
	}
}

// ReportTodos 待办一行条目:新汇报认 Todos,旧汇报退回未完成段
// (去契约前缀);与结论同源的条目不重复展示。
func ReportTodos(r *ExecReport) []string {
	if r == nil {
		return nil
	}
	src := r.Todos
	if len(src) == 0 {
		src = r.Unfinished
	}
	var out []string
	for _, it := range src {
		it = strings.TrimSpace(it)
		if strings.HasPrefix(it, "契约未完成 ") {
			if i := strings.Index(it, "："); i > 0 {
				it = strings.TrimSpace(it[i+len("："):])
			}
		}
		if it == "" || it == "无" || it == "无记录" {
			continue
		}
		if SameReportLine(it, r.Conclusion) {
			continue
		}
		dup := false
		for _, kept := range out {
			if SameReportLine(it, kept) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, it)
		}
	}
	return out
}

// ChecksFoldSummary 契约核对折叠行状态:未核对计数优先明示
// (琥珀点),其次未完成,全核对报总数。
func ChecksFoldSummary(r *ExecReport) (string, int) {
	done, unverified, unfinished, superseded := 0, 0, 0, 0
	for _, ck := range r.Checks {
		switch {
		case ck.State == "superseded":
			// 被修订取代的旧条目不计入核对分母（批 G），只在
			// 摘要尾部明示有几项被取代，展开看取代关系。
			superseded++
		case ck.Done || ck.State == "done":
			done++
		case ck.State == "unfinished":
			unfinished++
		default:
			unverified++
		}
	}
	total := done + unverified + unfinished
	var summary string
	var tone int
	switch {
	case unverified > 0 && done == 0 && unfinished == 0:
		summary, tone = fmt.Sprintf("%d 项未核对 · 无工具佐证", unverified), ReportToneAmber
	case unverified > 0 && unfinished > 0:
		// 未核对与未完成同时存在都明示(评审低 13),不拿未核对
		// 计数掩盖未完成计数。
		summary, tone = fmt.Sprintf("%d/%d 已核对 · %d 项未完成 · %d 项未核对", done, total, unfinished, unverified), ReportToneAmber
	case unverified > 0:
		summary, tone = fmt.Sprintf("%d/%d 已核对 · %d 项未核对", done, total, unverified), ReportToneAmber
	case unfinished > 0:
		summary, tone = fmt.Sprintf("%d/%d 已核对 · %d 项未完成", done, total, unfinished), ReportToneAmber
	default:
		summary, tone = fmt.Sprintf("%d 项全部核对", total), ReportToneMuted
	}
	if superseded > 0 {
		summary += fmt.Sprintf(" · %d 项已被修订取代", superseded)
	}
	return summary, tone
}

// ValidationFold 验证折叠行:有验证记录报命令结局(自报明示
// 未经宿主核对,不冒充已验证);无记录时按改动/读取情况报
// 状态,展开看证据行。无工具无核对无改动的纯答复不展示。
func ValidationFold(r *ExecReport, m *Message) (string, int, []string, bool) {
	// 摘要以原始验证事实为准,不以同源去重后的展示行为准:
	// 去重删空展示行时仍报真实结局,不误报「无验证记录」。
	rawAll := rawValidationLines(r)
	lines := ReportValidationLines(r)
	// plan 自报证据行不进验证计数(批5):它混在验证段展示,
	// 但不是宿主验证事实,自报「（通过）」不能凑全部通过。
	var raw []string
	planEvidence := 0
	for _, line := range rawAll {
		if isPlanEvidenceLine(line) {
			planEvidence++
			continue
		}
		raw = append(raw, line)
	}
	if len(rawAll) > 0 && len(raw) == 0 {
		return "仅 plan 自报证据 · 未经宿主验证", ReportToneAmber, lines, true
	}
	if len(raw) > 0 {
		failed, selfReported, untrusted, passed := 0, 0, 0, 0
		var failedLines []string
		for _, line := range raw {
			if strings.Contains(line, "（失败）") {
				failed++
				failedLines = append(failedLines, line)
			}
			if strings.Contains(line, "（通过）") {
				passed++
			}
			if strings.Contains(line, "插件自报") {
				selfReported++
			}
			if isUntrustedValidationLine(line) {
				untrusted++
			}
		}
		switch {
		case failed > 0:
			summary := fmt.Sprintf("%d 项验证失败", failed)
			if labels := validationCommandLabels(failedLines, 2); len(labels) > 0 {
				summary += " · " + strings.Join(labels, " · ")
			}
			return summary, ReportToneError, lines, true
		case untrusted == len(raw):
			return "验证未确认 · 退出码被掩盖或归属不确定", ReportToneAmber, lines, true
		case selfReported == len(raw):
			return "插件自报 · 未经宿主核对", ReportToneAmber, lines, true
		default:
			// 摘要口径(深色设计稿):「N 项全部通过 · go test ./... ·
			// go vet ./...」,只报计数与干净命令标签;原始命令
			// ($env:PATH=... 前缀等)不截断进折叠行,完整命令在
			// 展开的证据行里看。
			summary := fmt.Sprintf("%d 项验证", len(raw))
			if passed == len(raw) {
				summary = fmt.Sprintf("%d 项全部通过", len(raw))
			}
			if labels := validationCommandLabels(raw, 3); len(labels) > 0 {
				summary += " · " + strings.Join(labels, " · ")
			}
			if untrusted > 0 {
				summary += fmt.Sprintf(" · %d 项未确认", untrusted)
			}
			if planEvidence > 0 {
				summary += fmt.Sprintf(" · %d 项 plan 自报", planEvidence)
			}
			return summary, ReportToneMuted, lines, true
		}
	}
	if len(r.Changes) > 0 {
		return "无验证记录 · 有写入未跑验证命令", ReportToneAmber,
			[]string{"有写入但无验证记录：未跑项目验证命令，改动未经测试确认"}, true
	}
	reads := ReportReadFiles(m)
	switch {
	case len(reads) > 0:
		lines := make([]string, 0, len(reads)+1)
		for _, f := range reads {
			lines = append(lines, "读取 "+f)
		}
		lines = append(lines, "无写入型任务，未跑验证命令")
		return fmt.Sprintf("读取 %d 文件 · 无写入型任务", len(reads)),
			ReportToneMuted, lines, true
	case len(m.Tools) > 0 || len(r.Checks) > 0:
		return "无写入型任务 · 未跑验证命令", ReportToneMuted,
			[]string{"本轮无写入型任务，未跑验证命令"}, true
	default:
		return "", ReportToneMuted, nil, false
	}
}

// rawValidationLines 原始验证事实行:只滤空行与占位,不做
// 同源去重。折叠摘要的失败/自报/未确认计数以它为准。
func rawValidationLines(r *ExecReport) []string {
	if r == nil {
		return nil
	}
	var out []string
	for _, line := range r.Validation {
		line = strings.TrimSpace(line)
		if line == "" || line == "无验证记录" || line == "无记录" {
			continue
		}
		out = append(out, line)
	}
	return out
}

// ReportValidationLines 验证证据展示行:与结论/契约核对证据
// 同源的行去重(旧汇报同内容三段反复,渲染只留一份),但验证
// 失败/未确认行永不去重删掉,且去重结果为空而原始有记录时
// 保留一行事实——展示去重不能把「有验证」变成「无验证」。
func ReportValidationLines(r *ExecReport) []string {
	raw := rawValidationLines(r)
	var out []string
	for _, line := range raw {
		fact := strings.Contains(line, "（失败）") ||
			isUntrustedValidationLine(line)
		if !fact && SameReportLine(line, r.Conclusion) {
			continue
		}
		dup := false
		if !fact {
			for _, ck := range r.Checks {
				if ck.Evidence != "" && SameReportLine(line, ck.Evidence) {
					dup = true
					break
				}
			}
		}
		if !dup {
			out = append(out, line)
		}
	}
	if len(out) == 0 && len(raw) > 0 {
		out = []string{bestValidationLine(raw)}
	}
	return out
}

// ValidationLineSummary 把一条验证证据行压成干净命令标签:
// "run_shell $env:PATH=...; go test ./...（通过）：ok" →
// "go test ./..."。env 赋值/cd 前缀/结果后缀都不进标签,
// 完整原始命令保留在展开证据行。
func ValidationLineSummary(line string) string {
	s := strings.TrimSpace(line)
	for _, mark := range []string{"（通过）", "（失败）", "（未确认"} {
		if i := strings.Index(s, mark); i > 0 {
			s = strings.TrimSpace(s[:i])
			break
		}
	}
	s = strings.TrimPrefix(s, "run_shell ")
	s = strings.TrimPrefix(s, "shell ")
	// 复合命令逐段看,取第一段真正的验证命令(env/cd/echo 段跳过)。
	for _, seg := range splitCommandSegments(s) {
		if label := validationSegmentLabel(seg); label != "" {
			return label
		}
	}
	return Clip(s, 30)
}

// validationCommandLabels 汇总多条验证行的命令标签:去重、限量,
// 超出部分以「等」收尾,不把折叠行挤成命令清单。
func validationCommandLabels(lines []string, max int) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range lines {
		label := ValidationLineSummary(line)
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		if len(out) == max {
			out = append(out, "等")
			break
		}
		out = append(out, label)
	}
	return out
}

// splitCommandSegments 按 &&/||/;/| 切复合命令(引号内分隔符
// 切错也无妨:含验证命令的那段仍能被挑出来)。
func splitCommandSegments(s string) []string {
	r := strings.NewReplacer("&&", "\n", "||", "\n", ";", "\n", "|", "\n")
	return strings.Split(r.Replace(s), "\n")
}

var validationAssignRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// validationSegmentLabel 把一段命令压成标签;env 赋值/cd/echo 等
// 前置段返回空,由调用方看下一段。
func validationSegmentLabel(seg string) string {
	s := strings.TrimSpace(strings.Trim(seg, " \t&"))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	for _, pre := range []string{"$env:", "env:", "export ", "set ", "cd ", "chdir ", "echo ", "pushd ", "popd"} {
		if strings.HasPrefix(lower, pre) {
			return ""
		}
	}
	fields := strings.Fields(s)
	// 剥行首 env 赋值(GOFLAGS=-count=1 go test ...)。
	for len(fields) > 1 && validationAssignRe.MatchString(fields[0]) {
		fields = fields[1:]
	}
	if len(fields) == 0 || validationAssignRe.MatchString(fields[0]) {
		return ""
	}
	// go 子命令只留程序+子命令+首个包模式,不带旗标串。
	if fields[0] == "go" && len(fields) > 1 {
		label := "go " + fields[1]
		for _, f := range fields[2:] {
			if strings.HasPrefix(f, "./") || f == "." {
				label += " " + f
				break
			}
		}
		return label
	}
	var kept []string
	for _, f := range fields {
		if f == "通过" || f == "失败" || f == "ok" {
			break
		}
		if strings.HasPrefix(f, "-") {
			continue
		}
		kept = append(kept, strings.Trim(f, `"'`))
		if len(kept) == 3 {
			break
		}
	}
	return Clip(strings.Join(kept, " "), 30)
}

// ReportReadFiles 取本轮读取的文件路径(去重),供验证折叠行
// 报「读取 N 文件」;只认 read 类工具的 path 参数。
func ReportReadFiles(m *Message) []string {
	if m == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range m.Tools {
		if c == nil || c.State == ToolFailed {
			continue
		}
		name := strings.ToLower(c.Name)
		if name != "read_file" && name != "read" && name != "view_file" {
			continue
		}
		path := ""
		var args map[string]any
		if json.Unmarshal([]byte(c.Args), &args) == nil {
			for _, k := range []string{"path", "file", "filePath"} {
				if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
					path = strings.TrimSpace(v)
					break
				}
			}
		}
		if path == "" {
			if p := strings.TrimSpace(c.Args); p != "" && !strings.Contains(p, " ") &&
				len([]rune(p)) <= 200 {
				path = p
			}
		}
		if path != "" && !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}

// ReportArtifacts 产物行:已在改动段列出的文件不重复展示。
func ReportArtifacts(r *ExecReport) []string {
	changed := map[string]bool{}
	for _, f := range r.Changes {
		changed[strings.TrimSpace(f)] = true
	}
	var out []string
	for _, it := range r.Artifacts {
		it = strings.TrimSpace(it)
		if it == "" || changed[it] {
			continue
		}
		out = append(out, it)
	}
	return out
}

// ReportRiskLines 风险行:空段不展示;与折叠行同源的状态
// (未核对计数、验证失败、无验证记录)已在折叠行明示,不再
// 重复一段;与结论/待办同源的行去重。
func ReportRiskLines(r *ExecReport, m *Message) []string {
	foldSummary, foldTone, _, foldShown := ValidationFold(r, m)
	var out []string
	for _, line := range r.Risks {
		line = strings.TrimSpace(line)
		if line == "" || line == "无" || line == "无记录" {
			continue
		}
		if strings.Contains(line, "契约无可追溯证据") ||
			(strings.Contains(line, "项契约") && strings.Contains(line, "未核对")) {
			continue
		}
		// 只在折叠行确实明示了同一事实时才抑制风险行:折叠行
		// 没报失败(或报的是无验证)时,验证失败风险必须保留,
		// 不能被「折叠行已展示」一刀切吞掉。
		if foldShown && strings.HasPrefix(line, "验证失败：") &&
			foldTone == ReportToneError {
			continue
		}
		if foldShown && strings.HasPrefix(line, "有写入但无验证记录") &&
			strings.Contains(foldSummary, "无验证记录") {
			continue
		}
		if SameReportLine(line, r.Conclusion) {
			continue
		}
		dup := false
		for _, td := range ReportTodos(r) {
			if SameReportLine(line, td) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, line)
		}
	}
	return out
}

var reportUsageNumRe = regexp.MustCompile(`(输入|输出|缓存读)\s*(\d+)`)

// ReportUsageLine 模型用量+成本合并一行 muted 小字:模型名 ·
// 输入/输出(k 记法) · 缓存命中 · 费用口径。Models 与 Cost
// 的输入/输出同源只留一份;未配单价明示不估费用。
func ReportUsageLine(r *ExecReport) string {
	if r == nil {
		return ""
	}
	cost := strings.TrimSpace(r.Cost)
	cache := ""
	if i := strings.Index(cost, "缓存命中"); i >= 0 {
		rest := cost[i:]
		if j := strings.Index(rest, "·"); j > 0 {
			rest = rest[:j]
		}
		cache = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "）"))
		if k := strings.Index(cache, "（"); k > 0 {
			cache = strings.TrimSpace(cache[:k])
		}
	}
	fee := ""
	switch {
	case strings.Contains(cost, "未配"):
		fee = "未配单价，不估费用"
	case strings.Contains(cost, "费用约"):
		rest := cost[strings.Index(cost, "费用约"):]
		if j := strings.Index(rest, "（"); j > 0 {
			rest = rest[:j]
		}
		fee = strings.TrimSpace(rest)
	}
	formatNums := func(s string) string {
		return reportUsageNumRe.ReplaceAllStringFunc(s, func(m string) string {
			parts := reportUsageNumRe.FindStringSubmatch(m)
			n, _ := strconv.Atoi(parts[2])
			return parts[1] + " " + FormatTokenCount(n)
		})
	}
	var parts []string
	if len(r.Models) == 1 {
		line := r.Models[0]
		name, rest, _ := strings.Cut(line, "：")
		rest = formatNums(strings.TrimSpace(rest))
		rest = strings.Replace(rest, " · 输出 ", " / 输出 ", 1)
		// 缓存读与成本段缓存命中同源:有命中率时去掉缓存读。
		if cache != "" {
			if i := strings.Index(rest, " · 缓存读 "); i > 0 {
				rest = rest[:i]
			}
		}
		parts = append(parts, strings.TrimSpace(name), rest)
	} else if len(r.Models) > 1 {
		for _, line := range r.Models {
			name, rest, _ := strings.Cut(line, "：")
			rest = formatNums(strings.TrimSpace(rest))
			rest = strings.Replace(rest, " · 输出 ", " / 输出 ", 1)
			if i := strings.Index(rest, " · 缓存读 "); i > 0 {
				rest = rest[:i]
			}
			parts = append(parts, strings.TrimSpace(name)+" "+rest)
		}
	} else if cost != "" {
		// 只有成本行:去掉 token 后缀与单价说明,数字 k 记法。
		line := cost
		if i := strings.Index(line, " · 缓存命中"); i > 0 {
			line = line[:i]
		}
		if i := strings.Index(line, " · 费用约"); i > 0 {
			line = line[:i]
		}
		if i := strings.Index(line, " · 未配"); i > 0 {
			line = line[:i]
		}
		line = strings.Replace(line, " token", "", 1)
		line = formatNums(line)
		line = strings.Replace(line, " · 输出 ", " / 输出 ", 1)
		parts = append(parts, line)
	}
	if cache != "" {
		parts = append(parts, cache)
	}
	if fee != "" {
		parts = append(parts, fee)
	}
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}

// FormatTokenCount token 数 k/M 记法:100500 → 100.5k。
func FormatTokenCount(n int) string {
	switch {
	case n >= 1000000:
		return trimDecimal(float64(n)/1000000) + "M"
	case n >= 1000:
		return trimDecimal(float64(n)/1000) + "k"
	default:
		return strconv.Itoa(n)
	}
}

func trimDecimal(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

// SameReportLine 渲染侧同源判定:归一化(只留字母/数字/CJK)
// 后包含即重复,短条目只认近等包含。与生成侧同口径。
func SameReportLine(a, b string) bool {
	na, nb := NormalizeReportLine(a), NormalizeReportLine(b)
	la, lb := len([]rune(na)), len([]rune(nb))
	if na == "" || nb == "" {
		return false
	}
	if la < 8 || lb < 8 {
		short, long := la, lb
		if short > long {
			short, long = long, short
		}
		return short >= 3 && long-short <= 4 &&
			(strings.Contains(na, nb) || strings.Contains(nb, na))
	}
	return strings.Contains(na, nb) || strings.Contains(nb, na)
}

func NormalizeReportLine(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ExtraReportSection 是插件汇报段的渲染形态:标题恒带来源
// 插件,空行/空段过滤。汇报卡与后台弹窗共用,同口径。
type ExtraReportSection struct {
	Title string
	Lines []string
}

func ExtraReportSections(r *ExecReport) []ExtraReportSection {
	if r == nil {
		return nil
	}
	var out []ExtraReportSection
	for _, sec := range r.Extra {
		var lines []string
		for _, line := range sec.Lines {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
		if len(lines) == 0 {
			continue
		}
		out = append(out, ExtraReportSection{
			Title: sec.Title + " · 插件 " + sec.PluginID, Lines: lines,
		})
	}
	return out
}

// BriefCheckLines 把契约核对渲染成逐项一行:状态+条目+证据,可追溯。
func BriefCheckLines(r *ExecReport) []string {
	if r == nil || len(r.Checks) == 0 {
		return nil
	}
	var out []string
	for _, ck := range r.Checks {
		state := "未核对"
		switch {
		case ck.State == "superseded":
			state = "已取代"
		case ck.Done || ck.State == "done":
			state = "完成"
		case ck.State == "unfinished":
			state = "未完成"
		}
		line := state + " " + ck.ID + " " + ck.Text
		if ck.Amendment != "" {
			line += "｜" + ck.Amendment
		}
		// 验收/证据对照:步级 acceptance 与条目文案不同才单列验收,
		// 相同(带 briefRefs 省略 acceptance 的常态)不重复占行。
		if ck.Acceptance != "" && ck.Acceptance != ck.Text {
			line += "｜验收：" + ck.Acceptance
		}
		if ck.Evidence != "" {
			line += "｜证据：" + ck.Evidence
		}
		out = append(out, line)
	}
	return out
}

// ChangeLines 改动段:diff stat 在前、改动文件逐行;无改动返回空,
// 界面不展示改动段,不伪造。
func ChangeLines(r *ExecReport) []string {
	if r == nil || len(r.Changes) == 0 {
		return nil
	}
	out := make([]string, 0, len(r.Changes)+1)
	if r.DiffStat != "" {
		out = append(out, r.DiffStat)
	}
	return append(out, r.Changes...)
}
