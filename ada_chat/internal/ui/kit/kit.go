// Package kit 是宿主接入 Onevra 组件的薄适配层。
//
// ada_chat 的页面布局、业务状态和事件仍由 internal/ui 自己拥有;这里只把
// 重复出现的原子控件(按钮、图标按钮、徽章、模态框)换成 Onevra 的实现。
// 参数类型沿用宿主原先使用的描述结构,调用点可以逐个迁移而不用改动业务逻辑。
// 颜色、圆角、材质全部来自 Onevra 组件读取的当前帧主题,不在这里另藏一套色值。
package kit

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"ada_chat/internal/design"
)

// ButtonVariant 别名让调用方继续使用原有按钮语义。
type ButtonVariant = action.ButtonVariant

const (
	ButtonPrimary = action.Primary
	ButtonLink    = action.Link
)

// ButtonProps 与宿主原有按钮描述兼容。
type ButtonProps = action.ButtonProps

// Button 创建 Onevra 按钮。Primary 是赤陶实心主操作;Default/Filled 使用
// 描边或柔和填充的次级操作;Text/Link 是无底色的安静操作。Onevra 只有一档
// 标准尺寸,Small 在保持相同圆角、颜色与字重的前提下收紧高度和内边距,
// 让密集的表单/工具栏行仍能保持节奏。
func Button(c *mui.Context, label string, p action.ButtonProps) mui.Element {
	variant := components.ButtonOutline
	switch p.Variant {
	case action.Primary:
		variant = components.ButtonPrimary
	case action.Filled:
		variant = components.ButtonSecondary
	case action.Text:
		variant = components.ButtonGhost
	case action.Link:
		variant = components.ButtonLink
	case action.Dashed:
		variant = components.ButtonOutline
	}
	b := components.Button(c, label, variant)
	if p.Size == theme.Small && p.Variant != action.Link {
		b.Height(28).PaddingX(10).Gap(4)
	}
	// 描边/柔和次按钮是真实可点击控件：边界与装饰性分隔线分开，达到非文本
	// 对比 3:1。悬停/按下的填充与主色卷仍由 Onevra Button 原生状态绘制。
	if p.Variant == action.Default || p.Variant == action.Dashed || p.Variant == action.Filled {
		if tk := theme.TokensOf(c); tk != nil {
			b.Border(1, design.ControlBorder(tk))
		}
	}
	return b
}

// DangerButton 是危险动作的描边触发按钮（删除供应商等）。Onevra Button 暂无
// danger 变体，这里沿用同一几何/尺寸，只把文字与边界切到语义危险色；确认框
// 仍由调用方弹出，不改变动作本身。
func DangerButton(c *mui.Context, label string, size theme.Size) mui.Element {
	tk := theme.TokensOf(c)
	b := components.Button(c, label, components.ButtonOutline)
	if size == theme.Small {
		b.Height(28).PaddingX(10).Gap(4)
	}
	if tk != nil {
		b.Border(1, tk.Error).TextColor(tk.Error)
	}
	return b
}

// dangerPrimaryButton 是危险确认框里的实心确认键：沿用 Onevra Primary 的
// 几何与交互，但填充改用语义危险色，和普通「保存/创建」的暖色主按钮区分。
func dangerPrimaryButton(c *mui.Context, label string) mui.Element {
	tk := theme.TokensOf(c)
	b := components.Button(c, label, components.ButtonPrimary)
	if tk == nil {
		return b
	}
	bg, fg := tk.Error, mui.RGB(255, 255, 255)
	if tk.Dark {
		// 暗色危险色是提亮的暖粉，实心按钮上改用深色字保持高对比。
		fg = mui.Hex("#291B14")
	}
	if !b.IsDisabled() {
		switch {
		case b.Pressed():
			bg = tk.ErrorActive
		case b.Hovered():
			bg = tk.ErrorHover
		}
	}
	return b.Background(bg).TextColor(fg).Border(1, bg)
}

// destructiveConfirmLabel 识别确认按钮文案是否属于不可逆/放弃性动作。
// 文案由宿主各调用点提供，名单保持显式，避免误把「拒绝」「保存」染红。
func destructiveConfirmLabel(label string) bool {
	switch label {
	case "删除", "确认移除", "移出", "清空", "放弃更改":
		return true
	}
	return false
}

// ActionIconProps 与宿主原有图标按钮描述兼容。
type ActionIconProps = action.ActionIconProps

// ActionIcon 创建 Onevra 图标按钮(自带无障碍标签与玻璃质感提示)。
// 小尺寸映射到 Onevra 的紧凑图标按钮;其余用标准图标按钮。
func ActionIcon(c *mui.Context, icon *mui.SVG, p action.ActionIconProps) mui.Element {
	style := components.IconButtonPlain
	if p.Size == theme.Small && p.BlockSize <= 0 && p.GlyphSize <= 0 {
		style = components.IconButtonCompact
	}
	b := components.IconButton(c, icon, p.Title, style)
	if style == components.IconButtonCompact {
		// Onevra Compact 的 20px 方框适合组件内部密集表头，却低于桌面端可靠的
		// 指针目标，也让消息底部的三个相邻动作难以点中。保留 12px 视觉字形，
		// 把宿主所有紧凑图标按钮的透明命中区统一扩到 32×32。
		b.Size(32, 32)
	}
	if p.Active {
		b.Background(theme.TokensOf(c).PrimaryBg)
	}
	if p.Danger {
		// 破坏性图标静息时保持安静的中性色，悬停/键盘聚焦才点亮危险色，
		// 既提供明确预警，也不让成排的垃圾桶把列表变成一片红。
		if tk := theme.TokensOf(c); tk != nil && (b.Hovered() || b.Focused()) {
			b.TextColor(tk.Error)
		}
	}
	return b
}

// TagProps 沿用宿主标签描述;Onevra Badge 只保留 tone/icon,其余字段作为
// 兼容输入被忽略。
type TagProps = display.TagProps

// Tag 把宿主的语义标签映射到 Onevra Badge 的五种色调。
func Tag(c *mui.Context, label string, p display.TagProps) mui.Element {
	tone := components.BadgeNeutral
	switch p.Color {
	case display.TagError, display.TagRed, display.TagMagenta, display.TagVolcano:
		tone = components.BadgeDanger
	case display.TagWarning, display.TagGold, display.TagOrange, display.TagYellow:
		tone = components.BadgeWarning
	case display.TagSuccess, display.TagGreen, display.TagLime:
		tone = components.BadgeSuccess
	case display.TagInfo, display.TagProcessing, display.TagBlue, display.TagGeekblue, display.TagCyan, display.TagPurple:
		tone = components.BadgeAccent
	}
	return components.Badge(c, label, components.BadgeOptions{Tone: tone, Icon: p.Icon})
}

// ModalProps 沿用宿主原有模态框描述。
type ModalProps = feedback.ModalProps

// Modal 使用 Onevra Dialog + Button + IconButton 绘制模态面板。
//
// 保留调用约定:*open 为真时构建;取消、右上角关闭、Esc 与点击遮罩由 Onevra
// Dialog 自己把 *open 置为 false;确认按钮点击当帧返回 true,由调用方决定何时
// 把 *open 置为 false(例如校验失败时保持打开)。面板的玻璃材质、暖色描边、
// 16 DIP 圆角、阴影与入场/退场动效都来自 Onevra 组件。
func Modal(c *mui.Context, open *bool, p feedback.ModalProps, content func()) bool {
	return modal(c, open, p, 0, content)
}

// ModalTall 是大弹窗口径:面板高度固定为窗体高度的 80%,不随内容
// 多少伸缩。标题行固定,正文区占满剩余高度且不套外层滚动——调用方
// 自己安排内部滚动区(左右两栏各自滚动、列表区滚动等),底部操作
// 由调用方放在正文末尾并保持可见。后台执行/任务收件箱/运行日志/
// 技能自检这类查看型大弹窗统一走这里;表单与确认弹窗仍用 Modal
// 按内容高度。
func ModalTall(c *mui.Context, open *bool, p feedback.ModalProps, content func()) bool {
	_, winH := c.Size()
	return modal(c, open, p, winH*0.8, content)
}

func modal(c *mui.Context, open *bool, p feedback.ModalProps, height float32, content func()) bool {
	if open == nil {
		return false
	}
	width := p.Width
	if width <= 0 {
		width = 520
	}
	title := p.Title
	if title == "" {
		title = "对话框"
	}
	ok := false
	components.Dialog(c, open, components.DialogOptions{Label: title}, func(panel mui.Element) {
		if p.Width > 0 {
			panel.Width(width)
		}
		if height > 0 {
			panel.Height(height)
		}
		// 标题行:左侧标题,右侧是真正的 Onevra 图标按钮。
		mui.Row(c).FillWidth().AlignItems(mui.Center).Gap(design.Space2XL).Shrink(0).Children(func() {
			if p.Title != "" {
				components.Text(c, p.Title).Bold().SingleLine().Grow(1).Shrink(1).MinWidth(0)
			} else {
				mui.Spacer(c)
			}
			if ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: "关闭"}).Clicked() {
				*open = false
			}
		})
		if height > 0 {
			// 固定高度:正文区占满标题与底部操作之间的剩余空间,
			// 滚动由调用方在内部安排,不再套一层整页滚动。
			mui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(content)
		} else {
			// 正文:较长内容在面板内部滚动,标题和底部操作始终可见。
			mui.Scroll(c).Shrink(1).Children(func() {
				mui.Column(c).Children(content)
			})
		}
		if !p.NoFooter {
			cancel := p.CancelText
			if cancel == "" {
				cancel = "取消"
			}
			confirm := p.OkText
			if confirm == "" {
				confirm = "确定"
			}
			mui.Row(c).FillWidth().Wrap().Justify(mui.End).AlignItems(mui.Center).
				Gap(design.SpaceLG).Shrink(0).Children(func() {
				if components.Button(c, cancel, components.ButtonOutline).Clicked() {
					*open = false
				}
				var confirmBtn mui.Element
				if destructiveConfirmLabel(confirm) {
					confirmBtn = dangerPrimaryButton(c, confirm)
				} else {
					confirmBtn = components.Button(c, confirm, components.ButtonPrimary)
				}
				if confirmBtn.Clicked() {
					ok = true
				}
			})
		}
	})
	return ok
}
