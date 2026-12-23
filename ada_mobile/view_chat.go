package main

import (
	"fmt"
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

func (a *app) chatScreen() {
	st := a.currentChat.Get()
	if st == nil {
		ui.Column().Style(fillStyle).Children(func() {
			kit.EmptyState("没有打开的对话", kit.NoticeOptions{Description: "返回会话列表，选择一个对话。"})
		})
		return
	}
	ui.Column().Style(fillStyle).Children(func() {
		a.chatHeader(st)
		a.pendingArea()
		kit.Separator()
		ui.ScrollView().FollowEnd().Style(scrollStyle).Children(func() {
			ui.Column().Style(s.Padding(12, 14, 20, 14), s.Gap(14), s.Width(s.Fill)).Children(func() {
				ui.Show(func() bool { return st.loading.Get() }, func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
						kit.SpinnerWith(kit.Small, "加载中", s.Size(16))
						ui.Text("正在加载历史…").Style(mutedText)
					})
				})
				ui.Show(func() bool { return !st.loading.Get() && len(st.messages.Get()) == 0 }, func() {
					kit.EmptyState("开始对话", kit.NoticeOptions{Description: "在下方输入消息，或点一个快捷指令开始。"})
				})
				ui.For(st.messages, func(m *chatMessage) int { return m.id }, func(m *chatMessage) {
					a.messageRow(st, m)
				})
				ui.Show(func() bool { return strings.TrimSpace(st.err.Get()) != "" }, func() {
					kit.Alert(st.err, kit.NoticeOptions{Tone: kit.ErrorTone})
				})
			})
		})
		kit.Separator()
		a.composer(st)
	})
}

func (a *app) chatHeader(st *chatState) {
	ui.Row().Style(s.Padding(6, 8, 6, 8), s.Gap(4), s.Align(s.Center), s.Width(s.Fill),
		s.Background(s.Palette.Surface)).Children(func() {
		iconButton("返回", lucide.ArrowLeft, func() { a.screen.Set(int(screenHome)) })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(func() string {
				if t := strings.TrimSpace(st.title.Get()); t != "" {
					return t
				}
				return "对话"
			}).Style(s.FontSize(17), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Show(func() bool { return st.streaming.Get() }, func() {
				ui.Text("正在回复…").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
			})
		})
		ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
			ui.Row().Style(s.Gap(5), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Size(7, 7), s.Radius(999), s.Background(s.Palette.Success), s.Shrink(0))
				ui.Text(func() string { return st.statusText("在线") }).
					Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.MaxWidth(160), s.SingleLine(true))
			})
		}, func() {
			ui.Row().Style(s.Gap(5), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Size(7, 7), s.Radius(999), s.Background(s.Palette.TextMuted), s.Shrink(0))
				ui.Text(func() string { return st.statusText("离线") }).
					Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.MaxWidth(160), s.SingleLine(true))
			})
		})
	})
}

// pendingArea 是聊天页顶部的待处理区：权限确认卡与 Agent 提问表单。
func (a *app) pendingArea() {
	ui.Show(func() bool { return a.pendingCount() > 0 }, func() {
		ui.Column().Style(s.Padding(10, 14, 6, 14), s.Gap(8), s.Width(s.Fill)).Children(func() {
			ui.For(a.permissions, func(p *permissionPrompt) *permissionPrompt { return p }, func(p *permissionPrompt) {
				a.permissionCard(p)
			})
			ui.For(a.asks, func(p *askPrompt) *askPrompt { return p }, func(p *askPrompt) {
				a.askCard(p)
			})
			ui.Show(func() bool { return a.pendingCount() > 1 }, func() {
				ui.Text(func() string { return fmt.Sprintf("还有 %d 项待确认", a.pendingCount()-1) }).
					Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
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
			ui.Text("需要你确认").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Warning))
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
	style := []s.Attr{s.Grow(1)}
	if variant == kit.Primary {
		style = primaryStyle(s.Grow(1))
	}
	kit.Button(o.Label, kit.ButtonOptions{Variant: variant, Override: kit.Override{
		Style: style,
	}}).OnClick(func() { a.resolvePermission(p, o.ID) })
}

// askCard 渲染 Agent 的提问表单（单选/多选/自由文本）。
func (a *app) askCard(p *askPrompt) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10), s.Radius(16), s.BorderWidth(1),
		s.Background(infoSoftBg), s.BorderColor(infoSoftBorder)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(lucide.CircleHelp()).Style(s.Size(15), s.TextColor(s.Palette.Accent), s.Shrink(0))
			ui.Text("A哒 想问你").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
			ui.Spacer()
			if len(p.questions) > 1 {
				ui.Text(fmt.Sprintf("共 %d 题", len(p.questions))).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		})
		for qi, q := range p.questions {
			qi, q := qi, q
			ui.Column().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
				ui.Text(q.Question).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.LineHeight(1.4))
				if len(q.Options) > 0 {
					if q.Multiple {
						ui.Text("可多选").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
					}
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
				_ = qi
			})
		}
		ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
			kit.Button("跳过", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
				Style: []s.Attr{s.Grow(1)},
			}}).OnClick(func() { a.skipAsk(p) })
			kit.Button("提交", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style: primaryStyle(s.Grow(1)),
			}}).Disabled(func() bool { return !p.complete() }).OnClick(func() { a.submitAsk(p) })
		})
	})
}

func (a *app) askOptionRow(q *askQuestionView, o askOptionView) {
	tokens := kit.CurrentTokens()
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(10),
		s.BorderWidth(1), s.Cursor(s.CursorPointer)).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			if q.selected(o.ID) {
				return s.Of(s.Background(t.AccentSubtle), s.BorderColor(t.Accent))
			}
			return s.Of(s.Background(t.Surface), s.BorderColor(t.Border))
		})).
		Role(ui.RoleButton).Label("选项 " + o.Label).OnClick(func() { q.toggle(o.ID) }).Children(func() {
		ui.Box().Style(s.Size(16, 16), s.BorderWidth(1.5), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				if q.Multiple {
					if q.selected(o.ID) {
						return s.Of(s.Radius(4), s.Background(t.Accent), s.BorderColor(t.Accent))
					}
					return s.Of(s.Radius(4), s.Background(s.Transparent), s.BorderColor(t.BorderStrong))
				}
				if q.selected(o.ID) {
					return s.Of(s.Radius(8), s.Background(t.Accent), s.BorderColor(t.Accent))
				}
				return s.Of(s.Radius(8), s.Background(s.Transparent), s.BorderColor(t.BorderStrong))
			})).Children(func() {
			ui.Show(func() bool { return q.selected(o.ID) }, func() {
				ui.Icon(lucide.Check()).Style(s.Size(11), s.TextColor(s.Palette.AccentText))
			})
		})
		ui.Text(o.Label).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
		if o.Description != "" {
			ui.Text(o.Description).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(1))
		}
	})
}

// ---- 消息 ----

func (a *app) messageRow(st *chatState, m *chatMessage) {
	if m.mine {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			ui.Column().Style(s.MaxWidth(300), s.Padding(10, 14), s.Radius(18),
				s.Background(s.Palette.Accent)).Children(func() {
				ui.Text(m.text).Style(s.FontSize(14), s.LineHeight(1.5), s.TextColor(s.Palette.AccentText))
			})
		})
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		// 运行中：过程（注记 / 思考 / 工具 / 计划）按事件顺序实时展开。
		ui.Show(func() bool { return !m.done.Get() }, func() {
			a.notesBlock(m)
			a.blocksBlock(m, nil)
			a.planBlock(m)
		})
		// 已完成：过程折成一行摘要；点开才展开过程，最终报告始终单独展示。
		ui.Show(func() bool { return m.done.Get() && hasCollapsibleProcess(m) }, func() {
			a.processSummaryRow(m)
			ui.Show(func() bool { return m.processOpen.Get() }, func() {
				a.notesBlock(m)
				a.blocksBlock(m, finalTextBlock(m))
				a.planBlock(m)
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
		a.finalReport(m)
		a.usageBlock(m)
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
				ui.Text(n.text).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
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
		ui.Show(func() bool { return m.failed.Get() }, func() {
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
		}).Style(s.FontSize(11), s.TextColor(s.Palette.Accent), s.Shrink(0))
	})
}

// finalReport 是完成后的最终报告：只取最后一段非空正文；过程折叠后仍始终展示。
func (a *app) finalReport(m *chatMessage) {
	ui.Show(func() bool { return m.done.Get() }, func() {
		blk := finalTextBlock(m)
		if blk != nil {
			kit.MarkdownStream(blk.text, m.done, kit.MarkdownOptions{PreserveLineBreaks: true})
			return
		}
		if strings.TrimSpace(m.text.Get()) != "" {
			kit.MarkdownStream(m.text, m.done, kit.MarkdownOptions{PreserveLineBreaks: true})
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
						kit.MarkdownStream(b.text, m.done, kit.MarkdownOptions{PreserveLineBreaks: true})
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
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				ui.Spacer()
				ui.Text(func() string {
					if b.open.Get() {
						return "收起"
					}
					return "展开"
				}).Style(s.FontSize(11), s.TextColor(s.Palette.Accent))
			})
			ui.Show(func() bool { return b.open.Get() }, func() {
				ui.Text(b.text).Style(s.Width(s.Fill), s.Padding(10), s.Radius(12), s.Background(thinkingBg),
					s.FontSize(12), s.LineHeight(1.6), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

// planBlock 是任务计划卡：标题 + 完成进度 + 步骤状态。
func (a *app) planBlock(m *chatMessage) {
	ui.Show(func() bool { return m.planShown.Get() }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Radius(14), s.Background(accentSubtle)).Children(func() {
			head := ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(9, 11), s.Gap(7), s.Align(s.Center),
				s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label("展开任务计划").
				OnClick(func() { m.planOpen.Set(!m.planOpen.Get()) })
			head.Children(func() {
				ui.Icon(lucide.ListChecks()).Style(s.Size(14), s.TextColor(s.Palette.Accent), s.Shrink(0))
				ui.Text(func() string {
					if t := strings.TrimSpace(m.planTitle.Get()); t != "" {
						return "任务计划 · " + t
					}
					return "任务计划"
				}).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.MinWidth(0), s.SingleLine(true))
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
				}).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				ui.Text(func() string {
					if m.planOpen.Get() {
						return "收起"
					}
					return "展开"
				}).Style(s.FontSize(10.5), s.TextColor(s.Palette.Accent))
			})
			ui.Show(func() bool { return m.planOpen.Get() }, func() {
				ui.Column().Style(s.Padding(0, 11, 10, 11), s.Gap(5), s.Width(s.Fill)).Children(func() {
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
		ui.Text(st.content).Style(s.FontSize(11.5), s.Grow(1), s.MinWidth(0), s.LineHeight(1.4)).
			Style(s.Dynamic(func() s.Attr {
				t := kit.CurrentTokens()()
				if st.status.Get() == "completed" {
					return s.TextColor(t.TextMuted)
				}
				return s.TextColor(t.Foreground)
			}))
	})
}

func (a *app) toolsBlock(m *chatMessage) {
	ui.Show(func() bool { return len(m.tools.Get()) > 0 }, func() {
		ui.Column().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
			ui.For(m.tools, func(t *toolCallView) string { return t.id }, func(t *toolCallView) {
				a.toolCard(m, t)
			})
		})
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
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				})
				ui.Text(t.summary).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
			ui.Text(func() string {
				if open() {
					return "收起"
				}
				return "展开"
			}).Style(s.FontSize(11), s.TextColor(s.Palette.Accent), s.Shrink(0))
		})
		ui.Show(open, func() {
			ui.Column().Style(s.Padding(0, 2, 2, 2), s.Gap(6), s.Width(s.Fill)).Children(func() {
				if t.args != "" {
					ui.Text("参数").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
					ui.Text(t.args).Style(s.Width(s.Fill), s.Padding(10), s.Radius(10), s.Background(thinkingBg),
						s.FontSize(11), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
				}
				ui.Show(func() bool { return strings.TrimSpace(t.result.Get()) != "" }, func() {
					ui.Text("结果").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
					ui.Text(t.result).Style(s.Width(s.Fill), s.Padding(10), s.Radius(10), s.Background(thinkingBg),
						s.FontSize(11), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
				})
				ui.Show(func() bool { return len(t.images.Get()) > 0 }, func() {
					ui.Row().Style(s.Gap(6), s.Wrap(true), s.Width(s.Fill)).Children(func() {
						for _, bmp := range t.images.Get() {
							a.toolImageThumb(bmp)
						}
					})
				})
			})
		})
	})
}

// toolImageThumb 是工具结果里的图片缩略图，点击弹全屏预览。
func (a *app) toolImageThumb(bmp *ui.Bitmap) {
	if bmp == nil {
		return
	}
	box := ui.Box().Style(s.Width(s.Fill), s.MaxWidth(260), s.Height(160), s.Radius(10), s.Overflow(s.Clip),
		s.Cursor(s.CursorZoomIn), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
		Role(ui.RoleButton).Label("预览图片").OnClick(func() { a.previewImage(bmp) })
	box.Children(func() {
		ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

func (a *app) previewImage(bmp *ui.Bitmap) {
	if bmp == nil {
		return
	}
	a.preview.Set(bmp)
	a.previewOpen.Set(true)
}

// usageBlock 是消息尾部的用量行：模型 · 输入/输出 · 上下文占比条。
func (a *app) usageBlock(m *chatMessage) {
	ui.Show(func() bool { return m.usage.Get() != nil }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(func() string { return m.usage.Get().line() }).
				Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill), s.SingleLine(true))
			ui.Show(func() bool {
				u := m.usage.Get()
				return u != nil && u.ContextWindow > 0
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(func() string { return m.usage.Get().contextLine() }).
						Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
					kit.ProgressWith(func() float64 {
						u := m.usage.Get()
						if u == nil || u.ContextWindow <= 0 {
							return 0
						}
						return float64(u.ContextUsed) / float64(u.ContextWindow)
					}, kit.ProgressOptions{Style: []s.Attr{s.Grow(1), s.MinWidth(0)}})
				})
			})
		})
	})
}

func (a *app) messageActions(st *chatState, m *chatMessage) {
	hasCopy := func() bool {
		return m.done.Get() && !m.failed.Get() && strings.TrimSpace(m.text.Get()) != ""
	}
	hasRetry := func() bool { return m.failed.Get() }
	ui.Show(func() bool { return hasCopy() || hasRetry() }, func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Show(hasCopy, func() {
				chipButton("复制回复", func() string {
					if m.copied.Get() {
						return "已复制"
					}
					return "复制"
				}, func() { a.copyMessage(m) })
			})
			ui.Show(hasRetry, func() {
				chipButton("重试", func() string { return "重试" }, func() { a.retry(st) })
			})
		})
	})
}

// ---- 输入区 ----

func (a *app) composer(st *chatState) {
	chips := []string{"总结当前项目", "列出工作目录", "你能做什么？"}
	ui.Column().Style(s.Padding(8, 12, 12, 12), s.Gap(8), s.Width(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		ui.Show(func() bool {
			return !st.streaming.Get() && strings.TrimSpace(st.draft.Get()) == "" && a.status.Get() == statusConnected
		}, func() {
			ui.Row().Style(s.Gap(6), s.Wrap(true), s.Width(s.Fill)).Children(func() {
				for _, text := range chips {
					text := text
					ui.Box().Style(s.MinHeight(44), s.Padding(0, 12), s.Radius(999), s.Background(s.Transparent),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
						Role(ui.RoleButton).Label("快捷指令 " + text).OnClick(func() { st.draft.Set(text) }).Children(func() {
						ui.Text(text).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
					})
				}
			})
		})
		// 输入区采用常见的「胶囊输入框 + 内嵌发送键」：外层 Row 负责边框/背景，
		// TextArea 去边框并在里面生长，停止/发送按钮始终贴右下角、与文本区同属一个框。
		ui.Row().Style(s.Gap(4), s.Align(s.End), s.Width(s.Fill),
			s.Padding(3, 4, 3, 4), s.Radius(24), s.BorderWidth(1)).Style(s.Dynamic(func() s.Attr {
			t := kit.CurrentTokens()()
			return s.Of(s.Background(t.Surface), s.BorderColor(t.BorderStrong))
		})).Children(func() {
			ta := ui.TextAreaBase(st.draft).Lines(1, 4)
			ta.Label("消息输入")
			ta.Placeholder("给 A哒 发消息…")
			ta.BaseStyle(s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(9, 6, 9, 10), s.Radius(20),
				s.BorderWidth(0), s.FontSize(14), s.Overflow(s.Clip), s.Cursor(s.CursorText)))
			ta.Style(s.Dynamic(func() s.Attr {
				t := kit.CurrentTokens()()
				return s.Of(s.Background(s.Transparent), s.TextColor(t.Foreground),
					s.PlaceholderColor(t.TextMuted))
			}))
			ta.OnSubmit(a.send)
			ui.Show(func() bool { return st.streaming.Get() }, func() {
				kit.Button("停止", kit.ButtonOptions{Variant: kit.Danger, Override: kit.Override{
					Style: []s.Attr{s.Width(44), s.Height(44), s.MinHeight(44), s.Padding(0), s.Radius(22)},
					// 生成中停止键也同样只显示图标；可访问名称保留「停止」。
					Content: kit.Slot{Render: func() ui.Element { return ui.Icon(lucide.Square()).Style(s.Size(17)) }},
				}}).OnClick(func() { a.cancelTurn(st) })
			}, func() {
				kit.Button("发送", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
					Style: primaryStyle(s.Width(44), s.Height(44), s.MinHeight(44), s.Padding(0), s.Radius(22)),
					// 发送只显示图标；按钮的可访问名称仍是「发送」，点击与读屏语义不变。
					Content: kit.Slot{Render: func() ui.Element { return ui.Icon(lucide.Send()).Style(s.Size(18)) }},
				}}).Disabled(func() bool {
					return strings.TrimSpace(st.draft.Get()) == "" || a.status.Get() != statusConnected
				}).OnClick(a.send)
			})
		})
	})
}
