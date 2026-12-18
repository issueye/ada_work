package ui

// 对话列表与标题栏的公共画法。主对话和子代理抽屉共用这一套:
// 标题 + 标签 + 元信息 + 尾部动作,消息行则按 user/assistant/tool 同样渲染。
// 子代理只把 messageView.ReadOnly 打开,隐藏复制/重新生成与嵌套查看入口。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// headerChip 是标题行/元信息行里的一个灰色小标签。
type headerChip struct {
	Label string
	Icon  *mui.SVG
	Tip   string
	Color display.TagColor
}

type conversationHeaderSpec struct {
	Title    string
	Chips    []headerChip
	Meta     []headerChip
	Tail     string
	Live     bool
	Trailing func()
}

// conversationHeader 画对话卡片的标题栏;主对话与子代理抽屉共用。
func (u *UI) conversationHeader(c *mui.Context, tk *theme.Tokens, h conversationHeaderSpec) {
	mui.Row(c).Height(chatHeaderHeight).Shrink(0).Padding(spaceLG, space2XL).Gap(spaceLG).
		AlignItems(mui.Center).Justify(mui.SpaceBetween).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceSM).Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Text(c, h.Title).FontSize(15).FontWeight(600).TextColor(tk.Text).
					SingleLine().MaxWidth(560)
				for _, chip := range h.Chips {
					headerChipTag(c, chip)
				}
			})
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				for _, chip := range h.Meta {
					headerChipTag(c, chip)
				}
				if h.Tail != "" {
					mui.Text(c, "·").FontSize(12).TextColor(tk.TextTertiary)
					if h.Live {
						feedback.Spin(c, feedback.SpinProps{CustomSize: 11}, nil).AlignSelf(mui.Center)
					}
					display.Text(c, h.Tail, display.TextProps{Type: display.TextSecondary, FontSize: 12})
				}
			})
		})
		if h.Trailing != nil {
			mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(h.Trailing)
		}
	})
}

func headerChipTag(c *mui.Context, chip headerChip) {
	color := chip.Color
	if color == "" {
		color = display.TagGray
	}
	tag := kit.Tag(c, chip.Label, display.TagProps{
		Variant: display.TagBorderless, Color: color, Size: theme.Small, Icon: chip.Icon,
	})
	if chip.Tip != "" {
		overlay.Tooltip(c, tag, chip.Tip, overlay.TooltipProps{})
	}
}

// messageView 决定同一条消息在主对话与子代理里怎么署名、是否允许操作。
type messageView struct {
	UserName       string
	AssistantName  string
	StreamingLabel string
	ReadOnly       bool
}

func (v messageView) userName(u *UI) string {
	if v.UserName != "" {
		return v.UserName
	}
	return u.App.UserName()
}

func (v messageView) assistantName(u *UI) string {
	if v.AssistantName != "" {
		return v.AssistantName
	}
	return u.assistantName()
}

func (v messageView) streamingLabel() string {
	if v.StreamingLabel != "" {
		return v.StreamingLabel
	}
	return "思考中"
}

// subagentToolState 把子会话 transcript 的 tool 状态映射成卡片状态。
func subagentToolState(status string) app.ToolState {
	switch status {
	case "running":
		return app.ToolRunning
	case "", "ok":
		return app.ToolDone
	default:
		return app.ToolFailed
	}
}
