package controlacp

// ACP 侧的提问通道:把 seam/ask 的请求转成 `_ada/ask` 反向方法,由客户端
// (ada_chat)弹窗回答;`_ada/notify` 是单向通知。两个方法都是项目扩展,
// 不占用 ACP 标准方法名;客户端不支持时连接会返回方法不存在,由工具层报错。

import (
	"context"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

const (
	// AskMethod 是向客户端提问的反向方法。
	AskMethod = "_ada/ask"
	// NotifyMethod 是单向通知的反向方法。
	NotifyMethod = "_ada/notify"
	// AskerName 是 ACP client 在 ask 注册表里的名字。
	AskerName = "acp-client"
)

type acpAskOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type askResponse struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
	Text     string `json:"text,omitempty"`
}

// Ask 向客户端提问并等待回答。
func (e *Endpoint) Ask(ctx context.Context, req ask.Request) (ask.Answer, error) {
	if e == nil || e.conn == nil {
		return ask.Answer{}, control.Unavailable("ACP 连接不可用")
	}
	if req.SessionID == "" {
		return ask.Answer{}, control.Invalid("ACP 提问需要 sessionId")
	}
	params := map[string]any{
		"sessionId":     req.SessionID,
		"question":      req.Question,
		"allowFreeText": req.AllowFreeText,
	}
	if len(req.Options) > 0 {
		options := make([]acpAskOption, 0, len(req.Options))
		for _, o := range req.Options {
			options = append(options, acpAskOption{ID: o.ID, Label: o.Label, Description: o.Description})
		}
		params["options"] = options
	}
	if req.Timeout > 0 {
		params["timeoutSeconds"] = int(req.Timeout / time.Second)
	}
	var res askResponse
	if err := e.conn.Call(ctx, AskMethod, params, &res); err != nil {
		return ask.Answer{}, err
	}
	switch res.Outcome {
	case "answered":
		if res.OptionID == "" && res.Text == "" {
			return ask.Answer{}, control.Invalid("ACP 提问响应为空")
		}
		return ask.Answer{OptionID: res.OptionID, Text: res.Text}, nil
	case "cancelled":
		// 用户取消:交给 seam 统一映射成 ECANCELED。
		return ask.Answer{}, context.Canceled
	default:
		return ask.Answer{}, control.Invalid("ACP 提问响应非法: " + res.Outcome)
	}
}

// Notify 发送一条单向通知;客户端不支持时返回错误。
func (e *Endpoint) Notify(ctx context.Context, n ask.Notification) error {
	if e == nil || e.conn == nil {
		return control.Unavailable("ACP 连接不可用")
	}
	if n.SessionID == "" {
		return control.Invalid("ACP 通知需要 sessionId")
	}
	params := map[string]any{
		"sessionId": n.SessionID,
		"title":     n.Title,
		"text":      n.Text,
		"level":     n.Level,
	}
	var res struct{}
	return e.conn.Call(ctx, NotifyMethod, params, &res)
}

type acpAsker struct {
	ep *Endpoint
}

func (a *acpAsker) Name() string { return AskerName }

func (a *acpAsker) Ask(ctx context.Context, req ask.Request) (ask.Answer, error) {
	return a.ep.Ask(ctx, req)
}

func (a *acpAsker) Notify(ctx context.Context, n ask.Notification) error {
	return a.ep.Notify(ctx, n)
}

// Asker 返回把提问转成 ACP 反向调用的 ask.Asker。
func (e *Endpoint) Asker() ask.Asker { return &acpAsker{ep: e} }

// BindAsk 把 ACP client 注册为提问通道;由宿主装配层决定是否调用。
func (e *Endpoint) BindAsk(ctx *kernel.Context) (kernel.Dispose, error) {
	reg, err := kernel.Service[*ask.Registry](ctx, ask.ServiceName)
	if err != nil {
		return nil, err
	}
	return reg.Register(e.Asker())
}

var _ ask.Asker = (*acpAsker)(nil)
