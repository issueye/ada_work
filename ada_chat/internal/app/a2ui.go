package app

// A2UI 界面 pending 队列:agent 经反向方法 a2ui.render 下发声明式
// surface(扁平组件 + dataModel 原样 JSON),桌面弹窗渲染,用户动作
// 回送等待中的工具调用。结构参照 question.go:真源在 app 队列,
// 插件只是渲染通道,重载/晚装载靠 pending 补画;轮次结束清理。
// 协议口径见 ada_go/docs/a2ui.md。

import (
	"encoding/json"
	"fmt"
	"time"
)

// A2UISurface 是一次等待用户操作的 A2UI 界面。Components/DataModel
// 是 agent 下发的原始 JSON,桌面不解析组件语义(校验在 agent 侧
// a2ui-helper 与入队前的限额复核),只透传给渲染插件。
type A2UISurface struct {
	BotID      int
	Turn       int
	ID         string
	SurfaceID  string
	Title      string
	Components json.RawMessage
	DataModel  json.RawMessage
	Timeout    time.Duration
	At         time.Time
}

// A2UIAction 是用户在界面上发出的动作(Button 点击)。
type A2UIAction struct {
	Name              string          `json:"name"`
	SourceComponentID string          `json:"sourceComponentId,omitempty"`
	Context           json.RawMessage `json:"context,omitempty"`
}

// a2uiAnswerer 是引擎的可选能力:把动作路由回等待中的 RPC 请求。
// 与 questionAnswerer 同口径用可选接口,不改 BotEngine。
type a2uiAnswerer interface {
	A2UIAction(botID int, id string, action *A2UIAction, dataModel json.RawMessage) error
}

// BotA2UI 收到一次界面渲染请求;同一 id 只入队一次。
func (a *App) BotA2UI(botID, turn int, s A2UISurface) {
	s.BotID, s.Turn = botID, turn
	if s.ID == "" {
		a.a2uiSeq++
		s.ID = fmt.Sprintf("a2ui-%d-%d", botID, a.a2uiSeq)
	}
	a.a2uiMu.Lock()
	if a.a2uiOwner == nil {
		a.a2uiOwner = map[string]A2UISurface{}
	}
	if _, ok := a.a2uiOwner[s.ID]; ok {
		a.a2uiMu.Unlock()
		return
	}
	a.a2uiOwner[s.ID] = s
	a.a2uiMu.Unlock()

	a.apply(func() {
		if m, _ := a.botTurn(botID, turn); m != nil {
			m.clearRetry()
		}
		for _, x := range a.A2UISurfaces {
			if x.ID == s.ID {
				return
			}
		}
		a.A2UISurfaces = append(a.A2UISurfaces, s)
		title := s.Title
		if title == "" {
			title = s.SurfaceID
		}
		a.recordRunDecision(botID, turn, "等待操作界面："+title)
		a.recordDecisionInbox(botID, turn, "decision:a2ui:"+s.ID,
			"需操作：等待界面动作", title)
		a.WakeMailboxConsumers()
	})
}

// AnswerA2UI 回送一次界面结果;action 为 nil 表示用户取消。
// 找不到 id 时按「已超时/该轮已结束」宽容处理,不报错。
func (a *App) AnswerA2UI(id string, action *A2UIAction, dataModel json.RawMessage) error {
	a.a2uiMu.Lock()
	s, ok := a.a2uiOwner[id]
	delete(a.a2uiOwner, id)
	a.a2uiMu.Unlock()
	if !ok {
		return nil
	}
	a.resolveInboxKey("decision:a2ui:" + id)
	verdict := "已操作界面"
	if action == nil {
		verdict = "界面已取消"
	}
	a.mailboxDecisionAnswer(s.BotID, s.Turn, "decision:a2ui:"+id, verdict)
	a.recordRunDecision(s.BotID, s.Turn, verdict)
	a.apply(func() {
		for i := range a.A2UISurfaces {
			if a.A2UISurfaces[i].ID == id {
				a.A2UISurfaces = append(a.A2UISurfaces[:i], a.A2UISurfaces[i+1:]...)
				return
			}
		}
	})
	if a.Engine == nil {
		return fmt.Errorf("机器人进程还没有接上")
	}
	aa, ok := a.Engine.(a2uiAnswerer)
	if !ok {
		return fmt.Errorf("当前引擎不支持回送界面动作")
	}
	return aa.A2UIAction(s.BotID, id, action, dataModel)
}

// ExpireA2UI 按宿主侧清理一张待操作界面(工具超时或 RPC ctx 取消时调用)。
// 不回调引擎(工具调用方自己已按超时/取消返回);只摘除队列与收件箱条目。
func (a *App) ExpireA2UI(id string) {
	a.a2uiMu.Lock()
	_, ok := a.a2uiOwner[id]
	delete(a.a2uiOwner, id)
	a.a2uiMu.Unlock()
	if !ok {
		return
	}
	a.resolveInboxKey("decision:a2ui:" + id)
	a.apply(func() {
		for i := range a.A2UISurfaces {
			if a.A2UISurfaces[i].ID == id {
				a.A2UISurfaces = append(a.A2UISurfaces[:i], a.A2UISurfaces[i+1:]...)
				return
			}
		}
	})
}

// A2UISurfacesForTurn 返回某机器人某一轮的待操作界面列表(主对话内联渲染用)。
func (a *App) A2UISurfacesForTurn(botID, turn int) []A2UISurface {
	if a == nil || botID <= 0 || turn <= 0 {
		return nil
	}
	out := make([]A2UISurface, 0, 2)
	for _, s := range a.A2UISurfaces {
		if s.BotID == botID && s.Turn == turn {
			out = append(out, s)
		}
	}
	return out
}

// removeA2UISurfaces 丢掉属于某一轮的界面;回合结束/失败/停止后
// 用户不必再操作(等待中的工具调用由 ctx 取消/超时收尾)。
func (a *App) removeA2UISurfaces(botID, turn int) {
	a.a2uiMu.Lock()
	for id, s := range a.a2uiOwner {
		if s.BotID == botID && s.Turn == turn {
			delete(a.a2uiOwner, id)
		}
	}
	a.a2uiMu.Unlock()

	kept := a.A2UISurfaces[:0]
	for _, s := range a.A2UISurfaces {
		if s.BotID == botID && s.Turn == turn {
			a.resolveInboxKey("decision:a2ui:" + s.ID)
			continue
		}
		kept = append(kept, s)
	}
	a.A2UISurfaces = kept
}
