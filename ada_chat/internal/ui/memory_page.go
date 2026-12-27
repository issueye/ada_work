package ui

// 记忆页:顶部是每机器人四块常驻记忆（批 D，查看/编辑/删除/添加），
// 下方是统一记忆（可检索库）的视图 + 删除。
//
// 为什么是宿主页面而不是插件:记忆是宿主能力(host.memory.*),数据在宿主的
// memory.Store 里;页面直接读同一个 Store,不需要经过 agent 进程。
// 页面只做展示/筛选/删除,写入仍由 agent 工具或宿主流程完成。

import (
	"fmt"
	"strconv"
	"strings"

	mui "ada_chat/internal/mui"
	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"github.com/Cyenoch/mygoicons/lucide"
	"ada_chat/internal/lobe/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/memory"
	"ada_chat/internal/ui/kit"
)

// memoryViewLimit 是页面最多渲染多少条:再多也没人一屏屏看,先用搜索缩小。
const memoryViewLimit = 300

// openMemoryPage 打开记忆页并加载一次。
func (u *UI) openMemoryPage() { u.openMemoryPageForBot(0) }

// openMemoryPageForBot 打开记忆页并预选某机器人的记忆块(右键
// 「记忆块」直达);botID<=0 时按当前会话机器人/第一个默认。
func (u *UI) openMemoryPageForBot(botID int) {
	u.memoryPage = true
	u.collabPage = false
	u.settingsPageOpen = false
	u.providerPageOpen = false
	u.userMenu = false
	u.memQuery = ""
	u.memScope = ""
	u.memErr = ""
	u.memDeleteID = ""
	u.memBotID = botID
	u.loadMemories()
	u.loadMemoryBlocks()
}

// memorySidebarButton 是侧栏底部的记忆入口:图标+文字,一步直达
// 记忆页(记忆块+统一记忆),不必绕用户菜单。当前在记忆页时灰底选中。
func (u *UI) memorySidebarButton(c *mui.Context, tk *theme.Tokens) {
	b := mui.ButtonBase(c).Label("记忆").Row().Gap(spaceLG).AlignItems(mui.Center).
		Grow(1).Basis(0).MinWidth(0).MinHeight(28).Padding(spaceSM, spaceSM, spaceSM, spaceMD).
		Radius(6).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if u.memoryPage {
		b.Background(design.SelectedSurface(tk))
	} else if b.Hovered() {
		b.Background(design.HoverSurface(tk))
	}
	b.Children(func() {
		mui.Icon(c, lucide.Database()).FontSize(15).TextColor(tk.TextSecondary).Shrink(0)
		mui.Text(c, "记忆").FontSize(13).TextColor(tk.Text).SingleLine().
			Grow(1).Basis(0).MinWidth(0)
	})
	if b.Clicked() {
		u.openMemoryPage()
		c.Invalidate()
	}
}

// loadMemories 从宿主记忆服务取全量记录;页面自己筛选与截断。
func (u *UI) loadMemories() {
	recs, _, err := u.App.Memory().List("", 0, 0)
	u.memErr = ""
	if err != nil {
		u.memErr = "读取记忆失败: " + err.Error()
		u.memAll = nil
		return
	}
	u.memAll = recs
}

// filteredMemories 按作用域与关键词过滤;关键词对正文/标签/作用域做不区分大小写子串匹配。
func (u *UI) filteredMemories() []memory.Record {
	q := strings.ToLower(strings.TrimSpace(u.memQuery))
	scope := strings.TrimSpace(u.memScope)
	out := make([]memory.Record, 0, len(u.memAll))
	for _, r := range u.memAll {
		if !matchMemoryScope(string(r.Scope), scope) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(r.Text + " " + strings.Join(r.Tags, " ") + " " + string(r.Scope))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, r)
	}
	if len(out) > memoryViewLimit {
		out = out[:memoryViewLimit]
	}
	return out
}

// matchMemoryScope 支持「全部/global/bot/leader 前缀/精确 scope」四种筛选。
func matchMemoryScope(recScope, want string) bool {
	switch want {
	case "", "all":
		return true
	case "bot", "leader":
		return strings.HasPrefix(recScope, want+":")
	default:
		return recScope == want
	}
}

// memoryPageView 画整页记忆:顶部统计/筛选,主体按更新时间倒序,行内可删除。
func (u *UI) memoryPageView(c *mui.Context, tk *theme.Tokens) {
	u.pageFrame(c, tk, func() {
		u.memoryHeader(c, tk)
		if u.memErr != "" {
			mui.Text(c, u.memErr).FontSize(12).TextColor(tk.Error).Padding(space2XL, spaceLG)
		}
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Padding(space2XL, spaceLG, space2XL, space2XL).Gap(spaceLG).Children(func() {
				u.memoryBlocksSection(c, tk)
				recs := u.filteredMemories()
				if len(recs) == 0 {
					u.memoryEmpty(c, tk)
					return
				}
				for _, rec := range recs {
					u.memoryRow(c, tk, rec)
				}
			})
		})
	})
	u.memoryDeleteDialog(c)
}

// memoryHeader 是标题、统计、搜索、作用域筛选与刷新/返回。
func (u *UI) memoryHeader(c *mui.Context, tk *theme.Tokens) {
	stats, _ := u.App.Memory().Stats()
	u.pageHeader(c, tk, pageHeaderSpec{
		Title: "记忆",
		Meta:  fmt.Sprintf("%d 条 · %s · 所有会话共享", stats.Total, memBytes(stats.Bytes)),
		Actions: func() {
			if kit.Button(c, "刷新", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.loadMemories()
				u.loadMemoryBlocks()
			}
			if kit.BackButton(c, "返回对话").Clicked() {
				u.memoryPage = false
			}
		},
	})
	mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Padding(spaceXL, space2XL).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			kit.Input(c, &u.memQuery, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "搜索正文 / 标签 / 作用域",
			})
		})
		scope := u.memScope
		kit.Select(c, &scope, field.SelectProps{
			Variant: field.InputOutlined, Options: []field.SelectOption{
				{Value: "", Label: "全部作用域"},
				{Value: string(memory.Global), Label: "全局"},
				{Value: "bot", Label: "机器人"},
				{Value: "leader", Label: "编排共享"},
			},
		})
		u.memScope = scope
	})
}

// memoryRow 画一条记忆:作用域、重要度、标签、时间、正文与删除入口。
func (u *UI) memoryRow(c *mui.Context, tk *theme.Tokens, rec memory.Record) {
	card := mui.Column(c).FillWidth().Gap(spaceLG).Padding(spaceXL, space2XL).
		Radius(design.RadiusCard).Background(tk.BgContainer).Border(1, tk.BorderSecondary)
	card.Children(func() {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Text(c, string(rec.Scope)).FontSize(fontCaption).FontWeight(600).TextColor(tk.PrimaryText)
			if rec.Importance > 0 {
				mui.Text(c, fmt.Sprintf("重要度 %d", rec.Importance)).FontSize(fontCaption).TextColor(tk.TextTertiary)
			}
			for _, tag := range rec.Tags {
				mui.Text(c, "#"+tag).FontSize(fontCaption).TextColor(tk.TextTertiary)
			}
			mui.Spacer(c)
			mui.Text(c, rec.UpdatedAt.Local().Format("01-02 15:04")).FontSize(fontCaption).TextColor(tk.TextTertiary)
			if kit.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{Size: theme.Small, Title: "删除这条记忆", Danger: true}).Clicked() {
				u.memDeleteID = rec.ID
				u.memDeleteUp = true
			}
		})
		body := mui.Text(c, rec.Text).FontSize(fontBody).LineHeight(1.6).TextColor(tk.Text)
		// 长记录先显示约四行摘要，卡片高度可预测、列表可扫读；原文完整保留在
		// 同一节点的语义里，需要时可逐条展开/收起，不删除也不改写记忆。
		long := len([]rune(rec.Text)) > 180 || strings.Count(rec.Text, "\n") >= 5
		expanded := u.memExpanded[rec.ID]
		if long && !expanded {
			body.MaxLines(4)
		}
		if long {
			label := "展开全文"
			if expanded {
				label = "收起全文"
			}
			toggle := kit.Button(c, label, action.ButtonProps{Size: theme.Small, Variant: action.Text}).AlignSelf(mui.Start)
			if toggle.Clicked() {
				if u.memExpanded == nil {
					u.memExpanded = map[string]bool{}
				}
				u.memExpanded[rec.ID] = !expanded
				c.Invalidate()
			}
		}
	})
}

// memoryEmpty 区分「一条都没有」与「筛选没命中」。
func (u *UI) memoryEmpty(c *mui.Context, tk *theme.Tokens) {
	msg := "还没有任何记忆。机器人在对话里记下的偏好、约定与长期事实会出现在这里。"
	if strings.TrimSpace(u.memQuery) != "" || strings.TrimSpace(u.memScope) != "" {
		msg = "没有匹配的记忆，换个关键词或清掉筛选。"
	}
	mui.Column(c).AlignItems(mui.Center).Padding(space3XL, 48).Gap(spaceMD).Children(func() {
		mui.Icon(c, lucide.Database()).FontSize(22).TextColor(tk.TextTertiary)
		mui.Text(c, msg).FontSize(fontLabel).TextColor(tk.TextTertiary)
	})
}

// memoryDeleteDialog 删除前确认:记忆是不可撤销的(没有回收站)。
func (u *UI) memoryDeleteDialog(c *mui.Context) {
	if u.memDeleteID == "" {
		return
	}
	tk := theme.TokensOf(c)
	ok := kit.Modal(c, &u.memDeleteUp, feedback.ModalProps{
		Title: "删除这条记忆?", Width: 420, OkText: "删除", CancelText: "取消",
	}, func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			hintTip(c, tk, "删除后无法恢复；如果只是不想再被召回，可以留着自己判断。")
		})
	})
	if !ok {
		return
	}
	id := u.memDeleteID
	u.memDeleteUp = false
	u.memDeleteID = ""
	if _, err := u.App.Memory().Forget(id); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	u.loadMemories()
	feedback.ShowToast(c, feedback.ToastProps{Title: "记忆已删除", Type: feedback.ToastSuccess})
}

// memBytes 把字节数折成人类可读(复用 logs.go 的 humanBytes 会重名,这里单独一份)。
func memBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// ---- 记忆块区（批 D）----
//
// 每机器人四块 persona/user/project/task 在记忆页顶部整段展示：容量、
// 来源/更新时间审计、条目编辑/删除/添加全部页内展开（弹窗深度 0），
// 灰阶口径与全站一致，图标用 lucide SVG。persona 是 SOUL.md 全文编辑，
// 其余三块一条一行。统一记忆（可检索库）在下方，搜索只筛它。

// loadMemoryBlocks 按选中机器人加载四块；没选时默认当前会话机器人/第一个。
func (u *UI) loadMemoryBlocks() {
	if u.memBotID <= 0 || u.App.BotByID(u.memBotID) == nil {
		u.memBotID = 0
		if s := u.App.Current(); s != nil && s.BotID > 0 {
			u.memBotID = s.BotID
		} else if len(u.App.Bots) > 0 && u.App.Bots[0] != nil {
			u.memBotID = u.App.Bots[0].ID
		}
	}
	u.memBlockErr = ""
	u.memEditKind, u.memEditIdx, u.memAddKind, u.memClearKind = "", -1, "", ""
	if u.memBotID <= 0 {
		u.memBlocks = nil
		return
	}
	blocks, err := u.App.MemoryBlocks(u.memBotID)
	if err != nil {
		u.memBlockErr = "读取记忆块失败: " + err.Error()
		u.memBlocks = nil
		return
	}
	u.memBlocks = blocks
	for _, b := range blocks {
		if b.Kind == app.BlockPersona {
			u.memPersonaText = b.Text
		}
	}
}

// memoryBlocksSection 画四块：机器人选择 + 每块容量/审计/条目。
func (u *UI) memoryBlocksSection(c *mui.Context, tk *theme.Tokens) {
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		mui.Text(c, "记忆块").FontSize(fontBody).FontWeight(600).TextColor(tk.Text).SingleLine().Shrink(0)
		mui.Text(c, "每机器人四块常驻记忆，有容量上限；临时过程进任务文件，不进这里").
			FontSize(fontCaption).TextColor(tk.TextTertiary)
		mui.Spacer(c)
		if len(u.App.Bots) > 0 {
			opts := make([]field.SelectOption, 0, len(u.App.Bots))
			for _, b := range u.App.Bots {
				if b != nil {
					opts = append(opts, field.SelectOption{Value: strconv.Itoa(b.ID), Label: b.Name})
				}
			}
			sel := strconv.Itoa(u.memBotID)
			kit.Select(c, &sel, field.SelectProps{Variant: field.InputOutlined, Options: opts})
			if id, err := strconv.Atoi(sel); err == nil && id != u.memBotID {
				u.memBotID = id
				u.loadMemoryBlocks()
			}
		}
	})
	if u.memBlockErr != "" {
		mui.Text(c, u.memBlockErr).FontSize(fontCaption).TextColor(tk.Error)
	}
	if u.memBotID <= 0 {
		mui.Text(c, "还没有机器人，建好机器人后这里会出现它的四块记忆。").
			FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	for _, b := range u.memBlocks {
		u.memoryBlockCard(c, tk, b)
	}
	mui.Text(c, "统一记忆（可检索）").FontSize(fontBody).FontWeight(600).TextColor(tk.Text)
}

// memoryBlockCard 画一块：标题行（容量/更新/淘汰记账）+ 条目或 persona 全文。
func (u *UI) memoryBlockCard(c *mui.Context, tk *theme.Tokens, b app.MemoryBlockView) {
	mui.Column(c).FillWidth().Gap(spaceMD).Padding(spaceXL, space2XL).
		Radius(design.RadiusCard).Background(tk.BgContainer).Border(1, tk.BorderSecondary).
		Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Text(c, b.Title).FontSize(fontLabel).FontWeight(600).TextColor(tk.Text)
				mui.Text(c, fmt.Sprintf("%d/%d 字", b.Used, b.Cap)).
					FontSize(fontCaption).TextColor(tk.TextTertiary)
				if b.Evicted > 0 {
					mui.Text(c, fmt.Sprintf("已淘汰 %d 条", b.Evicted)).
						FontSize(fontCaption).TextColor(tk.TextTertiary)
				}
				mui.Spacer(c)
				if !b.Updated.IsZero() {
					mui.Text(c, "更新 "+b.Updated.Local().Format("01-02 15:04")).
						FontSize(fontCaption).TextColor(tk.TextTertiary)
				}
				if b.Kind != app.BlockPersona && len(b.Entries) > 0 {
					if kit.Button(c, "清空", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
						u.memClearKind = string(b.Kind)
					}
				}
			})
			if b.Kind == app.BlockProject && b.Workspace != "" {
				mui.Text(c, "工作区 "+b.Workspace).FontSize(fontCaption).TextColor(tk.TextTertiary)
			}
			if u.memClearKind == string(b.Kind) {
				mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
					mui.Text(c, "清空整块？删除后无法恢复。").FontSize(fontCaption).TextColor(tk.Error)
					if kit.Button(c, "确认清空", action.ButtonProps{Size: theme.Small}).Clicked() {
						u.memClearKind = ""
						if err := u.App.ClearMemoryBlock(u.memBotID, b.Kind); err != nil {
							u.memBlockErr = err.Error()
						}
						u.loadMemoryBlocks()
					}
					if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
						u.memClearKind = ""
					}
				})
			}
			if b.Kind == app.BlockPersona {
				u.memoryPersonaEditor(c, tk, b)
				return
			}
			if len(b.Entries) == 0 {
				mui.Text(c, "还没有条目。回顾与机器人写入的稳定事实会出现在这里，也可以手动添加。").
					FontSize(fontCaption).TextColor(tk.TextTertiary)
			}
			for i, e := range b.Entries {
				u.memoryBlockEntryRow(c, tk, b, i, e)
			}
			u.memoryBlockAddRow(c, tk, b)
		})
}

// memoryPersonaEditor persona 整段编辑（SOUL.md）：保存/清空都走宿主，
// 超注入上限明示。机器人与回顾不能写这一块，界面是唯一写入口之一。
func (u *UI) memoryPersonaEditor(c *mui.Context, tk *theme.Tokens, b app.MemoryBlockView) {
	mui.Text(c, "人格/语气/价值观，只许用户写；保存后下次进程启动注入。清空保存删除 SOUL.md。").
		FontSize(fontCaption).TextColor(tk.TextTertiary)
	if b.Used > b.Cap {
		mui.Text(c, "当前超过注入上限，注入时会被截断并明示；请精简。").
			FontSize(fontCaption).TextColor(tk.Error)
	}
	kit.TextArea(c, &u.memPersonaText, field.TextAreaProps{
		Variant: field.InputOutlined, Placeholder: "# 人格\n- 直接、可靠…",
		MinRows: 4, MaxRows: 10,
	}).Label("人格 persona")
	mui.Row(c).Gap(spaceMD).Children(func() {
		if kit.Button(c, "保存人格", action.ButtonProps{Size: theme.Small}).Clicked() {
			if err := u.App.WriteBotSoul(u.memBotID, u.memPersonaText); err != nil {
				u.memBlockErr = err.Error()
			} else {
				feedback.ShowToast(c, feedback.ToastProps{Title: "人格已保存，下次启动生效", Type: feedback.ToastSuccess})
			}
			u.loadMemoryBlocks()
		}
		if b.Text != "" {
			if kit.Button(c, "删除人格", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
				u.memClearKind = string(app.BlockPersona)
			}
		}
	})
	if u.memClearKind == string(app.BlockPersona) {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			mui.Text(c, "删除 SOUL.md？机器人将没有人格底色。").FontSize(fontCaption).TextColor(tk.Error)
			if kit.Button(c, "确认删除", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.memClearKind = ""
				if err := u.App.ClearMemoryBlock(u.memBotID, app.BlockPersona); err != nil {
					u.memBlockErr = err.Error()
				}
				u.loadMemoryBlocks()
			}
			if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
				u.memClearKind = ""
			}
		})
	}
}

// memoryBlockEntryRow 一条块记忆：正文 + 来源/时间/重要度审计 + 编辑/删除。
func (u *UI) memoryBlockEntryRow(c *mui.Context, tk *theme.Tokens, b app.MemoryBlockView, idx int, e app.MemoryBlockEntry) {
	editing := u.memEditKind == string(b.Kind) && u.memEditIdx == idx
	mui.Column(c).Gap(spaceSM).Children(func() {
		if editing {
			kit.Input(c, &u.memEditText, field.InputProps{Variant: field.InputOutlined})
			mui.Row(c).Gap(spaceMD).Children(func() {
				if kit.Button(c, "保存条目", action.ButtonProps{Size: theme.Small}).Clicked() {
					if err := u.App.UpdateMemoryBlockEntry(u.memBotID, b.Kind, idx, u.memEditText); err != nil {
						u.memBlockErr = err.Error()
					}
					u.loadMemoryBlocks()
				}
				if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
					u.memEditKind, u.memEditIdx = "", -1
				}
			})
			return
		}
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceSM).Children(func() {
				mui.Text(c, e.Text).FontSize(fontBody).LineHeight(1.5).TextColor(tk.Text)
				meta := "来源 " + e.Source
				if !e.At.IsZero() {
					meta += " · " + e.At.Local().Format("01-02 15:04")
				}
				if e.Importance > 0 {
					meta += fmt.Sprintf(" · 重要度 %d", e.Importance)
				}
				mui.Text(c, meta).FontSize(fontCaption).TextColor(tk.TextTertiary)
			})
			if kit.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{Size: theme.Small, Title: "编辑这条"}).Clicked() {
				u.memEditKind, u.memEditIdx, u.memEditText = string(b.Kind), idx, e.Text
			}
			if kit.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{Size: theme.Small, Title: "删除这条", Danger: true}).Clicked() {
				if err := u.App.DeleteMemoryBlockEntry(u.memBotID, b.Kind, idx); err != nil {
					u.memBlockErr = err.Error()
				}
				u.loadMemoryBlocks()
			}
		})
	})
}

// memoryBlockAddRow 手动添加一条（来源记「用户」；超限由宿主报错明示）。
func (u *UI) memoryBlockAddRow(c *mui.Context, tk *theme.Tokens, b app.MemoryBlockView) {
	if u.memAddKind != string(b.Kind) {
		if kit.Button(c, "添加条目", action.ButtonProps{Size: theme.Small, Variant: action.Text}).AlignSelf(mui.Start).Clicked() {
			u.memAddKind, u.memAddText = string(b.Kind), ""
		}
		return
	}
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			kit.Input(c, &u.memAddText, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "一句话稳定事实（≤300 字）",
			})
		})
		if kit.Button(c, "保存", action.ButtonProps{Size: theme.Small}).Clicked() {
			if _, err := u.App.AppendMemoryBlock(u.memBotID, b.Kind, u.memAddText, "用户", 4, ""); err != nil {
				u.memBlockErr = err.Error()
			}
			u.loadMemoryBlocks()
		}
		if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			u.memAddKind = ""
		}
	})
}
