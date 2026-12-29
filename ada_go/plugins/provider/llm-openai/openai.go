// Package openai 是 `provider/llm-openai`:OpenAI 兼容的 Chat Completions 实现。
//
// 它只做一次调用:重试/路由/裁剪属于 policy;密钥优先从 seam/secrets 取,
// 没有 secrets 服务时才退回环境变量(本地开发/真实端点测试用)。
package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamsecrets "github.com/issueye/ada_go_v2/plugins/seam/secrets"
)

// ProviderName 是 provider 与插件 id。
const ProviderName = "llm-openai"

// DefaultEndpoint 是 OpenAI 官方端点;本地兼容端点通过配置覆盖。
const DefaultEndpoint = "https://api.openai.com/v1"

// DefaultModel 是未配置模型时的兜底。
const DefaultModel = "gpt-4o-mini"

// DefaultTimeout 是单次请求默认超时。
//
// 它覆盖整个流式响应(直到 [DONE]),不是首包超时:设计/长文任务的一次
// 生成经常超过 2 分钟,120s 会在中途切断并表现为「读取流式响应失败」。
const DefaultTimeout = 10 * time.Minute

// Options 构造 provider。
type Options struct {
	Endpoint  string
	Model     string
	Models    []llm.ModelInfo
	APIKey    string
	Timeout   time.Duration
	MaxTokens int
	// ReasoningEffort 是每次请求附带的推理强度(low/medium/high 或端点自定义值)。
	// 空值表示不发送:没有推理能力的模型不接受这个字段。
	ReasoningEffort string
}

// Provider 是 OpenAI 兼容实现。
type Provider struct {
	endpoint  string
	model     string
	models    []llm.ModelInfo
	apiKey    string
	maxTokens int
	effort    string
	http      *http.Client
}

// New 构造 provider。
func New(opts Options) (*Provider, error) {
	endpoint := strings.TrimRight(opts.Endpoint, "/")
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	model := opts.Model
	if model == "" {
		model = DefaultModel
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	p := &Provider{
		endpoint: endpoint, model: model,
		models: opts.Models, apiKey: opts.APIKey,
		maxTokens: opts.MaxTokens,
		effort:    strings.TrimSpace(opts.ReasoningEffort),
		http:      &http.Client{Timeout: timeout},
	}
	if len(p.models) == 0 {
		// 未配置模型元数据:窗口未知(0),不伪造 8192(下沉批0);
		// 宿主设置里有窗口时以设置值为准显示占比。
		p.models = []llm.ModelInfo{{ID: model}}
	}
	return p, nil
}

// Name 返回 provider 名。
func (p *Provider) Name() string { return ProviderName }

// Version 返回契约主版本。
func (p *Provider) Version() int { return 1 }

// Models 返回配置的模型。
func (p *Provider) Models(ctx context.Context) ([]llm.ModelInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "列模型前已取消", err)
	}
	out := make([]llm.ModelInfo, len(p.models))
	copy(out, p.models)
	return out, nil
}

// Complete 非流式补全。
func (p *Provider) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	return p.do(ctx, req, false, nil)
}

// Stream 流式补全;SSE 增量经 onDelta 回调。
func (p *Provider) Stream(ctx context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	if onDelta == nil {
		return llm.Response{}, seamerr.New(seamerr.ErrInvalid, ProviderName, "Stream 需要 onDelta", false)
	}
	return p.do(ctx, req, true, onDelta)
}

func (p *Provider) do(ctx context.Context, req llm.Request, stream bool, onDelta func(llm.Delta) error) (llm.Response, error) {
	if err := ctx.Err(); err != nil {
		return llm.Response{}, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "请求前已取消", err)
	}
	model := req.Model
	if model == "" {
		model = p.model
	}
	wire := wireRequest{
		Model:       model,
		Messages:    toWireMessages(req.Messages),
		Tools:       toWireTools(req.Tools),
		ToolChoice:  toWireChoice(req.ToolChoice),
		Temperature: req.Temperature,
		TopP:        req.TopP,
		MaxTokens:   req.MaxTokens,
		Stop:        req.Stop,
		// 单次请求覆盖优先(批 S 思考预算降档经 llm/request 注入);
		// 空才用 provider 配置的进程级档位。
		ReasoningEffort: effortOf(req, p.effort),
		Stream:          stream,
	}
	if wire.MaxTokens <= 0 {
		wire.MaxTokens = p.maxTokens
	}
	if stream {
		wire.StreamOptions = &streamOptions{IncludeUsage: true}
	}
	body, err := json.Marshal(wire)
	if err != nil {
		return llm.Response{}, seamerr.Wrap(seamerr.ErrInvalid, ProviderName, "序列化请求失败", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, seamerr.Wrap(seamerr.ErrInvalid, ProviderName, "构造请求失败", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := p.http.Do(httpReq)
	if err != nil {
		return llm.Response{}, seamerr.WrapRetryable(seamerr.ErrUnavailable, ProviderName, "连接模型端点失败", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		return llm.Response{}, statusError(resp.StatusCode, string(data))
	}
	if stream {
		return p.readStream(ctx, resp.Body, onDelta)
	}
	return p.readComplete(resp.Body)
}

func (p *Provider) readComplete(body io.Reader) (llm.Response, error) {
	var wr wireResponse
	if err := json.NewDecoder(body).Decode(&wr); err != nil {
		return llm.Response{}, seamerr.Wrap(seamerr.ErrUnavailable, ProviderName, "解析响应失败", err)
	}
	if len(wr.Choices) == 0 {
		return llm.Response{}, seamerr.New(seamerr.ErrUnavailable, ProviderName, "响应没有 choices", false)
	}
	return fromWireChoice(wr.Choices[0], wr.Usage)
}

func (p *Provider) readStream(ctx context.Context, body io.Reader, onDelta func(llm.Delta) error) (llm.Response, error) {
	sc := bufio.NewScanner(body)
	// 某些兼容端点会把一整段工具参数放在单个 data 行里;2 MiB 不足以覆盖
	// 大型画布/设计 JSON,读到一半会报 token too long。放宽到 8 MiB。
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	var content, reasoning strings.Builder
	calls := map[int]*wireToolCall{}
	var usage *llm.Usage
	finish := ""
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return llm.Response{}, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "流式读取被取消", err)
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk wireChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return llm.Response{}, seamerr.WrapRetryable(seamerr.ErrUnavailable, ProviderName, "解析流式块失败", err)
		}
		if chunk.Usage != nil {
			u := usageFromWire(*chunk.Usage)
			usage = &u
			if err := onDelta(llm.Delta{Kind: llm.DeltaUsage, Usage: usage}); err != nil {
				return llm.Response{}, err
			}
		}
		for _, ch := range chunk.Choices {
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
			if ch.Delta.ReasoningContent != "" {
				reasoning.WriteString(ch.Delta.ReasoningContent)
				if err := onDelta(llm.Delta{Kind: llm.DeltaReasoning, Text: ch.Delta.ReasoningContent}); err != nil {
					return llm.Response{}, err
				}
			}
			if ch.Delta.Content != "" {
				content.WriteString(ch.Delta.Content)
				if err := onDelta(llm.Delta{Kind: llm.DeltaText, Text: ch.Delta.Content}); err != nil {
					return llm.Response{}, err
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				cur := calls[tc.Index]
				if cur == nil {
					cur = &wireToolCall{Type: "function"}
					calls[tc.Index] = cur
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				if tc.Function.Name != "" {
					cur.Function.Name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					cur.Function.Arguments += tc.Function.Arguments
				}
				if err := onDelta(llm.Delta{
					Kind: llm.DeltaToolArgs, ToolIndex: tc.Index, ToolID: cur.ID,
					Text: tc.Function.Arguments,
				}); err != nil {
					return llm.Response{}, err
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return llm.Response{}, seamerr.WrapRetryable(seamerr.ErrUnavailable, ProviderName, "读取流式响应失败", err)
	}
	if err := onDelta(llm.Delta{Kind: llm.DeltaDone}); err != nil {
		return llm.Response{}, err
	}

	msg := llm.Message{Role: llm.RoleAssistant}
	if content.Len() > 0 {
		msg.Content = append(msg.Content, llm.Block{Kind: llm.BlockText, Text: content.String()})
	}
	if reasoning.Len() > 0 {
		msg.Content = append(msg.Content, llm.Block{Kind: llm.BlockReasoning, Text: reasoning.String()})
	}
	toolCalls := fromWireCalls(calls, finishReason(finish))
	msg.ToolCalls = toolCalls
	u := llm.Usage{}
	if usage != nil {
		u = *usage
	}
	return llm.Response{Message: msg, ToolCalls: toolCalls, Usage: u, Finish: finishReason(finish)}, nil
}

// 下面是 OpenAI 兼容的 wire 类型(只覆盖用到的子集)。
type wireRequest struct {
	Model           string         `json:"model"`
	Messages        []wireMessage  `json:"messages"`
	Tools           []wireTool     `json:"tools,omitempty"`
	ToolChoice      any            `json:"tool_choice,omitempty"`
	Temperature     *float64       `json:"temperature,omitempty"`
	TopP            *float64       `json:"top_p,omitempty"`
	MaxTokens       int            `json:"max_tokens,omitempty"`
	Stop            []string       `json:"stop,omitempty"`
	ReasoningEffort string         `json:"reasoning_effort,omitempty"`
	Stream          bool           `json:"stream,omitempty"`
	StreamOptions   *streamOptions `json:"stream_options,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// wireContentPart 是 OpenAI 多模态消息里的一个片段:文字或图片。
type wireContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *wireImageURL `json:"image_url,omitempty"`
}

type wireImageURL struct {
	URL string `json:"url"`
}

type wireMessage struct {
	Role             string         `json:"role"`
	Content          any            `json:"content,omitempty"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
}

type wireTool struct {
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Arguments   string          `json:"arguments,omitempty"`
}

type wireToolCall struct {
	Index    int          `json:"index"`
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function wireFunction `json:"function"`
}

type wireResponse struct {
	Choices []wireChoice `json:"choices"`
	Usage   wireUsage    `json:"usage"`
}

type wireChoice struct {
	Message      wireMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

type wireChunk struct {
	Choices []wireChunkChoice `json:"choices"`
	Usage   *wireUsage        `json:"usage"`
}

type wireChunkChoice struct {
	Delta        wireDelta `json:"delta"`
	FinishReason string    `json:"finish_reason"`
}

type wireDelta struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content"`
	ToolCalls        []wireToolCall `json:"tool_calls"`
}

type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// CachedTokens 是 OpenAI 风格的 prompt 缓存命中数。
	CachedTokens int `json:"cached_tokens"`
	// PromptCacheHitTokens 是 DeepSeek 风格的缓存命中数(命中 + 未命中 = prompt_tokens)。
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
	// PromptTokensDetails 是 OpenAI 新版把 cached_tokens 放进嵌套对象的位置。
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	// ReasoningTokens 是部分兼容端点把思考 token 平铺在 usage 顶层的写法。
	ReasoningTokens int `json:"reasoning_tokens"`
	// CompletionTokensDetails 是 OpenAI 把 reasoning_tokens 放进嵌套对象的位置。
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

// effortOf 取这一次请求实际发的思考档位:请求覆盖优先,空用配置档位。
func effortOf(req llm.Request, configured string) string {
	if v := strings.TrimSpace(req.ReasoningEffort); v != "" {
		return v
	}
	return configured
}

// toolImageNote 顶替「只剩图片」的 tool 消息:OpenAI 不接受空 content 的 tool 消息。
const toolImageNote = "工具返回的图片见随后的消息。"

func toWireMessages(msgs []llm.Message) []wireMessage {
	out := make([]wireMessage, 0, len(msgs))
	// pending 攒着连续几条 tool 消息里的图片。OpenAI 兼容端点不接受 tool 消息带图
	// (会直接 400),所以 tool 消息只发文字,图片挪到这组 tool 消息之后的一条 user
	// 消息里;并行工具调用产生的多条 tool 结果因此只补一条。
	var pending []wireContentPart
	flush := func() {
		if len(pending) == 0 {
			return
		}
		out = append(out, wireMessage{Role: string(llm.RoleUser), Content: pending})
		pending = nil
	}
	for _, m := range msgs {
		isTool := m.Role == llm.RoleTool
		if !isTool {
			flush()
		}
		wm := wireMessage{Role: string(m.Role)}
		var texts []string
		var parts []wireContentPart
		moved := 0
		for _, b := range m.Content {
			switch b.Kind {
			case llm.BlockText:
				texts = append(texts, b.Text)
			case llm.BlockImage:
				if strings.TrimSpace(b.Resource) == "" {
					continue
				}
				part := wireContentPart{
					Type: "image_url", ImageURL: &wireImageURL{URL: imageDataURL(b)},
				}
				if isTool {
					// 图片离开 tool 消息后就没有 tool_call_id 了,靠工具名把它对回那次调用。
					if name := b.Meta["toolName"]; name != "" {
						pending = append(pending, wireContentPart{Type: "text", Text: "工具 " + name + " 返回的图片:"})
					}
					pending = append(pending, part)
					moved++
					continue
				}
				parts = append(parts, part)
			}
		}
		text := strings.Join(texts, "\n")
		if isTool && text == "" && moved > 0 {
			text = toolImageNote
		}
		if len(parts) == 0 {
			wm.Content = text
		} else {
			if text != "" {
				parts = append([]wireContentPart{{Type: "text", Text: text}}, parts...)
			}
			wm.Content = parts
		}
		if len(m.ToolCalls) > 0 {
			wm.ToolCalls = make([]wireToolCall, 0, len(m.ToolCalls))
			for i, tc := range m.ToolCalls {
				args := string(tc.Args)
				if args == "" {
					args = "{}"
				}
				wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
					Index: i, ID: tc.ID, Type: "function",
					Function: wireFunction{Name: tc.Name, Arguments: args},
				})
			}
		}
		if m.Role == llm.RoleTool {
			for _, b := range m.Content {
				if b.Meta != nil && b.Meta["toolCallId"] != "" {
					wm.ToolCallID = b.Meta["toolCallId"]
					break
				}
			}
		}
		out = append(out, wm)
	}
	flush()
	// 出站最后一道配对修复,见 pairing.go。
	return repairWirePairing(out)
}

// imageDataURL 把 image 块的 Resource 转成 OpenAI 能收的 URL:
// 已是 data:/http(s) 的原样使用;否则按 base64 + mimeType 拼 data URL。
func imageDataURL(b llm.Block) string {
	res := strings.TrimSpace(b.Resource)
	if strings.HasPrefix(res, "data:") || strings.HasPrefix(res, "http://") || strings.HasPrefix(res, "https://") {
		return res
	}
	mime := strings.TrimSpace(b.MimeType)
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + res
}

// wireText 从响应内容里取文字:兼容 string 与多模态分段数组两种形态。
func wireText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := m["text"].(string); ok {
				b.WriteString(t)
			}
		}
		return b.String()
	}
	return ""
}

func toWireTools(in []llm.ToolSchema) []wireTool {
	if len(in) == 0 {
		return nil
	}
	out := make([]wireTool, 0, len(in))
	for _, t := range in {
		params := t.Input
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, wireTool{Type: "function", Function: wireFunction{
			Name: t.Name, Description: t.Description, Parameters: params,
		}})
	}
	return out
}

func toWireChoice(c llm.ToolChoice) any {
	switch c.Mode {
	case "", "auto":
		return nil
	case "none":
		return "none"
	case "required":
		return "required"
	case "name", "function":
		if c.Name == "" {
			return nil
		}
		return map[string]any{"type": "function", "function": map[string]string{"name": c.Name}}
	default:
		return nil
	}
}

func fromWireChoice(ch wireChoice, usage wireUsage) (llm.Response, error) {
	msg := llm.Message{Role: llm.RoleAssistant}
	if text := wireText(ch.Message.Content); text != "" {
		msg.Content = append(msg.Content, llm.Block{Kind: llm.BlockText, Text: text})
	}
	if ch.Message.ReasoningContent != "" {
		msg.Content = append(msg.Content, llm.Block{Kind: llm.BlockReasoning, Text: ch.Message.ReasoningContent})
	}
	fin := finishReason(ch.FinishReason)
	ids := make([]string, len(ch.Message.ToolCalls))
	names := make([]string, len(ch.Message.ToolCalls))
	for i, tc := range ch.Message.ToolCalls {
		ids[i], names[i] = tc.ID, tc.Function.Name
	}
	calls := make([]llm.ToolCall, 0, len(ch.Message.ToolCalls))
	for _, i := range normalizeCallIDs(ids, names) {
		tc := ch.Message.ToolCalls[i]
		args := normalizeToolArgs(tc.Function.Name, tc.Function.Arguments, fin)
		calls = append(calls, llm.ToolCall{ID: ids[i], Name: tc.Function.Name, Args: args})
	}
	msg.ToolCalls = calls
	return llm.Response{
		Message: msg, ToolCalls: calls, Usage: usageFromWire(usage),
		Finish: finishReason(ch.FinishReason),
	}, nil
}

// fromWireCalls 汇总流式工具参数：非法或被 length 截断的参数不中断整个模型请求，
// 而是包装成合法 JSON 交给 tools 层返回工具错误给模型修正（见 tool_args.go）。
func fromWireCalls(calls map[int]*wireToolCall, finish llm.FinishReason) []llm.ToolCall {
	idx := sortedCallIndexes(calls)
	ids := make([]string, len(idx))
	names := make([]string, len(idx))
	for k, i := range idx {
		ids[k], names[k] = calls[i].ID, calls[i].Function.Name
	}
	out := make([]llm.ToolCall, 0, len(idx))
	for _, k := range normalizeCallIDs(ids, names) {
		tc := calls[idx[k]]
		args := normalizeToolArgs(tc.Function.Name, tc.Function.Arguments, finish)
		out = append(out, llm.ToolCall{ID: ids[k], Name: tc.Function.Name, Args: args})
	}
	return out
}

func usageFromWire(u wireUsage) llm.Usage {
	// 缓存命中数有三种写法:OpenAI 顶层 cached_tokens、DeepSeek prompt_cache_hit_tokens、
	// OpenAI 新版嵌套 prompt_tokens_details.cached_tokens;按出现顺序取第一个非零值。
	cacheRead := u.CachedTokens
	if cacheRead == 0 {
		cacheRead = u.PromptCacheHitTokens
	}
	if cacheRead == 0 && u.PromptTokensDetails != nil {
		cacheRead = u.PromptTokensDetails.CachedTokens
	}
	// 思考 token 两种写法:OpenAI 嵌套 completion_tokens_details.reasoning_tokens
	// 与部分端点顶层 reasoning_tokens;嵌套优先。口径是 ⊆ completion_tokens,
	// 端点报超了就夹到 completion,免得占比算出 >100%。
	reasoning := u.ReasoningTokens
	if u.CompletionTokensDetails != nil && u.CompletionTokensDetails.ReasoningTokens > 0 {
		reasoning = u.CompletionTokensDetails.ReasoningTokens
	}
	if reasoning < 0 {
		reasoning = 0
	}
	if u.CompletionTokens > 0 && reasoning > u.CompletionTokens {
		reasoning = u.CompletionTokens
	}
	return llm.Usage{InputTokens: u.PromptTokens, OutputTokens: u.CompletionTokens, CacheRead: cacheRead, ReasoningTokens: reasoning}
}

func finishReason(s string) llm.FinishReason {
	switch s {
	case "stop":
		return llm.FinishStop
	case "length":
		return llm.FinishLength
	case "tool_calls", "function_call":
		return llm.FinishToolCalls
	case "content_filter":
		return llm.FinishContentFilter
	case "":
		return ""
	default:
		return llm.FinishError
	}
}

func statusError(status int, body string) error {
	body = strings.TrimSpace(body)
	if len(body) > 512 {
		body = body[:512]
	}
	msg := fmt.Sprintf("模型端点返回 HTTP %d: %s", status, body)
	if status == http.StatusBadRequest && isToolPairingError(body) {
		// 配对 400 说人话:出站已自动修复,仍被拒多半是端点更严或历史
		// 损坏超出修复范围,给用户可执行的下一步而不是英文原文。
		msg = "模型端点拒绝了请求:历史里工具调用与工具结果配对不一致(HTTP 400)。宿主已自动修复配对,仍被拒请新开会话重试。端点原文: " + body
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return seamerr.New(seamerr.ErrAuth, ProviderName, msg, false)
	case status == http.StatusTooManyRequests:
		return seamerr.New(seamerr.ErrRateLimit, ProviderName, msg, true)
	case status >= 500:
		return seamerr.New(seamerr.ErrUnavailable, ProviderName, msg, true)
	case status == http.StatusBadRequest && strings.Contains(strings.ToLower(body), "context"):
		return seamerr.New(seamerr.ErrContext, ProviderName, msg, false)
	default:
		return seamerr.New(seamerr.ErrInvalid, ProviderName, msg, false)
	}
}

type config struct {
	Endpoint        string          `json:"endpoint,omitempty"`
	Model           string          `json:"model,omitempty"`
	Models          []llm.ModelInfo `json:"models,omitempty"`
	APIKeyName      string          `json:"apiKeyName,omitempty"`
	APIKeyEnv       string          `json:"apiKeyEnv,omitempty"`
	TimeoutMs       int             `json:"timeoutMs,omitempty"`
	MaxTokens       int             `json:"maxTokens,omitempty"`
	ReasoningEffort string          `json:"reasoningEffort,omitempty"`
}

// Plugin 返回 llm-openai 插件:inject llm seam,可选 secrets,注册 provider。
func Plugin() contract.Plugin {
	return contract.Func(ProviderName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		registry, err := contract.Service[*llm.Registry](ctx, "llm")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "llm-openai: 解析配置失败: %v", err)
		}
		key, err := resolveKey(ctx, conf)
		if err != nil {
			return nil, err
		}
		p, err := New(Options{
			Endpoint: conf.Endpoint, Model: conf.Model, Models: conf.Models,
			APIKey: key, Timeout: time.Duration(conf.TimeoutMs) * time.Millisecond,
			MaxTokens: conf.MaxTokens, ReasoningEffort: conf.ReasoningEffort,
		})
		if err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "llm-openai: %v", err)
		}
		return registry.Register(p)
	}).WithInject("llm").WithOptional("secrets")
}

// resolveKey 优先用 secrets 服务,再退回环境变量;两者都没有时返回空 key(本地端点可无鉴权)。
func resolveKey(ctx contract.Context, conf config) (string, error) {
	name := conf.APIKeyName
	if name != "" {
		if err := seamsecrets.ValidateName(name); err != nil {
			return "", contract.Fail(contract.CodeInvalid, "llm-openai: apiKeyName 非法: %v", err)
		}
		if v, ok := ctx.TryService("secrets"); ok {
			if chain, ok := v.(*seamsecrets.Chain); ok {
				getter, err := chain.Get()
				if err != nil {
					return "", err
				}
				key, err := getter.Get(ctx.Context(), name)
				if err != nil {
					return "", err
				}
				return key, nil
			}
		}
	}
	env := conf.APIKeyEnv
	if env == "" {
		env = "ADA_LLM_API_KEY"
	}
	return os.Getenv(env), nil
}
