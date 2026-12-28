package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// toolIcon 按工具名选一个近似图标（不认识的工具用扳手）。
func toolIcon(name string) func() *ui.SVG {
	switch {
	case strings.HasPrefix(name, "image") || strings.Contains(name, "screenshot"):
		return lucide.Image
	case strings.Contains(name, "read") || strings.Contains(name, "search") || strings.Contains(name, "list"):
		return lucide.FileText
	case strings.Contains(name, "edit") || strings.Contains(name, "write"):
		return lucide.Pencil
	default:
		return lucide.Wrench
	}
}

// ---- 聊天页 ----

// chatScreen 由 view 按 currentChat 的 sessionID 键控挂载：传入的 st 在子树生命周期内固定。
func (a *app) chatScreen(st *chatState) {
	ui.Column().Style(fillStyle).Children(func() {
		a.chatHeader(st)
		a.noticeBars(st)
		a.pendingArea(st)
		kit.Separator()
		a.chatMessageViewport(st)
		kit.Separator()
		a.composer(st)
	})
}

// chatMessageViewport 用 ZStack 承载消息列表与悬浮层：悬浮的计划与当前会话用量放在
// Position(Absolute) 的子树里（脱离正常文档流），因此输入框与消息视口尺寸完全不变。
// 消息分页渲染（只渲染最近 N 条，顶部「加载更早消息」扩页）；上滑读历史时
// 右下出现「回到底部」；横屏时计划/用量收成一行摘要，点开才展开完整卡片。
func (a *app) chatMessageViewport(st *chatState) {
	planItems := ui.NewMemoFunc(func() []*chatMessage {
		if m := latestPlanMessage(st.messages.Get()); m != nil {
			return []*chatMessage{m}
		}
		return nil
	}, func(x, y []*chatMessage) bool {
		return len(x) == len(y) && (len(x) == 0 || x[0] == y[0])
	})
	usage := ui.NewMemoFunc(func() *usageView { return latestSessionUsage(st.messages.Get()) },
		func(x, y *usageView) bool { return x == y })
	visible := ui.NewMemoFunc(func() []*chatMessage {
		msgs := st.messages.Get()
		if limit := st.msgLimit.Get(); len(msgs) > limit {
			return msgs[len(msgs)-limit:]
		}
		return msgs
	}, nil)
	size := ui.Current().Size()
	landscape := func() bool {
		sz := size.Get()
		return sz.Width > sz.Height && sz.Height > 0 && sz.Height < 560
	}
	summaryMode := func() bool {
		return landscape() && !st.metaExpanded.Get() &&
			(len(planItems.Get()) > 0 || usage.Get() != nil)
	}
	farFromBottom := func() bool { return st.scroll.MaxY()-st.scroll.Y() > 240 }
	inset := func() float32 {
		base := floatingBottomInset(planItems.Get(), usage.Get(), st.usageOpen.Get())
		if summaryMode() {
			base = 44 + 18
		}
		if farFromBottom() {
			base += 50 // 「回到底部」按钮行高 + 间距
		}
		return base
	}

	ui.ZStack().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
		ui.ScrollView().FollowEnd().TrackScroll(st.scroll).
			Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Style(s.Dynamic(func() s.Attr {
				return s.Padding(12, 14, inset(), 14)
			})).Children(func() {
				ui.Show(func() bool { return st.loading.Get() && len(st.messages.Get()) == 0 }, func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
						kit.SpinnerWith(kit.Small, "加载中", s.Size(16))
						ui.Text("正在加载历史…").Style(mutedText)
					})
				})
				ui.Show(func() bool { return !st.loading.Get() && len(st.messages.Get()) == 0 }, func() {
					kit.EmptyState("开始对话", kit.NoticeOptions{Description: "在下方输入消息开始对话。"})
				})
				ui.Show(func() bool { return len(st.messages.Get()) > st.msgLimit.Get() }, func() {
					kit.Button(func() string {
						return fmt.Sprintf("加载更早消息（还有 %d 条）", len(st.messages.Get())-st.msgLimit.Get())
					}, kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
						Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.TextColor(s.Palette.Accent)},
					}}).OnClick(func() { st.msgLimit.Set(st.msgLimit.Peek() + messagePageSize) })
				})
				ui.For(visible, func(m *chatMessage) int { return m.id }, func(m *chatMessage) {
					a.messageRow(st, m)
				})
				ui.Show(func() bool { return strings.TrimSpace(st.err.Get()) != "" }, func() {
					kit.Alert(st.err, kit.NoticeOptions{Tone: kit.ErrorTone})
				})
			})
		})

		// 贴输入框上沿的悬浮层：无交互容器的空白处命中测试自动穿透给下面的消息列表。
		ui.Column().Style(s.Position(s.Absolute), s.Left(12), s.Right(12), s.Bottom(8), s.Gap(6)).Children(func() {
			// 上滑读历史后回到底部：距底部超过一屏左右才出现，悬浮卡上方右侧。
			ui.Show(farFromBottom, func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
					// 纯图标圆形钮：文字胶囊占消息区宽度且与悬浮卡抢视线，
					// 语义靠无障碍 Label「回到底部」保留，触控仍 44×44。
					ui.Box().Style(s.Width(44), s.Height(44),
						s.Radius(22), s.Background(s.Palette.Surface), s.BorderWidth(1),
						s.BorderColor(s.Palette.Border), floatingCardShadow,
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Pressed(s.Background(s.Palette.SurfacePressed))).
						Role(ui.RoleButton).Label("回到底部").
						OnClick(func() { st.scroll.ScrollTo(0, math.MaxFloat32, ui.Smooth) }).Children(func() {
						ui.Icon(lucide.ArrowDown()).Style(s.Size(18), s.TextColor(s.Palette.Accent))
					})
				})
			})
			ui.Show(summaryMode, func() {
				a.floatingMetaSummary(st, planItems, usage)
			}, func() {
				ui.For(planItems, func(m *chatMessage) int { return m.id }, func(m *chatMessage) {
					a.floatingPlanCard(m)
				})
				ui.Show(func() bool { return usage.Get() != nil }, func() {
					a.floatingUsageCard(st, usage)
				})
			})
		})
	})
}

// floatingMetaSummary 是横屏下计划+用量的一行摘要：高度受限时不让两张
// 悬浮卡占掉大半消息区；点摘要展开完整卡片。
func (a *app) floatingMetaSummary(st *chatState, planItems *ui.Memo[[]*chatMessage], usage *ui.Memo[*usageView]) {
	bar := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 11), s.Gap(7), s.Align(s.Center),
		s.Radius(14), s.Background(s.Palette.Surface), s.BorderWidth(1),
		s.BorderColor(s.Palette.Border), floatingCardShadow, s.Cursor(s.CursorPointer),
		s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label("展开计划与用量").
		OnClick(func() { st.metaExpanded.Set(true) })
	bar.Children(func() {
		ui.Icon(lucide.ListChecks()).Style(s.Size(15), s.TextColor(s.Palette.Accent), s.Shrink(0))
		ui.Text(func() string {
			var parts []string
			if plans := planItems.Get(); len(plans) > 0 {
				m := plans[0]
				steps := m.planSteps.Get()
				done := 0
				for _, step := range steps {
					if step.status.Get() == "completed" {
						done++
					}
				}
				title := strings.TrimSpace(m.planTitle.Get())
				if title == "" {
					title = "任务计划"
				}
				parts = append(parts, fmt.Sprintf("%s %d/%d", title, done, len(steps)))
			}
			if u := usage.Get(); u != nil {
				parts = append(parts, u.line())
				if cl := u.contextLine(); cl != "" {
					parts = append(parts, cl)
				}
			}
			return strings.Join(parts, " · ")
		}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		ui.Icon(lucide.ChevronUp()).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
	})
}

func latestPlanMessage(messages []*chatMessage) *chatMessage {
	for i := len(messages) - 1; i >= 0; i-- {
		if m := messages[i]; m != nil && m.planShown.Get() {
			return m
		}
	}
	return nil
}

func latestSessionUsage(messages []*chatMessage) *usageView {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i] == nil {
			continue
		}
		if u := messages[i].usage.Get(); u != nil {
			return u
		}
	}
	return nil
}

// floatingBottomInset 只是滚动内容内部的底部留白（用于把最后一条消息滚到悬浮卡上方），
// 不是悬浮卡本身的布局占位；视口和输入框的位置高度均不受它影响。
func floatingBottomInset(plans []*chatMessage, u *usageView, usageOpen bool) float32 {
	hasPlan := len(plans) > 0 && plans[0] != nil
	if !hasPlan && u == nil {
		return 20
	}
	h := float32(0)
	if hasPlan {
		m := plans[0]
		if m.planOpen.Get() {
			body := float32(len(m.planSteps.Get()))*26 + 16
			if body > 150 {
				body = 150
			}
			h += 48 + body
		} else {
			h += 46
		}
	}
	if u != nil {
		if usageOpen && u.ContextWindow > 0 {
			h += 68
		} else {
			h += 46 // 收起为一行（44 触控行）或无上下文进度条
		}
	}
	if hasPlan && u != nil {
		h += 6
	}
	return h + 18
}

func (a *app) chatHeader(st *chatState) {
	ui.Row().Style(s.Padding(6, 10, 6, 8), s.Gap(4), s.Align(s.Center), s.Width(s.Fill), s.Shrink(0),
		s.Background(brandHeaderBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(brandHeaderBorder)).Children(func() {
		headerIconButton("返回", lucide.ArrowLeft, func() {
			// 离开会话先停听写，不在后台占麦克风；朗读一并停止。
			a.stopDictation()
			a.stopSpeech()
			a.screen.Set(int(screenHome))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(func() string {
				if t := strings.TrimSpace(st.title.Get()); t != "" {
					return t
				}
				return "对话"
			}).Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(brandHeaderFg), s.SingleLine(true))
			ui.Show(func() bool { return st.streaming.Get() }, func() {
				ui.Text("正在回复…").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(brandHeaderSubtitle))
			})
		})
		ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
			ui.Row().Style(s.Gap(5), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Size(7, 7), s.Radius(999), s.Background(s.Palette.Success), s.Shrink(0))
				ui.Text(func() string { return st.statusText("在线") }).
					Style(s.FontSize(11.5), s.TextColor(brandHeaderSubtitle), s.MaxWidth(160), s.SingleLine(true))
			})
		}, func() {
			ui.Row().Style(s.Gap(5), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Size(7, 7), s.Radius(999), s.Background(s.Palette.TextMuted), s.Shrink(0))
				ui.Text(func() string { return st.statusText("离线") }).
					Style(s.FontSize(11.5), s.TextColor(brandHeaderSubtitle), s.MaxWidth(160), s.SingleLine(true))
			})
		})
	})
}

// noticeBars 展示会话注记（审批/提问超时取消等）：内联条 + 关闭按钮，
// 不随过程折叠隐藏，用户回到会话时一定能看到发生了什么。
func (a *app) noticeBars(st *chatState) {
	ui.Show(func() bool { return len(st.notices.Get()) > 0 }, func() {
		ui.Column().Style(s.Padding(8, 14, 0, 14), s.Gap(6), s.Width(s.Fill)).Children(func() {
			ui.For(st.notices, func(n string) string { return n }, func(n string) {
				ui.Row().Style(s.Width(s.Fill), s.Padding(4, 4, 4, 12), s.Gap(6), s.Align(s.Center), s.Radius(12),
					s.Background(warningSoftBg), s.BorderWidth(1), s.BorderColor(warningSoftBorder)).Children(func() {
					ui.Icon(lucide.Clock()).Style(s.Size(14), s.TextColor(s.Palette.Warning), s.Shrink(0))
					ui.Text(n).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.LineHeight(1.4),
						s.Grow(1), s.MinWidth(0))
					ui.Box().Style(s.Size(44, 44), s.Radius(10), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
						s.Cursor(s.CursorPointer), s.Pressed(s.Background(s.Palette.SurfacePressed))).
						Role(ui.RoleButton).Label("关闭注记").OnClick(func() { st.dismissNotice(n) }).Children(func() {
						ui.Icon(lucide.X()).Style(s.Size(15), s.TextColor(s.Palette.TextMuted))
					})
				})
			})
		})
	})
}

// pendingArea 只展示属于当前聊天会话的请求；其他会话的请求收敛为一条跳转横幅，
// 避免用户在会话 B 里看到并误点会话 A 的「允许一次」。内容过高时内部滚动，不挤没消息区。
func (a *app) pendingArea(st *chatState) {
	perms := ui.NewMemoFunc(func() []*permissionPrompt { return a.permissionsFor(st.sessionID) }, nil)
	asks := ui.NewMemoFunc(func() []*askPrompt { return a.asksFor(st.sessionID) }, nil)
	ui.Show(func() bool {
		return len(perms.Get())+len(asks.Get()) > 0 || a.otherPendingCount(st.sessionID) > 0
	}, func() {
		ui.Column().Style(s.Padding(10, 14, 6, 14), s.Gap(8), s.Width(s.Fill)).Children(func() {
			ui.Show(func() bool { return a.otherPendingCount(st.sessionID) > 0 }, func() {
				bar := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(8, 12), s.Gap(8), s.Align(s.Center),
					s.Radius(12), s.Background(warningSoftBg), s.Cursor(s.CursorPointer),
					s.Pressed(s.Background(s.Palette.SurfacePressed))).
					Role(ui.RoleButton).Label("处理其他会话的待确认事项").
					OnClick(func() { a.openOtherPending(st.sessionID) })
				bar.Children(func() {
					ui.Icon(lucide.BellRing()).Style(s.Size(15), s.TextColor(s.Palette.Warning), s.Shrink(0))
					ui.Text(func() string {
						return fmt.Sprintf("其他会话还有 %d 项待确认，点此前往", a.otherPendingCount(st.sessionID))
					}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					ui.Icon(lucide.ChevronRight()).Style(s.Size(15), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
				})
			})
			ui.Show(func() bool { return len(perms.Get())+len(asks.Get()) > 0 }, func() {
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(500), s.Shrink(0)).Children(func() {
					ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
						ui.For(perms, func(p *permissionPrompt) *permissionPrompt { return p }, func(p *permissionPrompt) {
							a.permissionCard(p)
						})
						ui.For(asks, func(p *askPrompt) *askPrompt { return p }, func(p *askPrompt) {
							a.askCard(p)
						})
					})
				})
			})
		})
	})
}

func (a *app) permissionCard(p *permissionPrompt) {
	opts := permissionOptions(p.req)
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Radius(16), s.BorderWidth(1),
		s.Background(warningSoftBg), s.BorderColor(warningSoftBorder)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(lucide.ShieldCheck()).Style(s.Size(15), s.TextColor(s.Palette.Warning), s.Shrink(0))
			ui.Text("需要审批").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Warning))
			ui.Text(func() string { return "· " + remainingText(p.deadline, a.clock.Get()) }).
				Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Warning))
			ui.Spacer()
			if tool := strings.TrimSpace(p.req.Tool); tool != "" {
				kit.BadgeWith(tool, kit.BadgeOptions{Tone: kit.BadgeNeutral, Size: kit.Small, Pill: true})
			}
		})
		title := strings.TrimSpace(p.req.Title)
		if title == "" {
			title = strings.TrimSpace(p.req.Tool)
		}
		if title != "" {
			ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.LineHeight(1.35))
		}
		if d := strings.TrimSpace(p.req.Detail); d != "" {
			ui.Text(d).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
		}
		for i := 0; i < len(opts); i += 2 {
			i := i
			if i >= 2 {
				ui.Text("持久授权：会影响后续同类调用").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			}
			ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				a.permButton(p, opts[i])
				if i+1 < len(opts) {
					a.permButton(p, opts[i+1])
				}
			})
		}
	})
}

func (a *app) permButton(p *permissionPrompt, o permOption) {
	variant := kit.Secondary
	// 只给「允许一次」填色主按钮；「拒绝一次」保持描边。
	// 「始终允许 / 始终拒绝」都是影响后续所有调用的持久决定，统一降为文字按钮，
	// 避免高风险项在视觉上压过拒绝项或与一次性操作同样显眼。
	switch o.Kind {
	case control.OptionAllowOnce:
		variant = kit.Primary
	case control.OptionRejectOnce:
		variant = kit.Secondary
	default:
		variant = kit.Ghost
	}
	style := []s.Attr{s.Grow(1), s.MinHeight(44)}
	if variant == kit.Primary {
		style = primaryStyle(s.Grow(1), s.MinHeight(44))
	}
	kit.Button(o.Label, kit.ButtonOptions{Variant: variant, Override: kit.Override{
		Style: style,
	}}).OnClick(func() { a.resolvePermission(p, o.ID) })
}

// askCard 渲染 Agent 的提问表单（单选/多选/自由文本）。
// 多题参照桌面端 AskForm 一题一屏：进度「第 N / M 题」、上一题/下一题分页、
// 最后一题才提交；已答状态存在各题信号里，来回翻页保留、可回改。
// 仍是聊天页内联卡（弹窗深度 0），按钮触控高 44。
func (a *app) askCard(p *askPrompt) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10), s.Radius(16), s.BorderWidth(1),
		s.Background(infoSoftBg), s.BorderColor(infoSoftBorder)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(lucide.CircleHelp()).Style(s.Size(15), s.TextColor(s.Palette.Accent), s.Shrink(0))
			ui.Text("A哒 想问你").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
			ui.Text(func() string { return "· " + remainingText(p.deadline, a.clock.Get()) }).
				Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
			ui.Spacer()
			if len(p.questions) > 1 {
				ui.Text(func() string {
					return fmt.Sprintf("第 %d / %d 题", p.stepIndex()+1, len(p.questions))
				}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			}
		})
		for qi, q := range p.questions {
			qi, q := qi, q
			ui.Show(func() bool { return p.stepIndex() == qi }, func() {
				ui.Column().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ui.Spacer()
						ui.Text(askModeLabel(q)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
					ui.Text(q.Question).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.LineHeight(1.45))
					if len(q.Options) > 0 {
						ui.Column().Style(s.Gap(5), s.Width(s.Fill)).Children(func() {
							for _, o := range q.Options {
								o := o
								a.askOptionRow(q, o)
							}
						})
					}
					if q.AllowFreeText {
						kit.TextInput(q.text, kit.InputOptions{
							Label:       q.freeLabel(),
							Placeholder: q.freePlaceholder(),
							Style:       []s.Attr{s.Width(s.Fill)},
						})
					}
				})
			})
		}
		// 当前题未答就点下一题/提交：原地提示，答上后自动消失（与桌面端同口径）。
		ui.Show(func() bool {
			q := p.currentQuestion()
			return p.errorSignal().Get() && q != nil && !q.answered()
		}, func() {
			ui.Text(func() string { return askErrorText(p.currentQuestion()) }).
				Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Warning), s.LineHeight(1.4))
		})
		ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
			kit.Button("跳过", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
				Style: []s.Attr{s.Width(64), s.Shrink(0), s.MinHeight(44)},
			}}).OnClick(func() { a.skipAsk(p) })
			ui.Show(func() bool { return p.stepIndex() > 0 }, func() {
				kit.Button("上一题", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
					Style: []s.Attr{s.Width(88), s.Shrink(0), s.MinHeight(44)},
				}}).OnClick(func() { p.prevAsk() })
			})
			ui.Show(func() bool { return !p.isLast() }, func() {
				kit.Button("下一题", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
					Style: primaryStyle(s.Grow(1), s.MinHeight(44)),
				}}).OnClick(func() { p.nextAsk() })
			})
			ui.Show(func() bool { return p.isLast() }, func() {
				kit.Button("提交", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
					Style: primaryStyle(s.Grow(1), s.MinHeight(44)),
				}}).OnClick(func() { a.submitAsk(p) })
			})
		})
		ui.Text("「跳过」会取消本次提问并返回给 Agent，不会提交当前选择。").
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.4))
	})
}

func askModeLabel(q *askQuestionView) string {
	if len(q.Options) == 0 {
		return "自由回答"
	}
	if q.Multiple {
		return "可多选"
	}
	return "单选"
}

func (a *app) askOptionRow(q *askQuestionView, o askOptionView) {
	tokens := kit.CurrentTokens()
	role := ui.RoleRadio
	if q.Multiple {
		role = ui.RoleCheckBox
	}
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(46), s.Padding(9, 11), s.Gap(9), s.Align(s.Center), s.Radius(10),
		s.BorderWidth(1), s.Cursor(s.CursorPointer), s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			if q.selected(o.ID) {
				return s.Of(s.Background(t.AccentSubtle), s.BorderColor(t.Accent))
			}
			return s.Of(s.Background(t.Surface), s.BorderColor(t.Border))
		})).
		Role(role).Label("选项 " + o.Label).Checked(func() bool { return q.selected(o.ID) }).
		OnClick(func() { q.toggle(o.ID) }).Children(func() {
		ui.Box().Style(s.Size(18, 18), s.BorderWidth(1.5), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				radius := float32(9)
				if q.Multiple {
					radius = 5
				}
				if q.selected(o.ID) {
					return s.Of(s.Radius(radius), s.Background(t.Accent), s.BorderColor(t.Accent))
				}
				return s.Of(s.Radius(radius), s.Background(s.Transparent), s.BorderColor(t.BorderStrong))
			})).Children(func() {
			ui.Show(func() bool { return q.selected(o.ID) }, func() {
				if q.Multiple {
					ui.Icon(lucide.Check()).Style(s.Size(12), s.TextColor(s.Palette.AccentText))
				} else {
					ui.Box().Style(s.Size(6, 6), s.Radius(3), s.Background(s.Palette.AccentText))
				}
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(o.Label).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.LineHeight(1.35))
			if o.Description != "" {
				ui.Text(o.Description).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(2), s.LineHeight(1.35))
			}
		})
	})
}

// ---- 消息 ----

func (a *app) messageRow(st *chatState, m *chatMessage) {
	if m.mine {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				ui.Column().Style(s.MaxWidth(s.Percent(82)), s.Padding(10, 14), s.Radius(18),
					s.Background(s.Palette.Accent)).Style(s.Dynamic(func() s.Attr {
					if m.queued.Get() {
						return s.Opacity(.65)
					}
					return s.Opacity(1)
				})).Children(func() {
					ui.Text(m.text).Style(s.FontSize(14), s.LineHeight(1.5), s.TextColor(s.Palette.AccentText))
				})
			})
			// 离线待发送标记 + 撤销（连上自动发，发送前可撤）。
			ui.Show(func() bool { return m.queued.Get() }, func() {
				ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Icon(lucide.Clock()).Style(s.Size(12), s.TextColor(s.Palette.TextMuted))
					ui.Text("待发送 · 连上后自动发送").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					chipButton("撤销待发送", func() string { return "撤销" }, func() { a.undoQueued(m.queuedID) })
				})
			})
		})
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		// 运行中：过程（注记 / 思考 / 工具）按事件顺序实时展开；计划固定在输入框上方悬浮显示。
		ui.Show(func() bool { return !m.done.Get() }, func() {
			a.notesBlock(m)
			a.blocksBlock(m, nil)
		})
		// 已完成：过程折成一行摘要；点开才展开过程，最终报告始终单独展示。
		ui.Show(func() bool { return m.done.Get() && hasCollapsibleProcess(m) }, func() {
			a.processSummaryRow(m)
			ui.Show(func() bool { return m.processOpen.Get() }, func() {
				a.notesBlock(m)
				a.blocksBlock(m, finalTextBlock(m))
			})
		})
		// 还没有任何内容时显示等待占位。
		ui.Show(func() bool {
			return !m.done.Get() && strings.TrimSpace(m.text.Get()) == "" && !hasActivity(m)
		}, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				kit.SpinnerWith(kit.Small, "思考中", s.Size(14))
				ui.Text("A哒 正在思考…").Style(mutedText)
			})
		})
		ui.Show(func() bool { return m.failed.Get() }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.CircleAlert()).Style(s.Size(14), s.TextColor(s.Palette.Danger))
				ui.Text("发送失败").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
			})
		})
		// 已中断但没有可折叠过程（只有一段正文）时摘要行不出现，这里单独标出。
		ui.Show(func() bool { return m.interrupted.Get() && !hasCollapsibleProcess(m) }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.CircleAlert()).Style(s.Size(14), s.TextColor(s.Palette.Danger))
				ui.Text("本轮已中断").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
			})
		})
		a.finalReport(m)
		a.reportBlock(m)
		a.messageActions(st, m)
	})
}

func hasActivity(m *chatMessage) bool {
	return len(m.blocks.Get()) > 0 || strings.TrimSpace(m.reasoning.Get()) != "" || len(m.tools.Get()) > 0 ||
		strings.TrimSpace(m.planTitle.Get()) != "" || m.planShown.Get()
}

func (a *app) notesBlock(m *chatMessage) {
	ui.Show(func() bool { return len(m.notes.Get()) > 0 }, func() {
		ui.Column().Style(s.Gap(2), s.Width(s.Fill)).Children(func() {
			ui.For(m.notes, func(n *noteView) string { return n.key }, func(n *noteView) {
				ui.Text(n.text).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
			})
		})
	})
}

// processSummaryRow 是过程收起后的那一行：状态 + 思考段数 + 工具次数 + 计划进度；
// 点击在「展开过程 / 收起过程」间切换。最终报告在这行下面独立展示。
func (a *app) processSummaryRow(m *chatMessage) {
	open := func() bool { return m.processOpen.Get() }
	row := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 2), s.Gap(7), s.Align(s.Center),
		s.Radius(10), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label(func() string {
		if open() {
			return "收起过程"
		}
		return "展开过程"
	}).OnClick(func() { m.processOpen.Set(!m.processOpen.Get()) })
	row.Children(func() {
		ui.Show(func() bool { return m.failed.Get() || m.interrupted.Get() }, func() {
			ui.Icon(lucide.CircleAlert()).Style(s.Size(15), s.TextColor(s.Palette.Danger), s.Shrink(0))
		}, func() {
			ui.Icon(lucide.CircleCheck()).Style(s.Size(15), s.TextColor(s.Palette.Success), s.Shrink(0))
		})
		ui.Text(func() string { return processSummaryText(m) }).
			Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		ui.Text(func() string {
			if open() {
				return "收起过程"
			}
			return "展开过程"
		}).Style(s.FontSize(11.5), s.TextColor(s.Palette.Accent), s.Shrink(0))
	})
}

// finalReport 是完成后的最终报告：只取最后一段非空正文；过程折叠后仍始终展示。
// DynamicOn 按「done + 最终块身份 + m.text 是否非空」重建：done 先到、
// 正文块后到的迟到事件下，Show 主体只跑一次会把报告冻结成空/旧块；
// 同一块内文字继续增长不重建，markdownBody 的信号绑定自己跟随。
func (a *app) finalReport(m *chatMessage) {
	type finalKey struct {
		done    bool
		blk     *chatBlock
		hasText bool
	}
	ui.DynamicOn(func() finalKey {
		return finalKey{
			done:    m.done.Get(),
			blk:     finalTextBlock(m),
			hasText: strings.TrimSpace(m.text.Get()) != "",
		}
	}, func(k finalKey) {
		if !k.done {
			return
		}
		if k.blk != nil {
			markdownBody(k.blk.text, m.done)
			return
		}
		if k.hasText {
			markdownBody(m.text, m.done)
		}
	})
}

// blocksBlock 按真实事件顺序画思考、工具与正文：桌面端每个步骤的思考
// 与工具交替出现时，手机端也保持同样的顺序，而不是把全轮思考合成最上面
// 的一块、再把所有工具铺在下面。
func (a *app) blocksBlock(m *chatMessage, skip *chatBlock) {
	ui.Show(func() bool { return len(m.blocks.Get()) > 0 }, func() {
		ui.Column().Style(s.Gap(2), s.Width(s.Fill)).Children(func() {
			ui.For(m.blocks, func(b *chatBlock) string { return b.key }, func(b *chatBlock) {
				if b == skip {
					return
				}
				switch b.kind {
				case "reasoning":
					a.reasoningBlock(m, b)
				case "text":
					ui.Show(func() bool { return strings.TrimSpace(b.text.Get()) != "" }, func() {
						markdownBody(b.text, m.done)
					})
				case "tool":
					if b.tool != nil {
						a.toolCard(m, b.tool)
					}
				}
			})
		})
	})
}

// reasoningBlock 是可折叠的思考过程卡：每个步骤一块，结束时显示字数并
// 清掉 spinner（done 是块级信号，不再依赖整轮消息的 m.done）。
func (a *app) reasoningBlock(m *chatMessage, b *chatBlock) {
	ui.Show(func() bool { return strings.TrimSpace(b.text.Get()) != "" }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			head := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 2), s.Gap(7), s.Align(s.Center),
				s.Radius(10), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label("展开思考过程").
				OnClick(func() { b.open.Set(!b.open.Get()) })
			head.Children(func() {
				ui.Icon(lucide.Brain()).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
				ui.Text("思考过程").Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				ui.Show(func() bool { return !b.done.Get() }, func() {
					kit.SpinnerWith(kit.Small, "", s.Size(12))
				})
				ui.Text(func() string {
					if b.done.Get() {
						return fmt.Sprintf("已思考 · %d 字", runeLen(strings.TrimSpace(b.text.Get())))
					}
					return "思考中…"
				}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				ui.Spacer()
				ui.Text(func() string {
					if b.open.Get() {
						return "收起"
					}
					return "展开"
				}).Style(s.FontSize(11.5), s.TextColor(s.Palette.Accent))
			})
			ui.Show(func() bool { return b.open.Get() }, func() {
				ui.Text(b.text).Style(s.Width(s.Fill), s.Padding(10), s.Radius(12), s.Background(thinkingBg),
					s.FontSize(12), s.LineHeight(1.6), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

// floatingPlanCard 是固定在输入框上方的当前会话任务计划悬浮卡：用实底 Surface +
// 轻投影从消息流上「浮」起来；展开步骤过多时内部滚动，不盖住整屏。
func (a *app) floatingPlanCard(m *chatMessage) {
	ui.Column().Style(s.Width(s.Fill), s.Radius(14), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), floatingCardShadow).Children(func() {
		head := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 11), s.Gap(7), s.Align(s.Center),
			s.Radius(14), s.Cursor(s.CursorPointer), s.Pressed(s.Background(s.Palette.SurfacePressed))).
			Role(ui.RoleButton).Label(func() string {
			if m.planOpen.Get() {
				return "收起任务计划"
			}
			return "展开任务计划"
		}).OnClick(func() { m.planOpen.Set(!m.planOpen.Peek()) })
		head.Children(func() {
			ui.Icon(lucide.ListChecks()).Style(s.Size(15), s.TextColor(s.Palette.Accent), s.Shrink(0))
			ui.Text(func() string {
				if t := strings.TrimSpace(m.planTitle.Get()); t != "" {
					return "任务计划 · " + t
				}
				return "任务计划"
			}).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.MinWidth(0), s.SingleLine(true))
			ui.Spacer()
			ui.Text(func() string {
				steps := m.planSteps.Get()
				done := 0
				for _, st := range steps {
					if st.status.Get() == "completed" {
						done++
					}
				}
				return fmt.Sprintf("%d / %d", done, len(steps))
			}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
			ui.Icon(func() *ui.SVG {
				if m.planOpen.Get() {
					return lucide.ChevronDown()
				}
				return lucide.ChevronUp()
			}).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		})
		ui.Show(func() bool { return m.planOpen.Get() }, func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(150), s.Shrink(0)).Children(func() {
				ui.Column().Style(s.Padding(0, 11, 10, 11), s.Gap(6), s.Width(s.Fill)).Children(func() {
					ui.For(m.planSteps, func(st *planStep) string { return st.key }, func(st *planStep) {
						a.planStepRow(st)
					})
				})
			})
		})
	})
}

func (a *app) planStepRow(st *planStep) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return st.status.Get() == "completed" }, func() {
			ui.Icon(lucide.CircleCheck()).Style(s.Size(14), s.TextColor(s.Palette.Success), s.Shrink(0))
		}, func() {
			ui.Show(func() bool { return st.status.Get() == "in_progress" }, func() {
				ui.Box().Style(s.Size(14, 14), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
					ui.Box().Style(s.Size(6, 6), s.Radius(3), s.Background(s.Palette.Accent))
				})
			}, func() {
				ui.Box().Style(s.Size(14, 14), s.Radius(7), s.BorderWidth(1.5), s.BorderColor(s.Palette.BorderStrong), s.Shrink(0))
			})
		})
		ui.Text(st.content).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.LineHeight(1.4)).
			Style(s.Dynamic(func() s.Attr {
				t := kit.CurrentTokens()()
				if st.status.Get() == "completed" {
					return s.TextColor(t.TextMuted)
				}
				return s.TextColor(t.Foreground)
			}))
	})
}

// toolCard 是一次工具调用：头部（名称/摘要/状态）+ 展开后的参数、结果与图片。
func (a *app) toolCard(m *chatMessage, t *toolCallView) {
	open := func() bool { return m.toolsOpen.Get() == t.id }
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		head := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 2), s.Gap(7), s.Align(s.Center),
			s.Radius(10), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
			s.Pressed(s.Background(s.Palette.SurfacePressed))).
			Role(ui.RoleButton).Label("工具 " + t.name).
			OnClick(func() {
				if open() {
					m.toolsOpen.Set("")
				} else {
					m.toolsOpen.Set(t.id)
				}
			})
		head.Children(func() {
			ui.Icon(toolIcon(t.name)()).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(t.name).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true))
					ui.Box().Style(s.Size(6, 6), s.Radius(3), s.Shrink(0)).Style(s.Dynamic(func() s.Attr {
						tk := kit.CurrentTokens()()
						switch t.status.Get() {
						case "running":
							return s.Background(tk.Accent)
						case "ok":
							return s.Background(tk.Success)
						default:
							return s.Background(tk.Danger)
						}
					}))
					ui.Text(func() string {
						switch t.status.Get() {
						case "running":
							return "运行中"
						case "ok":
							return "完成"
						default:
							return "失败"
						}
					}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				})
				ui.Text(t.summary).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
			ui.Text(func() string {
				if open() {
					return "收起"
				}
				return "展开"
			}).Style(s.FontSize(11.5), s.TextColor(s.Palette.Accent), s.Shrink(0))
		})
		ui.Show(open, func() {
			ui.Column().Style(s.Padding(0, 2, 2, 2), s.Gap(6), s.Width(s.Fill)).Children(func() {
				if t.args != "" {
					ui.Text("参数").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
					ui.Text(formatToolPayload(t.args)).Style(s.Width(s.Fill), s.Padding(10), s.Radius(10), s.Background(thinkingBg),
						s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
				}
				ui.Show(func() bool { return strings.TrimSpace(t.result.Get()) != "" }, func() {
					ui.Text("结果").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
					ui.Text(func() string { return formatToolPayload(t.result.Get()) }).Style(s.Width(s.Fill), s.Padding(10), s.Radius(10), s.Background(thinkingBg),
						s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
				})
				// Dynamic 跟随 images 信号重建缩略图行：工具结果分批
				// 追加图片时 Show 主体只跑一次，后到的图不会补缩略图。
				ui.Dynamic(func() {
					imgs := t.images.Get()
					if len(imgs) == 0 {
						return
					}
					ui.Row().Style(s.Gap(6), s.Wrap(true), s.Width(s.Fill)).Children(func() {
						for _, img := range imgs {
							a.toolImageThumb(img)
						}
					})
				})
			})
		})
	})
}

// toolImageThumb 是工具结果里的图片缩略图，点击弹全屏预览。
func (a *app) toolImageThumb(img *toolImage) {
	if img == nil || img.bmp == nil {
		return
	}
	box := ui.Box().Style(s.Width(s.Fill), s.MaxWidth(260), s.Height(160), s.Radius(10), s.Overflow(s.Clip),
		s.Cursor(s.CursorZoomIn), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
		Role(ui.RoleButton).Label("预览图片").OnClick(func() { a.previewImage(img) })
	box.Children(func() {
		ui.Image(img.bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

// previewImage 打开图片预览并重置缩放/平移；覆盖层互斥：打开预览时
// 关闭抽屉，保证弹窗深度 ≤1。
func (a *app) previewImage(img *toolImage) {
	if img == nil || img.bmp == nil {
		return
	}
	a.drawerOpen.Set(false)
	a.botEditorOpen.Set(false)
	a.preview.Set(img)
	a.resetPreviewZoom()
	a.previewOpen.Set(true)
}

// formatToolPayload 把完整 JSON 对象/数组缩进格式化；普通文本或被截断的 JSON 原样返回，
// 避免为了美化而破坏工具输出里的数字精度或字段顺序。
func formatToolPayload(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return raw
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
		return raw
	}
	return buf.String()
}

var floatingCardShadow = s.Shadow(s.BoxShadow{
	Y: 4, Blur: 16, Color: s.LightDark(s.RGBA(0, 0, 0, .10), s.RGBA(0, 0, 0, .36)),
})

// floatingUsageCard 是当前会话最近一次用量（模型/token/缓存 + 上下文占比）的悬浮摘要，
// 紧贴输入框上方，随会话最新 usage 事件实时更新，不随历史消息滚动。
// 点标题行可收起为一行（只剩模型/token/上下文百分比），再点展开进度条。
func (a *app) floatingUsageCard(st *chatState, usage *ui.Memo[*usageView]) {
	ui.Column().Style(s.Width(s.Fill), s.Radius(14), s.Padding(0, 11, 8, 11), s.Gap(6),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(borderSubtleInk),
		floatingCardShadow).Children(func() {
		head := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Gap(8), s.Align(s.Center),
			s.Radius(14), s.Cursor(s.CursorPointer), s.Pressed(s.Background(s.Palette.SurfacePressed))).
			Role(ui.RoleButton).Label(func() string {
			if st.usageOpen.Get() {
				return "收起用量"
			}
			return "展开用量"
		}).OnClick(func() { st.usageOpen.Set(!st.usageOpen.Peek()) })
		head.Children(func() {
			ui.Icon(lucide.Gauge()).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
			ui.Text(func() string {
				if u := usage.Get(); u != nil {
					return u.line()
				}
				return ""
			}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Show(func() bool {
				u := usage.Get()
				return u != nil && u.contextLine() != ""
			}, func() {
				ui.Text(func() string {
					if u := usage.Get(); u != nil {
						return u.contextLine()
					}
					return ""
				}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.Shrink(0))
			})
			ui.Icon(func() *ui.SVG {
				if st.usageOpen.Get() {
					return lucide.ChevronDown()
				}
				return lucide.ChevronUp()
			}).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		})
		ui.Show(func() bool {
			u := usage.Get()
			return st.usageOpen.Get() && u != nil && u.ContextWindow > 0
		}, func() {
			kit.Progress(func() float64 {
				u := usage.Get()
				if u == nil || u.ContextWindow <= 0 {
					return 0
				}
				return float64(u.ContextUsed) / float64(u.ContextWindow)
			}, "当前会话上下文占用", s.Width(s.Fill), s.Height(4), s.Radius(2))
		})
	})
}

func (a *app) messageActions(st *chatState, m *chatMessage) {
	hasCopy := func() bool {
		return m.done.Get() && !m.failed.Get() && strings.TrimSpace(m.text.Get()) != ""
	}
	hasRetry := func() bool { return m.failed.Get() }
	// 朗读只在报告完成且 TTS 可用（移动端）时与复制并列展示。
	hasSpeech := func() bool { return hasCopy() && a.ttsAvailable() }
	isSpeechTarget := func() bool { return a.speechMsg.Get() == m }
	speechActive := func() bool {
		return isSpeechTarget() && a.speechMode.Get() == speechPlaying
	}
	ui.Show(func() bool { return hasCopy() || hasRetry() }, func() {
		ui.Column().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(hasCopy, func() {
					// 复制与朗读只展示图标，44 圆形浅底描边，触控目标不缩水。
					// 复制成功图标切为对勾，无声反馈；无障碍 Label 保持不变。
					messageIconButton(func() string {
						if m.copied.Get() {
							return "已复制"
						}
						return "复制回复"
					}, func() *ui.SVG {
						if m.copied.Get() {
							return lucide.Check()
						}
						return lucide.Copy()
					}, func() { a.copyMessage(m) })
				})
				ui.Show(func() bool { return hasSpeech() && !speechActive() }, func() {
					messageIconButton(func() string { return "朗读报告" }, lucide.Volume2,
						func() { a.toggleReadout(st, m) })
				})
				ui.Show(speechActive, func() {
					messageIconButton(func() string { return "停止朗读" }, lucide.Square, a.stopSpeech)
				})
				ui.Show(hasRetry, func() {
					chipButton("重试", func() string { return "重试" }, func() { a.retry(st) })
				})
			})
			ui.Show(func() bool {
				return isSpeechTarget() && a.speechMode.Get() == speechGuide
			}, func() { a.speechGuideBar() })
		})
	})
}

// messageIconButton 是消息末尾的 44 圆形图标钮：只展示图标，不显示文字，
// 动态 Label 仅用于读屏与测试，不渲染可见文本。
func messageIconButton(label func() string, icon func() *ui.SVG, onClick func()) {
	ui.Box().Style(s.MinWidth(44), s.MinHeight(44), s.Padding(0), s.Radius(22),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label(label).
		OnClick(onClick).Children(func() {
		ui.Icon(icon).Style(s.Size(16), s.TextColor(s.Palette.Accent))
	})
}

// speechGuideBar 是聚合朗读服务未配置令牌/地址时的内联引导条（页面内展开，
// 弹窗深度 0）：说明缺什么，给「去设置」与「关闭」两个直达动作。
func (a *app) speechGuideBar() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10), s.Radius(14), s.BorderWidth(1),
		s.Background(infoSoftBg), s.BorderColor(infoSoftBorder)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(lucide.Volume2()).Style(s.Size(15), s.TextColor(s.Palette.Accent), s.Shrink(0))
			ui.Text(func() string { return a.speechGuideReason.Get() }).
				Style(s.FontSize(12.5), s.LineHeight(1.4), s.Grow(1), s.MinWidth(0))
		})
		ui.Row().Style(s.Gap(8), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			kit.Button("去设置朗读服务", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style: primaryStyle(s.Grow(1), s.MinHeight(44)),
			}}).OnClick(a.openTTSSettings)
			kit.Button("关闭", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
				Style: []s.Attr{s.MinHeight(44)},
			}}).OnClick(a.closeSpeechGuide)
		})
	})
}

// ---- 输入区 ----

// composer 是底部输入区：未连接/连接中/生成中草稿提示放在输入胶囊上方，
// 胶囊本身用浅一级 SurfaceRaised 从米白页面中托出，聚焦时给墨色描边与柔和光环。
// Shrink(0) 保证键盘弹出或长草稿增高时输入区不会被压缩。
func (a *app) composer(st *chatState) {
	focused := ui.NewSignal(false)
	ui.Column().Style(s.Padding(8, 12, 10, 12), s.Gap(6), s.Width(s.Fill), s.Shrink(0),
		s.Background(s.Palette.Background)).Children(func() {
		ui.Show(func() bool { return a.status.Get() == statusDisconnected && !st.streaming.Get() }, func() {
			bar := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
				s.Radius(12), s.Background(warningSoftBg), s.BorderWidth(1), s.BorderColor(warningSoftBorder),
				s.Cursor(s.CursorPointer), s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label("去首页连接电脑").
				OnClick(func() { a.screen.Set(int(screenHome)) })
			bar.Children(func() {
				ui.Icon(lucide.WifiOff()).Style(s.Size(14), s.TextColor(s.Palette.Warning), s.Shrink(0))
				ui.Text("未连接，发送将加入队列").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Text("去连接").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent), s.Shrink(0))
				ui.Icon(lucide.ChevronRight()).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
			})
		})
		// 离线队列条：本会话有待发送消息时显示条数与撤销入口。
		ui.Show(func() bool { return a.queuedFor(st.sessionID) > 0 }, func() {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center),
				s.Radius(12), s.Background(infoSoftBg), s.BorderWidth(1), s.BorderColor(infoSoftBorder)).Children(func() {
				ui.Icon(lucide.Clock()).Style(s.Size(14), s.TextColor(s.Palette.Accent), s.Shrink(0))
				ui.Text(func() string {
					return fmt.Sprintf("%d 条待发送，连上后自动发送", a.queuedFor(st.sessionID))
				}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				chipButton("撤销最近一条待发送", func() string { return "撤销" },
					func() { a.undoLastQueued(st.sessionID) })
			})
		})
		ui.Show(func() bool { return a.status.Get() == statusConnecting && !st.streaming.Get() }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(2, 4)).Children(func() {
				ui.Box().Style(s.Size(6, 6), s.Radius(3), s.Background(s.Palette.Warning))
				ui.Text("正在连接电脑客户端，可先输入草稿").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			})
		})
		ui.Show(func() bool { return st.streaming.Get() && strings.TrimSpace(st.draft.Get()) != "" }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(2, 4)).Children(func() {
				ui.Icon(lucide.Clock()).Style(s.Size(12), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
				ui.Text("本轮生成中，草稿已保留，结束后可发送").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			})
		})
		// 听写提示：明示识别只进草稿不自动发送；Android 追加厂商服务口径。
		ui.Show(func() bool { return a.dictating.Get() }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(2, 4)).Children(func() {
				ui.Box().Style(s.Size(8, 8), s.Radius(4), s.Background(s.Palette.Danger), s.Shrink(0))
				ui.Text(dictationHint()).Style(s.FontSize(11.5), s.FontWeight(s.Semibold),
					s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0))
			})
		})

		ui.Row().Style(s.Gap(6), s.Align(s.End), s.Width(s.Fill), s.Shrink(0),
			s.Padding(4, 4, 4, 6), s.Radius(22), s.BorderWidth(1)).Style(s.Dynamic(func() s.Attr {
			t := kit.CurrentTokens()()
			if focused.Get() {
				return s.Of(s.Background(t.SurfaceRaised), s.BorderColor(t.Accent),
					s.Shadow(s.BoxShadow{Blur: 12, Spread: 1, Color: t.Focus.Alpha(.28)}))
			}
			return s.Of(s.Background(t.SurfaceRaised), s.BorderColor(t.Border))
		})).Children(func() {
			// 多行 1–5 行自适应，超出后在输入框内部滚动（不加 Overflow(Clip) 截断滚动）。
			// ReturnKey 明确为换行；桌面/外接键盘 Ctrl(Cmd)+Enter 走 OnSubmit 发送。
			ta := ui.TextAreaBase(st.draft).Lines(1, 5)
			ta.Label("消息输入")
			ta.Placeholder(func() string {
				switch a.status.Get() {
				case statusDisconnected:
					return "未连接，发送将加入队列…"
				case statusConnecting:
					return "连接中，发送将加入队列…"
				default:
					return "给 A哒 发消息…"
				}
			})
			ta.Keyboard(ui.KeyboardDefault).ReturnKey(ui.ReturnDefault).Capitalize(ui.CapitalizeSentences).Autocorrect(true)
			ta.BaseStyle(s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(9, 10, 9, 10), s.Radius(18),
				s.BorderWidth(0), s.FontSize(15), s.LineHeight(1.4), s.Cursor(s.CursorText)))
			ta.Style(s.Dynamic(func() s.Attr {
				t := kit.CurrentTokens()()
				return s.Of(s.Background(s.Transparent), s.TextColor(t.Foreground),
					s.PlaceholderColor(t.TextMuted))
			}))
			ta.OnFocus(focused.Set)
			ta.OnSubmit(a.send)
			// 草稿边输入边防抖落盘：杀进程/切客户端/重启后都能恢复。
			ta.OnChange(func() { a.persistDraft(st) })

			// 语音输入钮在发送钮左侧：仅原生识别可用时展示（桌面预览隐藏）。
			// 听写中换危险色底 + MicOff，与上方聆听提示同色。
			ui.Show(func() bool { return a.dictationAvailable() }, func() {
				ui.Show(func() bool { return a.dictating.Get() }, func() {
					ui.Box().Style(s.Size(44, 44), s.Radius(22), s.Shrink(0),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(s.Palette.Danger), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.Palette.Danger)),
						s.Pressed(s.Opacity(.85))).
						Role(ui.RoleButton).Label("停止语音输入").
						OnClick(func() { a.toggleDictation(st) }).Children(func() {
						ui.Icon(lucide.MicOff()).Style(s.Size(20), s.TextColor(s.Palette.Background))
					})
				}, func() {
					ui.Box().Style(s.Size(44, 44), s.Radius(22), s.Shrink(0),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(s.Transparent), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.Palette.SurfaceHover)),
						s.Pressed(s.Background(s.Palette.SurfacePressed))).
						Role(ui.RoleButton).Label("开始语音输入").
						OnClick(func() { a.toggleDictation(st) }).Children(func() {
						ui.Icon(lucide.Mic()).Style(s.Size(20), s.TextColor(s.Palette.Accent))
					})
				})
			})

			ui.Show(func() bool { return st.streaming.Get() }, func() {
				stopStyle := []s.Attr{
					s.Width(44), s.Height(44), s.MinHeight(44), s.Padding(0), s.Radius(22), s.BorderWidth(0),
					s.Background(s.Palette.Danger), s.BorderColor(s.Palette.Danger),
					// 点完「发送」后鼠标/触摸悬停会立刻落到同位置的「停止」上，必须同时覆写 Hover，否则按钮会变成浅底白块。
					s.Hover(s.Background(s.Palette.Danger), s.BorderColor(s.Palette.Danger)),
					s.Pressed(s.Opacity(.85)),
					s.Disabled(s.Opacity(.75), s.Background(s.Palette.Danger), s.BorderColor(s.Palette.Danger)),
				}
				ui.Show(func() bool { return st.stopping.Get() }, func() {
					// 停止请求进行中：spinner + 禁用，防重复点击。
					kit.Button("停止中", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
						Style: stopStyle,
						Content: kit.Slot{Render: func() ui.Element {
							return kit.SpinnerWith(kit.Small, "停止中", s.Size(16))
						}},
					}}).Disabled(true)
				}, func() {
					kit.Button("停止", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
						Style: stopStyle,
						// 实心方块 + 实色圆钮：停止语义一眼可辨，不再像灰白次级按钮。
						Content: kit.Slot{Render: func() ui.Element {
							return ui.Box().Style(s.Size(13, 13), s.Radius(3), s.Background(s.Palette.Background))
						}},
					}}).OnClick(func() { a.cancelTurn(st) })
				})
			}, func() {
				// 离线也可点发送：进离线队列，连上自动发（见 send）。
				kit.Button("发送", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
					Style: primaryStyle(s.Width(44), s.Height(44), s.MinHeight(44), s.Padding(0), s.Radius(22)),
					Content: kit.Slot{Render: func() ui.Element {
						return ui.Icon(lucide.ArrowUp()).Style(s.Size(20))
					}},
				}}).Disabled(func() bool {
					return strings.TrimSpace(st.draft.Get()) == ""
				}).OnClick(a.send)
			})
		})

		// 长草稿字符计数只在超过 400 字时出现，短消息不占额外高度。
		ui.Show(func() bool { return runeLen(st.draft.Get()) > 400 }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(0, 4)).Children(func() {
				ui.Text(func() string { return fmt.Sprintf("%d 字", runeLen(st.draft.Get())) }).
					Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

// reportBlock 渲染网关下发的汇报投影（批 F，只读）：汇报头定性、
// 待办一行、契约核对/验证折叠行（点开页内展开证据）、用量一行。
// 判定与文案由桌面宿主拼好下发，移动端不重算；结论已在正文
// 展示，不重复。AGENT 异常轮次只有一条核对折叠行。
func (a *app) reportBlock(m *chatMessage) {
	// DynamicOn 按投影指针重建：done 后汇报投影被更新（新指针）时
	// Show 条件仍为真、主体不重跑，定性/待办/用量会冻结在旧投影。
	type reportKey struct {
		done bool
		p    *control.ReportProjection
	}
	ui.DynamicOn(func() reportKey {
		return reportKey{done: m.done.Get(), p: m.report.Get()}
	}, func(k reportKey) {
		p := k.p
		if !k.done || p == nil {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8, 0, 2, 0)).Children(func() {
			ui.Box().Style(s.Height(1), s.Background(borderSubtleInk))
			if p.Qualifier != "" || p.ElapsedMs > 0 {
				meta := p.Qualifier
				if p.ElapsedMs > 0 {
					elapsed := "用时 " + formatElapsedMs(p.ElapsedMs)
					if meta != "" {
						meta = elapsed + " · " + meta
					} else {
						meta = elapsed
					}
				}
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text("汇报").Style(s.FontSize(13), s.FontWeight(s.Semibold))
					ui.Text(meta).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			}
			if len(p.Todos) > 0 {
				ui.Row().Style(s.Gap(8), s.Align(s.Start)).Children(func() {
					ui.Text("待办").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.Shrink(0))
					ui.Text(strings.Join(p.Todos, " · ")).Style(s.FontSize(13), s.LineHeight(1.5),
						s.Grow(1), s.MinWidth(0))
				})
			}
			for _, fold := range p.Folds {
				a.reportFoldRow(m, fold)
			}
			if p.Usage != "" {
				ui.Text(p.Usage).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			}
		})
	})
}

// reportFoldRow 是一条汇报折叠行：状态点+段名+摘要+展开入口，
// 点开页内展开证据行（弹窗深度 0），默认折叠。
func (a *app) reportFoldRow(m *chatMessage, fold control.ReportFold) {
	open := func() bool { return m.reportOpen.Get()[fold.Title] }
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		row := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 2), s.Gap(7),
			s.Align(s.Center), s.Radius(10), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
			s.Pressed(s.Background(s.Palette.SurfacePressed))).
			Role(ui.RoleButton).Label(func() string {
			if open() {
				return "收起" + fold.Title
			}
			return "展开" + fold.Title
		}).OnClick(func() {
			next := map[string]bool{}
			for k, v := range m.reportOpen.Peek() {
				next[k] = v
			}
			next[fold.Title] = !next[fold.Title]
			m.reportOpen.Set(next)
		})
		row.Children(func() {
			dot := s.Palette.TextMuted
			switch fold.Tone {
			case control.ReportToneAmber:
				dot = s.Palette.Warning
			case control.ReportToneError:
				dot = s.Palette.Danger
			}
			ui.Box().Style(s.Size(6, 6), s.Radius(3), s.Background(dot), s.Shrink(0))
			ui.Text(fold.Title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Shrink(0))
			ui.Text(fold.Summary).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Text(func() string {
				if open() {
					return "收起 ‹"
				}
				return "展开 ›"
			}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		})
		ui.Show(open, func() {
			ui.Column().Style(s.Gap(2), s.Padding(0, 0, 4, 13)).Children(func() {
				for _, line := range fold.Lines {
					ui.Text("– "+line).Style(s.FontSize(13), s.LineHeight(1.5))
				}
			})
		})
	})
}

// formatElapsedMs 汇报头用时：秒级一档，与桌面 formatElapsed 同口径。
func formatElapsedMs(ms int64) string {
	if ms < 1000 {
		return "不到 1 秒"
	}
	sec := ms / 1000
	if sec < 60 {
		return strconv.FormatInt(sec, 10) + " 秒"
	}
	return strconv.FormatInt(sec/60, 10) + " 分 " + strconv.FormatInt(sec%60, 10) + " 秒"
}
