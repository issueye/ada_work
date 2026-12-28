package ui

// 对话公共画法。标题栏真保留式在 conversation_retained.go;
// 这里只留消息署名口径(messageView)。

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
