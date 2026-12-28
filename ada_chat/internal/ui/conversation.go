package ui

// 对话公共画法。标题栏真保留式在 conversation_retained.go;
// 这里只留消息署名口径(messageView)与尚未迁移调用方
// (工作台/摘要卡/输入区)共用的 mui 纯文字钮——那几件翻完
// 后本文件整删 mui 部分,只留 messageView。

import (
	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
)

// plainTextButton 是顶栏纯文字动作的 mui 形态(待迁移调用方
// 专用):无描边盒子,悬停一档灰底,圆角 6。retained 形态见
// plainTextButtonRetained。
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
