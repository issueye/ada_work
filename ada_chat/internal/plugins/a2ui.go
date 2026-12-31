package plugins

// A2UI 界面插件通道:把反向方法 a2ui.render 的 surface 直接内联画在
// 主对话对应轮次的消息流里(组件 ui/A2uiInline.tsx),不再弹窗。
//
// 数据真源在 app.A2UISurfaces:每条 surface 记录所属 BotID/Turn(即助手消息
// ID),UI 在画那条助手消息时按 BotID+Turn 取出所有待操作界面并挂载独立的
// A2uiInline 实例(props.surface);用户动作经 host.a2ui.action/cancel 回到
// app.AnswerA2UI,再路由到等待中的工具调用。超时由 agent/supervisor 决定
// 并调 app.ExpireA2UI 清理。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

const (
	a2uiPluginID  = "a2ui-helper"
	a2uiComponent = "A2uiInline"
)

// A2UIPending 是下发给内联渲染组件的一条界面数据;字段名与
// A2uiInline.tsx 读取的 JSON 一致。Components/DataModel 以数组/对象
// 传给 props(goToJS 直接把 json.RawMessage 当 []byte,必须先解开)。
type A2UIPending struct {
	ID         string `json:"id"`
	BotID      int    `json:"botId,omitempty"`
	SurfaceID  string `json:"surfaceId"`
	Title      string `json:"title,omitempty"`
	Components any    `json:"components"`
	DataModel  any    `json:"dataModel,omitempty"`
	TimeoutMs  int    `json:"timeoutMs,omitempty"`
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
	_ = h.exposeHost("host", "a2ui.pending", func() *A2UIPending {
		if p := h.snapshot().A2UI; p != nil {
			return p
		}
		return nil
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

// A2UIForTurn 返回某机器人某一轮(turn = 助手消息 ID)待内联渲染的界面列表。
// 供 retained 行计算 DynamicOn 重建键:pending 增删时该行内联卡随之刷新。
func (h *Host) A2UIForTurn(botID, turn int) []app.A2UISurface {
	if h == nil || h.app == nil {
		return nil
	}
	return h.app.A2UISurfacesForTurn(botID, turn)
}

// A2UITurnSignature 生成某轮 pending A2UI 的稳定签名(按 id 与剩余超时段),
// 供宿主行键感知界面出现/消失。
func (h *Host) A2UITurnSignature(botID, turn int) string {
	list := h.A2UIForTurn(botID, turn)
	if len(list) == 0 {
		return ""
	}
	parts := make([]string, 0, len(list))
	for _, s := range list {
		parts = append(parts, s.ID)
	}
	return strings.Join(parts, ",")
}

// A2UITurnSignatures 一趟扫全表给出某机器人各轮的签名
// (turn -> A2UITurnSignature 同口径),供消息流整帧折算
// 预计算(卡顿修复批2:每行扫全表是 O(n²))。无 pending
// 返回 nil。
func (h *Host) A2UITurnSignatures(botID int) map[int]string {
	if h == nil || h.app == nil || botID <= 0 {
		return nil
	}
	var out map[int]string
	for _, s := range h.app.A2UISurfaces {
		if s.BotID != botID {
			continue
		}
		if out == nil {
			out = map[int]string{}
		}
		if prev := out[s.Turn]; prev != "" {
			out[s.Turn] = prev + "," + s.ID
		} else {
			out[s.Turn] = s.ID
		}
	}
	return out
}

// DrawA2UIInlineRetained 在主对话消息流中内联挂载一轮的所有待操作 A2UI 界面。
// 只在 retained 行构建期调用;每个 surface 用 props.surface 挂一个全新实例,
// 不监听全局广播事件,因此同轮多张界面、不同机器人并行界面互不串扰。
func (h *Host) DrawA2UIInlineRetained(botID, turn int) {
	if h == nil {
		return
	}
	list := h.A2UIForTurn(botID, turn)
	if len(list) == 0 || !h.app.PluginEnabled(a2uiPluginID) {
		return
	}
	h.tsxMu.Lock()
	tp, ok := h.tsxPlugins[a2uiPluginID]
	var mod string
	var viewFn func(string, any) func()
	if ok {
		mod = tp.components[a2uiComponent]
		viewFn = tp.app.ViewFuncProps
	}
	h.tsxMu.Unlock()
	if !ok || mod == "" || viewFn == nil {
		return
	}
	for _, surf := range list {
		p := a2uiPendingOf(surf)
		props := map[string]any{"surface": p}
		draw := viewFn(mod, props)
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(680), s.PaddingY(4)).Children(func() {
			draw()
		})
	}
}

func rawToAny(raw json.RawMessage, fallback any) any {
	if len(raw) == 0 {
		return fallback
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return fallback
	}
	return v
}

// a2uiPendingOf 把 app 的一条界面转成下发形状;超时按剩余时间折算。
func a2uiPendingOf(s app.A2UISurface) *A2UIPending {
	p := &A2UIPending{
		ID: s.ID, BotID: s.BotID, SurfaceID: s.SurfaceID, Title: s.Title,
		Components: rawToAny(s.Components, []any{}),
		DataModel:  rawToAny(s.DataModel, map[string]any{}),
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
