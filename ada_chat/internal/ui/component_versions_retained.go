package ui

// 全局 footer + 版本检测弹窗真保留式内容(批 E)。弹窗壳仍是 mui
// Modal;footer 整行与弹窗明细走同一桥快照。关于页的 componentRow
// mui 版随设置页批次一起迁,暂保留。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type compSnapshot struct {
	FooterLeft string
	Runtime    string
	Warn       string
	OK         bool
	HasReport  bool
	Probing    bool
	Rows       []compRowItem
	Plugins    string
	Issues     []string
}

type compRowItem struct {
	Label  string
	Value  string
	Status string
	Tone   int // 0 中性 1 成功 2 错误
	Detail string
}

type compBridge struct {
	*rkit.Bridge[compSnapshot]
	muiCtx    *mui.Context
	rowBuilds int
}

func (u *UI) compBridge() *compBridge {
	if u.compRetained == nil {
		u.compRetained = &compBridge{Bridge: rkit.NewBridge[compSnapshot]()}
	}
	return u.compRetained
}

func (u *UI) compSnapshotOf() *compSnapshot {
	warn := u.footerWarning()
	snap := &compSnapshot{
		FooterLeft: footerVersionText("ada_chat", app.Version, app.Commit),
		Runtime:    "ada 检测中…",
		Warn:       warn,
		Probing:    u.compProbing,
		Issues:     u.connectedRuntimeIssues(),
	}
	if rep := u.compReport; rep != nil {
		snap.HasReport = true
		snap.OK = warn == "" && app.Commit != ""
		if rt := rep.Runtime(); rt != nil {
			if rt.Version == "" {
				snap.Runtime = "ada 未找到"
			} else {
				snap.Runtime = footerVersionText("ada", rt.Version, rt.Commit)
			}
		}
		for _, comp := range rep.Components {
			tone := 0
			switch {
			case comp.Status == app.ComponentOK:
				tone = 1
			case comp.Status.Bad():
				tone = 2
			}
			detail := comp.Detail
			if comp.Path != "" {
				if detail != "" {
					detail += " · "
				}
				detail += comp.Path
			}
			snap.Rows = append(snap.Rows, compRowItem{
				Label: comp.Label, Value: componentValueText(comp),
				Status: comp.Status.Label(), Tone: tone, Detail: detail,
			})
		}
		snap.Plugins = pluginsCountText(rep)
	}
	return snap
}

// appFooter 是常驻窗口底部的全局 footer(mui 每帧调用推快照)。
func (u *UI) appFooter(c *mui.Context, tk *theme.Tokens) {
	u.ensureComponentProbe(false)
	br := u.compBridge()
	br.muiCtx = c
	br.Push(u.compSnapshotOf(), tk)
	mui.Custom(c, "app-footer-retained", func() {
		br.Builds++
		br.footerView(u)
	}).FillWidth().Shrink(0)
}

func (br *compBridge) footerView(u *UI) {
	tk := br.Tk
	ui.ButtonBase().Label("版本检测详情").OnClick(func() {
		u.compDialogUp = true
		br.muiCtx.Invalidate()
	}).Style(
		s.Direction(s.Horizontal), s.Width(s.Fill), s.NoShrink(true),
		s.Padding(style.Pad(spaceSM, space2XL)), s.Gap(spaceLG), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			return s.Hover(s.Background(tk.Get().PrimaryFillQuaternary))
		}),
	).Children(func() {
		ui.Text(func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.FooterLeft
			}
			return ""
		}).Style(s.FontSize(11), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text("·").Style(s.FontSize(11), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text(func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Runtime
			}
			return ""
		}).Style(s.FontSize(11), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if snap := br.Snap.Get(); snap != nil && snap.Warn != "" {
					return s.TextColor(t.Error)
				}
				return s.TextColor(t.TextTertiary)
			}))
		ui.Spacer()
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Warn != ""
		}, func() {
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.TriangleAlert()).Style(s.Width(12), s.Height(12),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
				ui.Text(func() string { return br.Snap.Get().Warn }).
					Style(s.FontSize(11), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Warn == "" && snap.OK
		}, func() {
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.Check()).Style(s.Width(12), s.Height(12),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Success }))
				ui.Text("五件同批").Style(s.FontSize(11), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
		})
	})
}

// compDialogContentView 在弹窗壳内每帧调用。
func (u *UI) compDialogContentView(c *mui.Context, tk *theme.Tokens) {
	br := u.compBridge()
	br.muiCtx = c
	br.Push(u.compSnapshotOf(), tk)
	mui.Custom(c, "component-dialog-retained", func() {
		br.Builds++
		br.dialogView(u)
	}).FillWidth()
}

func (br *compBridge) dialogView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
		ui.Text("五件套应同批换新:ada_chat / ada / ada_pty / computer_use / ada_index 与 plugins/ 一起替换。" +
			"agent-loop 等 Go 内置插件编译在 ada 运行时里,只换桌面与 plugins 时机器人仍跑旧运行时,修复不生效。").
			Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && !snap.HasReport
		}, func() {
			ui.Text("检测中…").Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		ui.For(func() []compRowItem {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Rows
			}
			return nil
		}, func(r compRowItem) string { return r.Label }, func(r compRowItem) {
			br.rowBuilds++
			ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
					ui.Text(r.Label).Style(s.FontSize(fontLabel),
						s.FontWeight(s.Weight(500)), s.SingleLine(true),
						s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					ui.Text(r.Value).Style(s.FontSize(fontCaption), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
					ui.Text(r.Status).Style(s.FontSize(fontCaption), s.SingleLine(true),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							t := tk.Get()
							switch r.Tone {
							case 1:
								return s.TextColor(t.Success)
							case 2:
								return s.TextColor(t.Error)
							default:
								return s.TextColor(t.TextTertiary)
							}
						}))
				})
				if r.Detail != "" {
					ui.Text(r.Detail).Style(s.FontSize(11),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				}
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.HasReport
		}, func() {
			ui.Text(func() string { return br.Snap.Get().Plugins }).
				Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		ui.For(func() []string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Issues
			}
			return nil
		}, func(issue string) string { return issue }, func(issue string) {
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Start)).Children(func() {
				ui.Icon(lucide.TriangleAlert()).Style(s.Width(13), s.Height(13),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
				ui.Text(issue + "。换新后需重启机器人进程,已连接的旧进程不会自动切换。").
					Style(s.FontSize(fontCaption), s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			})
		})
		ui.Text("换新指引:退出桌面,把新包的五件 exe 与 plugins/ 覆盖到同一目录(ada 路径若在设置里改过,以设置→Agent 路径为准),再重新启动桌面与机器人。" +
			"若机器人连的是远程运行时,本地 ada 缺失可忽略,以能力抽屉的 hello 核对为准。").
			Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(spaceLG)).Children(func() {
			ui.DynamicOn(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.Probing
			}, func(probing bool) {
				label := "重新检测"
				if probing {
					label = "检测中…"
				}
				rkit.Button(tk, label, rkit.BtnOutline, func() {
					if !u.compProbing {
						u.ensureComponentProbe(true)
						br.muiCtx.Invalidate()
					}
				})
			})
			rkit.Button(tk, "关闭", rkit.BtnOutline, func() {
				u.compDialogUp = false
				br.muiCtx.Invalidate()
			})
		})
	})
}
