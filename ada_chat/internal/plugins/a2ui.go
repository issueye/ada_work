package plugins

// A2UI 界面插件通道:把反向方法 a2ui.render 的 surface 交给
// ada_tsx 组件(A2uiSurface.tsx)渲染。参照 ask.go:待操作真源在
// app.A2UISurfaces,插件只是通道,重载或晚装载时用
// host.a2ui.pending 补画;动作经 host.a2ui.action 回到
// app.AnswerA2UI,再路由到等待中的工具调用。超时由 agent 侧决定。

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"ada_chat/internal/app"
)

const (
	a2uiPluginID = "a2ui-helper"
	// a2uiEvent 是宿主 → 插件的「有新界面」事件,payload 为 A2UIPending。
	a2uiEvent = "a2ui"
	// a2uiClear 表示队首界面已结束(动作/取消/回合结束)。
	a2uiClear = "a2ui.clear"
)

// A2UIPending 是下发给渲染组件的队首界面;字段名与
// A2uiSurface.tsx 读取的 JSON 一致。Components/DataModel 原样透传。
type A2UIPending struct {
	ID         string          `json:"id"`
	BotID      int             `json:"botId,omitempty"`
	SurfaceID  string          `json:"surfaceId"`
	Title      string          `json:"title,omitempty"`
	Components json.RawMessage `json:"components"`
	DataModel  json.RawMessage `json:"dataModel,omitempty"`
	TimeoutMs  int             `json:"timeoutMs,omitempty"`
}

// A2UIActionIn 是组件回传的用户动作。
type A2UIActionIn struct {
	Name              string          `json:"name"`
	SourceComponentID string          `json:"sourceComponentId,omitempty"`
	Context           json.RawMessage `json:"context,omitempty"`
}

// exposeA2UI 暴露界面渲染用到的宿主服务(默认拒绝,需在清单
// capabilities 声明 host.a2ui.*)。
func (h *Host) exposeA2UI() {
	_ = h.exposeHost("host", "a2ui.pending", func() A2UIPending {
		if p := h.snapshot().A2UI; p != nil {
			return *p
		}
		return A2UIPending{}
	})
	_ = h.exposeHost("host", "a2ui.action", func(id string, action A2UIActionIn, dataModel json.RawMessage) (bool, error) {
		return h.answerA2UI(id, &action, dataModel)
	})
	_ = h.exposeHost("host", "a2ui.cancel", func(id string) (bool, error) {
		return h.answerA2UI(id, nil, nil)
	})
}

// answerA2UI 把动作/取消送回 app;action 为 nil 表示取消。所有 app
// 改动都送到 UI 线程做(同 answerAsk)。
func (h *Host) answerA2UI(id string, action *A2UIActionIn, dataModel json.RawMessage) (bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return false, fmt.Errorf("界面 id 不能为空")
	}
	var out *app.A2UIAction
	if action != nil {
		if strings.TrimSpace(action.Name) == "" {
			return false, fmt.Errorf("动作 name 不能为空")
		}
		out = &app.A2UIAction{
			Name:              action.Name,
			SourceComponentID: action.SourceComponentID,
			Context:           action.Context,
		}
	}
	var err error
	if !h.onUI(func() { err = h.app.AnswerA2UI(id, out, dataModel) }) {
		return false, fmt.Errorf("宿主忙，动作未送达")
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// SyncA2UI 把队首界面的变化推给渲染插件;每帧调用,只在 id 变化时
// 发事件(同 SyncAsk)。
func (h *Host) SyncA2UI() {
	if h == nil {
		return
	}
	s := h.snapshot()
	id := ""
	if s.A2UI != nil {
		id = s.A2UI.ID
	}
	h.mu.Lock()
	if id == h.a2uiID {
		h.mu.Unlock()
		return
	}
	h.a2uiID = id
	h.mu.Unlock()

	if id == "" {
		if err := h.emitTo(a2uiPluginID, a2uiClear, nil); err != nil {
			log.Printf("[plugin] A2UI 界面未接收 a2ui.clear: %v", err)
		}
		return
	}
	if err := h.emitTo(a2uiPluginID, a2uiEvent, s.A2UI); err != nil {
		log.Printf("[plugin] A2UI 界面未接收 a2ui: %v", err)
	}
}

// a2uiPendingOf 把 app 的一条界面转成下发形状;超时按剩余时间折算。
func a2uiPendingOf(s app.A2UISurface) *A2UIPending {
	p := &A2UIPending{
		ID: s.ID, BotID: s.BotID, SurfaceID: s.SurfaceID, Title: s.Title,
		Components: s.Components, DataModel: s.DataModel,
	}
	if s.Timeout > 0 {
		left := s.Timeout - time.Since(s.At)
		if left < 0 {
			left = 0
		}
		p.TimeoutMs = int(left.Milliseconds())
	}
	return p
}
