// Package hostmod 是 ada:tools 的贡献者:shim 与方法实现随 seam/tools
// 一起维护,bridge 不再认识 tools 命名空间。住 seam 的子包是为了守住
// 「seam 包只放类型/错误/事件名」(AGENTS §5.1)。
//
// 内层调用走同一个 tools.Registry.Invoke:scope、guard、审批、超时与 caps
// 全部照常执行;会话/轮次/步骤归因经 pluginhost.CallInfo 的机制字段
// (SessionID/CallID/CallAttrs)补全,便于审计与审批归因。
// 实例无状态:注册表在调用时经 CallInfo.Services 查。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:tools 的宿主模块贡献。tools 服务缺席时模块
// 不进模块表(静态 import 失败),与迁移前一致。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS: "tools",
		ShimJS: `const host = globalThis.__adaHost;
export function list() { return JSON.parse(host.dispatch("tools", "list", "{}")); }
export function invoke(name, args, options) {
  const payload = args === undefined ? {} : args;
  const timeoutMs = Number(options && options.timeoutMs) || 0;
  return JSON.parse(host.dispatch("tools", "invoke", JSON.stringify({ name: String(name), args: payload, timeoutMs: timeoutMs })));
}
`,
		AvailableWhen: func(lookup pluginhost.ServiceLookup) bool {
			v, ok := lookup("tools")
			if !ok {
				return false
			}
			_, ok = v.(*tools.Registry)
			return ok
		},
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(call), nil
		},
	}
}

// registry 在调用时取 tools 注册表:注册静态、装配动态。
func registry(info pluginhost.CallInfo) *tools.Registry {
	if info.Services != nil {
		if v, ok := info.Services("tools"); ok {
			if reg, ok := v.(*tools.Registry); ok {
				return reg
			}
		}
	}
	return nil
}

// outerCall 从 CallInfo 的机制字段重建外层工具调用坐标;
// CallAttrs 非 nil 表示 dispatch 发生在一次工具调用之内。
func outerCall(info pluginhost.CallInfo) (tools.CallInfo, bool) {
	if info.CallAttrs == nil {
		return tools.CallInfo{}, false
	}
	return tools.CallInfo{
		ID: info.CallID, Name: info.CallAttrs["toolName"], SessionID: info.SessionID,
		TurnID: info.CallAttrs["turnId"], StepID: info.CallAttrs["stepId"],
		Origin: info.CallAttrs["origin"],
	}, true
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	switch method {
	case "list":
		out, err := hostToolsList(registry(info), ctx)
		return []byte(out), err
	case "invoke":
		var req struct {
			Name      string          `json:"name"`
			Args      json.RawMessage `json:"args"`
			TimeoutMs int64           `json:"timeoutMs"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("tools.invoke 的参数不是合法 JSON: %w", err)
		}
		cur, hasCur := outerCall(info)
		out, err := hostToolsInvoke(registry(info), ctx, cur, hasCur, req.Name, string(req.Args), req.TimeoutMs)
		return []byte(out), err
	default:
		return nil, fmt.Errorf("ada:tools 没有方法 %q", method)
	}
}

// maxNestedToolTimeout 是 ada:tools.invoke 的附加超时上限(由脚本传入)。
const maxNestedToolTimeout = 10 * time.Minute

// toolListEntry 是 ada:tools.list() 的返回项;Input 是 JSON Schema。
type toolListEntry struct {
	Name     string          `json:"name"`
	Summary  string          `json:"summary,omitempty"`
	ReadOnly bool            `json:"readOnly,omitempty"`
	Tags     []string        `json:"tags,omitempty"`
	Input    json.RawMessage `json:"input,omitempty"`
}

// hostToolsList 返回当前调用作用域内可见的工具信息(JSON 数组)。
func hostToolsList(reg *tools.Registry, ctx context.Context) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("tools 服务不可用:请挂载 seam-tools")
	}
	list, err := reg.List(ctx)
	if err != nil {
		return "", err
	}
	out := make([]toolListEntry, 0, len(list))
	for _, info := range list {
		entry := toolListEntry{
			Name: info.Name, Summary: info.Summary, ReadOnly: info.ReadOnly, Tags: info.Tags,
		}
		if info.Input != nil {
			if body, merr := json.Marshal(info.Input.Raw()); merr == nil {
				entry.Input = body
			}
		}
		out = append(out, entry)
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("ada:tools.list 编码失败: %w", err)
	}
	return string(body), nil
}

// hostToolsInvoke 调用一个已注册工具,并返回 {status, content, details} JSON。
// cur 是外层工具调用(脚本拿不到):用于把内层调用的会话/轮次/步骤对齐。
func hostToolsInvoke(reg *tools.Registry, ctx context.Context, cur tools.CallInfo, hasCur bool,
	name, argsJSON string, timeoutMs int64) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("tools 服务不可用:请挂载 seam-tools")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("工具名不能为空")
	}
	raw := json.RawMessage(argsJSON)
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage(`{}`)
	}
	call := tools.CallInfo{Name: name, Args: raw, Origin: "tool_exec"}
	if hasCur {
		// 内外层共用外层调用 id:前端只有外层卡片,内层工具上报的运行期进度
		// (例如经 tool_exec 委派的 subagent 快照)必须落回这张卡片才能实时查看。
		// Origin 仍保留 tool_exec,审批与审计据此区分嵌套调用。
		call.ID, call.SessionID, call.TurnID, call.StepID = cur.ID, cur.SessionID, cur.TurnID, cur.StepID
	}
	if call.SessionID == "" {
		if sess, ok := session.FromContext(ctx); ok && sess != nil {
			call.SessionID = sess.ID()
		}
	}
	if timeoutMs > 0 {
		budget := time.Duration(timeoutMs) * time.Millisecond
		if budget > maxNestedToolTimeout {
			budget = maxNestedToolTimeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	res, err := reg.Invoke(ctx, call)
	if err != nil {
		return "", err
	}
	payload := map[string]any{"status": res.Status, "content": stripImages(res.Content)}
	if len(res.Details) > 0 {
		payload["details"] = res.Details
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("ada:tools.invoke 编码失败: %w", err)
	}
	return string(body), nil
}

// stripImages 把 image 块换成文字占位。
//
// ada:tools.invoke 的结果要整份转成 JSON 交给脚本,图片的 base64 有几百 KB 到 1 MB:
// 既触发 AGENTS §5.6 的「大对象不过 JSON 边界」,脚本也拿不到像素(只能看到一个字符串)。
// 模型需要看图时应直接调用 computer_screenshot,那条路径的 image 块留在 Go 侧,
// 由 agent-loop 原样渲染进模型消息。
func stripImages(blocks []llm.Block) []llm.Block {
	out := make([]llm.Block, 0, len(blocks))
	for _, block := range blocks {
		if block.Kind != llm.BlockImage {
			out = append(out, block)
			continue
		}
		kind := block.MimeType
		if kind == "" {
			kind = "图片"
		}
		out = append(out, llm.Block{
			Kind: llm.BlockText,
			Text: "(已省略 " + kind + " 图片:图片不能经 ada:tools 传给脚本,需要看图请直接调用 computer_screenshot。)",
		})
	}
	return out
}
