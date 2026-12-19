package bridge

// ada:tools 的宿主实现:枚举可见工具与按名调用。
//
// 内层调用走同一个 tools.Registry.Invoke:scope、guard、审批、超时与 caps
// 全部照常执行;宿主只补全会话/轮次/步骤与 Origin,便于审计与审批归因。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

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
