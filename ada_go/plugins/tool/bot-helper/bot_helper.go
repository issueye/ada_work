// Package bothelper 是 `bot-helper`:把桌面宿主(ada_chat)的机器人操作暴露给模型。
//
// 它只消费 ACP client 声明的 bot 扩展;没有连接、没有声明扩展或宿主不支持时
// 直接拒绝,不回退到文件/日志等旁路。发送方由 ACP 会话绑定决定,模型只能选
// 目标,不能伪造「我是谁」。
package bothelper

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	acpseam "github.com/issueye/ada_go_v2/plugins/seam/acp"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "bot-helper"

const (
	listTool   = "bot_list"
	sendTool   = "bot_send"
	readTool   = "bot_read"
	addTool    = "bot_add"
	updateTool = "bot_update"
	wakeTool   = "bot_wake"
)

// extension 是桌面宿主声明的扩展命名空间。
const extension = "bot"

type helper struct {
	reg *acpseam.Registry
}

// Plugin 返回 bot-helper:inject tools + acp,注册机器人列表/发送/读取/新建/修改/唤醒六个工具。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*acpseam.Registry](ctx, acpseam.ServiceName)
		if err != nil {
			return nil, err
		}
		tl, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		h := &helper{reg: reg}
		defs := []tools.ToolDef{listDef(h), sendDef(h), readDef(h), addDef(h), updateDef(h), wakeDef(h)}
		var disposers []kernel.Dispose
		for _, def := range defs {
			d, rerr := tl.Register(def)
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
	}).WithInject("tools", acpseam.ServiceName)
}

func listDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: listTool, Summary: "列出桌面宿主里的机器人:id、名字、工作目录与运行状态",
		ReadOnly: true, Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "properties": map[string]any{},
		}),
		Handler: h.list,
	}
}

func sendDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: sendTool, Summary: "以当前机器人的身份给另一个机器人发一条消息(不等待回复);await=true 时对方完成后唤醒你",
		Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"to", "text"},
			"properties": map[string]any{
				"to": map[string]any{
					"type":        "string",
					"description": "目标机器人 id 或唯一名字;先 bot_list 查询",
				},
				"text": map[string]any{
					"type": "string", "maxLength": 8000,
					"description": "消息正文",
				},
				"newSession": map[string]any{
					"type":        "boolean",
					"description": "true 时新建一条会话,不复用目标机器人最近的会话",
				},
				"await": map[string]any{
					"type": "boolean",
					"description": "true 时登记「等待唤醒」:目标这一轮完成后,宿主把结果送回你的会话并开始一轮;" +
						"你的这一轮可以先结束。默认 false(纯异步,之后可 bot_read 查看回复)",
				},
				"note": map[string]any{
					"type":        "string",
					"description": "等待说明,写进登记与提醒里,便于知道在等什么",
				},
			},
		}),
		Handler: h.send,
	}
}

func wakeDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: wakeTool, Summary: "主动唤醒另一个机器人:把一条消息送进它的会话并开始一轮",
		Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"to"},
			"properties": map[string]any{
				"to": map[string]any{
					"type":        "string",
					"description": "目标机器人 id 或唯一名字",
				},
				"text": map[string]any{
					"type": "string", "maxLength": 4000,
					"description": "唤醒内容;不传时用「请继续处理之前的任务」。",
				},
				"targetSessionId": map[string]any{
					"type":        "integer",
					"description": "要唤醒的会话 id;不传时用目标最近一条未归档会话,没有就新建",
				},
			},
		}),
		Handler: h.wake,
	}
}

func readDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: readTool, Summary: "读取另一个机器人最近一条会话的末尾消息(用于查看回复)",
		ReadOnly: true, Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"to"},
			"properties": map[string]any{
				"to": map[string]any{
					"type":        "string",
					"description": "目标机器人 id 或唯一名字;先 bot_list 查询",
				},
				"targetSessionId": map[string]any{
					"type":        "integer",
					"description": "要读取的会话 id,通常用 bot_send 返回的 sessionId;不传则读最近一条会话",
				},
				"limit": map[string]any{
					"type": "integer", "minimum": 1, "maximum": 50,
					"description": "最多读取多少条,默认 10",
				},
			},
		}),
		Handler: h.read,
	}
}

func addDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: addTool, Summary: "在桌面宿主里新建一个机器人并启动它;权限不能高于当前机器人",
		Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"name"},
			"properties": map[string]any{
				"name": map[string]any{
					"type": "string", "description": "机器人名字,不能与已有机器人重名",
				},
				"workspace": map[string]any{
					"type":        "string",
					"description": "新机器人进程的工作目录(绝对路径);不传时用当前机器人的工作目录",
				},
				"permission": map[string]any{
					"type":        "string",
					"enum":        []any{"read-only", "workspace-write", "danger-full-access"},
					"description": "权限档位,默认 workspace-write;不能高于当前机器人的档位",
				},
				"model": map[string]any{
					"type":        "string",
					"description": "模型 id;不传时跟随当前供应商的默认模型",
				},
				"thinking": map[string]any{
					"type":        "string",
					"description": "思考等级标签(如 low/medium/high);不传时跟随模型配置",
				},
				"instruction": map[string]any{
					"type": "string", "description": "系统提示词,描述这个机器人该怎么做事",
				},
				"description": map[string]any{
					"type": "string", "description": "一句话说明这个机器人擅长什么",
				},
			},
		}),
		Handler: h.add,
	}
}

func updateDef(h *helper) tools.ToolDef {
	return tools.ToolDef{
		Name: updateTool, Summary: "修改一个机器人的名称、介绍、提示词、工作目录、权限或模型;只改传入的字段",
		Source: PluginName,
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"to"},
			"properties": map[string]any{
				"to": map[string]any{
					"type":        "string",
					"description": "目标机器人 id 或唯一名字;先 bot_list 查询",
				},
				"name": map[string]any{
					"type": "string", "description": "新名字,不能与其它机器人重名",
				},
				"description": map[string]any{
					"type": "string", "description": "一句话介绍;空串表示清空",
				},
				"instruction": map[string]any{
					"type": "string", "description": "系统提示词;空串表示清空,下一次进程启动生效",
				},
				"workspace": map[string]any{
					"type":        "string",
					"description": "新的工作目录(绝对路径,必须已存在);改它会重启目标机器人的进程",
				},
				"permission": map[string]any{
					"type":        "string",
					"enum":        []any{"read-only", "workspace-write", "danger-full-access"},
					"description": "权限档位;不能高于当前机器人,改它会重启目标机器人的进程",
				},
				"model": map[string]any{
					"type":        "string",
					"description": "模型 id;空串表示跟随供应商默认,改它会重启目标机器人的进程",
				},
				"thinking": map[string]any{
					"type":        "string",
					"description": "思考等级标签;空串表示跟随模型配置,改它会重启目标机器人的进程",
				},
			},
		}),
		Handler: h.update,
	}
}

// botInfo 是宿主 bot/list 返回的单条机器人信息。
type botInfo struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Workspace   string   `json:"workspace"`
	Permission  string   `json:"permission"`
	Model       string   `json:"model"`
	Thinking    string   `json:"thinking"`
	State       string   `json:"state"`
	Self        bool     `json:"self"`
	WaitingFor  []string `json:"waitingFor"`
}

type listResult struct {
	Bots []botInfo `json:"bots"`
}

type addResult struct {
	Bot botInfo `json:"bot"`
}

type updateResult struct {
	Bot botInfo `json:"bot"`
}

type sendResult struct {
	To        botInfo `json:"to"`
	SessionID int     `json:"sessionId"`
	Queued    bool    `json:"queued"`
	Waiting   bool    `json:"waiting"`
}

type wakeResult struct {
	To        botInfo `json:"to"`
	SessionID int     `json:"sessionId"`
	Queued    bool    `json:"queued"`
}

type readResult struct {
	To        botInfo `json:"to"`
	SessionID int     `json:"sessionId"`
	Messages  []struct {
		Role      string `json:"role"`
		Text      string `json:"text"`
		Streaming bool   `json:"streaming"`
	} `json:"messages"`
}

func (h *helper) list(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	client, res := h.client()
	if client == nil {
		return res, nil
	}
	if call.SessionID == "" {
		return denied("缺少会话上下文(sessionId)"), nil
	}
	if !client.Capabilities().HasExtension(extension) {
		return denied("宿主没有声明 bot 扩展"), nil
	}
	inv, hasInv := client.(acpseam.HostInvoker)
	if !hasInv {
		return denied("ACP client 不支持扩展调用"), nil
	}
	var out listResult
	if err := inv.Invoke(ctx, call.SessionID, "bot/list", map[string]any{}, &out); err != nil {
		return invokeError("列出机器人失败", err), nil
	}
	if len(out.Bots) == 0 {
		return ok("桌面宿主里还没有机器人。"), nil
	}
	var b strings.Builder
	b.WriteString("桌面宿主里的机器人:\n")
	for _, bot := range out.Bots {
		b.WriteString(fmt.Sprintf("- %d. %s", bot.ID, bot.Name))
		if bot.Self {
			b.WriteString("(当前)")
		}
		if bot.Description != "" {
			b.WriteString(" — " + bot.Description)
			b.WriteString(", 状态: " + bot.State)
		} else {
			b.WriteString(" — 状态: " + bot.State)
		}
		if bot.Model != "" {
			b.WriteString(", 模型: " + bot.Model)
		}
		if bot.Thinking != "" {
			b.WriteString(", 思考: " + bot.Thinking)
		}
		if bot.Permission != "" {
			b.WriteString(", 权限: " + permissionLabel(bot.Permission))
		}
		if len(bot.WaitingFor) > 0 {
			b.WriteString(", 等待唤醒: " + strings.Join(bot.WaitingFor, "、"))
		}
		if bot.Workspace != "" {
			b.WriteString(", 工作目录: " + bot.Workspace)
		}
		b.WriteString("\n")
	}
	return ok(strings.TrimRight(b.String(), "\n")), nil
}

func (h *helper) send(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	client, res := h.client()
	if client == nil {
		return res, nil
	}
	if call.SessionID == "" {
		return denied("缺少会话上下文(sessionId)"), nil
	}
	if !client.Capabilities().HasExtension(extension) {
		return denied("宿主没有声明 bot 扩展"), nil
	}
	inv, hasInv := client.(acpseam.HostInvoker)
	if !hasInv {
		return denied("ACP client 不支持扩展调用"), nil
	}
	var args struct {
		To         string `json:"to"`
		Text       string `json:"text"`
		NewSession bool   `json:"newSession"`
		Await      bool   `json:"await"`
		Note       string `json:"note"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	if strings.TrimSpace(args.To) == "" {
		return failed("to 不能为空"), nil
	}
	if strings.TrimSpace(args.Text) == "" {
		return failed("text 不能为空"), nil
	}
	var out sendResult
	err := inv.Invoke(ctx, call.SessionID, "bot/send", map[string]any{
		"to": args.To, "text": args.Text, "newSession": args.NewSession,
		"await": args.Await, "note": args.Note,
	}, &out)
	if err != nil {
		return invokeError("发送失败", err), nil
	}
	if out.Waiting {
		return ok(fmt.Sprintf("已发送给 %s(会话 #%d),并登记等待唤醒;它完成这一轮后,结果会送回你的会话并开始一轮。",
			out.To.Name, out.SessionID)), nil
	}
	if out.Queued {
		return ok(fmt.Sprintf("已排入 %s 的会话队列(会话 #%d),等它当前这一轮结束后发送。", out.To.Name, out.SessionID)), nil
	}
	return ok(fmt.Sprintf("已发送给 %s(会话 #%d)。", out.To.Name, out.SessionID)), nil
}

// wake 主动唤醒另一个机器人:和 bot_send 的区别是消息送进目标的会话并开始一轮,
// 常用于「任务完成,通知发起方继续」。
func (h *helper) wake(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	client, res := h.client()
	if client == nil {
		return res, nil
	}
	if call.SessionID == "" {
		return denied("缺少会话上下文(sessionId)"), nil
	}
	if !client.Capabilities().HasExtension(extension) {
		return denied("宿主没有声明 bot 扩展"), nil
	}
	inv, hasInv := client.(acpseam.HostInvoker)
	if !hasInv {
		return denied("ACP client 不支持扩展调用"), nil
	}
	var args struct {
		To              string `json:"to"`
		Text            string `json:"text"`
		TargetSessionID int    `json:"targetSessionId"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	if strings.TrimSpace(args.To) == "" {
		return failed("to 不能为空"), nil
	}
	var out wakeResult
	if err := inv.Invoke(ctx, call.SessionID, "bot/wake", map[string]any{
		"to": args.To, "text": args.Text, "targetSessionId": args.TargetSessionID,
	}, &out); err != nil {
		return invokeError("唤醒失败", err), nil
	}
	if out.Queued {
		return ok(fmt.Sprintf("已唤醒 %s(会话 #%d):它正在生成,这条唤醒进了队列,等这一轮结束再处理。",
			out.To.Name, out.SessionID)), nil
	}
	return ok(fmt.Sprintf("已唤醒 %s(会话 #%d),它开始处理你的消息。", out.To.Name, out.SessionID)), nil
}

// add 新建机器人。身份由会话绑定确定,权限由宿主编入上限:新机器人不能比当前
// 机器人权限更高,避免模型借「新建机器人」绕过自己的沙箱档位。
func (h *helper) add(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	client, res := h.client()
	if client == nil {
		return res, nil
	}
	if call.SessionID == "" {
		return denied("缺少会话上下文(sessionId)"), nil
	}
	if !client.Capabilities().HasExtension(extension) {
		return denied("宿主没有声明 bot 扩展"), nil
	}
	inv, hasInv := client.(acpseam.HostInvoker)
	if !hasInv {
		return denied("ACP client 不支持扩展调用"), nil
	}
	var args struct {
		Name        string `json:"name"`
		Workspace   string `json:"workspace"`
		Permission  string `json:"permission"`
		Model       string `json:"model"`
		Thinking    string `json:"thinking"`
		Instruction string `json:"instruction"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	if strings.TrimSpace(args.Name) == "" {
		return failed("name 不能为空"), nil
	}
	var out addResult
	if err := inv.Invoke(ctx, call.SessionID, "bot/add", map[string]any{
		"name":        args.Name,
		"workspace":   args.Workspace,
		"permission":  args.Permission,
		"model":       args.Model,
		"thinking":    args.Thinking,
		"instruction": args.Instruction,
		"description": args.Description,
	}, &out); err != nil {
		return invokeError("添加机器人失败", err), nil
	}
	desc := fmt.Sprintf("已添加机器人 %s(#%d):工作目录 %s", out.Bot.Name, out.Bot.ID, out.Bot.Workspace)
	if out.Bot.Permission != "" {
		desc += ", 权限 " + permissionLabel(out.Bot.Permission)
	}
	if out.Bot.State != "" {
		desc += ", 状态 " + out.Bot.State
	}
	return ok(desc + "。"), nil
}

// update 修改机器人资料。只把调用方显式给出的字段转给宿主:nil 表示不改,
// 空串表示清空(名字、工作目录、权限不能清空,宿主会拒绝)。
func (h *helper) update(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	client, res := h.client()
	if client == nil {
		return res, nil
	}
	if call.SessionID == "" {
		return denied("缺少会话上下文(sessionId)"), nil
	}
	if !client.Capabilities().HasExtension(extension) {
		return denied("宿主没有声明 bot 扩展"), nil
	}
	inv, hasInv := client.(acpseam.HostInvoker)
	if !hasInv {
		return denied("ACP client 不支持扩展调用"), nil
	}
	var args struct {
		To          string  `json:"to"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Instruction *string `json:"instruction"`
		Workspace   *string `json:"workspace"`
		Permission  *string `json:"permission"`
		Model       *string `json:"model"`
		Thinking    *string `json:"thinking"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	if strings.TrimSpace(args.To) == "" {
		return failed("to 不能为空"), nil
	}
	params := map[string]any{"to": args.To}
	var changed []string
	if args.Name != nil {
		params["name"] = *args.Name
		changed = append(changed, "名称")
	}
	if args.Description != nil {
		params["description"] = *args.Description
		changed = append(changed, "介绍")
	}
	if args.Instruction != nil {
		params["instruction"] = *args.Instruction
		changed = append(changed, "系统提示词")
	}
	if args.Workspace != nil {
		params["workspace"] = *args.Workspace
		changed = append(changed, "工作目录")
	}
	if args.Permission != nil {
		params["permission"] = *args.Permission
		changed = append(changed, "权限")
	}
	if args.Model != nil {
		params["model"] = *args.Model
		changed = append(changed, "模型")
	}
	if args.Thinking != nil {
		params["thinking"] = *args.Thinking
		changed = append(changed, "思考等级")
	}
	if len(changed) == 0 {
		return failed("没有要修改的字段"), nil
	}
	var out updateResult
	if err := inv.Invoke(ctx, call.SessionID, "bot/update", params, &out); err != nil {
		return invokeError("修改机器人失败", err), nil
	}
	desc := fmt.Sprintf("已更新机器人 %s(#%d)(%s)", out.Bot.Name, out.Bot.ID, strings.Join(changed, "、"))
	if out.Bot.Permission != "" {
		desc += ", 权限 " + permissionLabel(out.Bot.Permission)
	}
	if out.Bot.Workspace != "" {
		desc += ", 工作目录 " + out.Bot.Workspace
	}
	if out.Bot.State != "" {
		desc += ", 状态 " + out.Bot.State
	}
	return ok(desc + "。"), nil
}

// permissionLabel 把宿主的权限档位翻成中文:模型读中文比读枚举值更不容易误判。
func permissionLabel(p string) string {
	switch p {
	case "read-only":
		return "仅可查看"
	case "danger-full-access":
		return "完全权限"
	case "workspace-write":
		return "工作区修改"
	}
	return p
}

func (h *helper) read(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	client, res := h.client()
	if client == nil {
		return res, nil
	}
	if call.SessionID == "" {
		return denied("缺少会话上下文(sessionId)"), nil
	}
	if !client.Capabilities().HasExtension(extension) {
		return denied("宿主没有声明 bot 扩展"), nil
	}
	inv, hasInv := client.(acpseam.HostInvoker)
	if !hasInv {
		return denied("ACP client 不支持扩展调用"), nil
	}
	var args struct {
		To              string `json:"to"`
		TargetSessionID int    `json:"targetSessionId,omitempty"`
		Limit           int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return failed("参数解析失败: " + err.Error()), nil
	}
	if strings.TrimSpace(args.To) == "" {
		return failed("to 不能为空"), nil
	}
	var out readResult
	if err := inv.Invoke(ctx, call.SessionID, "bot/read", map[string]any{
		"to": args.To, "targetSessionId": args.TargetSessionID, "limit": args.Limit,
	}, &out); err != nil {
		return invokeError("读取消息失败", err), nil
	}
	if out.SessionID == 0 || len(out.Messages) == 0 {
		return ok(fmt.Sprintf("%s 还没有可读取的消息。", out.To.Name)), nil
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s 的会话 #%d 最近 %d 条消息:\n", out.To.Name, out.SessionID, len(out.Messages)))
	for _, m := range out.Messages {
		role := "用户"
		if m.Role == "assistant" {
			role = out.To.Name
		}
		text := clipText(strings.TrimSpace(m.Text), 1500)
		if text == "" {
			text = "(无文本)"
		}
		b.WriteString("[" + role + "] " + text)
		if m.Streaming {
			b.WriteString("(生成中)")
		}
		b.WriteString("\n")
	}
	return ok(clipText(strings.TrimRight(b.String(), "\n"), 32000)), nil
}

// clipText 按 rune 截断,避免切坏 UTF-8;超限时明确告诉模型内容不完整。
func clipText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n(内容已截断)"
}

// client 返回当前 ACP client;没有连接时用 StatusDenied 表达能力不可用。
func (h *helper) client() (acpseam.Client, tools.Result) {
	c, err := h.reg.Get()
	if err != nil {
		return nil, denied("ACP client 不可用: " + err.Error())
	}
	return c, tools.Result{}
}

// invokeError 把「宿主未实现/未声明」映射成 denied,其余失败映射成 error。
func invokeError(prefix string, err error) tools.Result {
	if seamerr.Is(err, seamerr.ErrUnimplemented) {
		return denied(prefix + ": " + err.Error())
	}
	return failed(prefix + ": " + err.Error())
}

func ok(text string) tools.Result     { return statusResult(tools.StatusOK, text) }
func denied(text string) tools.Result { return statusResult(tools.StatusDenied, text) }
func failed(text string) tools.Result { return statusResult(tools.StatusError, text) }

func statusResult(status tools.Status, text string) tools.Result {
	return tools.Result{Status: status, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}
