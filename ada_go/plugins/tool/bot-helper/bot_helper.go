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
	listTool = "bot_list"
	sendTool = "bot_send"
)

// extension 是桌面宿主声明的扩展命名空间。
const extension = "bot"

type helper struct {
	reg *acpseam.Registry
}

// Plugin 返回 bot-helper:inject tools + acp,注册两个工具。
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
		defs := []tools.ToolDef{listDef(h), sendDef(h)}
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
		Name: sendTool, Summary: "以当前机器人的身份给另一个机器人发一条消息(不等待回复)",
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
			},
		}),
		Handler: h.send,
	}
}

// botInfo 是宿主 bot/list 返回的单条机器人信息。
type botInfo struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
	State     string `json:"state"`
	Self      bool   `json:"self"`
}

type listResult struct {
	Bots []botInfo `json:"bots"`
}

type sendResult struct {
	To        botInfo `json:"to"`
	SessionID int     `json:"sessionId"`
	Queued    bool    `json:"queued"`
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
		b.WriteString(" — 状态: " + bot.State)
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
		To   string `json:"to"`
		Text string `json:"text"`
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
		"to": args.To, "text": args.Text,
	}, &out)
	if err != nil {
		return invokeError("发送失败", err), nil
	}
	if out.Queued {
		return ok(fmt.Sprintf("已排入 %s 的会话队列(会话 #%d),等它当前这一轮结束后发送。", out.To.Name, out.SessionID)), nil
	}
	return ok(fmt.Sprintf("已发送给 %s(会话 #%d)。", out.To.Name, out.SessionID)), nil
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
