package ui

import (
	"strconv"
	"strings"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/ui/kit"
	"ada_chat/internal/ui/rkit"
	"github.com/Cyenoch/mygoicons/lucide"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"
)

var sendGlyph = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 19V5"/><path d="m5 12 7-7 7 7"/></svg>`))

// composerArea 在对话底部放输入框卡片。
func (u *UI) composerArea(c *mui.Context, tk *theme.Tokens) {
	if s := u.App.Current(); s != nil && s.TaskID != 0 {
		u.taskLockedBar(c, s, tk)
		return
	}
	mui.Column(c).Shrink(0).Padding(design.SpaceXL, design.Space2XL).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Width(conversationWidth).MaxWidthPercent(100).AlignItems(mui.Stretch).Children(func() {
			// 批 S 上下文行内提示:在卡片上方占一行布局(不浮动、
			// 不弹窗),不该提示时零高度。
			u.contextHintRow(c, tk)
			u.composerFloat(c, tk)
			card := u.composerCard(c, tk)
			// 卡片高度要等布局完才有,这里读的是上一帧的盒子,够浮动层定位用;
			// 差一帧的位移在第一次出现时看不出来,之后高度变化会跟着追上。
			if h := card.Bounds().H; h > 0 {
				u.composerCardH = h
			}
			// 上下文只留框内右下一处:框下不再画整行用量(缓存命中
			// 已在汇报用量行),框上也不再有上下文浮标插件。
		})
	})
}

// composerFloat 是输入框上方的浮动层:待发送队列 + 插件槽位。
//
// 整层 absolute 叠在卡片上方(底边取卡片高度 + 8),不进布局——队列再长也不会
// 把输入框顶下去或挤压对话区,它是「盖在对话之上」的一层。
func (u *UI) composerFloat(c *mui.Context, tk *theme.Tokens) {
	queue := u.hasQueue()
	row := u.hasPluginSlot(chatplugins.SlotComposerAboveRow)
	left := u.hasPluginSlot(chatplugins.SlotComposerAboveLeft)
	center := u.hasPluginSlot(chatplugins.SlotComposerAboveCenter)
	right := u.hasPluginSlot(chatplugins.SlotComposerAboveRight)
	if !queue && !row && !left && !center && !right && !u.cmdPanelUp {
		return
	}
	box := mui.Box(c).Absolute().Left(0).Right(0).Bottom(u.composerCardH + 8).ZIndex(2)
	box.Children(func() {
		mui.Column(c).Gap(spaceMD).Children(func() {
			if row {
				mui.Row(c).Padding(0, spaceSM, 0, spaceSM).AlignItems(mui.Center).Children(func() {
					u.pluginSlot(c, chatplugins.SlotComposerAboveRow)
				})
			}
			if left || center || right {
				mui.Row(c).Padding(0, spaceSM, 0, spaceSM).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
					if left {
						u.pluginSlot(c, chatplugins.SlotComposerAboveLeft)
					}
					mui.Spacer(c)
					if center {
						u.pluginSlot(c, chatplugins.SlotComposerAboveCenter)
					}
					mui.Spacer(c)
					if right {
						u.pluginSlot(c, chatplugins.SlotComposerAboveRight)
					}
				})
			}
			// 队列紧贴输入框:它是马上要发出去的东西,离手指最近。
			if queue {
				u.queuedMessages(c, tk)
			}
			// 指令面板贴在卡片上方、与「+」同侧左对齐。
			if u.cmdPanelUp {
				u.commandPanelRetained(c, tk)
			}
		})
	})
}

// hasQueue 报告当前会话有没有排队消息;浮层据此决定是否留出位置。
func (u *UI) hasQueue() bool {
	s := u.App.Current()
	return s != nil && len(s.Queue) > 0
}

func (u *UI) composerCard(c *mui.Context, tk *theme.Tokens) mui.Element {
	// 输入框:发丝边 + 主区底,圆角 6,零阴影。
	card := mui.Column(c).Radius(6).Border(1, tk.Border).Background(tk.BgContainer).ZIndex(1)
	card.Children(func() {
		u.composerImages(c, tk)
		mui.Row(c).AlignItems(mui.Start).Gap(spaceLG).Padding(design.SpaceXL, design.SpaceXL, design.SpaceSM, design.SpaceXL).Children(func() {
			placeholder := "给 " + u.assistantName() + " 发消息…"
			if u.App.Busy() {
				placeholder = "生成中…输入会排队，本轮结束后自动发送"
			}
			// 输入框按 key 定身份,而不是按在父节点里的兄弟序号:卡片里
			// 待发送图片是按需出现的节点,位置一变 id 就变,焦点、光标和
			// 撤销历史都会跟着断。
			c.Key("composer-input")
			area := kit.TextArea(c, &u.App.Draft, field.TextAreaProps{
				Variant:     field.InputBorderless,
				Placeholder: placeholder,
				MinRows:     3,
				MaxRows:     10,
			}).Label("给 " + u.assistantName() + " 发消息")
			area.Padding(0).FontSize(15).LineHeight(1.55).TextColor(tk.Text).Grow(1).Basis(0).MinWidth(0)
			if area.Focused() {
				card.Border(1, design.ControlBorder(tk))
			}
			// 粘贴先经过附件判定:剪贴板里是截图就挂成待发送图片,
			// 否则按普通文字粘贴(返回 false 走默认插入)。
			area.OnPaste(func(text string) bool {
				return u.pasteAttachments(c, text)
			})
			area.OnTextKey(func(k mui.TextKey) bool {
				send := k.Key == mui.KeyEnter &&
					((k.Mods == 0 && u.App.Prefs.EnterToSend) || k.Mods == mui.Cmd)
				if !send {
					return false
				}
				// OnTextKey 可能在下一帧把编辑器文本写回绑定值之前到达：以 k.Text()
				// 为准提交，成功清空后再用 SetText 立即清空编辑器，避免读到旧草稿。
				u.submitDraft(c, k.Text())
				if u.App.Draft == "" {
					k.SetText("")
				}
				return true
			})
		})
		mui.Row(c).Padding(design.SpaceSM, design.SpaceXL, design.SpaceXL, design.SpaceXL).Gap(spaceSM).AlignItems(mui.Center).Justify(mui.SpaceBetween).Children(func() {
			mui.Row(c).Gap(spaceXS).AlignItems(mui.Center).Children(func() {
				u.attachButton(c, tk)
				u.commandButtonRetained(c)
				if u.App.Busy() {
					if plainTextButton(c, tk, "插入上下文").Clicked() {
						u.contextDraft = ""
						u.contextErr = ""
						u.contextUp = true
					}
				}
				u.pluginSlot(c, plugin.SlotComposerAction)
			})
			mui.Row(c).Gap(space10).AlignItems(mui.Center).Children(func() {
				// 上下文唯一展示处:框内右下与发送提示同一行小字。
				hint := u.hintForSend()
				if pct, ok := u.composerContextPct(); ok {
					hint = "上下文 " + strconv.Itoa(pct) + "% · " + hint
				}
				mui.Text(c, hint).FontSize(11).TextColor(tk.TextQuaternary).SingleLine()
				u.sendButton(c, tk)
			})
		})
	})
	return card
}

// composerContextPct 是输入框内上下文百分比:上限优先用供应商
// 设置里的值(agent 没拿到模型元数据时会报保守的 8192,否则 1M
// 上下文会被算成 100%+),结果夹在 0–100。无用量时不显示。
func (u *UI) composerContextPct() (int, bool) {
	sess := u.App.Current()
	if sess == nil || sess.Usage == nil {
		return 0, false
	}
	window := sess.Usage.ContextWindow
	if w := u.App.ContextWindowFor(sess.Usage.Model); w > 0 {
		window = w
	}
	if window <= 0 {
		return 0, false
	}
	pct := sess.Usage.ContextUsed * 100 / window
	if pct > 100 {
		pct = 100
	}
	if pct < 0 {
		pct = 0
	}
	return pct, true
}

// contextDialog 在运行中的回合里插入一段用户上下文。真保留式
// 弹窗(批 E 第三轮):草稿信号打开时从宿主字段播种,编辑写回。
func (u *UI) contextDialog(c *mui.Context) {
	br := u.modalBridge("context")
	u.modalRetained(c, "context", &u.contextUp, modalSpec{
		Title: "插入上下文", Width: 560, OkText: "插入", CancelText: "取消",
		Err: u.contextErr,
	}, func() {
		draft := ui.NewSignal(u.contextDraft)
		ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
				rkit.HintTip(br.Tk, "这段内容会通过 session/inject 插入当前回合，agent 在下一步读取；不会结束当前生成。")
			})
			rkit.TextArea(br.Tk, draft, "上下文",
				"例如：补充约束、接口约定、刚查到的文件内容…", 4, 8, func() {
					u.contextDraft = draft.Peek()
				})
			u.modalSnapText("context", func(v *rkit.ModalSnapshot) string { return v.Err },
				fontCaption, func(t *theme.Tokens) s.Color { return t.Error })
		})
	}, func() {
		u.contextErr = ""
		if err := u.App.InjectContextText(u.contextDraft); err != nil {
			u.contextErr = err.Error()
			u.contextUp = true
			c.Invalidate()
			return
		}
		u.contextUp = false
		feedback.ShowToast(c, feedback.ToastProps{Title: "上下文已插入", Type: feedback.ToastSuccess})
		c.Invalidate()
	}, func() {
		u.contextUp = false
		c.Invalidate()
	})
}

func (u *UI) hintForSend() string {
	hasDraft := strings.TrimSpace(u.App.Draft) != "" || len(u.App.DraftImages) > 0
	if u.App.Busy() {
		if hasDraft {
			if u.App.Prefs.EnterToSend {
				return "Enter 排队"
			}
			return "Cmd/Ctrl+Enter 排队"
		}
		if u.App.Prefs.EnterToSend {
			return "Enter 排队"
		}
		return "Cmd/Ctrl+Enter 排队"
	}
	if u.App.Prefs.EnterToSend {
		return "Enter 发送 · Shift+Enter 换行"
	}
	return "Cmd/Ctrl+Enter 发送 · Enter 换行"
}

// submitDraft 是输入框键盘与按钮共用的提交入口。text 取编辑器此刻的文本；
// 生成中带图仍不可排队（保留草稿并提示），纯文字由 App.Send 写入待发送队列。
func (u *UI) submitDraft(c *mui.Context, text string) {
	u.App.Draft = text
	if u.App.Busy() && len(u.App.DraftImages) > 0 {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "这一轮还在生成", Description: "等它结束后再发图片；文字可以先排队。", Type: feedback.ToastInfo,
		})
		return
	}
	u.App.Send()
}

// attachButton 打开图片选择器;图片只支持随消息发送,不进入文本历史。
// 可见文案「附件」与旁边的「+」指令钮成对(设计稿),可达性标签
// 仍明示实际动作「添加图片」。
func (u *UI) attachButton(c *mui.Context, tk *theme.Tokens) {
	label := "添加图片"
	text := "附件"
	if u.imgPicking {
		label, text = "选择中…", "选择中…"
	}
	b := mui.ButtonBase(c).Label(label).Row().AlignItems(mui.Center).
		MinHeight(26).PaddingX(spaceLG).Radius(6).Cursor(mui.CursorPointer)
	if b.Hovered() {
		b.Background(design.HoverSurface(tk))
	}
	b.Children(func() {
		mui.Text(c, text).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
	})
	if b.Clicked() && !u.imgPicking {
		u.pickAndAttach()
	}
}

func (u *UI) sendButton(c *mui.Context, tk *theme.Tokens) {
	// 机器人还在生成时分两种状态：
	//   - 输入框为空：显示实心「停止生成」；
	//   - 输入框有草稿：显示「加入排队」主按钮 + 独立的轻量「停止生成」，
	//     点击主按钮与按排队快捷键走同一个 App.Send → Queue 路径。
	if u.App.Busy() {
		hasDraft := strings.TrimSpace(u.App.Draft) != "" || len(u.App.DraftImages) > 0
		if !hasDraft {
			u.stopGenerationButton(c, tk, false)
			return
		}
		u.stopGenerationButton(c, tk, true)
		u.queueButton(c, tk)
		return
	}
	empty := strings.TrimSpace(u.App.Draft) == "" && len(u.App.DraftImages) == 0
	b := mui.ButtonBase(c).Label("发送").Size(30, 30).Radius(6).Center().Disabled(empty).Cursor(mui.CursorPointer)
	bg := tk.BgSolid
	fg := tk.BgContainer
	if b.Hovered() && !empty {
		bg = tk.BgSolidHover
	}
	if empty {
		// 禁用态用中性的暖灰轨道 + 可读的深一档图标，而不是把浅主色再叠
		// 50% 透明度；仍明确不可用，但不再近乎看不见发送箭头。
		bg, fg = design.DisabledActionSurface(tk), tk.TextTertiary
		b.Cursor(mui.CursorNotAllowed)
	}
	b.Background(bg).TextColor(fg)
	b.Children(func() { mui.Icon(c, sendGlyph).FontSize(14) })
	if b.Clicked() {
		u.submitDraft(c, u.App.Draft)
	}
}

// stopGenerationButton 停止当前回合。quiet=true 时画成中性描边圆钮，给旁边的
// 主色「加入排队」让出视觉主次；输入框为空时仍使用原来的实心主色停止键。
func (u *UI) stopGenerationButton(c *mui.Context, tk *theme.Tokens, quiet bool) {
	b := mui.ButtonBase(c).Label("停止生成").Size(30, 30).Radius(6).Center().Cursor(mui.CursorPointer)
	if quiet {
		bg, border, fg := tk.BgContainer, design.ControlBorder(tk), tk.TextSecondary
		if b.Hovered() {
			bg, fg = design.HoverSurface(tk), tk.Text
		}
		if b.Pressed() {
			bg, fg = design.SelectedSurface(tk), tk.Text
		}
		b.Background(bg).Border(1, border).TextColor(fg)
	} else {
		bg := tk.BgSolid
		if b.Hovered() {
			bg = tk.BgSolidHover
		}
		b.Background(bg).TextColor(tk.BgContainer)
	}
	b.Children(func() { mui.Icon(c, lucide.Square()).FontSize(12) })
	if b.Clicked() && u.App.StopTurn() {
		feedback.ShowToast(c, feedback.ToastProps{Title: "已停止生成", Type: feedback.ToastInfo})
	}
}

// queueButton 是生成中带草稿时的主操作：把当前文本排到本轮之后，清空输入框，
// 输入框上方立即出现「待发送」面板。图片不能排队，由 submitDraft 给出提示。
func (u *UI) queueButton(c *mui.Context, tk *theme.Tokens) {
	b := mui.ButtonBase(c).Label("加入排队").Size(30, 30).Radius(6).Center().Cursor(mui.CursorPointer)
	bg := tk.BgSolid
	if b.Hovered() {
		bg = tk.BgSolidHover
	}
	if b.Pressed() {
		bg = tk.BgSolidActive
	}
	b.Background(bg).TextColor(tk.BgContainer)
	b.Children(func() { mui.Icon(c, lucide.ListPlus()).FontSize(15) })
	if b.Clicked() {
		u.submitDraft(c, u.App.Draft)
	}
}

// queuedMessages 是输入框上方的「待发送」面板:生成中按 Enter 的消息排在这里,
// 本轮结束时由 App 自动发出;每条可以插入上下文或移除。
//
// 它是浮动层里的一块卡片,不再塞进输入框内部——队列长短只改变浮层高度,
// 输入框的位置和大小不受影响。最多列 4 条,其余折成「还有 N 条」。
func (u *UI) queuedMessages(c *mui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	if s == nil || len(s.Queue) == 0 {
		return
	}
	remove := -1
	inject := -1
	shown := len(s.Queue)
	if shown > 4 {
		shown = 4
	}
	mui.Column(c).Gap(spaceXS).Padding(spaceLG, spaceXL, spaceLG, spaceXL).Radius(6).
		Background(tk.BgElevated).Border(1, tk.Border).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, lucide.ListOrdered()).FontSize(12).TextColor(tk.TextTertiary).Shrink(0)
			mui.Text(c, "待发送 "+strconv.Itoa(len(s.Queue))+" 条").FontSize(fontCaption).TextColor(tk.TextTertiary)
		})
		for i := 0; i < shown; i++ {
			i := i
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Text(c, app.Clip(s.Queue[i], 96)).FontSize(12).TextColor(tk.TextSecondary).
					SingleLine().Grow(1).Basis(0).MinWidth(0)
				if kit.Button(c, "插入", action.ButtonProps{Size: theme.Small}).Clicked() {
					inject = i
				}
				if kit.ActionIcon(c, lucide.X(), small("移除排队消息")).Clicked() {
					remove = i
				}
			})
		}
		if len(s.Queue) > 4 {
			mui.Text(c, "还有 "+strconv.Itoa(len(s.Queue)-4)+" 条…").FontSize(fontCaption).TextColor(tk.TextTertiary)
		}
	})
	if inject >= 0 {
		if err := u.App.InjectQueued(inject); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "插入上下文失败", Description: err.Error(), Type: feedback.ToastError,
			})
		}
	}
	if remove >= 0 {
		u.App.DropQueued(s, remove)
	}
}
