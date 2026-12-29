package ui

// 详情/看板设计稿(行式密度):契约/任务图/子代理等结构化
// 数据不再拼纯文本行原样展示,统一折成行快照结构化渲染——
// 状态点+id+名称省略+右 meta 一行,预期/依赖/证据进展开。
// 详情弹窗与看板共用本文件行组件,口径只此一份。

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// 行状态点色调:0 灰/1 靛蓝(运行)/2 红/3 琥珀/4 绿(完成)。
const (
	rowToneGray = iota
	rowTonePrimary
	rowToneError
	rowToneAmber
	rowToneSuccess
)

func rowToneColor(t *theme.Tokens, tone int) s.Color {
	switch tone {
	case rowTonePrimary:
		return t.Primary
	case rowToneError:
		return t.Error
	case rowToneAmber:
		return t.Warning
	case rowToneSuccess:
		return t.Success
	}
	return t.TextTertiary
}

// rowToneLabel 是状态点色调的文字等价:状态不只靠颜色传达。
func rowToneLabel(tone int) string {
	switch tone {
	case rowTonePrimary:
		return "状态：进行中"
	case rowToneError:
		return "状态：异常"
	case rowToneAmber:
		return "状态：等待"
	case rowToneSuccess:
		return "状态：完成"
	}
	return "状态：空闲"
}

// rowDot 是行首状态点(6px 圆),带文字等价(tooltip/无障碍名)。
func rowDot(tk *ui.Signal[*theme.Tokens], tone int) {
	ui.Box().Label(rowToneLabel(tone)).Tooltip(rowToneLabel(tone)).
		Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.Background(rowToneColor(tk.Get(), tone))
			}))
}

// taskNodeSnap 是任务图节点一行:点+id+名称,右 meta 状态·
// 第 N 轮;Refs 契约引用(看板拼进 meta,详情进展开明细);
// Detail 是展开明细(依赖/契约/预期/汇合/未声明)。
type taskNodeSnap struct {
	ID     string
	Label  string
	Meta   string
	Refs   string
	Tone   int
	Detail []string
}

var taskStateText = map[string]string{
	"done": "已完成", "failed": "失败", "running": "运行中",
	"blocked": "被依赖阻塞", "waiting": "等依赖", "ready": "待派",
	"interrupted": "已中断待续派",
}

func taskNodeTone(state string) int {
	switch state {
	case "done":
		return rowToneSuccess
	case "failed":
		return rowToneError
	case "running":
		return rowTonePrimary
	case "blocked", "waiting", "interrupted":
		return rowToneAmber
	}
	return rowToneGray
}

// taskNodeSnaps 把会话合并任务图折成行快照(详情/看板同源,
// 文案口径同 app.TaskGraphLines,不另立一套)。
func taskNodeSnaps(nodes []app.TaskNode) []taskNodeSnap {
	var out []taskNodeSnap
	for _, n := range nodes {
		meta := taskStateText[n.State]
		if meta == "" {
			meta = n.State
		}
		if n.TurnSeq > 0 {
			meta += fmt.Sprintf(" · 第%d轮", n.TurnSeq)
			if n.Turns > 1 {
				meta += "更新"
			}
		}
		snap := taskNodeSnap{
			ID: n.ID, Label: n.Label, Meta: meta,
			Tone: taskNodeTone(n.State),
		}
		if len(n.BriefRefs) > 0 {
			snap.Refs = strings.Join(n.BriefRefs, ",")
		}
		if len(n.DependsOn) > 0 {
			snap.Detail = append(snap.Detail,
				"依赖 "+strings.Join(n.DependsOn, "、"))
		}
		if snap.Refs != "" {
			snap.Detail = append(snap.Detail, "契约 "+snap.Refs)
		}
		if n.Expected != "" {
			snap.Detail = append(snap.Detail,
				"预期："+app.Clip(n.Expected, 120))
		}
		if n.JoinCondition != "" {
			snap.Detail = append(snap.Detail,
				"汇合："+app.Clip(n.JoinCondition, 120))
		}
		if !n.Declared && n.TurnSeq > 0 {
			snap.Detail = append(snap.Detail, "未声明 taskId")
		}
		out = append(out, snap)
	}
	return out
}

// taskGraphSummary 是窄窗折叠行任务图摘要:全完成报 id 范围,
// 否则报完成计数与运行中数,不编造。
func taskGraphSummary(nodes []taskNodeSnap) string {
	if len(nodes) == 0 {
		return ""
	}
	done, running := 0, 0
	for _, n := range nodes {
		switch n.Tone {
		case rowToneSuccess:
			done++
		case rowTonePrimary:
			running++
		}
	}
	if done == len(nodes) {
		if len(nodes) == 1 {
			return nodes[0].ID + " 已完成"
		}
		return nodes[0].ID + "–" + nodes[len(nodes)-1].ID + " 已完成"
	}
	summary := fmt.Sprintf("已完成 %d/%d", done, len(nodes))
	if running > 0 {
		summary += fmt.Sprintf(" · 运行中 %d", running)
	}
	return summary
}

// taskNodeRow 画任务图一行:状态点+id+名称省略+右 meta。
// meta 由调用方拼(详情状态·轮次;看板再带契约引用)。
func taskNodeRow(tk *ui.Signal[*theme.Tokens], n taskNodeSnap, meta string) {
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Width(s.Fill), s.PaddingY(spaceXS)).Children(func() {
		rowDot(tk, n.Tone)
		ui.Text(n.ID).Style(s.FontSize(fontCaption), s.SingleLine(true),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text(n.Label).Style(s.FontSize(13), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		if meta != "" {
			ui.Text(meta).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
	})
}

// taskNodeDetailRows 画节点展开明细:缩进对齐名称列的灰小字行。
func taskNodeDetailRows(tk *ui.Signal[*theme.Tokens], n taskNodeSnap) {
	for _, line := range n.Detail {
		ui.Row().Style(s.Width(s.Fill),
			s.Padding(s.Pad(0, 0, 0, 12))).Children(func() {
			ui.Text(line).Style(s.FontSize(fontCaption),
				s.LineHeight(1.5), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
	}
}

// sectionHeadRow 是分段段头:标题左,右侧动作文字钮
// (展开全部 ›/展开 ›/收起 ‹);action 为空只画标题。
func sectionHeadRow(tk *ui.Signal[*theme.Tokens], title, action string,
	onAction func()) {
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		if action != "" && onAction != nil {
			// label 带段名前缀防同名展开动作冲突,显示仍是 action。
			textAction(tk, title+action, action, onAction)
		}
	})
}

// textAction 是行尾文字动作钮(证据 ›/子会话 ›/展开 ›):
// label 是无障碍名,显示 text;灰字 hover 底,圆角 6。
func textAction(tk *ui.Signal[*theme.Tokens], label, text string,
	onClick func()) {
	rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(onClick).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true),
		s.Padding(s.Pad(spaceXS, spaceMD)), s.Radius(6),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.TextColor(t.TextTertiary),
				s.Hover(s.Background(t.FillTertiary)))
		}),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(fontCaption), s.SingleLine(true))
	})
}

// foldRow 是窄窗单栏折叠行:段名定宽列+摘要省略+展开 ›,
// 整行可点,页内展开(弹窗深度不变)。
func foldRow(tk *ui.Signal[*theme.Tokens], title, summary string,
	open bool, onToggle func()) {
	act := "展开 ›"
	label := "展开" + title
	if open {
		act = "收起 ‹"
		label = "收起" + title
	}
	rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(onToggle).Style(
		s.Width(s.Fill), s.PaddingY(spaceMD), s.Gap(spaceLG),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Hover(s.Of(
				s.Background(t.FillTertiary), s.Radius(6)))
		}),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
			s.SingleLine(true), s.NoShrink(true), s.MinWidth(96),
			s.MaxWidth(220),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Text(summary).Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		ui.Text(act).Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
	})
}

// subagentCompactRow 是子代理紧凑行(看板/详情子任务段同口径):
// 点+名称加粗+步数/工具/用时同行灰字,结论首句第二行截断,
// 右侧「子会话 ›」。非完成状态词拼进指标行明示,不只靠点色。
func subagentCompactRow(tk *ui.Signal[*theme.Tokens], sub SubagentView,
	onOpen func()) {
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
		s.Width(s.Fill), s.PaddingY(spaceXS)).Children(func() {
		ui.Box().Style(s.Margin(s.Pad(5, 0, 0, 0))).Children(func() {
			rowDot(tk, subagentRowTone(sub))
		})
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
				s.Width(s.Fill)).Children(func() {
				ui.Text(sub.Title()).Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
				metrics := sub.MetricsShort()
				if sub.Status != SubagentDone {
					if metrics != "" {
						metrics = sub.StatusLabel() + " · " + metrics
					} else {
						metrics = sub.StatusLabel()
					}
				}
				if metrics != "" {
					ui.Text(metrics).Style(s.FontSize(fontCaption),
						s.SingleLine(true), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				}
			})
			if detail := sub.DetailLine(); detail != "" {
				ui.Text(detail).Style(s.FontSize(fontCaption),
					s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
		})
		textAction(tk, "查看子会话", "子会话 ›", onOpen)
	})
}

// subagentRowTone 把 SubagentView.Tone(0灰/1主色/2红/3琥珀)
// 映射到行点色调:完成绿(设计稿),其余同义。
func subagentRowTone(sub SubagentView) int {
	if sub.Status == SubagentDone {
		return rowToneSuccess
	}
	switch sub.Tone() {
	case 1:
		return rowTonePrimary
	case 2:
		return rowToneError
	case 3:
		return rowToneAmber
	}
	return rowToneGray
}

// briefRowSnap 是契约一行:类别列(目标/交付/验收/修订/
// 需拍板)+条目 id+文本+标注(取代/原因)。
type briefRowSnap struct {
	Kind string
	ID   string
	Text string
	Note string
}

// briefRowSnaps 把任务契约折成行快照(口径同原 briefLines:
// 取代标注、修订留痕、需拍板都呈现,不静默吞)。
func briefRowSnaps(b *app.TaskBrief) []briefRowSnap {
	if b == nil {
		return nil
	}
	out := []briefRowSnap{{Kind: "目标", Text: b.Goal}}
	item := func(kind string, it app.BriefItem) briefRowSnap {
		row := briefRowSnap{Kind: kind, ID: it.ID, Text: it.Text}
		if it.SupersededBy != "" {
			row.Note = "已被 " + it.SupersededBy + " 取代，核对以 " +
				it.SupersededBy + " 为准"
		}
		return row
	}
	for _, it := range b.Deliverables {
		out = append(out, item("交付", it))
	}
	for _, it := range b.Acceptance {
		out = append(out, item("验收", it))
	}
	for _, a := range b.Amendments {
		switch {
		case a.Rejected != "":
			out = append(out, briefRowSnap{Kind: "修订",
				Text: "修订被拒（口径未变）：" + a.Rejected})
		case a.Supersedes != "":
			out = append(out, briefRowSnap{Kind: "修订", ID: a.ID,
				Text: "取代 " + a.Supersedes, Note: "原因：" + a.Reason})
		default:
			out = append(out, briefRowSnap{Kind: "修订", ID: a.ID,
				Text: "新增条目", Note: "原因：" + a.Reason})
		}
	}
	for _, d := range b.Decisions {
		out = append(out, briefRowSnap{Kind: "需拍板", Text: d})
	}
	return out
}

// briefRow 画契约一行:类别+id 定宽灰列,文本可换行,标注灰字。
func briefRow(tk *ui.Signal[*theme.Tokens], row briefRowSnap) {
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
		s.Width(s.Fill), s.PaddingY(spaceXS)).Children(func() {
		ui.Text(row.Kind).Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.NoShrink(true), s.MinWidth(36),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		if row.ID != "" {
			ui.Text(row.ID).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true), s.MinWidth(28),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		}
		ui.Column().Style(s.Gap(0), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			ui.Text(row.Text).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if row.Note != "" {
				ui.Text(row.Note).Style(s.FontSize(fontCaption),
					s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
		})
	})
}

// textActionBound 是 textAction 的绑定版:显示文案与显隐走
// 绑定,按钮元素只建一次——快照逐秒变化时整钮重建会吞
// 按下与抬起之间的点击(右侧按钮要点几次才生效)。
// labelPrefix+当前文案拼无障碍名,文案变化时名随之变
// (Label 静态取首次文案,测试按名点击展开/收起两态都
// 可能:调用方给两态各建一枚 Show 分支更稳,这里只供
// 文案不变、仅显隐变的动作)。
func textActionBound(tk *ui.Signal[*theme.Tokens], label string,
	text func() string, show func() bool, onClick func()) {
	ui.Show(show, func() {
		rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(onClick).Style(
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.NoShrink(true),
			s.Padding(s.Pad(spaceXS, spaceMD)), s.Radius(6),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.TextColor(t.TextTertiary),
					s.Hover(s.Background(t.FillTertiary)))
			}),
		).Children(func() {
			ui.Text(text).Style(s.FontSize(fontCaption),
				s.SingleLine(true))
		})
	})
}

// foldRowBound 是 foldRow 的绑定版:标题/摘要/开合文案走
// 绑定,整行按钮只建一次不随摘要变化重建吞点击。
// 无障碍名固定「展开<段名>」:开合两态同名,点选按名
// 找得到(旧口径两态异名,测试只点展开态)。
func foldRowBound(tk *ui.Signal[*theme.Tokens], label string,
	title, summary func() string, open func() bool,
	onToggle func()) {
	rkit.FocusRing(ui.ButtonBase()).Label("展开"+label).OnClick(onToggle).Style(
		s.Width(s.Fill), s.PaddingY(spaceMD), s.Gap(spaceLG),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Hover(s.Of(
				s.Background(t.FillTertiary), s.Radius(6)))
		}),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(13),
			s.FontWeight(s.Weight(600)),
			s.SingleLine(true), s.NoShrink(true), s.MinWidth(96),
			s.MaxWidth(220),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.Text
			}))
		ui.Text(summary).Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		ui.Text(func() string {
			if open() {
				return "收起 ‹"
			}
			return "展开 ›"
		}).Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
	})
}

// subagentCompactRowBound 是 subagentCompactRow 的绑定版:
// get 在绑定内读当前投影,步数/工具/用时/活动只更新文本,
// 「子会话 ›」按钮只建一次不被逐秒重建吞点击。
func subagentCompactRowBound(tk *ui.Signal[*theme.Tokens],
	get func() (SubagentView, bool), onOpen func()) {
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
		s.Width(s.Fill), s.PaddingY(spaceXS)).Children(func() {
		ui.Box().Style(s.Margin(s.Pad(5, 0, 0, 0))).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sub, _ := get()
					return s.Background(
						rowToneColor(tk.Get(), subagentRowTone(sub)))
				}))
		})
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
				s.Width(s.Fill)).Children(func() {
				ui.Text(func() string {
					sub, _ := get()
					return sub.Title()
				}).Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)),
					s.SingleLine(true), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
				ui.Text(func() string {
					sub, _ := get()
					metrics := sub.MetricsShort()
					if sub.Status != SubagentDone {
						if metrics != "" {
							metrics = sub.StatusLabel() +
								" · " + metrics
						} else {
							metrics = sub.StatusLabel()
						}
					}
					return metrics
				}).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
			ui.Show(func() bool {
				sub, ok := get()
				return ok && sub.DetailLine() != ""
			}, func() {
				ui.Text(func() string {
					sub, _ := get()
					return sub.DetailLine()
				}).Style(s.FontSize(fontCaption),
					s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
		textAction(tk, "查看子会话", "子会话 ›", onOpen)
	})
}
