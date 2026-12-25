package ui

// 记忆查看页:宿主统一记忆服务的只读视图 + 删除。
//
// 为什么是宿主页面而不是插件:记忆是宿主能力(host.memory.*),数据在宿主的
// memory.Store 里;页面直接读同一个 Store,不需要经过 agent 进程。
// 页面只做展示/筛选/删除,写入仍由 agent 工具或宿主流程完成。

import (
	"fmt"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/design"
	"ada_chat/internal/memory"
	"ada_chat/internal/ui/kit"
)

// memoryViewLimit 是页面最多渲染多少条:再多也没人一屏屏看,先用搜索缩小。
const memoryViewLimit = 300

// openMemoryPage 打开记忆页并加载一次。
func (u *UI) openMemoryPage() {
	u.memoryPage = true
	u.teamOverviewPage = false
	u.settingsPageOpen = false
	u.providerPageOpen = false
	u.userMenu = false
	u.memQuery = ""
	u.memScope = ""
	u.memErr = ""
	u.memDeleteID = ""
	u.loadMemories()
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

// matchMemoryScope 支持「全部/global/bot/team 前缀/精确 scope」四种筛选。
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
