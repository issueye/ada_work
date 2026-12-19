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
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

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
				_ = u.App.ClearLog(sel.Path)
				u.logAt = time.Time{}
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
		lines := logLines(u.logBody)
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Gap(spaceXS).Padding(spaceSM, spaceMD).Children(func() {
				if len(lines) == 0 {
					mui.Text(c, "(空)").FontSize(12).TextColor(tk.TextTertiary)
					return
				}
				for _, line := range lines {
					kit.Text(c, line, display.TextProps{
						Type: display.TextSecondary, FontSize: fontLabel, Code: true,
					}).LineHeight(1.55)
				}
			})
		})
	})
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
