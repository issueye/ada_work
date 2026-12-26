package ui

// 对话列表与标题栏的公共画法。主对话和子代理抽屉共用这一套:
// 标题 + 标签 + 元信息 + 尾部动作,消息行则按 user/assistant/tool 同样渲染。
// 子代理只把 messageView.ReadOnly 打开,隐藏复制/重新生成与嵌套查看入口。

import (
	"strings"

	"ada_chat/internal/design"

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
	Title string
	// Mode 是标题旁的模式标识:强调色纯文字,不再 chip 色块。
	Mode *headerChip
	// Subtitle 是标题行灰字(机器人名 · 主会话/旁聊),窄窗省略。
	Subtitle string
	Chips    []headerChip
	Meta     []headerChip
	Tail     string
	Live     bool
	Trailing func()
}

// conversationHeader 画对话标题栏;主对话与子代理抽屉共用。
// 去 AI 味:标题加粗 + 强调色模式字 + 灰字副标题;模型/思考/路径/条数
// 降为标题下一行弱化元信息;右侧动作纯文字按钮,无描边盒子。
func (u *UI) conversationHeader(c *mui.Context, tk *theme.Tokens, h conversationHeaderSpec) {
	width, _ := c.Size()
	mui.Row(c).Height(chatHeaderHeight).Shrink(0).Padding(spaceLG, space2XL).Gap(spaceLG).
		AlignItems(mui.Center).Justify(mui.SpaceBetween).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceXS).Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Text(c, h.Title).FontSize(15).FontWeight(600).TextColor(tk.Text).
					SingleLine().MaxWidth(560).MinWidth(0)
				if h.Mode != nil {
					modeLabel(c, tk, *h.Mode)
				}
				for _, chip := range h.Chips {
					headerChipTag(c, chip)
				}
				if h.Subtitle != "" && width >= 900 {
					mui.Text(c, h.Subtitle).FontSize(12).TextColor(tk.TextTertiary).SingleLine()
				}
			})
			meta := make([]string, 0, len(h.Meta)+1)
			for _, chip := range h.Meta {
				meta = append(meta, chip.Label)
			}
			if h.Tail != "" {
				meta = append(meta, h.Tail)
			}
			if len(meta) > 0 {
				mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
					if h.Live {
						kit.Spin(c, feedback.SpinProps{CustomSize: 10}, nil).AlignSelf(mui.Center)
					}
					mui.Text(c, strings.Join(meta, " · ")).FontSize(10.5).
						TextColor(tk.TextTertiary).SingleLine().MinWidth(0)
				})
			}
		})
		if h.Trailing != nil {
			mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(h.Trailing)
		}
	})
}

// modeLabel 是标题旁的模式标识:强调色纯文字(强调色只绑模式标识等小信号)。
func modeLabel(c *mui.Context, tk *theme.Tokens, chip headerChip) {
	el := mui.Text(c, chip.Label).FontSize(12).FontWeight(600).TextColor(tk.PrimaryText).SingleLine().Shrink(0)
	if chip.Tip != "" {
		kit.Tooltip(c, el, chip.Tip, overlay.TooltipProps{})
	}
}

// plainTextButton 是顶栏纯文字动作(任务/技能/协作):无描边盒子,
// 悬停一档灰底,圆角 6。
func plainTextButton(c *mui.Context, tk *theme.Tokens, label string) mui.Element {
	b := mui.ButtonBase(c).Label(label).Row().AlignItems(mui.Center).
		MinHeight(26).PaddingX(spaceLG).Radius(6).Cursor(mui.CursorPointer)
	if b.Hovered() {
		b.Background(design.HoverSurface(tk))
	}
	b.Children(func() {
		mui.Text(c, label).FontSize(13).TextColor(tk.TextSecondary).SingleLine()
	})
	return b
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
		kit.Tooltip(c, tag, chip.Tip, overlay.TooltipProps{})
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
