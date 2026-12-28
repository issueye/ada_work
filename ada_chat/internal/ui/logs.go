package ui

// 运行日志面板:宿主日志 + 每个机器人自己的日志,直接在这里看最近若干行,
// 也能一键打开日志目录或清空。
//
// 为什么需要它:agent 的装配日志、警告与 JS 异常栈都只走 stderr,以前写在
// %TEMP% 的随机文件名下;用户看到「工具没有跑完」时根本无处可查。

import (
	"fmt"
	"strings"
	"time"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

	"ada_chat/internal/app"
)

const (
	// logPanelLines 是面板里最多渲染多少行:日志动辄上千行,整段渲染既慢也没人看。
	logPanelLines = 200
	// logRefresh 是面板打开时的自动刷新间隔。
	logRefresh = 2 * time.Second
)

// openLogs 打开运行日志面板,默认选中最近写过的那个文件。
//
// 时间相同(同一秒内启动/写入)时优先选机器人日志:用户多半是来找
// 「机器人为啥报错」,宿主的启动日志不是第一落点。
func (u *UI) openLogs() {
	u.userMenu = false
	u.logsUp = true
	u.logSel = ""
	u.logAt = time.Time{}
	u.logBody, u.logErr = "", ""
	u.logQuery, u.logFilter = "", 0
	u.logClearConfirm = false
	best := app.LogFile{}
	for _, f := range u.App.LogFiles() {
		switch {
		case best.Path == "":
			best = f
		case f.ModTime.After(best.ModTime):
			best = f
		case f.ModTime.Equal(best.ModTime) && f.BotID != 0 && best.BotID == 0:
			best = f
		}
	}
	u.logSel = best.Path
}

// logsDialog 是运行日志的模态框壳:真保留式壳+内容(见
// logs_retained.go)。大弹窗口径:高度固定窗体 80%,左右两列
// 占满剩余高度各自滚动。
func (u *UI) logsDialog(c *hostui.Context) {
	if u.logsUp {
		u.logsContentPush(c, theme.TokensOf(c.Beta()))
	}
	u.modalPush(c, "logs", &u.logsUp, modalSpec{
		Title: "运行日志", Width: 1000, Tall: true, NoFooter: true,
	}, func() {
		br := u.logsBridge()
		br.Builds++
		br.view(u)
	}, nil, func() {
		u.logsUp = false
		c.Invalidate()
	})
}

// logSeverity 是运行日志视图的轻量级别判断：只用于着色与「仅问题」筛选，
// 不改变原始行，也不假装完整解析任意 logger 的格式。
type logSeverity int

const (
	logInfo logSeverity = iota
	logWarning
	logError
)

// classifyLogLines 逐行给出级别。结构化日志的 level= 字段最权威
// (level=WARN 的行即使含「失败/超时」也是警告,不是错误);无 level 时
// 才用关键词启发式。堆栈延续行只认 "at ..." 等栈帧形态——机器人日志的
// 普通行普遍带缩进,按缩进继承会把一条错误后的整段装配行全算成错误
// (曾出现 196 行报 47 错误、0 警告)。
func classifyLogLines(lines []string) []logSeverity {
	out := make([]logSeverity, len(lines))
	prev := logInfo
	for i, line := range lines {
		lower := strings.ToLower(line)
		trimmed := strings.TrimSpace(lower)
		sev := logInfo
		switch {
		case strings.Contains(lower, "level=error") || strings.Contains(lower, "level=fatal"):
			sev = logError
		case strings.Contains(lower, "level=warn"):
			sev = logWarning
		case strings.Contains(lower, "level=info") || strings.Contains(lower, "level=debug"):
			sev = logInfo
		case isStackContinuation(trimmed) && prev != logInfo:
			sev = prev
		case strings.Contains(lower, "[warn]") || strings.Contains(lower, "warn:") ||
			containsAny(lower, "警告", "重试", "降级", "超时重连", "deprecated"):
			sev = logWarning
		case strings.Contains(lower, "error") || strings.Contains(lower, "fatal") ||
			strings.Contains(lower, "panic") || strings.Contains(lower, "exception") ||
			containsAny(lower, "失败", "错误", "异常", "超时", "拒绝访问", "无法打开", "eacces", "enoent", "etimedout"):
			sev = logError
		case strings.Contains(lower, "warn"):
			sev = logWarning
		}
		out[i] = sev
		if sev != logInfo && !isStackContinuation(trimmed) {
			prev = sev
		} else if sev == logInfo && trimmed != "" {
			prev = logInfo
		}
	}
	return out
}

// isStackContinuation 判断一行是不是堆栈延续(栈帧/caused by),而不是
// 恰好带缩进的普通日志行。
func isStackContinuation(trimmedLower string) bool {
	return strings.HasPrefix(trimmedLower, "at ") ||
		strings.HasPrefix(trimmedLower, "caused by") ||
		strings.HasPrefix(trimmedLower, "... ")
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// countLogSeverities 统计问题行数:堆栈延续行随所属问题保留在「仅问题」
// 视图里,但不重复计数——一条错误带十行栈仍是一条错误。
func countLogSeverities(lines []string, all []logSeverity) (errs, warns int) {
	for i, s := range all {
		if i < len(lines) && isStackContinuation(strings.TrimSpace(strings.ToLower(lines[i]))) {
			continue
		}
		switch s {
		case logError:
			errs++
		case logWarning:
			warns++
		}
	}
	return
}

// filterLogLines 按全部关键词（不区分大小写）与级别选择共同筛选；返回选中
// 行及其对应级别，保持原顺序供复制定位。
func filterLogLines(lines []string, severities []logSeverity, query string, filter int) ([]string, []logSeverity) {
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	outLines := make([]string, 0, len(lines))
	outKinds := make([]logSeverity, 0, len(lines))
	for i, line := range lines {
		if filter == 1 && (i >= len(severities) || severities[i] == logInfo) {
			continue
		}
		lower := strings.ToLower(line)
		matched := true
		for _, term := range terms {
			if !strings.Contains(lower, term) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		outLines = append(outLines, line)
		if i < len(severities) {
			outKinds = append(outKinds, severities[i])
		} else {
			outKinds = append(outKinds, logInfo)
		}
	}
	return outLines, outKinds
}

// reloadLogBody 按自动刷新的节拍重读日志;读完让下一帧继续跑,
// 这样日志新增的行会自己滚进来,不用手动点刷新。
func (u *UI) reloadLogBody(c *hostui.Context, path string) {
	now := time.Now()
	if !u.logAt.IsZero() && now.Sub(u.logAt) < logRefresh {
		return
	}
	u.logAt = now
	u.logErr = ""
	text, err := u.App.ReadLog(path, logPanelLines)
	if err != nil {
		u.logBody = ""
		u.logErr = "读日志失败: " + err.Error()
	} else {
		u.logBody = text
	}
	if u.logsUp {
		c.Invalidate()
	}
}

// logLines 把日志正文切成面板要渲染的行。
func logLines(body string) []string {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	if len(lines) > logPanelLines {
		lines = lines[len(lines)-logPanelLines:]
	}
	return lines
}

// botLabel 给日志文件列表用:优先机器人名字,找不到就退回 #{id}。
func botLabel(u *UI, botID int) string {
	if b := u.App.BotByID(botID); b != nil && strings.TrimSpace(b.Name) != "" {
		return b.Name
	}
	return fmt.Sprintf("#%d", botID)
}

// humanBytes 把字节数变成人看的大小。
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
