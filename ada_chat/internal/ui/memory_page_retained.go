package ui

// 记忆页真保留式实现(批 E)。共存挂载/快照单向/状态归属口径同
// 插件列表页(见 docs/mygo-retained-rewrite-recipe.md):
//   - 跨关合状态(筛选/展开/编辑/确认)归宿主 UI 字段,进快照;
//   - 输入草稿是挂载期信号,OnChange 写回宿主字段(宿主是真相,
//     保存读宿主字段);草稿文本不进 DynamicOn 键,打字不重建区;
//   - 作用域/机器人选择改胶囊行(配方:下拉优先胶囊),删除确认改
//     行内两段式(深度 0,不再弹窗)。

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/memory"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type memorySnapshot struct {
	Meta        string
	Err         string
	SidebarOpen bool
	Scope       string
	Filtered    bool // 有筛选条件(空状态文案区分)
	Records     []memRecordItem
	Bots        []memBotItem
	MemBotID    int
	BlockErr    string
	Blocks      []app.MemoryBlockView
	EditKind    string
	EditIdx     int
	AddKind     string
	ClearKind   string
}

type memBotItem struct {
	ID   int
	Name string
}

type memRecordItem struct {
	ID        string
	Scope     string
	Meta      string // 重要度 + 标签
	Time      string
	Text      string
	Long      bool
	Expanded  bool
	Confirm   bool // 行内删除确认展开
}

type memoryBridge struct {
	*rkit.Bridge[memorySnapshot]
	muiCtx   *mui.Context
	rowBuilds int
}

func (u *UI) memoryBridge() *memoryBridge {
	if u.memoryRetained == nil {
		u.memoryRetained = &memoryBridge{Bridge: rkit.NewBridge[memorySnapshot]()}
	}
	return u.memoryRetained
}

// memoryPageView 是整页入口(mui 每帧调用):折算快照推桥,挂子树。
func (u *UI) memoryPageView(c *mui.Context, tk *theme.Tokens) {
	br := u.memoryBridge()
	br.muiCtx = c
	br.Push(u.memorySnapshotOf(), tk)
	mui.Custom(c, "memory-retained", func() {
		br.Builds++
		br.view(u)
	}).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
}

func (u *UI) memorySnapshotOf() *memorySnapshot {
	stats, _ := u.App.Memory().Stats()
	snap := &memorySnapshot{
		Meta:        fmt.Sprintf("%d 条 · %s · 所有会话共享", stats.Total, memBytes(stats.Bytes)),
		Err:         u.memErr,
		SidebarOpen: u.sidebarOpen,
		Scope:       u.memScope,
		Filtered:    strings.TrimSpace(u.memQuery) != "" || strings.TrimSpace(u.memScope) != "",
		MemBotID:    u.memBotID,
		BlockErr:    u.memBlockErr,
		Blocks:      u.memBlocks,
		EditKind:    u.memEditKind,
		EditIdx:     u.memEditIdx,
		AddKind:     u.memAddKind,
		ClearKind:   u.memClearKind,
	}
	for _, b := range u.App.Bots {
		if b != nil {
			snap.Bots = append(snap.Bots, memBotItem{ID: b.ID, Name: b.Name})
		}
	}
	for _, rec := range u.filteredMemories() {
		var meta []string
		if rec.Importance > 0 {
			meta = append(meta, fmt.Sprintf("重要度 %d", rec.Importance))
		}
		for _, tag := range rec.Tags {
			meta = append(meta, "#"+tag)
		}
		snap.Records = append(snap.Records, memRecordItem{
			ID:       rec.ID,
			Scope:    string(rec.Scope),
			Meta:     strings.Join(meta, "  "),
			Time:     rec.UpdatedAt.Local().Format("01-02 15:04"),
			Text:     rec.Text,
			Long:     len([]rune(rec.Text)) > 180 || strings.Count(rec.Text, "\n") >= 5,
			Expanded: u.memExpanded[rec.ID],
			Confirm:  u.memDeleteID == rec.ID,
		})
	}
	return snap
}

func (br *memoryBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Background(t.BgContainer)}
			if snap := br.Snap.Get(); snap != nil && snap.SidebarOpen {
				attrs = append(attrs, s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(t.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		br.header(u)
		rkit.Divider(tk)
		br.filterBar(u)
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Err != ""
		}, func() {
			ui.Text(func() string { return br.Snap.Get().Err }).Style(
				s.FontSize(12), s.Padding(style.Pad(space2XL, spaceLG)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(
				s.Padding(style.Pad(space2XL, spaceLG, space2XL, space2XL)),
				s.Gap(spaceLG), s.Width(s.Fill),
			).Children(func() {
				br.blocksSection(u)
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && len(snap.Records) == 0
				}, func() { br.empty() })
				ui.For(func() []memRecordItem {
					if snap := br.Snap.Get(); snap != nil {
						return snap.Records
					}
					return nil
				}, func(r memRecordItem) string { return r.ID }, func(r memRecordItem) {
					br.recordRow(u, r)
				})
			})
		})
	})
}

func (br *memoryBridge) header(u *UI) {
	tk := br.Tk
	ui.Row().Style(
		s.Height(chatHeaderHeight), s.NoShrink(true),
		s.Padding(style.Pad(spaceLG, space2XL)), s.Gap(spaceLG), s.Align(s.Center),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Text("记忆").Style(s.FontSize(15), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Meta
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			rkit.Button(tk, "刷新", rkit.BtnOutline, func() {
				u.loadMemories()
				u.loadMemoryBlocks()
				br.muiCtx.Invalidate()
			})
			rkit.BackButton(tk, "返回对话", func() {
				u.memoryPage = false
				br.muiCtx.Invalidate()
			})
		})
	})
}

// filterBar 是搜索 + 作用域胶囊。查询草稿挂载期信号,写回宿主字段
// 触发快照重筛;作用域胶囊选中态进快照。
func (br *memoryBridge) filterBar(u *UI) {
	tk := br.Tk
	query := ui.NewSignal(u.memQuery)
	ui.Row().Style(
		s.Gap(spaceLG), s.Align(s.Center), s.Wrap(true),
		s.Padding(style.Pad(spaceXL, space2XL)),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(200)).Children(func() {
			rkit.Input(tk, query, "搜索记忆", "搜索正文 / 标签 / 作用域", func() {
				u.memQuery = query.Peek()
				br.muiCtx.Invalidate()
			})
		})
		rkit.Capsules(tk, func() []rkit.Capsule {
			scope := ""
			if snap := br.Snap.Get(); snap != nil {
				scope = snap.Scope
			}
			opts := []struct{ v, l string }{
				{"", "全部作用域"},
				{string(memory.Global), "全局"},
				{"bot", "机器人"},
				{"leader", "编排共享"},
			}
			out := make([]rkit.Capsule, 0, len(opts))
			for _, o := range opts {
				out = append(out, rkit.Capsule{Value: o.v, Label: o.l, Selected: scope == o.v})
			}
			return out
		}, func(v string) {
			u.memScope = v
			br.muiCtx.Invalidate()
		})
	})
}

func (br *memoryBridge) empty() {
	tk := br.Tk
	ui.Column().Style(
		s.Align(s.Center), s.Padding(style.Pad(space3XL, 48)), s.Gap(spaceMD),
	).Children(func() {
		ui.Icon(lucide.Database()).Style(s.Width(22), s.Height(22),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text(func() string {
			if snap := br.Snap.Get(); snap != nil && snap.Filtered {
				return "没有匹配的记忆，换个关键词或清掉筛选。"
			}
			return "还没有任何记忆。机器人在对话里记下的偏好、约定与长期事实会出现在这里。"
		}).Style(s.FontSize(fontLabel),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
}

// recordRow 是一条统一记忆卡片;删除走行内两段确认(深度 0)。
func (br *memoryBridge) recordRow(u *UI, r memRecordItem) {
	br.rowBuilds++
	tk := br.Tk
	rkit.Card(tk, false, spaceLG, func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text(r.Scope).Style(s.FontSize(fontCaption), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
			if r.Meta != "" {
				ui.Text(r.Meta).Style(s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			}
			ui.Spacer()
			ui.Text(r.Time).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			rkit.IconButton(tk, lucide.Trash2(), "删除这条记忆", true, func() {
				u.memDeleteID = r.ID
				br.muiCtx.Invalidate()
			})
		})
		body := ui.Text(r.Text).Style(s.FontSize(fontBody), s.LineHeight(1.6),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		// 长记录先显示约四行摘要,原文完整保留,逐条展开/收起。
		if r.Long && !r.Expanded {
			body.Style(s.MaxLines(4))
		}
		if r.Long {
			label := "展开全文"
			if r.Expanded {
				label = "收起全文"
			}
			ui.Row().Children(func() {
				rkit.Button(tk, label, rkit.BtnGhost, func() {
					if u.memExpanded == nil {
						u.memExpanded = map[string]bool{}
					}
					u.memExpanded[r.ID] = !r.Expanded
					br.muiCtx.Invalidate()
				})
			})
		}
		if r.Confirm {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text("删除这条记忆?删除后无法恢复。").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
				rkit.Button(tk, "删除", rkit.BtnPrimary, func() {
					u.memDeleteID = ""
					if _, err := u.App.Memory().Forget(r.ID); err != nil {
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						u.loadMemories()
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "记忆已删除", Type: feedback.ToastSuccess})
					}
					br.muiCtx.Invalidate()
				})
				rkit.Button(tk, "取消", rkit.BtnOutline, func() {
					u.memDeleteID = ""
					br.muiCtx.Invalidate()
				})
			})
		}
	})
}

// blocksSection 是记忆块区:整区 DynamicOn 按块+编辑状态键重建
// (区小;草稿文本不进键,打字不重建)。统一记忆标题在区尾。
func (br *memoryBridge) blocksSection(u *UI) {
	ui.DynamicOn(func() string {
		snap := br.Snap.Get()
		if snap == nil {
			return ""
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d\x00%s\x00%s\x00%d\x00%s\x00%s", snap.MemBotID, snap.BlockErr,
			snap.EditKind, snap.EditIdx, snap.AddKind, snap.ClearKind)
		for _, bot := range snap.Bots {
			fmt.Fprintf(&b, "\x00bot%d:%s", bot.ID, bot.Name)
		}
		for _, blk := range snap.Blocks {
			// persona 全文不进键(草稿打字经宿主字段回流不重建区)。
			fmt.Fprintf(&b, "\x00%s|%s|%d/%d|%d|%s|%s", blk.Kind, blk.Title,
				blk.Used, blk.Cap, blk.Evicted, blk.Workspace,
				blk.Updated.Format("01-02 15:04"))
			for _, e := range blk.Entries {
				fmt.Fprintf(&b, "\x00%s|%s|%s|%d", e.Text, e.Source,
					e.At.Format("01-02 15:04"), e.Importance)
			}
		}
		return b.String()
	}, func(string) {
		snap := br.Snap.Peek()
		if snap == nil {
			return
		}
		br.blocksBody(u, snap)
	})
}

func (br *memoryBridge) blocksBody(u *UI, snap *memorySnapshot) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text("记忆块").Style(s.FontSize(fontBody), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text("每机器人四块常驻记忆，有容量上限；临时过程进任务文件，不进这里").
				Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Spacer()
			if len(snap.Bots) > 0 {
				rkit.Capsules(tk, func() []rkit.Capsule {
					out := make([]rkit.Capsule, 0, len(snap.Bots))
					for _, bot := range snap.Bots {
						out = append(out, rkit.Capsule{
							Value: strconv.Itoa(bot.ID), Label: bot.Name,
							Selected: snap.MemBotID == bot.ID,
						})
					}
					return out
				}, func(v string) {
					if id, err := strconv.Atoi(v); err == nil && id != u.memBotID {
						u.memBotID = id
						u.loadMemoryBlocks()
						br.muiCtx.Invalidate()
					}
				})
			}
		})
		if snap.BlockErr != "" {
			ui.Text(snap.BlockErr).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
		}
		if snap.MemBotID <= 0 {
			ui.Text("还没有机器人，建好机器人后这里会出现它的四块记忆。").
				Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		} else {
			for _, blk := range snap.Blocks {
				br.blockCard(u, snap, blk)
			}
		}
		ui.Text("统一记忆（可检索）").Style(s.FontSize(fontBody),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
	})
}

func (br *memoryBridge) blockCard(u *UI, snap *memorySnapshot, blk app.MemoryBlockView) {
	tk := br.Tk
	rkit.Card(tk, false, spaceMD, func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text(blk.Title).Style(s.FontSize(fontLabel), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(fmt.Sprintf("%d/%d 字", blk.Used, blk.Cap)).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			if blk.Evicted > 0 {
				ui.Text(fmt.Sprintf("已淘汰 %d 条", blk.Evicted)).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			}
			ui.Spacer()
			if !blk.Updated.IsZero() {
				ui.Text("更新 "+blk.Updated.Local().Format("01-02 15:04")).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			}
			if blk.Kind != app.BlockPersona && len(blk.Entries) > 0 {
				rkit.Button(tk, "清空", rkit.BtnGhost, func() {
					u.memClearKind = string(blk.Kind)
					br.muiCtx.Invalidate()
				})
			}
		})
		if blk.Kind == app.BlockProject && blk.Workspace != "" {
			ui.Text("工作区 "+blk.Workspace).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
		if snap.ClearKind == string(blk.Kind) && blk.Kind != app.BlockPersona {
			br.clearConfirm(u, blk, "清空整块？删除后无法恢复。", "确认清空")
		}
		if blk.Kind == app.BlockPersona {
			br.personaEditor(u, snap, blk)
			return
		}
		if len(blk.Entries) == 0 {
			ui.Text("还没有条目。回顾与机器人写入的稳定事实会出现在这里，也可以手动添加。").
				Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
		for i, e := range blk.Entries {
			br.entryRow(u, snap, blk, i, e)
		}
		br.addRow(u, snap, blk)
	})
}

func (br *memoryBridge) clearConfirm(u *UI, blk app.MemoryBlockView, text, confirm string) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Text(text).Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
		rkit.Button(tk, confirm, rkit.BtnOutline, func() {
			u.memClearKind = ""
			if err := u.App.ClearMemoryBlock(u.memBotID, blk.Kind); err != nil {
				u.memBlockErr = err.Error()
			}
			u.loadMemoryBlocks()
			br.muiCtx.Invalidate()
		})
		rkit.Button(tk, "取消", rkit.BtnGhost, func() {
			u.memClearKind = ""
			br.muiCtx.Invalidate()
		})
	})
}

func (br *memoryBridge) personaEditor(u *UI, snap *memorySnapshot, blk app.MemoryBlockView) {
	tk := br.Tk
	ui.Text("人格/语气/价值观，只许用户写；保存后下次进程启动注入。清空保存删除 SOUL.md。").
		Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	if blk.Used > blk.Cap {
		ui.Text("当前超过注入上限，注入时会被截断并明示；请精简。").
			Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
	}
	draft := ui.NewSignal(u.memPersonaText)
	rkit.TextArea(tk, draft, "人格 persona", "# 人格\n- 直接、可靠…", 4, 10, func() {
		u.memPersonaText = draft.Peek()
	})
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
		rkit.Button(tk, "保存人格", rkit.BtnOutline, func() {
			if err := u.App.WriteBotSoul(u.memBotID, u.memPersonaText); err != nil {
				u.memBlockErr = err.Error()
			} else {
				feedback.ShowToast(br.muiCtx, feedback.ToastProps{
					Title: "人格已保存，下次启动生效", Type: feedback.ToastSuccess})
			}
			u.loadMemoryBlocks()
			br.muiCtx.Invalidate()
		})
		if blk.Text != "" {
			rkit.Button(tk, "删除人格", rkit.BtnGhost, func() {
				u.memClearKind = string(app.BlockPersona)
				br.muiCtx.Invalidate()
			})
		}
	})
	if snap.ClearKind == string(app.BlockPersona) {
		br.clearConfirm(u, blk, "删除 SOUL.md？机器人将没有人格底色。", "确认删除")
	}
}

func (br *memoryBridge) entryRow(u *UI, snap *memorySnapshot, blk app.MemoryBlockView, idx int, e app.MemoryBlockEntry) {
	tk := br.Tk
	editing := snap.EditKind == string(blk.Kind) && snap.EditIdx == idx
	if editing {
		draft := ui.NewSignal(u.memEditText)
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill)).Children(func() {
			rkit.Input(tk, draft, "编辑条目", "", func() {
				u.memEditText = draft.Peek()
			})
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
				rkit.Button(tk, "保存条目", rkit.BtnOutline, func() {
					if err := u.App.UpdateMemoryBlockEntry(u.memBotID, blk.Kind, idx, u.memEditText); err != nil {
						u.memBlockErr = err.Error()
					}
					u.loadMemoryBlocks()
					br.muiCtx.Invalidate()
				})
				rkit.Button(tk, "取消", rkit.BtnGhost, func() {
					u.memEditKind, u.memEditIdx = "", -1
					br.muiCtx.Invalidate()
				})
			})
		})
		return
	}
	meta := "来源 " + e.Source
	if !e.At.IsZero() {
		meta += " · " + e.At.Local().Format("01-02 15:04")
	}
	if e.Importance > 0 {
		meta += fmt.Sprintf(" · 重要度 %d", e.Importance)
	}
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceSM)).Children(func() {
			ui.Text(e.Text).Style(s.FontSize(fontBody), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(meta).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		rkit.IconButton(tk, lucide.Pencil(), "编辑这条", false, func() {
			u.memEditKind, u.memEditIdx, u.memEditText = string(blk.Kind), idx, e.Text
			br.muiCtx.Invalidate()
		})
		rkit.IconButton(tk, lucide.Trash2(), "删除这条", true, func() {
			if err := u.App.DeleteMemoryBlockEntry(u.memBotID, blk.Kind, idx); err != nil {
				u.memBlockErr = err.Error()
			}
			u.loadMemoryBlocks()
			br.muiCtx.Invalidate()
		})
	})
}

func (br *memoryBridge) addRow(u *UI, snap *memorySnapshot, blk app.MemoryBlockView) {
	tk := br.Tk
	if snap.AddKind != string(blk.Kind) {
		ui.Row().Children(func() {
			rkit.Button(tk, "添加条目", rkit.BtnGhost, func() {
				u.memAddKind, u.memAddText = string(blk.Kind), ""
				br.muiCtx.Invalidate()
			})
		})
		return
	}
	draft := ui.NewSignal(u.memAddText)
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
		rkit.Input(tk, draft, "添加条目内容", "一句话稳定事实（≤300 字）", func() {
			u.memAddText = draft.Peek()
		})
		rkit.Button(tk, "保存", rkit.BtnOutline, func() {
			if _, err := u.App.AppendMemoryBlock(u.memBotID, blk.Kind, u.memAddText, "用户", 4, ""); err != nil {
				u.memBlockErr = err.Error()
			}
			u.loadMemoryBlocks()
			br.muiCtx.Invalidate()
		})
		rkit.Button(tk, "取消", rkit.BtnGhost, func() {
			u.memAddKind = ""
			br.muiCtx.Invalidate()
		})
	})
}

