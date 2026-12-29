package ui

// 子代理过程折算(任务三段式批3:原子会话抽屉整删,
// 过程/用量折算件保留供任务弹窗复用):transcript→
// 全量过程事件(注入/正文/思考/工具)、状态/用时/工具/
// 产出格、用量格与费用口径。数据只认 SubagentView 投影
// 与 transcript,不编造无记录项。

import (
	"fmt"
	"strconv"
	"strings"

	"ada_chat/internal/app"
)

// subagentMetaCells 折算四格(与轮次详情同口径):状态带点
// (完成绿/运行靛蓝/失败红/排队超时中断琥珀)、用时(无
// 思考用时数据不报占比)、工具数(投影优先,transcript
// 兜底,失败数附报)、产出文件数(transcript 写入工具
// 去重计数,shell 写入不在内)。
func subagentMetaCells(v SubagentView,
	entries []subagentTranscript) []bgStatCell {
	elapsed := "—"
	if v.Elapsed > 0 {
		elapsed = formatElapsed(v.Elapsed)
	}
	tools, failed := 0, 0
	for _, e := range entries {
		if e.Kind == "tool" {
			tools++
			if subagentToolFailed(e.Status) {
				failed++
			}
		}
	}
	if v.ToolCalls > tools {
		tools = v.ToolCalls
	}
	toolsLabel := strconv.Itoa(tools)
	if failed > 0 {
		toolsLabel += fmt.Sprintf(" · 失败 %d", failed)
	}
	return []bgStatCell{
		{Label: "状态", Value: v.StatusLabel(), HasDot: true,
			Dot: subagentRowTone(v)},
		{Label: "用时", Value: elapsed},
		{Label: "工具", Value: toolsLabel},
		{Label: "产出", Value: fmt.Sprintf("%d 个文件",
			subagentOutputCount(entries))},
	}
}

// subagentUsageCells 折算用量 2×2(模型/输入/输出/缓存
// 命中,口径同 usageCellsOf):无记录明示未记录/—,不编造 0。
func subagentUsageCells(v SubagentView) []bgStatCell {
	model := v.Model
	if model == "" {
		model = "未记录"
	}
	in, out := "—", "—"
	if v.Usage.InputTokens > 0 || v.Usage.OutputTokens > 0 {
		in = app.FormatTokenCount(v.Usage.InputTokens)
		out = app.FormatTokenCount(v.Usage.OutputTokens)
	}
	cache := "未记录"
	if v.Usage.InputTokens > 0 {
		cache = fmt.Sprintf("%d%%",
			v.Usage.CacheRead*100/v.Usage.InputTokens)
	}
	return []bgStatCell{
		{Label: "模型", Value: model},
		{Label: "输入", Value: in},
		{Label: "输出", Value: out},
		{Label: "缓存命中", Value: cache},
	}
}

// subagentUsageFeeNote 是用量下的费用口径一行:配了模型
// 单价显示费用估算,未配明示不估;暂无用量不估。
func subagentUsageFeeNote(v SubagentView,
	estimate func(model string, in, out, cache int) (float64, bool)) string {
	if v.Usage.InputTokens == 0 && v.Usage.OutputTokens == 0 {
		return "暂无用量记录，不估费用"
	}
	if estimate != nil {
		if usd, ok := estimate(v.Model, v.Usage.InputTokens,
			v.Usage.OutputTokens, v.Usage.CacheRead); ok {
			return fmt.Sprintf("费用约 $%.4f（按配置单价估算）", usd)
		}
	}
	return "未配模型单价，不估费用"
}

func subagentToolFailed(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "error", "failed", "denied", "timeout":
		return true
	}
	return false
}

// subagentOutputCount 数产出文件:transcript 里成功的写入
// 类工具(write/create/edit 的 path、apply_patch 的
// Add/Update File)按路径去重;shell 写入无法逐文件统计,
// 不在内(与轮次详情改动段同边界)。
func subagentOutputCount(entries []subagentTranscript) int {
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Kind != "tool" || subagentToolFailed(e.Status) ||
			strings.EqualFold(e.Status, "running") {
			continue
		}
		args := parseToolArgs(e.Args)
		switch strings.ToLower(e.Name) {
		case "write_file", "create_file", "edit_file":
			if path, ok := firstStringArg(args, "path", "file"); ok &&
				strings.TrimSpace(path) != "" {
				seen[strings.TrimSpace(path)] = true
			}
		case "apply_patch":
			patch, _ := firstStringArg(args, "patch", "input", "content")
			for _, line := range strings.Split(patch, "\n") {
				line = strings.TrimSpace(line)
				for _, prefix := range []string{
					"*** Add File: ", "*** Update File: "} {
					if strings.HasPrefix(line, prefix) {
						seen[strings.TrimSpace(
							strings.TrimPrefix(line, prefix))] = true
					}
				}
			}
		}
	}
	return len(seen)
}

// subagentProcessEvents 把 transcript 折成全量过程事件
// (与轮次详情同一行式):user/info→注入(压一行,全文进
// Detail 可展开)、assistant→正文 Markdown 全文、
// thinking/reasoning→思考(折叠摘要+字数)、tool→工具
// (名+主参数+状态,参数与结果进 Detail 可展开)。
// Idx 是 transcript 下标,流式追加不漂移。
func subagentProcessEvents(entries []subagentTranscript,
	open func(idx int) bool) []bgProcessEvent {
	var events []bgProcessEvent
	for i, e := range entries {
		text := strings.TrimSpace(e.Text)
		isOpen := open != nil && open(i)
		switch strings.ToLower(e.Kind) {
		case "user", "info":
			if text == "" {
				continue
			}
			ev := bgProcessEvent{
				Idx: i, Kind: procKindInject, Open: isOpen,
				Text: app.Clip(firstLineOf(text), 72),
			}
			if text != ev.Text {
				ev.Detail = text
			}
			events = append(events, ev)
		case "assistant":
			if text == "" {
				continue
			}
			events = append(events, bgProcessEvent{
				Idx: i, Kind: procKindText, Text: text,
			})
		case "thinking", "reasoning":
			if text == "" {
				continue
			}
			events = append(events, bgProcessEvent{
				Idx: i, Kind: procKindThink, Text: text,
				Summary: app.Clip(text, 72),
				Runes:   len([]rune(text)), Open: isOpen,
			})
		case "tool":
			state := app.ToolDone
			switch {
			case strings.EqualFold(e.Status, "running"):
				state = app.ToolRunning
			case subagentToolFailed(e.Status):
				state = app.ToolFailed
			}
			ev := bgProcessEvent{
				Idx: i, Kind: procKindTool, Name: e.Name,
				Param: toolParamLine(&app.ToolCall{
					Name: e.Name, Args: e.Args}),
				State: int(state), Open: isOpen,
			}
			var detail []string
			if args := strings.TrimSpace(e.Args); args != "" {
				detail = append(detail, args)
			}
			if text != "" {
				detail = append(detail, text)
			} else if state == app.ToolDone {
				detail = append(detail, "(无输出)")
			}
			ev.Detail = strings.Join(detail, "\n")
			events = append(events, ev)
		}
	}
	return events
}

func firstLineOf(text string) string {
	if idx := strings.Index(text, "\n"); idx >= 0 {
		return strings.TrimSpace(text[:idx])
	}
	return text
}
