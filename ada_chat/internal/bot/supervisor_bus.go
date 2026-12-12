// supervisor_bus.go 是 bus.* 反向方法的协议适配：身份从控制会话绑定来，
// 所有读改写都回 UI 线程，错误码映射成 seamerr 让 agent 侧能区分限流/越权/上限。
package bot

import (
	"encoding/json"
	"errors"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/bus"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

func busSeamErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	var be *bus.Error
	if errors.As(err, &be) {
		msg = be.Msg
	}
	switch bus.CodeOf(err) {
	case bus.CodeInvalid:
		return seamerr.New(seamerr.ErrInvalid, "bus", msg, false)
	case bus.CodeLimit:
		return seamerr.New(seamerr.ErrLimit, "bus", msg, false)
	case bus.CodeRateLimit:
		return seamerr.New(seamerr.ErrRateLimit, "bus", msg, true)
	case bus.CodeDenied:
		return seamerr.New(seamerr.ErrDenied, "bus", msg, false)
	case bus.CodeUnimplemented:
		return seamerr.Unimplemented("bus", msg)
	case bus.CodeUnavailable:
		return seamerr.New(seamerr.ErrUnavailable, "bus", msg, true)
	default:
		return err
	}
}

func (s *Supervisor) rpcBusPublish(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID     string            `json:"sessionId"`
		Topic         string            `json:"topic"`
		Text          string            `json:"text"`
		Attrs         map[string]string `json:"attrs,omitempty"`
		ReplyTo       string            `json:"replyTo,omitempty"`
		CorrelationID string            `json:"correlationId,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, busSeamErr(bus.Invalid("bus.publish 参数非法"))
	}
	if p.SessionID == "" {
		return nil, busSeamErr(bus.Invalid("bus.publish 需要 sessionId"))
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out app.BusPublishView
		op  error
	)
	if !s.app.OnUI(func() {
		out, op = s.app.BusPublish(bind.BotID, bind.SessionID, bus.PublishRequest{
			Topic: p.Topic, Text: p.Text, Attrs: p.Attrs,
			ReplyTo: p.ReplyTo, CorrelationID: p.CorrelationID,
		})
	}) {
		return nil, busSeamErr(bus.Denied("界面线程未响应"))
	}
	if op != nil {
		return nil, busSeamErr(op)
	}
	return out, nil
}

func (s *Supervisor) rpcBusSubscribe(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID    string            `json:"sessionId"`
		Topic        string            `json:"topic"`
		Mode         string            `json:"mode,omitempty"`
		Where        map[string]string `json:"where,omitempty"`
		ExpiresInSec int               `json:"expiresInSec,omitempty"`
		AllowSelf    bool              `json:"allowSelf,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, busSeamErr(bus.Invalid("bus.subscribe 参数非法"))
	}
	if p.SessionID == "" {
		return nil, busSeamErr(bus.Invalid("bus.subscribe 需要 sessionId"))
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var expires time.Duration
	if p.ExpiresInSec > 0 {
		expires = time.Duration(p.ExpiresInSec) * time.Second
	}
	var (
		out app.BusSubscribeView
		op  error
	)
	if !s.app.OnUI(func() {
		out, op = s.app.BusSubscribe(bind.BotID, bind.SessionID, p.Topic, bus.Mode(p.Mode), expires, p.Where, p.AllowSelf)
	}) {
		return nil, busSeamErr(bus.Denied("界面线程未响应"))
	}
	if op != nil {
		return nil, busSeamErr(op)
	}
	return out, nil
}

func (s *Supervisor) rpcBusUnsubscribe(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		ID        string `json:"id"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, busSeamErr(bus.Invalid("bus.unsubscribe 需要 sessionId"))
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	if p.ID == "" {
		return nil, busSeamErr(bus.Invalid("bus.unsubscribe 需要 id"))
	}
	var (
		ok bool
		op error
	)
	if !s.app.OnUI(func() {
		ok, op = s.app.BusUnsubscribe(bind.BotID, bind.SessionID, p.ID)
	}) {
		return nil, busSeamErr(bus.Denied("界面线程未响应"))
	}
	if op != nil {
		return nil, busSeamErr(op)
	}
	return map[string]bool{"ok": ok}, nil
}

func (s *Supervisor) rpcBusList(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, busSeamErr(bus.Invalid("bus.list 需要 sessionId"))
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out app.BusListView
		ok  bool
	)
	ok = s.app.OnUI(func() {
		out = s.app.BusList(bind.BotID, bind.SessionID)
	})
	if !ok {
		return nil, busSeamErr(bus.Denied("界面线程未响应"))
	}
	return out, nil
}

func (s *Supervisor) rpcBusDrain(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID      string `json:"sessionId"`
		SubscriptionID string `json:"subscriptionId,omitempty"`
		Limit          int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, busSeamErr(bus.Invalid("bus.drain 需要 sessionId"))
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out bus.DrainResult
		op  error
	)
	// drain 站在 llm/request 的关键路径上，不能等 UI 线程 5 秒。
	if !s.app.OnUIWithin(func() {
		out, op = s.app.BusDrain(bind.BotID, bind.SessionID, p.SubscriptionID, p.Limit)
	}, 500*time.Millisecond) {
		return nil, busSeamErr(bus.Unavailable("宿主忙，本次不注入总线消息"))
	}
	if op != nil {
		return nil, busSeamErr(op)
	}
	return out, nil
}
