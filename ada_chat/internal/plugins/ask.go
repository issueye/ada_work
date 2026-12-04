package plugins

// 提问表单插件:把 ACP 扩展 `_ada/ask` 的提问交给 ada_t 组件(AskForm.aui)渲染。
//
// 待答提问的真源仍然在 app.Questions:插件只是通道,重载或晚装载时用
// host.ask.pending 补画;回答经 host.ask.answer 回到 app.AnswerQuestion,
// 再路由到等待中的 ACP 请求。超时由 agent 侧决定,组件只展示提示。

import (
	_ "embed"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
)

//go:embed AskForm.aui
var askAUI string

const (
	askPluginID = "chat-ask"
	// askEvent 是宿主 → 插件的「有新提问」事件,payload 为 AskForm。
	askEvent = "ask"
	// askClear 表示队首提问已结束(回答/取消/回合结束)。
	askClear = "ask.clear"
)

// AskOption 是提问的一个选项。
type AskOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AskItem 是一道题;字段名与 AskForm.aui 读取的 JSON 一致。
type AskItem struct {
	ID            string      `json:"id"`
	Question      string      `json:"question"`
	Options       []AskOption `json:"options,omitempty"`
	AllowFreeText bool        `json:"allowFreeText,omitempty"`
}

// AskForm 是一次提问(一题或多题)。
type AskForm struct {
	ID        string    `json:"id"`
	BotID     int       `json:"botId,omitempty"`
	Items     []AskItem `json:"items"`
	TimeoutMs int       `json:"timeoutMs,omitempty"`
}

// AskAnswer 是组件回传的一道题的回答。
type AskAnswer struct {
	ID       string `json:"id"`
	OptionID string `json:"optionId,omitempty"`
	Text     string `json:"text,omitempty"`
}

// loadBuiltinAsk 编译并装载提问表单组件。
func (h *Host) loadBuiltinAsk() error {
	pkg, err := adat.CompileSource("AskForm.aui", askAUI)
	if err != nil {
		return fmt.Errorf("编译提问表单: %w", err)
	}
	m := &plugin.Manifest{
		ID: askPluginID, Name: "提问表单", Version: "0.1.0", Kind: "ui",
		Caps: []string{"ui"},
		UI: &ada_plugin.Spec{
			APIVersion:   ada_plugin.APIVersion,
			Dir:          ".",
			Entry:        "AskForm",
			Components:   []string{"AskForm"},
			Slots:        []ada_plugin.Slot{{Slot: SlotDialogLayer, Component: "AskForm", Order: 20, Title: "提问", Width: 520}},
			Capabilities: []string{"host.ask.pending", "host.ask.answer", "host.ask.cancel"},
		},
	}
	if err := h.checkCapabilities(m); err != nil {
		return err
	}
	if _, err := h.adat.LoadBuiltinPlugin(pkg, m); err != nil {
		return fmt.Errorf("装载提问表单插件: %w", err)
	}
	return nil
}

// exposeAsk 暴露提问表单用到的宿主服务(默认拒绝,需在清单 capabilities 声明)。
func (h *Host) exposeAsk() {
	_ = h.adat.ExposeHost("host", "ask.pending", func() AskForm {
		if f := h.snapshot().Ask; f != nil {
			return *f
		}
		return AskForm{}
	})
	_ = h.adat.ExposeHost("host", "ask.answer", func(id string, answers []AskAnswer) (bool, error) {
		return h.answerAsk(id, answers)
	})
	_ = h.adat.ExposeHost("host", "ask.cancel", func(id string) (bool, error) {
		return h.answerAsk(id, nil)
	})
}

// answerAsk 把回答送回 app;空回答表示取消。所有 app 改动都送到 UI 线程做,
// 避免与界面上的队列修改并发(服务本身在插件的 JS loop 上执行)。
func (h *Host) answerAsk(id string, answers []AskAnswer) (bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return false, fmt.Errorf("提问 id 不能为空")
	}
	out := make([]app.ItemAnswer, 0, len(answers))
	for _, a := range answers {
		out = append(out, app.ItemAnswer{
			ID:       a.ID,
			OptionID: a.OptionID,
			Text:     strings.TrimSpace(a.Text),
		})
	}
	var err error
	h.onUI(func() { err = h.app.AnswerQuestion(id, out) })
	if err != nil {
		return false, err
	}
	return true, nil
}

// SyncAsk 把队首提问的变化推给表单插件;每帧调用,只在 id 变化时发事件。
func (h *Host) SyncAsk() {
	if h == nil {
		return
	}
	s := h.snapshot()
	id := ""
	if s.Ask != nil {
		id = s.Ask.ID
	}
	h.mu.Lock()
	if id == h.askID {
		h.mu.Unlock()
		return
	}
	h.askID = id
	h.mu.Unlock()

	if id == "" {
		if err := h.adat.EmitTo(askPluginID, askClear, nil); err != nil {
			log.Printf("[plugin] 提问表单未接收 ask.clear: %v", err)
		}
		return
	}
	if err := h.adat.EmitTo(askPluginID, askEvent, s.Ask); err != nil {
		log.Printf("[plugin] 提问表单未接收 ask: %v", err)
	}
}

// askFormOf 把 app 的一条提问转成下发形状;超时按剩余时间折算。
func askFormOf(q app.Question) *AskForm {
	f := &AskForm{ID: q.ID, BotID: q.BotID, Items: make([]AskItem, 0, len(q.Items))}
	for _, it := range q.Items {
		item := AskItem{ID: it.ID, Question: it.Question, AllowFreeText: it.AllowFreeText}
		for _, o := range it.Options {
			item.Options = append(item.Options, AskOption{ID: o.ID, Label: o.Label, Description: o.Description})
		}
		f.Items = append(f.Items, item)
	}
	if q.Timeout > 0 {
		left := q.Timeout - time.Since(q.At)
		if left < 0 {
			left = 0
		}
		f.TimeoutMs = int(left.Milliseconds())
	}
	return f
}
