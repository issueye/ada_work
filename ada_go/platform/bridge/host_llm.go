package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// `ada:llm` 让脚本发起一次独立的模型调用(例如会话结束后的回顾与记忆生成)。
//
// 边界:脚本只提供 messages 与少量参数;用哪个 provider、模型默认值、
// 重试与截断都由宿主决定,与 agent-loop 走同一条 llm/request 策略链。
// 数据面仍然在宿主:脚本拿到的只是最终文本与用量。

const (
	// maxLLMCompleteMessages 是一次调用最多带的消息条数;超过说明脚本在
	// 把整段历史抄进请求,应该先在脚本里裁剪。
	maxLLMCompleteMessages = 64
	// maxLLMCompleteChars 是全部文本块的字数上限,防止把大对象塞进 JSON 边界。
	maxLLMCompleteChars = 48000
	// maxLLMCompleteTokens 是单次调用允许的输出上限。这个预算同时覆盖推理模型的
	// 思考 token 与最终文本；回顾只用 320 时，较长对话的思考就会吃光预算，
	// 返回空正文或截断的 JSON。4096 给结构化判定留出空间，仍是硬上限。
	maxLLMCompleteTokens = 4096
)

// llmCompleteOptions 是脚本给的调用参数;零值表示由宿主选默认模型与上限。
type llmCompleteOptions struct {
	Model       string   `json:"model"`
	MaxTokens   int      `json:"maxTokens"`
	Temperature *float64 `json:"temperature"`
}

// llmCompleteResult 是回给脚本的结果:文本、实际模型与用量。
type llmCompleteResult struct {
	Text   string           `json:"text"`
	Model  string           `json:"model"`
	Usage  llm.Usage        `json:"usage"`
	Finish llm.FinishReason `json:"finish,omitempty"`
}

// hostLLMComplete 实现 ada:llm.complete(messagesJSON, optionsJSON)。
func hostLLMComplete(reg *llm.Registry, plugin string, ctx context.Context, messagesJSON, optionsJSON string) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("llm 服务不可用:请挂载 seam-llm 与模型 provider")
	}
	var messages []llm.Message
	if err := json.Unmarshal([]byte(messagesJSON), &messages); err != nil {
		return "", fmt.Errorf("llm.complete 的 messages 不是合法 JSON: %w", err)
	}
	if len(messages) == 0 {
		return "", fmt.Errorf("llm.complete 的 messages 不能为空")
	}
	if len(messages) > maxLLMCompleteMessages {
		return "", fmt.Errorf("llm.complete 的 messages 超过 %d 条,请先在插件里裁剪", maxLLMCompleteMessages)
	}
	chars := 0
	for _, m := range messages {
		for _, b := range m.Content {
			chars += len([]rune(b.Text))
		}
	}
	if chars > maxLLMCompleteChars {
		return "", fmt.Errorf("llm.complete 的文本超过 %d 字,请先在插件里裁剪", maxLLMCompleteChars)
	}

	var opts llmCompleteOptions
	if strings.TrimSpace(optionsJSON) != "" {
		if err := json.Unmarshal([]byte(optionsJSON), &opts); err != nil {
			return "", fmt.Errorf("llm.complete 的 options 不是合法 JSON: %w", err)
		}
	}
	if opts.MaxTokens < 0 {
		return "", fmt.Errorf("llm.complete 的 maxTokens 不能为负")
	}
	if opts.MaxTokens > maxLLMCompleteTokens {
		return "", fmt.Errorf("llm.complete 的 maxTokens 不能超过 %d", maxLLMCompleteTokens)
	}

	provider, err := reg.Get("")
	if err != nil {
		return "", err
	}
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		// 与 agent-loop 相同:模型默认值来自 provider 自己声明的清单,不猜。
		models, merr := provider.Models(ctx)
		if merr != nil {
			return "", merr
		}
		if len(models) == 0 {
			return "", fmt.Errorf("llm provider 没有声明任何模型")
		}
		model = models[0].ID
	}
	req := llm.Request{
		Model:       model,
		Messages:    messages,
		MaxTokens:   opts.MaxTokens,
		Temperature: opts.Temperature,
		Metadata:    map[string]string{"plugin": plugin},
	}
	// 为什么不走 llm/request 的 waterfall:这条链上的监听器多由其它 TS 插件注册,
	// 而一次回顾本身就在 JS 调用里;从 JS 再进 JS 会让同一个运行时等自己,
	// 监听器的 2s 闸门会先把它判成超时。provider 的装饰器(重试、计量)
	// 仍在 Get 之后生效,所以重试与预算不受影响;按模型改写请求的策略留给主循环。
	resp, err := provider.Complete(ctx, req)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(llmCompleteResult{
		Text:   resp.Message.Text(),
		Model:  req.Model,
		Usage:  resp.Usage,
		Finish: resp.Finish,
	})
	if err != nil {
		return "", fmt.Errorf("llm.complete 的结果编码失败: %w", err)
	}
	return string(payload), nil
}
