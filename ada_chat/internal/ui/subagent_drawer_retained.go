package ui

// 子代理会话抽屉真保留式(批 E 第四轮):右侧滑出壳(无遮罩、
// 不抢主对话输入)+头部(标题/用时/关闭)+transcript 回放
// (任务气泡/发言 markdown/工具折叠行)+续聊输入脱 mui。
// mui 帧折算快照推送;运行中每帧读最新 details 实时刷新。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type subagentEntrySnap struct {
	Key    string
	Kind   string // user/assistant/tool/info
	Text   string
	Name   string
	Args   string
	Status string
}

type subagentSnapshot struct {
	Open        bool
	Title       string
	Agent       string
	Description string
	Elapsed     string
	Running     bool
	Entries     []subagentEntrySnap
}

type subagentBridge struct {
	*rkit.Bridge[subagentSnapshot]
	muiCtx *mui.Context
}

func (u *UI) subagentBridge() *subagentBridge {
	if u.subagentRetained == nil {
		u.subagentRetained = &subagentBridge{
			Bridge: rkit.NewBridge[subagentSnapshot](),
		}
	}
	return u.subagentRetained
}

func (br *subagentBridge) inv() {
	if br.muiCtx != nil {
		br.muiCtx.Invalidate()
	}
}

func (u *UI) subagentSnapshotOf() *subagentSnapshot {
	d := u.subagentNow()
	snap := &subagentSnapshot{
		Open:        u.subagentUp,
		Agent:       d.Subagent.Agent,
		Description: d.Subagent.Description,
		Elapsed:     subagentElapsed(d),
		Running:     subagentRunning(d),
	}
	snap.Title = "子会话"
	if snap.Agent != "" {
		snap.Title = "子会话 · " + snap.Agent
	}
	for i, e := range d.Subagent.Transcript {
		snap.Entries = append(snap.Entries, subagentEntrySnap{
			Key:  strconv.Itoa(i) + "-" + e.Kind + "-" + e.Name,
			Kind: e.Kind, Text: e.Text, Name: e.Name,
			Args: e.Args, Status: e.Status,
		})
	}
	return snap
}

// subagentDrawer 是子代理抽屉入口(mui 帧):Esc 关闭,快照
// 推送,retained 子树常驻挂载(滑入动画靠 Animated)。
func (u *UI) subagentDrawer(c *mui.Context) {
	br := u.subagentBridge()
	br.muiCtx = c
	if u.subagentUp {
		if c.Shortcut(0, mui.KeyEscape) {
			u.subagentUp = false
			c.Invalidate()
		}
		if subagentRunning(u.subagentNow()) {
			c.MarkSpinnerActive()
		}
	}
	br.Push(u.subagentSnapshotOf(), theme.TokensOf(c))
	mui.Custom(c, "subagent-drawer-retained", func() {
		br.Builds++
		br.drawerView(u)
	}).Absolute().Left(0).Top(0).Right(0).Bottom(0)
}

func (br *subagentBridge) drawerView(u *UI) {
	tk := br.Tk
	shown := ui.AnimateTo(func() float32 {
		if v := br.Snap.Get(); v != nil && v.Open {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 220_000_000, Ease: ui.EaseOut})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return (v != nil && v.Open) || shown.Get() > 0.01
	}, func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Position(s.Relative)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute),
				s.Top(TitleBarHeight), s.Right(0), s.Bottom(0),
				s.Width(s.Percent(50)), s.MinWidth(440), s.MaxWidth(600),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.Background(t.BgElevated),
						s.TextColor(t.Text),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid),
						s.TranslatePercent(100*(1-shown.Get()), 0))
				})).OnClick(func() {}).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
					s.Justify(s.Start)).Children(func() {
					br.drawerHeader(u)
					rkit.Divider(tk)
					br.drawerBody(u)
				})
			})
		})
	})
}

func (br *subagentBridge) drawerHeader(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.Height(40), s.NoShrink(true),
		s.PaddingX(spaceLG), s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.Title
			}
			return "子会话"
		}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
			s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.Elapsed
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Box().Style(s.Grow(1))
		rkit.IconButton(tk, lucide.X(), "关闭子会话抽屉", false, func() {
			u.subagentUp = false
			br.inv()
		})
	})
}

func (br *subagentBridge) drawerBody(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.Description != ""
		}, func() {
			ui.Row().Style(s.Padding(style.Pad(spaceLG, space2XL, 0, space2XL)),
				s.NoShrink(true)).Children(func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.Description
					}
					return ""
				}).Style(s.FontSize(12),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v == nil || len(v.Entries) == 0
		}, func() {
			ui.Row().Style(s.Grow(1), s.Padding(space2XL),
				s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil && v.Running {
						return "子代理已启动,正在等待第一条记录…"
					}
					return "没有可回放的内容。"
				}).Style(s.FontSize(12),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && len(v.Entries) > 0
		}, func() {
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(
					s.Padding(style.Pad(spaceXL, space2XL, space10, space2XL)),
					s.Gap(spaceSM), s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					ui.For(func() []subagentEntrySnap {
						if v := br.Snap.Get(); v != nil {
							return v.Entries
						}
						return nil
					}, func(e subagentEntrySnap) string { return e.Key },
						func(e subagentEntrySnap) {
							br.entryView(u, e)
						})
				})
			})
		})
		rkit.Divider(tk)
		br.drawerFooter(u)
	})
}

func (br *subagentBridge) entryView(u *UI, e subagentEntrySnap) {
	tk := br.Tk
	switch e.Kind {
	case "user":
		ui.Row().Style(s.Justify(s.End), s.PaddingY(space10),
			s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.MaxWidth(s.Percent(80)),
				s.Gap(spaceSM), s.Align(s.End),
				s.Justify(s.Start)).Children(func() {
				if strings.TrimSpace(e.Text) != "" {
					ui.Box().Style(s.Padding(style.Pad(space10, 14)),
						s.Radius(6),
						s.Dynamic(func() s.Attr {
							t := tk.Get()
							if t.Dark {
								return s.Background(t.BgElevated)
							}
							return s.Background(t.BgContainerSecondary)
						})).Children(func() {
						ui.Text(e.Text).Style(s.FontSize(14),
							s.LineHeight(1.5),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.Text
							}))
					})
				}
				ui.Text("任务").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			})
		})
	case "tool":
		open := ui.NewSignal(false)
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS),
			s.Justify(s.Start)).Children(func() {
			ui.ButtonBase().Label(e.Name).OnClick(func() {
				open.Set(!open.Peek())
			}).Style(
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Gap(spaceMD), s.Width(s.Fill),
				s.Padding(style.Pad(spaceSM, spaceMD)), s.Radius(6),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Hover(s.Background(t.PrimaryFillQuaternary))
				}),
			).Children(func() {
				ui.Icon(lucide.Wrench()).Style(s.Width(13), s.Height(13),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				ui.Text(e.Name).Style(s.FontSize(12),
					s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(subagentToolStatusLabel(e.Status)).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				ui.Box().Style(s.Grow(1))
				ui.Text(func() string {
					if open.Get() {
						return "收起"
					}
					return "展开"
				}).Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
			ui.Show(func() bool { return open.Get() }, func() {
				ui.Column().Style(s.Gap(spaceXS),
					s.Padding(style.Pad(0, spaceMD, spaceSM, space2XL)),
					s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					if strings.TrimSpace(e.Args) != "" {
						ui.Text(e.Args).Style(s.FontSize(11),
							s.LineHeight(1.44),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
					}
					result := e.Text
					if result == "" && e.Status == "ok" {
						result = "(无输出)"
					}
					if result != "" {
						ui.Text(result).Style(s.FontSize(11),
							s.LineHeight(1.44),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
					}
				})
			})
		})
	default: // assistant / info
		if strings.TrimSpace(e.Text) == "" {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS),
			s.PaddingY(spaceSM), s.Justify(s.Start)).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil && v.Agent != "" {
					return v.Agent
				}
				return "子代理"
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			markdownRetained(tk, e.Text, markdown.MarkdownProps{})
		})
	}
}

func subagentToolStatusLabel(status string) string {
	switch strings.ToLower(status) {
	case "running":
		return "运行中"
	case "ok", "":
		return "已完成"
	case "error":
		return "失败"
	default:
		return status
	}
}

func (br *subagentBridge) drawerFooter(u *UI) {
	tk := br.Tk
	field := newDraftField(u.subagentDraft, func() string {
		// 续聊草稿在宿主字段;发送后清空经 Watch 同步回输入框。
		_ = br.Snap.Get()
		return u.subagentDraft
	})
	ui.Row().Style(s.NoShrink(true),
		s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
		s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.DynamicOn(func() string {
				if v := br.Snap.Get(); v != nil && v.Running {
					return "running"
				}
				return "idle"
			}, func(key string) {
				placeholder := "继续发消息给这个 subagent…"
				if key == "running" {
					placeholder = "子代理运行中,等这一轮结束再继续发…"
				}
				field.input(tk, "子会话续聊", placeholder,
					func(v string) { u.subagentDraft = v }, br.inv)
			})
		})
		rkit.Button(tk, "发送", rkit.BtnPrimary, func() {
			text := strings.TrimSpace(u.subagentDraft)
			if text == "" {
				return
			}
			if v := br.snap(); v != nil && v.Running {
				return
			}
			if err := u.App.ContinueSubagent(u.subagentSessionID,
				u.subagentTurn, u.subagentToolID, text); err != nil {
				br.toastError("续聊发送失败", err.Error())
				return
			}
			u.subagentDraft = ""
			br.inv()
		})
	})
}

func (br *subagentBridge) snap() *subagentSnapshot { return br.Snap.Peek() }

// toastError 经 mui 帧发错误 toast(反馈层仍在 mui)。
func (br *subagentBridge) toastError(title, desc string) {
	if br.muiCtx != nil {
		feedback.ShowToast(br.muiCtx, feedback.ToastProps{
			Title: title, Description: desc, Type: feedback.ToastError,
		})
	}
}
