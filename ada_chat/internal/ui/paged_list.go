package ui

// 分页上限列表(卡顿修复批5):框架 ui.List 虚拟化只适合独占
// 滚动区的列表(对话/任务已迁移);嵌在整页滚动里的长列表
// (日志行/记忆/能力/队列/收件箱/插件表/模型表等)旧口径
// ui.For 全量建节点无上限。pagedFor 给它们统一分页:默认
// 只挂载首 page 条,「显示更多」逐页展开,挂载上限
// pagedMaxShown 条明示(超了请用筛选/搜索缩小范围),可收起
// 回首屏——展开不回缩的旧病(对话 300 窗口)在此一并治。

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// pagedMaxShown 是分页列表挂载上限:再多建节点本身就是卡顿源,
// 明示用户用筛选/搜索缩小范围而不是继续堆。
const pagedMaxShown = 1000

// pagedFor 渲染分页列表:items/key/row 同 ui.For 口径,page
// 为每页条数。调用点须在 retained 稳定子树(不在 DynamicOn
// 重建段内),shown 信号随挂载存活。
func pagedFor[T any, K comparable](tk *ui.Signal[*theme.Tokens], page int,
	items func() []T, key func(T) K, row func(T)) {
	if page <= 0 {
		page = 100
	}
	shown := ui.NewSignal(page)
	// items 可能现折算(队列/插件表):memo 一帧只算一次。
	// 等值恒 false:同键内容变化(插件表展开详情/行状态)
	// 必须通知下游,行复用由 ui.For 的键+Equal 决定。
	allMemo := ui.NewMemoFunc(items, func(a, b []T) bool { return false })
	ui.For(func() []T {
		all := allMemo.Get()
		if n := shown.Get(); len(all) > n {
			return all[:n]
		}
		return all
	}, key, row)
	// 页脚:还有未显示时明示条数+显示更多;已展开时可收起。
	ui.DynamicOn(func() string {
		return strconv.Itoa(len(allMemo.Get())) + "\x00" + strconv.Itoa(shown.Get())
	}, func(string) {
		total := len(allMemo.Peek())
		n := shown.Peek()
		if total <= page {
			return
		}
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill), s.PaddingY(spaceSM)).Children(func() {
			ui.Text(func() string {
				t := len(allMemo.Get())
				cur := shown.Get()
				if cur > t {
					cur = t
				}
				return "已显示 " + strconv.Itoa(cur) + " / " + strconv.Itoa(t) + " 条"
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			if n < total && n < pagedMaxShown {
				rkit.Button(tk, "显示更多", rkit.BtnOutline, func() {
					next := shown.Peek() + page
					if next > pagedMaxShown {
						next = pagedMaxShown
					}
					shown.Set(next)
				})
			}
			if n >= pagedMaxShown && total > pagedMaxShown {
				ui.Text("已达挂载上限，请用筛选或搜索缩小范围").Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			}
			if n > page {
				rkit.Button(tk, "收起", rkit.BtnOutline, func() {
					shown.Set(page)
				})
			}
		})
	})
}
