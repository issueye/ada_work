package ui

// 记忆页:顶部是每机器人四块常驻记忆（批 D，查看/编辑/删除/添加），
// 下方是统一记忆（可检索库）的视图 + 删除。
//
// 为什么是宿主页面而不是插件:记忆是宿主能力(host.memory.*),数据在宿主的
// memory.Store 里;页面直接读同一个 Store,不需要经过 agent 进程。
// 页面只做展示/筛选/删除,写入仍由 agent 工具或宿主流程完成。
// 视图真保留式实现见 memory_page_retained.go(批 E)。

import (
	"fmt"
	"strings"

	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"
	"ada_chat/internal/lobe/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/memory"
)

// memoryViewLimit 是页面最多渲染多少条:再多也没人一屏屏看,先用搜索缩小。
const memoryViewLimit = 300

// openMemoryPage 打开记忆页并加载一次。
func (u *UI) openMemoryPage() { u.openMemoryPageForBot(0) }

// openMemoryPageForBot 打开记忆页并预选某机器人的记忆块(右键
// 「记忆块」直达);botID<=0 时按当前会话机器人/第一个默认。
func (u *UI) openMemoryPageForBot(botID int) {
	u.closeHostPages()
	u.memoryPage = true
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
