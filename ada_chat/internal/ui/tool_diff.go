package ui

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"ada_chat/internal/app"
)

// 工具卡片展示层的清洗与 diff 计算。
//
// 工具调用的 Args/Result 直接来自模型/工具输出：Windows 里常见的 UTF-8 BOM、
// CRLF 与 LCS 同内容混在一起会让 JSON 参数变成不可读的转义串，也会把只差换行
// 的编辑显示成整篇重写。这里只在**展示层**统一为 LF 并去掉开头 BOM，不回写
// 调用参数、结果或会话记录（工具仍按原始字节执行/留档）。

const (
	toolDiffContext  = 2
	toolDiffMaxLines = 160
	toolDiffDPBudget = 200000
)

// toolDiffLine 是展示用的一行 diff；Kind: ' ' 上下文、'+' 新增、'-' 删除、
// '~' 省略说明、'@' 文件头或 hunk 说明。
type toolDiffLine struct {
	Kind  byte
	Text  string
	OldNo int
	NewNo int
}

// toolChangeInfo 是 write_file / edit_file 的展示摘要。
type toolChangeInfo struct {
	Path            string
	Write           bool
	All             bool
	Added           int
	Removed         int
	Lines           []toolDiffLine
	HasBOM          bool
	OnlyNewlineDiff bool
	Truncated       bool
	Omitted         int
	LineCount       int
}

// normalizeToolText 把展示文本抹平为 LF，并剥离开头的 UTF-8 BOM。
// 返回是否检测到 BOM；只在展示层处理，不改原值。
func normalizeToolText(s string) (string, bool) {
	hadBOM := false
	if strings.HasPrefix(s, "\ufeff") {
		hadBOM = true
		s = strings.TrimPrefix(s, "\ufeff")
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s, hadBOM
}

// parseToolArgs 解析工具参数 JSON；先去掉 BOM 再解析，避免一份带 BOM 的参数
// 让整张卡片丢掉标题里的路径/命令。
func parseToolArgs(raw string) map[string]any {
	s, _ := normalizeToolText(raw)
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(s), &args); err != nil {
		return nil
	}
	return args
}

// prettyToolArgs 把合法 JSON 参数展开成缩进结构；不合法则只做换行/ BOM 清洗。
func prettyToolArgs(raw string) string {
	s, _ := normalizeToolText(raw)
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(s), "", "  "); err != nil {
		return s
	}
	return out.String()
}

func firstStringArg(args map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := args[k].(string); ok {
			return v, true
		}
	}
	return "", false
}

func toolTextLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	// 文件通常以换行结尾；这个结尾换行不构成一个额外空行。
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

// toolChangeFor 把 write_file / edit_file 转成可读的变更摘要。
// 不是这两个工具、参数无法解析或缺关键字段时返回 false，调用方仍走原参数卡。
func toolChangeFor(call *app.ToolCall) (toolChangeInfo, bool) {
	if call == nil {
		return toolChangeInfo{}, false
	}
	args := parseToolArgs(call.Args)
	if args == nil {
		return toolChangeInfo{}, false
	}
	path, _ := firstStringArg(args, "path", "file")
	switch call.Name {
	case "write_file", "create_file":
		content, ok := firstStringArg(args, "content", "text", "contents")
		if !ok {
			return toolChangeInfo{}, false
		}
		text, hadBOM := normalizeToolText(content)
		lines := toolTextLines(text)
		info := toolChangeInfo{Path: path, Write: true, Added: len(lines), HasBOM: hadBOM, LineCount: len(lines)}
		for i, line := range lines {
			info.Lines = append(info.Lines, toolDiffLine{Kind: '+', Text: line, NewNo: i + 1})
		}
		if len(info.Lines) > toolDiffMaxLines {
			info.Omitted = len(info.Lines) - toolDiffMaxLines
			info.Truncated = true
			info.Lines = append(append([]toolDiffLine(nil), info.Lines[:toolDiffMaxLines]...),
				toolDiffLine{Kind: '~', Text: "… 还有 " + strconv.Itoa(info.Omitted) + " 行未显示"})
		}
		return info, true

	case "edit_file":
		oldRaw, oldOK := firstStringArg(args, "old", "oldString", "old_str")
		newRaw, newOK := firstStringArg(args, "new", "newString", "new_str")
		if !oldOK || !newOK {
			return toolChangeInfo{}, false
		}
		oldText, oldBOM := normalizeToolText(oldRaw)
		newText, newBOM := normalizeToolText(newRaw)
		info := toolChangeInfo{Path: path, HasBOM: oldBOM || newBOM}
		if all, ok := args["all"].(bool); ok && all {
			info.All = true
		}
		oldLines, newLines := toolTextLines(oldText), toolTextLines(newText)
		info.OnlyNewlineDiff = oldText == newText && oldRaw != newRaw
		if oldText == newText {
			return info, true
		}
		ops := toolLineDiff(oldLines, newLines)
		for _, op := range ops {
			if op.Kind == '+' {
				info.Added++
			} else if op.Kind == '-' {
				info.Removed++
			}
		}
		info.Omitted, info.Truncated = 0, false
		if len(ops) > 0 {
			var omitted int
			ops, omitted = collapseDiffHunks(ops, toolDiffContext)
			info.Omitted += omitted
			if len(ops) > toolDiffMaxLines {
				info.Omitted += len(ops) - toolDiffMaxLines
				info.Truncated = true
				ops = append(append([]toolDiffLine(nil), ops[:toolDiffMaxLines]...),
					toolDiffLine{Kind: '~', Text: "… 还有 " + strconv.Itoa(info.Omitted) + " 行未显示"})
			}
		}
		info.Lines = ops
		return info, true
	}
	return toolChangeInfo{}, false
}

// toolLineDiff 对两段文本做按行 LCS（公共前后缀先裁掉，剩余 DP 有预算上限，
// 超限退回「全删再全加」），返回上下文行也带旧/新行号。只用于展示。
func toolLineDiff(oldLines, newLines []string) []toolDiffLine {
	pre := 0
	for pre < len(oldLines) && pre < len(newLines) && oldLines[pre] == newLines[pre] {
		pre++
	}
	suf := 0
	for suf < len(oldLines)-pre && suf < len(newLines)-pre &&
		oldLines[len(oldLines)-1-suf] == newLines[len(newLines)-1-suf] {
		suf++
	}
	midOld := oldLines[pre : len(oldLines)-suf]
	midNew := newLines[pre : len(newLines)-suf]

	ops := make([]toolDiffLine, 0, len(oldLines)+len(newLines))
	oldNo, newNo := 0, 0
	add := func(kind byte, text string) {
		line := toolDiffLine{Kind: kind, Text: text}
		switch kind {
		case ' ':
			oldNo++
			line.OldNo, line.NewNo = oldNo, newNo+1
			newNo++
		case '-':
			oldNo++
			line.OldNo = oldNo
		case '+':
			newNo++
			line.NewNo = newNo
		}
		ops = append(ops, line)
	}
	for i := 0; i < pre; i++ {
		add(' ', oldLines[i])
	}
	if len(midOld) == 0 || len(midNew) == 0 {
		for _, s := range midOld {
			add('-', s)
		}
		for _, s := range midNew {
			add('+', s)
		}
	} else if len(midOld)*len(midNew) > toolDiffDPBudget {
		for _, s := range midOld {
			add('-', s)
		}
		for _, s := range midNew {
			add('+', s)
		}
	} else {
		n, m := len(midOld), len(midNew)
		dp := make([][]int, n+1)
		for i := range dp {
			dp[i] = make([]int, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if midOld[i] == midNew[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && midOld[i] == midNew[j]:
				add(' ', midOld[i])
				i, j = i+1, j+1
			case i < n && (j == m || dp[i+1][j] >= dp[i][j+1]):
				// 同一处改动先删后加（常见 unified diff 的阅读顺序）。
				add('-', midOld[i])
				i++
			default:
				add('+', midNew[j])
				j++
			}
		}
	}
	for i := len(oldLines) - suf; i < len(oldLines); i++ {
		add(' ', oldLines[i])
	}
	return ops
}

// collapseDiffHunks 只保留变更行前后 context 行的上下文，中间未变的整段
// 收成一条「… N 行未展现的上下文」说明，返回值是省略的上下文行数。
func collapseDiffHunks(ops []toolDiffLine, context int) ([]toolDiffLine, int) {
	keep := make([]bool, len(ops))
	anyChange := false
	for i, op := range ops {
		if op.Kind != '+' && op.Kind != '-' {
			continue
		}
		anyChange = true
		from, to := i-context, i+context
		if from < 0 {
			from = 0
		}
		if to >= len(ops) {
			to = len(ops) - 1
		}
		for j := from; j <= to; j++ {
			keep[j] = true
		}
	}
	if !anyChange {
		return nil, 0
	}
	out := make([]toolDiffLine, 0, len(ops))
	omitted := 0
	for i := 0; i < len(ops); {
		if keep[i] {
			out = append(out, ops[i])
			i++
			continue
		}
		j := i
		for j < len(ops) && !keep[j] {
			j++
		}
		omitted += j - i
		out = append(out, toolDiffLine{Kind: '~', Text: "… 已省略 " + strconv.Itoa(j-i) + " 行未改动"})
		i = j
	}
	return out, omitted
}

// toolResultLooksLikeDiff 只认带统一 diff 头/hunk 标记的结果，避免把普通
// 以 +/- 开头的输出误标成 diff。
func toolResultLooksLikeDiff(s string) bool {
	hasHeader, hasChange := false, false
	for _, line := range strings.Split(s, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "@@ "):
			hasHeader = true
		case strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- "):
			hasHeader = true
		case strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-"):
			hasChange = true
		}
	}
	return hasHeader && hasChange
}

// toolResultDiffLines 把统一 diff 文本转成展示行；只做行前缀色彩，不解析
// patch 语义。文件头/hunk 行按说明行处理。
func toolResultDiffLines(s string) []toolDiffLine {
	var out []toolDiffLine
	oldNo, newNo := 0, 0
	for _, line := range strings.Split(s, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "),
			strings.HasPrefix(line, "index "),
			strings.HasPrefix(line, "--- "),
			strings.HasPrefix(line, "+++ "),
			strings.HasPrefix(line, "@@"):
			out = append(out, toolDiffLine{Kind: '@', Text: line})
		case strings.HasPrefix(line, "+"):
			newNo++
			out = append(out, toolDiffLine{Kind: '+', Text: line[1:], NewNo: newNo})
		case strings.HasPrefix(line, "-"):
			oldNo++
			out = append(out, toolDiffLine{Kind: '-', Text: line[1:], OldNo: oldNo})
		default:
			oldNo++
			newNo++
			out = append(out, toolDiffLine{Kind: ' ', Text: line, OldNo: oldNo, NewNo: newNo})
		}
	}
	if len(out) > toolDiffMaxLines {
		omitted := len(out) - toolDiffMaxLines
		out = append(append([]toolDiffLine(nil), out[:toolDiffMaxLines]...),
			toolDiffLine{Kind: '~', Text: "… 还有 " + strconv.Itoa(omitted) + " 行未显示"})
	}
	return out
}

func (c toolChangeInfo) statText() string {
	if c.Write {
		if c.LineCount == 0 {
			return "空文件"
		}
		return "+" + strconv.Itoa(c.Added) + " 行"
	}
	if c.Added == 0 && c.Removed == 0 {
		return ""
	}
	parts := make([]string, 0, 2)
	if c.Added > 0 {
		parts = append(parts, "+"+strconv.Itoa(c.Added))
	}
	if c.Removed > 0 {
		parts = append(parts, "−"+strconv.Itoa(c.Removed))
	}
	return strings.Join(parts, " ")
}
