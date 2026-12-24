// Package hostmod 是 ada:llm 的贡献者:shim 与方法实现随 seam/llm
// 一起维护,bridge 不再认识 llm 命名空间。住 seam 的子包是为了守住
// 「seam 包只放类型/错误/事件名」(AGENTS §5.1)。
//
// ada:llm 让脚本发起一次独立的模型调用(例如会话结束后的回顾与
// 记忆生成)。边界:脚本只提供 messages 与少量参数;用哪个 provider、
// 模型默认值、重试与截断都由宿主决定。数据面仍然在宿主:脚本拿到
// 的只是最终文本与用量。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:llm 的宿主模块贡献。模块始终可导入:
// 没有装 seam/llm 时调用 complete 得到明确错误,与迁移前一致。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS: "llm",
		ShimJS: `const host = globalThis.__adaHost;
export function complete(messages, options) {
  return JSON.parse(host.dispatch("llm", "complete", JSON.stringify({ messages: messages || [], options: options || {} })));
}
`,
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(call), nil
		},
	}
}

const (
	// maxMessages 是一次调用最多带的消息条数;超过说明脚本在
	// 把整段历史抄进请求,应该先在脚本里裁剪。
	maxMessages = 64
	// maxChars 是全部文本块的字数上限,防止把大对象塞进 JSON 边界。
	maxChars = 48000
	// maxTokens 是单次调用允许的输出上限。这个预算同时覆盖推理模型的
	// 思考 token 与最终文本;回顾只用 320 时,较长对话的思考就会吃光预算,
	// 返回空正文或截断的 JSON。4096 给结构化判定留出空间,仍是硬上限。
	maxTokens = 4096
)

// completeOptions 是脚本给的调用参数;零值表示由宿主选默认模型与上限。
type completeOptions struct {
	Model       string   `json:"model"`
	MaxTokens   int      `json:"maxTokens"`
	Temperature *float64 `json:"temperature"`
}

// completeResult 是回给脚本的结果:文本、实际模型与用量。
type completeResult struct {
	Text   string           `json:"text"`
	Model  string           `json:"model"`
	Usage  llm.Usage        `json:"usage"`
	Finish llm.FinishReason `json:"finish,omitempty"`
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	if method != "complete" {
		return nil, fmt.Errorf("ada:llm 没有方法 %q", method)
	}
	var req struct {
		Messages []llm.Message   `json:"messages"`
		Options  completeOptions `json:"options"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("llm.complete 的参数不是合法 JSON: %w", err)
	}
	return complete(ctx, info, req.Messages, req.Options)
}

func complete(ctx context.Context, info pluginhost.CallInfo, messages []llm.Message, opts completeOptions) ([]byte, error) {
	var reg *llm.Registry
	if info.Services != nil {
		if v, ok := info.Services("llm"); ok {
			reg, _ = v.(*llm.Registry)
		}
	}
	if reg == nil {
		return nil, fmt.Errorf("llm 服务不可用:请挂载 seam-llm 与模型 provider")
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("llm.complete 的 messages 不能为空")
	}
	if len(messages) > maxMessages {
		return nil, fmt.Errorf("llm.complete 的 messages 超过 %d 条,请先在插件里裁剪", maxMessages)
	}
	chars := 0
	for _, m := range messages {
		for _, b := range m.Content {
			chars += len([]rune(b.Text))
		}
	}
	if chars > maxChars {
		return nil, fmt.Errorf("llm.complete 的文本超过 %d 字,请先在插件里裁剪", maxChars)
	}
	if opts.MaxTokens < 0 {
		return nil, fmt.Errorf("llm.complete 的 maxTokens 不能为负")
	}
	if opts.MaxTokens > maxTokens {
		return nil, fmt.Errorf("llm.complete 的 maxTokens 不能超过 %d", maxTokens)
	}

	provider, err := reg.Get("")
	if err != nil {
		return nil, err
	}
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		// 与 agent-loop 相同:模型默认值来自 provider 自己声明的清单,不猜。
		models, merr := provider.Models(ctx)
		if merr != nil {
			return nil, merr
		}
		if len(models) == 0 {
			return nil, fmt.Errorf("llm provider 没有声明任何模型")
		}
		model = models[0].ID
	}
	llmReq := llm.Request{
		Model:       model,
		Messages:    messages,
		MaxTokens:   opts.MaxTokens,
		Temperature: opts.Temperature,
		Metadata:    map[string]string{"plugin": info.PluginID},
	}
	// 为什么不走 llm/request 的 waterfall:这条链上的监听器多由其它 TS 插件注册,
	// 而一次回顾本身就在 JS 调用里;从 JS 再进 JS 会让同一个运行时等自己,
	// 监听器的 2s 闸门会先把它判成超时。provider 的装饰器(重试、计量)
	// 仍在 Get 之后生效,所以重试与预算不受影响;按模型改写请求的策略留给主循环。
	resp, err := provider.Complete(ctx, llmReq)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(completeResult{
		Text:   resp.Message.Text(),
		Model:  llmReq.Model,
		Usage:  resp.Usage,
		Finish: resp.Finish,
	})
	if err != nil {
		return nil, fmt.Errorf("llm.complete 的结果编码失败: %w", err)
	}
	return payload, nil
}
