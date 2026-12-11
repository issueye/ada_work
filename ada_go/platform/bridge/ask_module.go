package bridge

// ada:ask 的宿主实现:把问答交给 seam/ask,会话取自当前工具调用。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/ask"
)

type askQuestionSpec struct {
	ID            string `json:"id"`
	Question      string `json:"question"`
	AllowFreeText bool   `json:"allowFreeText"`
	Multiple      bool   `json:"multiple"`
	Options       []struct {
		ID          string `json:"id"`
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

type askSpec struct {
	Questions []askQuestionSpec `json:"questions"`
	TimeoutMs int64             `json:"timeoutMs"`
}

type notifySpec struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Level string `json:"level"`
}

func hostAsk(ctx context.Context, reg *ask.Registry, sessionID, specJSON string) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("ask 服务不可用:请挂载 seam-ask")
	}
	var spec askSpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return "", fmt.Errorf("ada:ask 参数不是合法 JSON: %w", err)
	}
	questions := make([]ask.Question, 0, len(spec.Questions))
	for _, q := range spec.Questions {
		item := ask.Question{ID: q.ID, Question: q.Question, AllowFreeText: q.AllowFreeText, Multiple: q.Multiple}
		for _, o := range q.Options {
			item.Options = append(item.Options, ask.Option{ID: o.ID, Label: o.Label, Description: o.Description})
		}
		questions = append(questions, item)
	}
	var timeout time.Duration
	if spec.TimeoutMs > 0 {
		timeout = time.Duration(spec.TimeoutMs) * time.Millisecond
	}
	ans, err := ask.Ask(ctx, reg, "", ask.Request{SessionID: sessionID, Questions: questions, Timeout: timeout})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(ans.Answers)
	if err != nil {
		return "", fmt.Errorf("ada:ask 结果编码失败: %w", err)
	}
	return string(body), nil
}

func hostNotify(ctx context.Context, reg *ask.Registry, sessionID, specJSON string) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("ask 服务不可用:请挂载 seam-ask")
	}
	var spec notifySpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return "", fmt.Errorf("ada:ask.notify 参数不是合法 JSON: %w", err)
	}
	level := strings.TrimSpace(spec.Level)
	if level == "" {
		level = "info"
	}
	if err := ask.Notify(ctx, reg, "", ask.Notification{
		SessionID: sessionID, Title: strings.TrimSpace(spec.Title),
		Text: strings.TrimSpace(spec.Text), Level: level,
	}); err != nil {
		return "", err
	}
	return "{}", nil
}
