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

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

const (
	// logPanelLines 是面板里最多渲染多少行:日志动辄上千行,整段渲染既慢也没人看。
	logPanelLines = 200
	// logRefresh 是面板打开时的自动刷新间隔。
	logRefresh = 2 * time.Second
	// logPanelHeight 是面板内容区(文件列表 + 日志正文)的高度。
	logPanelHeight = 440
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

// logsDialog 是运行日志的模态框:左边文件列表,右边内容。
func (u *UI) logsDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	kit.Modal(c, &u.logsUp, feedback.ModalProps{
		Title: "运行日志", Width: 1000, NoFooter: true,
	}, func() {
		files := u.App.LogFiles()
		// 左右两列都给确定高度:弹窗内容不在 flex 容器里,只靠 Grow 会让子滚动区
		// 塌成 0×0(表现是「面板里能读到文字,但点不动」)。
		mui.Row(c).Gap(spaceXL).Height(logPanelHeight).Children(func() {
			u.logFileList(c, tk, files)
			mui.Box(c).Width(1).Height(logPanelHeight).Background(tk.BorderSecondary)
			u.logBodyPane(c, tk, files)
		})
	})
	u.logClearDialog(c, tk)
}

// logClearDialog 是清空日志前的危险确认。确认键由 kit.Modal 按「清空」
// 文案绘制为实心危险色；取消/点遮罩不改动文件，确认成功后才刷新当前视图。
func (u *UI) logClearDialog(c *mui.Context, tk *theme.Tokens) {
	if !u.logsUp || !u.logClearConfirm {
		return
	}
	ok := kit.Modal(c, &u.logClearConfirm, feedback.ModalProps{
		Title: "清空这个日志？", Width: 420, OkText: "清空", CancelText: "取消",
	}, func() {
		mui.Text(c, "将清空当前选中的日志文件，已经写入的内容无法恢复；之后新产生的日志不受影响。").
			FontSize(fontLabel).LineHeight(1.55).TextColor(tk.TextSecondary)
	})
	if !ok {
		return
	}
	u.logClearConfirm = false
	path := u.logSel
	if path == "" {
		return
	}
	if err := u.App.ClearLog(path); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{Title: "清空日志失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	u.logAt = time.Time{}
	u.logBody, u.logErr = "", ""
	feedback.ShowToast(c, feedback.ToastProps{Title: "日志已清空", Type: feedback.ToastInfo})
	c.Invalidate()
}

// logFileList 是左边的文件列表。
func (u *UI) logFileList(c *mui.Context, tk *theme.Tokens, files []app.LogFile) {
	mui.Column(c).Width(270).Height(logPanelHeight).Shrink(0).Children(func() {
		if len(files) == 0 {
			mui.Text(c, "还没有日志:启动一次机器人或触发一次错误后就有了。").
				FontSize(12).TextColor(tk.TextTertiary)
			return
		}
		mui.Scroll(c).Height(logPanelHeight).Children(func() {
			mui.Column(c).Gap(spaceXS).Padding(0, spaceSM, spaceSM, 0).Children(func() {
				for _, f := range files {
					u.logFileRow(c, tk, f)
				}
			})
		})
	})
}

// logFileRow 是一行文件:名字(机器人名 · 文件名)+ 大小与时间。
//
// 可点的按钮用「查看…日志」做无障碍名字,而不是文件名本身:文件名会和行内
// 正文里的同名文本撞,读屏与测试都会指到不确定的那个元素。
func (u *UI) logFileRow(c *mui.Context, tk *theme.Tokens, f app.LogFile) {
	title := f.Name
	label := "查看日志 " + f.Name
	if f.BotID != 0 {
		owner := botLabel(u, f.BotID)
		title = owner + " · " + f.Name
		label = "查看 " + owner + " 的日志"
	}
	row := mui.ButtonBase(c).Label(label).Column().Gap(spaceXS).AlignItems(mui.Start).FillWidth().
		Padding(spaceMD, spaceLG).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if f.Path == u.logSel {
		row.Background(tk.PrimaryBg)
	} else if row.Hovered() {
		row.Background(tk.PrimaryFillQuaternary)
	}
	row.Children(func() {
		mui.Text(c, title).FontSize(fontLabel).FontWeight(500).TextColor(tk.Text).SingleLine()
		mui.Text(c, humanBytes(f.Size)+" · "+f.ModTime.Format("01-02 15:04")).
			FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
	})
	if row.Clicked() {
		u.logSel = f.Path
		u.logAt = time.Time{}
		u.logBody, u.logErr = "", ""
	}
}

// logBodyPane 是右边的内容区:一行工具按钮 + 日志正文。
func (u *UI) logBodyPane(c *mui.Context, tk *theme.Tokens, files []app.LogFile) {
	var sel *app.LogFile
	for i := range files {
		if files[i].Path == u.logSel {
			sel = &files[i]
			break
		}
	}
	mui.Column(c).Grow(1).Basis(0).Height(logPanelHeight).MinWidth(0).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Padding(0, 0, spaceMD, 0).Children(func() {
			path := "(没有选中日志)"
			if sel != nil {
				path = sel.Path
			}
			mui.Text(c, path).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine().
				Grow(1).Basis(0).MinWidth(0)
			if u.logButton(c, tk, lucide.RefreshCw(), "刷新", false) {
				u.logAt = time.Time{}
			}
			if u.logButton(c, tk, lucide.FolderOpen(), "打开日志目录", false) {
				if dir, err := app.LogDir(); err == nil {
					go func() { _ = mygo.Shell.OpenPath(dir) }()
				}
			}
			if u.logButton(c, tk, lucide.Trash(), "清空这个日志", true) && sel != nil {
				u.logClearConfirm = true
				c.Invalidate()
			}
		})

		if sel == nil {
			mui.Row(c).Grow(1).Basis(0).AlignItems(mui.Center).Children(func() {
				mui.Text(c, "左边选一个日志文件查看。").FontSize(12).TextColor(tk.TextTertiary)
			})
			return
		}

		u.reloadLogBody(c, sel.Path)
		if u.logErr != "" {
			mui.Row(c).Grow(1).Basis(0).Padding(spaceLG, space10).AlignItems(mui.Center).Children(func() {
				mui.Text(c, u.logErr).FontSize(12).TextColor(tk.Error)
			})
			return
		}
		rawLines := logLines(u.logBody)
		severities := classifyLogLines(rawLines)
		lines, kinds := filterLogLines(rawLines, severities, u.logQuery, u.logFilter)
		// 第二行是检索与级别筛选：长日志按关键词收窄；高频装配行与异常行混在
		// 一起时，一键只看错误/警告（其后的堆栈延续行会随所属级别保留）。
		mui.Row(c).FillWidth().Gap(spaceSM).AlignItems(mui.Center).Padding(0, 0, spaceMD, 0).Children(func() {
			kit.Input(c, &u.logQuery, field.InputProps{Placeholder: "搜索日志内容", Prefix: lucide.Search()}).
				Label("搜索日志").Grow(1).Basis(0).MinWidth(0)
			idx := u.logFilter
			if idx < 0 || idx > 1 {
				idx = 0
			}
			tabs := components.Tabs(c, &idx, components.TabsSegmented, "全部", "仅问题")
			tabs.List.Label("日志级别")
			if idx != u.logFilter {
				u.logFilter = idx
				c.Invalidate()
			}
			errs, warns := countLogSeverities(rawLines, severities)
			summary := fmt.Sprintf("%d 行", len(lines))
			if strings.TrimSpace(u.logQuery) != "" || u.logFilter == 1 {
				summary += fmt.Sprintf(" / 共 %d", len(rawLines))
			}
			summary += fmt.Sprintf(" · %d 错误 · %d 警告", errs, warns)
			mui.Text(c, summary).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine().Shrink(0)
		})
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Gap(spaceXS).Padding(spaceSM, spaceMD).Children(func() {
				if len(lines) == 0 {
					hint := "(空)"
					if len(rawLines) > 0 {
						hint = "没有匹配的日志行。试试更短的关键词，或切回「全部」。"
					}
					mui.Text(c, hint).FontSize(fontLabel).TextColor(tk.TextTertiary)
					return
				}
				for i, line := range lines {
					u.logLine(c, tk, line, kinds[i])
				}
			})
		})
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

// logLine 渲染一行等宽日志：错误暖红淡底 + 红字，警告暖黄淡底 + 深琥珀字，
// 普通行沿用正文说明色；颜色之外级别关键词本身仍在原文里可读。
func (u *UI) logLine(c *mui.Context, tk *theme.Tokens, line string, kind logSeverity) {
	e := mui.Text(c, line).Font("monospace").FontSize(fontLabel).LineHeight(1.55).FillWidth().
		Padding(spaceXS, spaceMD).Radius(tk.BorderRadiusSM)
	switch kind {
	case logError:
		e.Background(tk.ErrorBg).TextColor(tk.Error)
	case logWarning:
		e.Background(tk.WarningBg).TextColor(tk.Warning)
	default:
		e.TextColor(tk.TextDescription)
	}
}

// logButton 是工具行上的图标按钮;返回 true 表示这一帧被点了。
func (u *UI) logButton(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, title string, danger bool) bool {
	// 与宿主其他图标动作统一为 32×32 命中区；危险清空悬停时亮起错误色与
	// 淡红底，与刷新/打开目录形成清晰区分。
	b := mui.ButtonBase(c).Label(title).Size(32, 32).Radius(tk.BorderRadius).Center().Cursor(mui.CursorPointer)
	fg := tk.TextSecondary
	if b.Hovered() || b.Focused() {
		if danger {
			b.Background(tk.ErrorBg)
			fg = tk.Error
		} else {
			b.Background(tk.PrimaryFillQuaternary)
			fg = tk.Text
		}
	}
	b.Children(func() {
		mui.Icon(c, icon).FontSize(15).TextColor(fg)
	})
	kit.Tooltip(c, b, title, overlay.TooltipProps{})
	return b.Clicked()
}

// reloadLogBody 按自动刷新的节拍重读日志;读完让下一帧继续跑,
// 这样日志新增的行会自己滚进来,不用手动点刷新。
func (u *UI) reloadLogBody(c *mui.Context, path string) {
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
