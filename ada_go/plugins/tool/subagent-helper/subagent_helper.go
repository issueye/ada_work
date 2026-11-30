// Package subagenthelper 是 `tool/subagent-helper`:把子代理委派暴露成模型工具。
//
// 档案(agents)是 preset 数据:prompt、模型、工具范围、步数与超时都由配置决定,
// 模型只能选档案名与任务文本,不能改范围/上限。子代理只回摘要,完整 transcript
// 留在子会话;默认不允许再嵌套子代理。
package subagenthelper

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "subagent-helper"

const toolName = "subagent"

const (
	defaultResultChars = 8192
	defaultToolTimeout = 15 * time.Minute
	maxToolTimeout     = 30 * time.Minute
)

type profile struct {
	Description    string      `json:"description,omitempty"`
	Prompt         string      `json:"prompt,omitempty"`
	Model          string      `json:"model,omitempty"`
	MaxSteps       int         `json:"maxSteps,omitempty"`
	TimeoutSeconds int         `json:"timeoutSeconds,omitempty"`
	Tools          tools.Scope `json:"tools,omitempty"`
}

type config struct {
	DefaultAgent      string              `json:"defaultAgent,omitempty"`
	ResultMaxChars    int                 `json:"resultMaxChars,omitempty"`
	MaxTimeoutSeconds int                 `json:"maxTimeoutSeconds,omitempty"`
	Backend           string              `json:"backend,omitempty"`
	Agents            map[string]*profile `json:"agents,omitempty"`
}

type helper struct {
	subagents   *subagent.Registry
	tools       *tools.Registry
	agents      map[string]*profile
	names       []string
	defAgent    string
	resultMax   int
	toolTimeout time.Duration
	backend     string
}

// Plugin 返回 subagent-helper:inject tools + subagent,注册 `subagent` 工具。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*subagent.Registry](ctx, "subagent")
		if err != nil {
			return nil, err
		}
		tr, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "subagent-helper: 解析配置失败: %v", err)
		}
		h, err := newHelper(reg, tr, conf)
		if err != nil {
			return nil, err
		}
		return tr.Register(h.def())
	}).WithInject("tools", "subagent")
}

func newHelper(reg *subagent.Registry, tr *tools.Registry, conf config) (*helper, error) {
	if len(conf.Agents) == 0 {
		return nil, kernel.Fail(kernel.CodeInvalid, "subagent-helper: agents 不能为空")
	}
	h := &helper{
		subagents: reg, tools: tr, agents: map[string]*profile{},
		backend: strings.TrimSpace(conf.Backend),
	}
	for name, p := range conf.Agents {
		if p == nil {
			continue
		}
		h.agents[name] = p
		h.names = append(h.names, name)
	}
	sort.Strings(h.names)
	if h.agents[conf.DefaultAgent] == nil {
		h.defAgent = h.names[0]
	} else {
		h.defAgent = conf.DefaultAgent
	}
	h.resultMax = conf.ResultMaxChars
	if h.resultMax <= 0 {
		h.resultMax = defaultResultChars
	}
	h.toolTimeout = defaultToolTimeout
	if conf.MaxTimeoutSeconds > 0 {
		h.toolTimeout = time.Duration(conf.MaxTimeoutSeconds) * time.Second
	}
	if h.toolTimeout > maxToolTimeout {
		h.toolTimeout = maxToolTimeout
	}
	return h, nil
}

func (h *helper) def() tools.ToolDef {
	enum := make([]any, 0, len(h.names))
	for _, n := range h.names {
		enum = append(enum, n)
	}
	return tools.ToolDef{
		Name:     toolName,
		Summary:  "委派一个子代理完成独立任务;子代理有独立会话与工具范围,只返回摘要",
		ReadOnly: false,
		Timeout:  h.toolTimeout,
		Source:   PluginName,
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"description", "prompt"},
			"properties": map[string]any{
				"description": map[string]any{"type": "string", "description": "一句话任务名,用于 UI 与日志"},
				"agent":       map[string]any{"type": "string", "enum": enum, "description": "档案名;缺省 " + h.defAgent},
				"prompt":      map[string]any{"type": "string", "description": "完整任务说明;子代理看不到父对话"},
				"context":     map[string]any{"type": "string", "description": "可选补充数据(片段、约束、验收标准)"},
			},
		}),
		Handler: h.run,
	}
}

type args struct {
	Description string `json:"description"`
	Agent       string `json:"agent"`
	Prompt      string `json:"prompt"`
	Context     string `json:"context"`
}

func (h *helper) run(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	parent, ok := session.FromContext(ctx)
	if !ok || parent == nil {
		return status(tools.StatusDenied, "子代理需要父会话上下文"), nil
	}
	var in args
	if err := json.Unmarshal(call.Args, &in); err != nil {
		return status(tools.StatusError, "参数解析失败: "+err.Error()), nil
	}
	name := strings.TrimSpace(in.Agent)
	if name == "" {
		name = h.defAgent
	}
	prof, ok := h.agents[name]
	if !ok {
		return status(tools.StatusError, "未知子代理档案: "+name), nil
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return status(tools.StatusError, "prompt 不能为空"), nil
	}
	scope, err := h.scope(ctx, prof.Tools)
	if err != nil {
		return status(tools.StatusError, err.Error()), nil
	}
	prompt := in.Prompt
	if c := strings.TrimSpace(in.Context); c != "" {
		prompt += "\n\n补充上下文:\n" + c
	}
	req := subagent.Request{
		ParentSessionID: parent.ID(), ParentTurnID: call.TurnID, ParentStepID: call.StepID,
		ParentToolCallID: call.ID, Agent: name, Description: in.Description, Prompt: prompt,
		Workspace: parent.Meta().Workspace, Model: prof.Model, PromptSuffix: prof.Prompt,
		Tools: scope, MaxSteps: prof.MaxSteps, Depth: parent.Meta().Depth + 1,
	}
	if prof.TimeoutSeconds > 0 {
		req.Timeout = time.Duration(prof.TimeoutSeconds) * time.Second
	}
	res, err := h.subagents.Run(ctx, h.backend, req)
	if err != nil {
		return statusErr(err), nil
	}
	summary := strings.TrimSpace(res.Summary)
	if res.Error != "" {
		if summary == "" {
			summary = res.Error
		} else {
			summary += "\n(" + res.Error + ")"
		}
	}
	text, truncated := clip(summary, h.resultMax)
	if truncated {
		text += fmt.Sprintf("\n…(已截断,子会话: %s)", res.ChildSessionID)
	}
	res.Truncated = truncated

	st := res.Status
	if st == "" {
		if res.Error != "" {
			st = tools.StatusError
		} else {
			st = tools.StatusOK
		}
	}
	prefix := fmt.Sprintf("[%s] %s · %d 步 / %d 次工具", st, name, res.Steps, res.ToolCalls)
	if res.ChildSessionID != "" {
		prefix += " · 子会话 " + res.ChildSessionID
	}
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": res.ChildSessionID, "agent": name, "model": res.Model,
		"steps": res.Steps, "toolCalls": res.ToolCalls, "usage": res.Usage,
		"truncated": truncated, "status": st,
	}})
	var usage *llm.Usage
	if res.Usage.InputTokens != 0 || res.Usage.OutputTokens != 0 || res.Usage.CacheRead != 0 {
		u := res.Usage
		usage = &u
	}
	return tools.Result{
		Status:  st,
		Content: []llm.Block{{Kind: llm.BlockText, Text: prefix + "\n" + text}},
		Details: details,
		Usage:   usage,
	}, nil
}

// scope 把档案的工具范围与父可见集合取交集;P0 不允许再嵌套子代理。
func (h *helper) scope(ctx context.Context, want tools.Scope) (tools.Scope, error) {
	visible, err := h.tools.List(ctx)
	if err != nil {
		return tools.Scope{}, err
	}
	parent := make(map[string]bool, len(visible))
	for _, t := range visible {
		parent[t.Name] = true
	}
	out := tools.Scope{Deny: append([]string(nil), want.Deny...)}
	out.Deny = append(out.Deny, toolName) // 默认禁止递归;嵌套留给后续显式模式
	if len(want.Allow) > 0 {
		for _, name := range want.Allow {
			if !parent[name] {
				return tools.Scope{}, fmt.Errorf("档案工具 %q 不在父可见集合里", name)
			}
			out.Allow = append(out.Allow, name)
		}
	}
	return out, nil
}

func clip(s string, max int) (string, bool) {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s, false
	}
	r := []rune(s)
	return string(r[:max]), true
}

func status(st tools.Status, text string) tools.Result {
	return tools.Result{Status: st, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}

func statusErr(err error) tools.Result {
	text := err.Error()
	switch {
	case seamerr.Is(err, seamerr.ErrDenied):
		return status(tools.StatusDenied, text)
	case seamerr.Is(err, seamerr.ErrTimeout):
		return status(tools.StatusTimeout, text)
	default:
		return status(tools.StatusError, text)
	}
}
