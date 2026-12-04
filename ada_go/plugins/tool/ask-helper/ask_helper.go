// Package askhelper 是 `tool/ask-helper`:把「向用户提问/通知」暴露成模型工具。
//
// 三个工具:
//   - ask_user:一题或多题(表单式),可带选项与自由输入,等用户一次答完;
//   - confirm:是/否确认,比 ask_user 更轻;
//   - notify_user:单向通知,不等回答。
//
// 通道由宿主决定(CLI 终端、桌面弹窗);没有通道时如实报错,不假装用户回答。
package askhelper

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "ask-helper"

const (
	askTool     = "ask_user"
	confirmTool = "confirm"
	notifyTool  = "notify_user"
)

const (
	defaultTimeoutSeconds = 300
	maxTimeoutSeconds     = 900
	maxOptions            = 6
	maxQuestions          = 5
)

// Plugin 返回 ask-helper:inject tools 与 ask,注册三个工具。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*ask.Registry](ctx, ask.ServiceName)
		if err != nil {
			return nil, err
		}
		tl, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		h := &helper{reg: reg}
		defs := []tools.ToolDef{askDef(), confirmDef(), notifyDef()}
		var disposers []kernel.Dispose
		for _, def := range defs {
			d, rerr := tl.Register(h.bind(def))
			if rerr != nil {
				for _, prior := range disposers {
					_ = prior(context.Background())
				}
				return nil, rerr
			}
			disposers = append(disposers, d)
		}
		return func(c context.Context) error {
			var first error
			for i := len(disposers) - 1; i >= 0; i-- {
				if err := disposers[i](c); err != nil && first == nil {
					first = err
				}
			}
			return first
		}, nil
	}).WithInject("tools", ask.ServiceName)
}

type helper struct {
	reg *ask.Registry
}

func (h *helper) bind(def tools.ToolDef) tools.ToolDef {
	switch def.Name {
	case askTool:
		def.Handler = h.askUser
	case confirmTool:
		def.Handler = h.confirm
	case notifyTool:
		def.Handler = h.notify
	}
	return def
}

func askDef() tools.ToolDef {
	optionSchema := map[string]any{
		"type": "array", "maxItems": maxOptions,
		"items":       map[string]any{"type": "string", "minLength": 1},
		"description": "可选项(最多 6 个);用户也可以直接输入,除非把 allowFreeText 设为 false",
	}
	return tools.ToolDef{
		Name: askTool, Summary: "向用户提问并等待回答:可以一次问多题(表单式),也可以只问一题", Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"question": map[string]any{"type": "string", "minLength": 1, "description": "单题提问的问题(与 questions 二选一)"},
				"options":  optionSchema,
				"allowFreeText": map[string]any{
					"type": "boolean", "description": "是否允许自由输入,缺省 true(options 为空时必须是 true)",
				},
				"questions": map[string]any{
					"type": "array", "maxItems": maxQuestions,
					"description": "多题提问(最多 5 题);给了 questions 就忽略 question/options",
					"items": map[string]any{
						"type": "object", "required": []any{"question"},
						"properties": map[string]any{
							"question":      map[string]any{"type": "string", "minLength": 1},
							"options":       optionSchema,
							"allowFreeText": map[string]any{"type": "boolean"},
						},
					},
				},
				"timeoutSeconds": map[string]any{
					"type": "integer", "minimum": 1, "maximum": maxTimeoutSeconds,
					"description": fmt.Sprintf("等多久,缺省 %d 秒,最长 %d 秒", defaultTimeoutSeconds, maxTimeoutSeconds),
				},
			},
		}),
		Timeout: (maxTimeoutSeconds + 30) * time.Second,
	}
}

func confirmDef() tools.ToolDef {
	return tools.ToolDef{
		Name: confirmTool, Summary: "向用户确认一件事(是/否),比 ask_user 更轻", Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"question"},
			"properties": map[string]any{
				"question": map[string]any{"type": "string", "minLength": 1, "description": "要确认的事"},
				"timeoutSeconds": map[string]any{
					"type": "integer", "minimum": 1, "maximum": maxTimeoutSeconds,
					"description": fmt.Sprintf("等多久,缺省 %d 秒,最长 %d 秒", defaultTimeoutSeconds, maxTimeoutSeconds),
				},
			},
		}),
		Timeout: (maxTimeoutSeconds + 30) * time.Second,
	}
}

func notifyDef() tools.ToolDef {
	return tools.ToolDef{
		Name: notifyTool, Summary: "给用户发一条单向通知/提醒,不等回答", Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"text"},
			"properties": map[string]any{
				"text":  map[string]any{"type": "string", "minLength": 1, "description": "通知内容"},
				"title": map[string]any{"type": "string", "description": "标题(可选)"},
				"level": map[string]any{
					"type": "string", "enum": []any{"info", "success", "warning", "error"},
					"description": "提示级别,缺省 info",
				},
			},
		}),
		Timeout: 10 * time.Second,
	}
}

type questionArg struct {
	Question      string   `json:"question"`
	Options       []string `json:"options"`
	AllowFreeText *bool    `json:"allowFreeText"`
}

func (h *helper) askUser(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Question      string        `json:"question"`
		Options       []string      `json:"options"`
		AllowFreeText *bool         `json:"allowFreeText"`
		Questions     []questionArg `json:"questions"`
		TimeoutSec    int           `json:"timeoutSeconds"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	var raw []questionArg
	if len(args.Questions) > 0 {
		if len(args.Questions) > maxQuestions {
			return failed(fmt.Sprintf("一次最多 %d 题", maxQuestions)), nil
		}
		raw = args.Questions
	} else {
		raw = []questionArg{{Question: args.Question, Options: args.Options, AllowFreeText: args.AllowFreeText}}
	}
	questions := make([]ask.Question, 0, len(raw))
	for i, q := range raw {
		built, err := buildQuestion(fmt.Sprintf("q%d", i+1), q.Question, q.Options, q.AllowFreeText)
		if err != nil {
			return failed(err.Error()), nil
		}
		questions = append(questions, built)
	}
	res, err := ask.Ask(ctx, h.reg, "", ask.Request{
		SessionID: call.SessionID, Questions: questions, Timeout: timeoutOf(args.TimeoutSec),
	})
	if err != nil {
		return mapAskError(err), nil
	}
	return ok(answersText(questions, res.Answers)), nil
}

func (h *helper) confirm(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Question   string `json:"question"`
		TimeoutSec int    `json:"timeoutSeconds"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	question := strings.TrimSpace(args.Question)
	if question == "" {
		return failed("question 不能为空"), nil
	}
	options := []ask.Option{{ID: "yes", Label: "是"}, {ID: "no", Label: "否"}}
	res, err := ask.Ask(ctx, h.reg, "", ask.Single(call.SessionID, question, options, false))
	if err != nil {
		return mapAskError(err), nil
	}
	if len(res.Answers) == 0 {
		return failed("没有收到回答"), nil
	}
	if res.Answers[0].OptionID == "yes" {
		return ok("用户选择: 是"), nil
	}
	return ok("用户选择: 否"), nil
}

func (h *helper) notify(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Text  string `json:"text"`
		Title string `json:"title"`
		Level string `json:"level"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	args.Text = strings.TrimSpace(args.Text)
	if args.Text == "" {
		return failed("text 不能为空"), nil
	}
	level := strings.TrimSpace(args.Level)
	switch level {
	case "", "info", "success", "warning", "error":
	default:
		level = "info"
	}
	if err := ask.Notify(ctx, h.reg, "", ask.Notification{
		SessionID: call.SessionID, Title: strings.TrimSpace(args.Title), Text: args.Text, Level: level,
	}); err != nil {
		return failed(err.Error()), nil
	}
	return ok("已通知用户"), nil
}

// buildQuestion 把字符串选项编号成 opt-1..opt-n,并决定是否允许自由输入。
func buildQuestion(id, question string, raw []string, allowFree *bool) (ask.Question, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return ask.Question{}, fmt.Errorf("question 不能为空")
	}
	if len(raw) > maxOptions {
		return ask.Question{}, fmt.Errorf("选项最多 %d 个", maxOptions)
	}
	seen := map[string]bool{}
	options := make([]ask.Option, 0, len(raw))
	for _, item := range raw {
		label := strings.TrimSpace(item)
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		options = append(options, ask.Option{ID: fmt.Sprintf("opt-%d", len(options)+1), Label: label})
	}
	free := len(options) == 0
	if allowFree != nil {
		free = *allowFree
	}
	if !free && len(options) == 0 {
		return ask.Question{}, fmt.Errorf("没有选项时必须允许自由输入")
	}
	return ask.Question{ID: id, Question: question, Options: options, AllowFreeText: free}, nil
}

func timeoutOf(seconds int) time.Duration {
	if seconds <= 0 {
		return defaultTimeoutSeconds * time.Second
	}
	if seconds > maxTimeoutSeconds {
		seconds = maxTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

// answersText 把回答整理成模型可读的文本;多题按题号列出来。
func answersText(questions []ask.Question, answers []ask.ItemAnswer) string {
	byID := make(map[string]ask.ItemAnswer, len(answers))
	for _, a := range answers {
		byID[a.ID] = a
	}
	var lines []string
	for i, q := range questions {
		a := byID[q.ID]
		text := strings.TrimSpace(a.Text)
		line := ""
		if a.OptionID != "" {
			if opt, ok := ask.FindOption(q.Options, a.OptionID); ok {
				line = "用户选择: " + opt.Label
				if text != "" && text != opt.Label {
					line += "(补充: " + text + ")"
				}
			}
		}
		if line == "" && text != "" {
			line = "用户回答: " + text
		}
		if line == "" {
			line = "用户没有给出可读的回答"
		}
		if len(questions) == 1 {
			return line
		}
		lines = append(lines, fmt.Sprintf("%d. %s → %s", i+1, q.Question, line))
	}
	return strings.Join(lines, "\n")
}

// mapAskError 把 seam 错误映射成工具状态:超时单独标出,取消按 denied。
func mapAskError(err error) tools.Result {
	switch {
	case seamerr.Is(err, seamerr.ErrTimeout):
		return statusResult(tools.StatusTimeout, "等待用户回答超时")
	case seamerr.Is(err, seamerr.ErrCanceled):
		return statusResult(tools.StatusDenied, "用户取消回答")
	case seamerr.Is(err, seamerr.ErrUnimplemented):
		return statusResult(tools.StatusDenied, err.Error())
	}
	return failed(err.Error())
}

func ok(text string) tools.Result     { return statusResult(tools.StatusOK, text) }
func failed(text string) tools.Result { return statusResult(tools.StatusError, text) }

func statusResult(status tools.Status, text string) tools.Result {
	return tools.Result{Status: status, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}
