package app

// AGENT 轻核对（批 D）：AGENT 轮次不生成机器人汇报、不动模式
// 定性；只在本轮出现异常时给一条折叠核对行，正常轮次静默。
// 异常四类：有写入无验证 / 验证失败 / plan 未完 / 子任务失败。
// 判定口径与机器人汇报同源（写入认 tag+内置兜底、验证结局
// 按模块、插件自报 validation 不算宿主验证、plan 只认本轮
// 更新过的步），只明示不拒绝工具、不停轮、不弹窗。

import (
	"fmt"
	"sort"
	"strings"
)

// AgentCheck 是一条 AGENT 轻核对行：Summary 一行摘要，Lines
// 展开证据，Failed 表示含验证/子任务失败（红点），否则琥珀。
type AgentCheck struct {
	Summary string
	Lines   []string
	Failed  bool
}

// validationOutcomes 按模块+类别收敛一轮验证结局:失败只被
// 同模块同类别的宿主可信通过清除(go vet 失败不被 go test
// 通过掩盖、ada_go 失败不被 ada_chat 通过掩盖);掩盖退出码
// 的完成(|| true 等)记 Untrusted,不记通过、不清失败;插件
// 自报通过只记 SelfReportedPassed,不清失败、不算已验证,自报
// 失败保守记失败(同模块宿主可信通过可清自报失败,宿主观察
// 优先于插件声称)。机器人汇报与 AGENT 轻核对共用这一份。
type validationOutcomes struct {
	Passed             []string
	Failed             []string
	Untrusted          []string
	SelfReportedPassed string
}

func turnValidationOutcomes(m *Message) validationOutcomes {
	type key struct{ module, class string }
	passed := map[key]string{}
	failed := map[key]string{}
	var untrusted []string
	var selfReported string
	// 模块键等价清理:同一模块绝对/相对两种写法(/repo/ada_chat
	// 与 ada_chat)是同一结局,重跑通过要清掉旧写法的失败,
	// 不因键不规范化永久留假失败。
	clearEquivalent := func(m map[key]string, module, class string) {
		for k := range m {
			if k.class == class && modulesEquivalent(k.module, module) {
				delete(m, k)
			}
		}
	}
	if m != nil {
		for _, c := range m.Tools {
			if c == nil || c.State == ToolRunning {
				continue
			}
			vc, ok := classifyValidation(c)
			if !ok {
				continue
			}
			label := validationLabel(c)
			if vc.Declared {
				label += selfReportedValidationLabel(c)
				k := key{vc.Module, vc.Classes[0]}
				if c.State == ToolFailed {
					clearEquivalent(passed, vc.Module, vc.Classes[0])
					failed[k] = label
				} else {
					selfReported = label
				}
				continue
			}
			switch {
			case c.State == ToolFailed:
				// 复合命令失败拆不开是哪段:涉及类别保守全记
				// 失败,逐类重跑通过才逐类清,不猜哪段挂的。
				for _, class := range vc.Classes {
					clearEquivalent(passed, vc.Module, class)
					failed[key{vc.Module, class}] = label
				}
			case vc.TrustedPass:
				for _, class := range vc.Classes {
					clearEquivalent(failed, vc.Module, class)
					passed[key{vc.Module, class}] = label
				}
				// 同模块宿主可信通过清自报失败(见类型注释)。
				for k := range failed {
					if modulesEquivalent(k.module, vc.Module) &&
						strings.HasPrefix(k.class, "declared:") {
						delete(failed, k)
					}
				}
			default:
				// 完成但退出码被掩盖:不记通过、不清失败,单列
				// 明示,无验证提醒据此不被抑制。
				untrusted = append(untrusted, label)
			}
		}
	}
	collect := func(src map[key]string) []string {
		keys := make([]key, 0, len(src))
		for k := range src {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].module != keys[j].module {
				return keys[i].module < keys[j].module
			}
			return keys[i].class < keys[j].class
		})
		var out []string
		seen := map[string]bool{}
		for _, k := range keys {
			if !seen[src[k]] {
				seen[src[k]] = true
				out = append(out, src[k])
			}
		}
		return out
	}
	return validationOutcomes{
		Passed: collect(passed), Failed: collect(failed),
		Untrusted: untrusted, SelfReportedPassed: selfReported,
	}
}

// uncoveredWriteFiles 返回本轮没有被「写入之后、同模块」宿主
// 验证覆盖的改动文件:写入前跑的验证、异模块通过、掩盖退出
// 码的完成、插件自报都不算覆盖;同模块验证失败算已尝试(失败
// 另行明示,不再叠加无验证提醒)。无验证提醒与契约验证条目
// 据此判定,不被无关通过抑制。
func uncoveredWriteFiles(m *Message) []string {
	if m == nil {
		return nil
	}
	type attempt struct {
		idx    int
		module string
	}
	var attempts []attempt
	for i, c := range m.Tools {
		if c == nil || c.State == ToolRunning {
			continue
		}
		vc, ok := classifyValidation(c)
		if !ok || vc.Declared {
			continue
		}
		// 可信通过与失败都是真实尝试;掩盖退出码的完成不是。
		if c.State == ToolFailed || vc.TrustedPass {
			attempts = append(attempts, attempt{i, vc.Module})
		}
	}
	seen := map[string]bool{}
	var out []string
	for i, c := range m.Tools {
		if c == nil || c.State != ToolDone {
			continue
		}
		var files []string
		if isWriteTool(c) {
			files = toolChangedFiles(c)
		}
		if sw := shellWritesOf(c); len(sw.Files) > 0 || sw.Unknown {
			files = append(files, sw.Files...)
			if sw.Unknown {
				// 目标识别不全的 shell 写入:同模块(或根模块)
				// 验证尝试才算覆盖,不被异模块通过掩盖。
				covered := false
				for _, a := range attempts {
					if a.idx > i && (a.module == "." ||
						modulesEquivalent(a.module, validationModule(c))) {
						covered = true
						break
					}
				}
				const label = "shell 写入（未逐文件统计）"
				if !covered && !seen[label] {
					seen[label] = true
					out = append(out, label)
				}
			}
		}
		for _, f := range files {
			covered := false
			for _, a := range attempts {
				if a.idx > i && validationCoversFile(a.module, f) {
					covered = true
					break
				}
			}
			if !covered && !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out
}

// validationCoversFile 判定某模块的验证是否覆盖某改动文件:
// 根模块验证(./... 等)按覆盖全仓记;命名模块只覆盖路径中
// 含该模块目录段的文件(ada_go 的验证不覆盖 ada_chat 的
// 改动,反之亦然)。模块是绝对路径而文件是相对路径时认末段
// 目录名对文件首段;其余对不上不猜覆盖。
func validationCoversFile(module, file string) bool {
	module = normalizeValidationModule(module)
	if module == "." {
		return true
	}
	file = strings.ReplaceAll(strings.TrimSpace(file), "\\", "/")
	fileParts := strings.Split(strings.Trim(file, "/"), "/")
	modParts := strings.Split(strings.Trim(module, "/"), "/")
	// 模块段作为连续路径段出现在文件路径里即覆盖。
	for i := 0; i+len(modParts) <= len(fileParts); i++ {
		match := true
		for j, p := range modParts {
			if fileParts[i+j] != p {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	// 绝对模块路径 vs 相对文件路径:末段对首段。
	if strings.HasPrefix(module, "/") && len(fileParts) > 0 &&
		fileParts[0] == modParts[len(modParts)-1] {
		return true
	}
	return false
}

// AgentTurnCheck 判定一轮 AGENT 轮次要不要出轻核对行：模式
// 认发送时快照（旧消息无快照认会话定性），机器人轮次走汇报
// 不在此重复；生成中/摘要轮不出；无异常返回 nil（静默）。
func (a *App) AgentTurnCheck(s *Session, m *Message) *AgentCheck {
	if m == nil || m.Streaming || m.Compact != nil {
		return nil
	}
	mode := NormalizeExecMode(m.ExecMode)
	if mode == "" && a != nil {
		mode = a.EffectiveExecMode(s)
	}
	if mode != ExecModeAgent {
		return nil
	}
	var summary []string
	var lines []string
	failed := false

	outcomes := turnValidationOutcomes(m)
	if len(outcomes.Failed) > 0 {
		failed = true
		summary = append(summary, fmt.Sprintf("验证失败 %d 项", len(outcomes.Failed)))
		for _, label := range outcomes.Failed {
			lines = append(lines, "验证失败："+label)
		}
	}
	// 无验证提醒按未覆盖改动判定:写入前/异模块/掩盖退出码的
	// 通过不抑制;与另一模块的验证失败可并存(失败模块的改动
	// 已算尝试,不重复报无验证)。
	if uncovered := uncoveredWriteFiles(m); len(uncovered) > 0 {
		summary = append(summary, "有写入无验证")
		line := fmt.Sprintf("改动 %d 个文件（%s）无验证记录：写入后未跑对应模块验证命令，改动未经测试确认",
			len(uncovered), Clip(strings.Join(uncovered, "、"), 120))
		switch {
		case outcomes.SelfReportedPassed != "" && len(outcomes.Passed) == 0:
			line = fmt.Sprintf("改动 %d 个文件（%s）无宿主验证记录：仅有插件自报验证，未经宿主核对，改动未经测试确认",
				len(uncovered), Clip(strings.Join(uncovered, "、"), 120))
		case len(outcomes.Untrusted) > 0:
			line = fmt.Sprintf("改动 %d 个文件（%s）无验证记录：验证命令退出码被掩盖（|| true 等），完成不证明通过，改动未经测试确认",
				len(uncovered), Clip(strings.Join(uncovered, "、"), 120))
		}
		lines = append(lines, line)
	}
	// plan 未完：只认本轮更新过的步，旧步不重复报。
	var planLeft []string
	for _, step := range turnTodoStepsFor(s, m) {
		if step.Status != "completed" {
			label := step.Content
			if step.Status == "blocked" {
				label += "（阻塞）"
			}
			planLeft = append(planLeft, label)
		}
	}
	if len(planLeft) > 0 {
		summary = append(summary, fmt.Sprintf("plan 未完 %d 步", len(planLeft)))
		for _, label := range planLeft {
			lines = append(lines, "plan 未完："+label)
		}
	}
	// 子任务失败：逐个点名，可续派的走统一继续行。
	var subFailed []string
	for _, c := range m.Tools {
		if c != nil && strings.ToLower(c.Name) == "subagent" && c.State == ToolFailed {
			subFailed = append(subFailed, subagentLabel(c))
		}
	}
	if len(subFailed) > 0 {
		failed = true
		summary = append(summary, fmt.Sprintf("子任务失败 %d 个", len(subFailed)))
		for _, label := range subFailed {
			lines = append(lines, "子任务失败："+label)
		}
	}
	if len(summary) == 0 {
		return nil
	}
	return &AgentCheck{
		Summary: strings.Join(summary, " · "),
		Lines:   lines,
		Failed:  failed,
	}
}
