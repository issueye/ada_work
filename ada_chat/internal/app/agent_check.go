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

// validationOutcomes 按模块+类别+作用域收敛一轮验证结局:
// 失败只被同模块同类别、作用域罩住失败范围的宿主可信通过
// 清除(go vet 失败不被 go test 通过掩盖、ada_go 失败不被
// ada_chat 通过掩盖、go test ./internal/app 的窄通过不清
// go test ./... 的宽失败、/tmp/ada_chat 的通过不清本仓
// ada_chat 失败);掩盖退出码的完成(|| true 等)、归属不
// 确定或作用域识别不出的通过记 Untrusted,不记通过、不清
// 失败;插件自报通过只记 SelfReportedPassed,不清失败、不算
// 已验证,自报失败保守记失败(同模块宿主可信通过可清自报
// 失败,宿主观察优先于插件声称)。机器人汇报与 AGENT 轻
// 核对共用这一份。
type validationOutcomes struct {
	Passed             []string
	Failed             []string
	Untrusted          []string
	SelfReportedPassed string
}

func turnValidationOutcomes(m *Message) validationOutcomes {
	return turnValidationOutcomesIn(m, "")
}

// turnValidationOutcomesIn 同 turnValidationOutcomes,workspace
// 是工作区锚点:锚点内绝对路径与相对写法同模块互清,锚点
// 外绝对路径(/tmp/ada_chat、另一 checkout)永不清本仓失败。
func turnValidationOutcomesIn(m *Message, workspace string) validationOutcomes {
	type outcome struct {
		entry validationEntry
		label string
	}
	var passed, failed []outcome
	var untrusted []string
	var selfReported string
	addOutcome := func(list []outcome, e validationEntry, label string) []outcome {
		for i, o := range list {
			if o.entry.Class == e.Class && o.entry.Module == e.Module &&
				encodeScopes(o.entry) == encodeScopes(e) {
				list[i].label = label
				return list
			}
		}
		return append(list, outcome{e, label})
	}
	if m != nil {
		for _, c := range m.Tools {
			if c == nil || c.State == ToolRunning {
				continue
			}
			vc, ok := classifyValidationIn(c, workspace)
			if !ok {
				continue
			}
			label := validationLabel(c)
			if vc.Declared {
				label += selfReportedValidationLabel(c)
				e := vc.Entries[0]
				if c.State == ToolFailed {
					// 自报失败保守记失败;同模块宿主通过随之
					// 不再作数(宿主通过清自报失败见下)。
					var kept []outcome
					for _, o := range passed {
						if !modulesEquivalent(o.entry.Module, e.Module) {
							kept = append(kept, o)
						}
					}
					passed = kept
					failed = addOutcome(failed, e, label)
				} else {
					selfReported = label
				}
				continue
			}
			switch {
			case c.State == ToolFailed:
				// 复合命令失败拆不开是哪段:涉及条目保守全记
				// 失败,逐条重跑通过才逐条清,不猜哪段挂的。
				// 作用域未知的失败按模块全量记(宽失败),窄
				// 通过罩不住不清;归属未知的失败任何通过都不
				// 清(不知道挂在哪个模块),本轮内明示保留。
				for _, e := range vc.Entries {
					if e.ScopeUnknown && e.KnownDir {
						e.Scopes = []validationScope{{Prefix: e.Module, Recursive: true}}
						e.ScopeUnknown = false
					}
					var kept []outcome
					for _, o := range passed {
						if !(o.entry.Class == e.Class &&
							modulesEquivalent(o.entry.Module, e.Module)) {
							kept = append(kept, o)
						}
					}
					passed = kept
					failed = addOutcome(failed, e, label)
				}
			case vc.TrustedPass:
				for _, e := range vc.Entries {
					if !e.KnownDir || e.ScopeUnknown {
						// 归属/作用域不确定的通过不记通过、不清
						// 失败,单列明示,无验证提醒不被抑制。
						untrusted = append(untrusted, label)
						continue
					}
					var kept []outcome
					for _, o := range failed {
						cleared := modulesEquivalent(o.entry.Module, e.Module) &&
							((o.entry.Class == e.Class &&
								scopeSuperset(e.Scopes, o.entry.Scopes)) ||
								strings.HasPrefix(o.entry.Class, "declared:"))
						if !cleared {
							kept = append(kept, o)
						}
					}
					failed = kept
					passed = addOutcome(passed, e, label)
				}
			default:
				// 完成但退出码被掩盖:不记通过、不清失败,单列
				// 明示,无验证提醒据此不被抑制。
				untrusted = append(untrusted, label)
			}
		}
	}
	collect := func(list []outcome) []string {
		sort.Slice(list, func(i, j int) bool {
			if list[i].entry.Module != list[j].entry.Module {
				return list[i].entry.Module < list[j].entry.Module
			}
			if list[i].entry.Class != list[j].entry.Class {
				return list[i].entry.Class < list[j].entry.Class
			}
			return encodeScopes(list[i].entry) < encodeScopes(list[j].entry)
		})
		var out []string
		seen := map[string]bool{}
		for _, o := range list {
			if !seen[o.label] {
				seen[o.label] = true
				out = append(out, o.label)
			}
		}
		return out
	}
	// Untrusted 去重保序:同一命令多条目不确定只明示一次。
	var untrustedOut []string
	seenUntrusted := map[string]bool{}
	for _, label := range untrusted {
		if !seenUntrusted[label] {
			seenUntrusted[label] = true
			untrustedOut = append(untrustedOut, label)
		}
	}
	return validationOutcomes{
		Passed: collect(passed), Failed: collect(failed),
		Untrusted: untrustedOut, SelfReportedPassed: selfReported,
	}
}

// uncoveredWriteFiles 返回本轮没有被「写入之后、作用域罩住
// 改动文件」宿主验证覆盖的改动文件:写入前跑的验证、目标包
// 不含改动文件的验证(根目录 go test ./ada_go/... 不覆盖
// ada_chat 改动)、掩盖退出码的完成、归属/作用域不确定的
// 通过、插件自报都不算覆盖;作用域罩住的验证失败算已尝试
// (失败另行明示,不再叠加无验证提醒)。无验证提醒与契约
// 验证条目据此判定,不被无关通过抑制。
func uncoveredWriteFiles(m *Message) []string {
	return uncoveredWriteFilesIn(m, "")
}

// uncoveredWriteFilesIn 同 uncoveredWriteFiles,workspace 是
// 工作区锚点:绝对文件/模块路径靠锚点归一后与相对作用域
// 比较,锚点外路径不被本仓作用域覆盖。
func uncoveredWriteFilesIn(m *Message, workspace string) []string {
	if m == nil {
		return nil
	}
	type attempt struct {
		idx   int
		entry validationEntry
	}
	var attempts []attempt
	for i, c := range m.Tools {
		if c == nil || c.State == ToolRunning {
			continue
		}
		vc, ok := classifyValidationIn(c, workspace)
		if !ok || vc.Declared {
			continue
		}
		// 可信通过与失败都是真实尝试;掩盖退出码的完成不是。
		// 归属/作用域不确定的条目作用域为空,天然罩不住任何
		// 文件,不必特判。
		if c.State == ToolFailed || vc.TrustedPass {
			for _, e := range vc.Entries {
				attempts = append(attempts, attempt{i, e})
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for i, c := range m.Tools {
		if c == nil || (c.State != ToolDone && c.State != ToolFailed) {
			continue
		}
		var files []string
		if c.State == ToolDone && isWriteTool(c) {
			files = toolChangedFiles(c)
		}
		if sw := shellWritesOf(c); len(sw.Files) > 0 || sw.Unknown {
			files = append(files, sw.Files...)
			if sw.Unknown {
				// 目标识别不全的 shell 写入:写入后验证的
				// 作用域罩住写入目录才算覆盖(根目录 go test
				// ./ada_go/... 罩不住 ada_chat 里的 shell
				// 写入),不被异模块通过掩盖。
				writeModule := validationModuleIn(c, workspace)
				covered := false
				for _, a := range attempts {
					if a.idx > i && a.entry.KnownDir && !a.entry.ScopeUnknown &&
						writeModule != validationUnknownModule &&
						scopeCoversModule(a.entry.Scopes, writeModule) {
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
			anchored := anchorFilePath(f, workspace)
			covered := false
			for _, a := range attempts {
				if a.idx > i && a.entry.KnownDir && !a.entry.ScopeUnknown &&
					scopesCoverFile(a.entry.Scopes, anchored) {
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

// scopeCoversModule 判定作用域是否罩住一个模块目录(shell
// 未知写入的覆盖判定):递归作用域罩住其下模块,非递归
// 作用域只罩住同目录模块。
func scopeCoversModule(scopes []validationScope, module string) bool {
	for _, s := range scopes {
		if scopeContains(s, validationScope{Prefix: module, Recursive: true}) {
			return true
		}
	}
	return false
}

// validationWorkspace 取会话对应的工作区锚点:机器人有效
// 工作区优先,退回 App 最近工作区;都没有返回空(绝对/相对
// 不等价,漏记方向)。
func (a *App) validationWorkspace(s *Session) string {
	if a == nil {
		return ""
	}
	if s != nil {
		if b := a.BotByID(s.BotID); b != nil {
			if ws := a.EffectiveWorkspace(b); ws != "" {
				return ws
			}
		}
	}
	return a.Workspace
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

	outcomes := turnValidationOutcomesIn(m, a.validationWorkspace(s))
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
	if uncovered := uncoveredWriteFilesIn(m, a.validationWorkspace(s)); len(uncovered) > 0 {
		summary = append(summary, "有写入无验证")
		line := fmt.Sprintf("改动 %d 个文件（%s）无验证记录：写入后未跑对应模块验证命令，改动未经测试确认",
			len(uncovered), Clip(strings.Join(uncovered, "、"), 120))
		switch {
		case outcomes.SelfReportedPassed != "" && len(outcomes.Passed) == 0:
			line = fmt.Sprintf("改动 %d 个文件（%s）无宿主验证记录：仅有插件自报验证，未经宿主核对，改动未经测试确认",
				len(uncovered), Clip(strings.Join(uncovered, "、"), 120))
		case len(outcomes.Untrusted) > 0:
			line = fmt.Sprintf("改动 %d 个文件（%s）无验证记录：验证未确认（退出码被掩盖或归属/作用域不确定），完成不证明通过，改动未经测试确认",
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
