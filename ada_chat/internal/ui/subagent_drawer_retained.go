package ui

// 子代理会话抽屉真保留式(批 E 第四轮,批2 展示收口):
// 右侧滑出壳(无遮罩、不抢主对话输入)+头部(状态点/标题/
// 状态·模型·指标/关闭)+结论置顶+过程时间线(transcript
// 回放:任务气泡/发言 markdown/工具折叠行,运行中跟随)+
// 底部按状态分流(已结束续聊输入;运行中明示批3 steer +
// 停止本轮)。宿主帧折算快照推送,投影与面板/看板同源。

import (
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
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
	Open bool
	// View 是统一投影:头部状态/模型/指标/结论都读它。
	View    SubagentView
	Title   string
	Entries []subagentEntrySnap
}

type subagentBridge struct {
	*rkit.Bridge[subagentSnapshot]
	hostCtx *hostui.Context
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
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (u *UI) subagentSnapshotOf() *subagentSnapshot {
	d := u.subagentNow()
	snap := &subagentSnapshot{
		Open: u.subagentUp,
		View: u.subagentViewNow(time.Now()),
	}
	snap.Title = "子会话"
	if snap.View.Agent != "" {
		snap.Title = "子会话 · " + snap.View.Agent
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

// subagentDrawer 是子代理抽屉入口(宿主帧):Esc 关闭,快照
// 推送,retained 子树常驻挂载(滑入动画靠 Animated)。
func (u *UI) subagentDrawer(c *hostui.Context) {
	br := u.subagentBridge()
	br.hostCtx = c
	if u.subagentUp {
		if c.Shortcut(0, ui.KeyEscape) {
			u.subagentUp = false
			c.Invalidate()
		}
		if u.subagentViewNow(time.Now()).Active() {
			c.MarkSpinnerActive()
			// 真机实时兜底:MarkSpinnerActive 只对无头 Tester
			// 有效,抽屉开着且子代理活跃时排 1 秒定时帧拾取
			// 步数/工具/用时;subTickAt 防重复链。
			now := c.Now()
			if u.subTickAt.IsZero() || !now.Before(u.subTickAt) {
				u.subTickAt = now.Add(bgLiveInterval)
				c.After(bgLiveInterval)
			}
		} else {
			u.subTickAt = time.Time{}
		}
	} else {
		u.subTickAt = time.Time{}
	}
	br.Push(u.subagentSnapshotOf(), theme.TokensOf(c.Beta()))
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
	ui.Column().Style(s.NoShrink(true), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, spaceLG, spaceSM, spaceLG)),
		s.Gap(spaceXS), s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4),
				s.NoShrink(true), s.Dynamic(func() s.Attr {
					if v := br.Snap.Get(); v != nil {
						return s.Background(subagentDotColor(tk.Get(), v.View))
					}
					return s.Background(tk.Get().TextTertiary)
				}))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Title
				}
				return "子会话"
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			rkit.IconButton(tk, lucide.X(), "关闭子会话抽屉", false, func() {
				u.subagentUp = false
				br.inv()
			})
		})
		// 状态/模型/指标/用量一行:读统一投影,不再只显示用时。
		ui.Text(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			parts := []string{v.View.StatusLabel()}
			if v.View.Model != "" {
				parts = append(parts, v.View.Model)
			}
			if m := v.View.MetricsLine(); m != "" {
				parts = append(parts, m)
			}
			if usage := v.View.Usage.Line(); usage != "" {
				parts = append(parts, usage)
			}
			return strings.Join(parts, " · ")
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
}

// drawerBody 是单一滚动区+固定 footer:描述/结论/过程全进
// 同一条 ScrollView(长结论不再 NoShrink 撑满面板把过程挤没、
// 自身也滚不了)。FollowEnd 只在排队/运行中挂(跟随最新过程);
// 已结束不挂,打开停在顶部先看结论,结论与过程上下滚通。
// DynamicOn 按子任务身份+活跃态重建滚动区:换子任务或运行
// 转结束时滚动位置按新语义重置(运行中落末尾/已结束回顶部),
// 运行中条目追加不换键,FollowEnd 持续跟随。
func (br *subagentBridge) drawerBody(u *UI) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			state := "done"
			if v.View.Active() {
				state = "active"
			}
			return v.View.Key + "\x00" + strconv.Itoa(v.View.SessionID) +
				"\x00" + strconv.Itoa(v.View.TurnID) + "\x00" +
				v.View.CallID + "\x00" + state
		}, func(key string) {
			sv := ui.ScrollView()
			if strings.HasSuffix(key, "\x00active") {
				sv = sv.FollowEnd()
			}
			sv.Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				br.drawerScrollContent(u)
			})
		})
		rkit.Divider(br.Tk)
		br.drawerFooter(u)
	})
}

// drawerScrollContent 是滚动区内容:描述+结论置顶+过程时间线。
func (br *subagentBridge) drawerScrollContent(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Padding(style.Pad(spaceLG, space2XL, space10, space2XL)),
		s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start),
	).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.View.Description != ""
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.View.Description
				}
				return ""
			}).Style(s.FontSize(12),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		// 结论置顶(批2):已结束先看结论,过程时间线在下面;
		// 运行中无结论不占位,活动在头部状态行与过程里。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && !v.View.Active() && v.View.Conclusion != ""
		}, func() {
			ui.Column().Style(s.Gap(spaceSM),
				s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
				ui.Text("结论").Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				ui.DynamicOn(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.View.Conclusion
					}
					return ""
				}, func(conclusion string) {
					markdownRetained(tk, conclusion, markdownProps{})
				})
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v == nil || len(v.Entries) == 0
		}, func() {
			ui.Row().Style(s.PaddingY(spaceLG),
				s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					v := br.Snap.Get()
					if v == nil {
						return "没有可回放的内容。"
					}
					switch v.View.Status {
					case SubagentQueued:
						return "子任务已派发,排队等待执行,启动后这里实时显示过程。"
					case SubagentRunning:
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
			ui.Text("过程").Style(s.FontSize(fontCaption),
				s.FontWeight(s.Weight(600)),
				s.PaddingY(spaceSM),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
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
				if v := br.Snap.Get(); v != nil && v.View.Agent != "" {
					return v.View.Agent
				}
				return "子代理"
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			markdownRetained(tk, e.Text, markdownProps{})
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

// drawerFooter 按状态分流:排队/运行中走 steer 发消息
// (批3,送达状态明示)+单独停止该子代理;已结束走续聊
// 输入,父轮运行中明示互斥等待,不做假按钮。
func (br *subagentBridge) drawerFooter(u *UI) {
	tk := br.Tk
	field := newDraftField(u.subagentDraft, func() string {
		// 续聊草稿在宿主字段;发送后清空经 Watch 同步回输入框。
		_ = br.Snap.Get()
		return u.subagentDraft
	})
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return "idle"
		}
		if v.View.Active() {
			return "active"
		}
		if v.View.ParentRunning {
			return "parent-running"
		}
		if !v.View.CanSend {
			return "no-send"
		}
		return "idle"
	}, func(key string) {
		switch key {
		case "active":
			ui.Column().Style(s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
				if snap := br.snap(); snap != nil && snap.View.SteerNote != "" {
					note := snap.View.SteerNote
					ui.Text(note).Style(s.FontSize(fontCaption),
						s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				}
				ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
					s.Width(s.Fill)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						field.input(tk, "给运行中子代理发消息",
							"补充/纠正,送达后下一步读到…",
							func(v string) { u.subagentDraft = v }, br.inv)
					})
					rkit.Button(tk, "发送", rkit.BtnPrimary, func() {
						text := strings.TrimSpace(u.subagentDraft)
						if text == "" {
							return
						}
						delivery, err := u.App.SteerSubagent(u.subagentSessionID,
							u.subagentTurn, u.subagentToolID, text)
						if err != nil {
							br.toastError("发送失败,未送达", err.Error())
							br.inv()
							return
						}
						u.subagentDraft = ""
						if br.hostCtx != nil {
							title := "已送达子会话,下一步读到"
							if delivery == "queued" {
								title = "已排入,子代理启动后送达"
							}
							hostui.ShowToast(br.hostCtx, hostui.ToastProps{
								Title: title, Type: hostui.ToastSuccess,
							})
						}
						br.inv()
					})
					rkit.Button(tk, "停止子代理", rkit.BtnOutline, func() {
						if _, err := u.App.StopSubagent(u.subagentSessionID,
							u.subagentTurn, u.subagentToolID); err != nil {
							br.toastError("停止子代理失败", err.Error())
						}
						br.inv()
					})
				})
			})
		case "parent-running", "no-send":
			note := "主轮正在执行，续聊需等主轮结束（防与主轮续派同一子会话并发）。"
			if key == "no-send" {
				note = "这个子任务没有子会话 id，不能续聊；可在主对话里重新派发。"
			}
			ui.Row().Style(s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Width(s.Fill)).Children(func() {
				ui.Text(note).Style(s.FontSize(fontCaption),
					s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		default:
			ui.Row().Style(s.NoShrink(true),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					field.input(tk, "子会话续聊",
						"继续发消息给这个 subagent…",
						func(v string) { u.subagentDraft = v }, br.inv)
				})
				rkit.Button(tk, "发送", rkit.BtnPrimary, func() {
					text := strings.TrimSpace(u.subagentDraft)
					if text == "" {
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
	})
}

func (br *subagentBridge) snap() *subagentSnapshot { return br.Snap.Peek() }

// toastError 经 宿主帧发错误 toast(反馈层仍在 旧对账)。
func (br *subagentBridge) toastError(title, desc string) {
	if br.hostCtx != nil {
		hostui.ShowToast(br.hostCtx, hostui.ToastProps{
			Title: title, Description: desc, Type: hostui.ToastError,
		})
	}
}
