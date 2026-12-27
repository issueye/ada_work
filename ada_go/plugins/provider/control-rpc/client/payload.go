package client

// update / ask 载荷的解析:桌面 update_map 与移动 chat/ask 原来各写一份
// 近乎逐行的解码,这里收敛成中立形状;截断、摘要、图片解码与界面映射
// 仍是各端渲染,保留双份不动。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// DeltaText 取流式增量载荷 {"text":...}。
func DeltaText(raw json.RawMessage) string {
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &p)
	return p.Text
}

type contentBlock struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// messageBlocks 取 assistant/user 事件的内容块,兼容 {"message":{content:[...]}}
// 与直接 llm.Message 两种形状;没有内容块时返回 nil。
func messageBlocks(raw json.RawMessage) ([]contentBlock, *string) {
	var envelope struct {
		Message json.RawMessage `json:"message"`
		Content []contentBlock  `json:"content"`
		Text    *string         `json:"text"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, nil
	}
	blocks := envelope.Content
	if envelope.Message != nil {
		var msg struct {
			Content []contentBlock `json:"content"`
		}
		if err := json.Unmarshal(envelope.Message, &msg); err == nil && len(msg.Content) > 0 {
			blocks = msg.Content
		}
	}
	return blocks, envelope.Text
}

// MessageText 从 assistant/user 事件里取正文:内容块优先,其次 {"text":...}。
func MessageText(raw json.RawMessage) string {
	blocks, text := messageBlocks(raw)
	var b strings.Builder
	for _, c := range blocks {
		if c.Kind == "" || c.Kind == "text" {
			b.WriteString(c.Text)
		}
	}
	if b.Len() > 0 {
		return b.String()
	}
	if text != nil {
		return *text
	}
	return ""
}

// MessageReasoning 取 assistant/message 里的 reasoning 内容块。落盘的 JSONL
// 只有整条 message 事件,不保存流式 reasoning delta;回放历史靠它还原思考。
func MessageReasoning(raw json.RawMessage) string {
	blocks, _ := messageBlocks(raw)
	var b strings.Builder
	for _, c := range blocks {
		if c.Kind == "reasoning" || c.Kind == "thinking" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// RawText 把任意 JSON 载荷转成显示字符串:字符串原样,对象用 JSON 原文。
func RawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// ToolImage 是工具结果里的一个图片块(未解码;各端按自己的上限与位图类型处理)。
type ToolImage struct {
	Resource string
	MimeType string
}

// ToolEvent 是 tool/call、tool/result、tool/progress 载荷的中立解析结果。
type ToolEvent struct {
	ID   string
	Name string
	Args json.RawMessage
	// Tags 是工具语义 tag 快照(批 4,tool/call 载荷的 tags):宿主
	// 汇报据此判定改动/验证段;旧 agent 不带时为空。
	Tags []string
	// ReadOnly 是工具只读声明快照:指针区分已声明 false 与旧
	// agent 未知(nil);声明非 write 但非只读时宿主保守记副作用。
	ReadOnly *bool
	// Source 是工具所属插件 id 快照:自报验证标来源用。
	Source  string
	Status  string // running | ok | error
	Text    string // 结果正文;progress 时是进度摘要
	Details json.RawMessage
	Images  []ToolImage
}

// ParseToolCall 解析 tool/call 载荷(状态 running)。
func ParseToolCall(raw json.RawMessage) (ToolEvent, bool) {
	var info struct {
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		Args     json.RawMessage `json:"args"`
		Tags     []string        `json:"tags"`
		ReadOnly *bool           `json:"readOnly"`
		Source   string          `json:"source"`
	}
	if json.Unmarshal(raw, &info) != nil || info.ID == "" {
		return ToolEvent{}, false
	}
	name := info.Name
	if name == "" {
		name = info.ID
	}
	return ToolEvent{ID: info.ID, Name: name, Args: info.Args, Tags: info.Tags,
		ReadOnly: info.ReadOnly, Source: info.Source, Status: "running"}, true
}

// ParseToolResult 解析 tool/result 与 tool/progress;inProgress 为真时状态
// 保持 running,文本取进度摘要。图片块只收集不解码、不设上限(各端自理)。
func ParseToolResult(raw json.RawMessage, inProgress bool) (ToolEvent, bool) {
	var p struct {
		Call struct {
			ID       string          `json:"id"`
			Name     string          `json:"name"`
			Args     json.RawMessage `json:"args"`
			Tags     []string        `json:"tags"`
			ReadOnly *bool           `json:"readOnly"`
			Source   string          `json:"source"`
		} `json:"call"`
		Text    string          `json:"text"`
		Details json.RawMessage `json:"details"`
		Result  struct {
			Content []struct {
				Kind     string `json:"kind"`
				Text     string `json:"text"`
				Resource string `json:"resource"`
				MimeType string `json:"mimeType"`
			} `json:"content"`
			Status  string          `json:"status"`
			Details json.RawMessage `json:"details"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Call.ID == "" {
		return ToolEvent{}, false
	}
	name := p.Call.Name
	if name == "" {
		name = p.Call.ID
	}
	ev := ToolEvent{ID: p.Call.ID, Name: name, Args: p.Call.Args, Tags: p.Call.Tags,
		ReadOnly: p.Call.ReadOnly, Source: p.Call.Source}
	if inProgress {
		ev.Status = "running"
		ev.Text = p.Text
		ev.Details = p.Details
		return ev, true
	}
	var b strings.Builder
	for _, block := range p.Result.Content {
		switch block.Kind {
		case "", "text":
			b.WriteString(block.Text)
		case "image":
			ev.Images = append(ev.Images, ToolImage{Resource: block.Resource, MimeType: block.MimeType})
		}
	}
	ev.Status = "ok"
	if p.Result.Status != "" && p.Result.Status != "ok" {
		ev.Status = "error"
	}
	ev.Text = b.String()
	ev.Details = p.Result.Details
	return ev, true
}

// ---- ask.request 参数(单一出处;agent 侧 seam/ask.Request 的线形状) ----

// AskOption 是提问的一个选项。
type AskOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AskQuestion 是一道题;Multiple 表示可勾选多项。
type AskQuestion struct {
	ID            string      `json:"id"`
	Question      string      `json:"question"`
	AllowFreeText bool        `json:"allowFreeText,omitempty"`
	Multiple      bool        `json:"multiple,omitempty"`
	Options       []AskOption `json:"options,omitempty"`
}

// AskParams 是 ask.request 的参数形状。
//
// Timeout 是 agent 侧 seam 传下来的 time.Duration(JSON 里是纳秒);
// TimeoutSeconds 是老形状。两者都有时以秒为准,都没有按 seam 默认 5 分钟。
type AskParams struct {
	SessionID      string        `json:"sessionId"`
	TimeoutSeconds int           `json:"timeoutSeconds,omitempty"`
	Timeout        int64         `json:"timeout,omitempty"`
	Questions      []AskQuestion `json:"questions"`
}

// TimeoutDuration 取这次提问宿主侧最多等多久:与 agent 侧等待时长对齐,
// 否则表单一直挂着而 agent 早已按超时回了模型。上限 15 分钟。
func (p AskParams) TimeoutDuration() time.Duration {
	d := 5 * time.Minute
	switch {
	case p.TimeoutSeconds > 0:
		d = time.Duration(p.TimeoutSeconds) * time.Second
	case p.Timeout > 0:
		d = time.Duration(p.Timeout)
	}
	if d > 15*time.Minute {
		d = 15 * time.Minute
	}
	return d
}

// NormalizedQuestions 清理题目:缺 id 按原始题号补、空题干跳过、空选项
// 跳过、没有选项时按自由输入处理(没有选项也就谈不上多选)。
func (p AskParams) NormalizedQuestions() []AskQuestion {
	items := make([]AskQuestion, 0, len(p.Questions))
	for i, q := range p.Questions {
		id := strings.TrimSpace(q.ID)
		if id == "" {
			id = fmt.Sprintf("q%d", i+1)
		}
		question := strings.TrimSpace(q.Question)
		if question == "" {
			continue
		}
		item := AskQuestion{ID: id, Question: question, AllowFreeText: q.AllowFreeText}
		for _, o := range q.Options {
			if strings.TrimSpace(o.ID) == "" || strings.TrimSpace(o.Label) == "" {
				continue
			}
			item.Options = append(item.Options, o)
		}
		if len(item.Options) == 0 {
			item.AllowFreeText = true
		}
		item.Multiple = q.Multiple && len(item.Options) > 0
		items = append(items, item)
	}
	return items
}

// AskCancelled 是 ask.request 的取消响应形状;agent 侧据此按未回答处理。
func AskCancelled() map[string]any { return map[string]any{"outcome": "cancelled"} }
