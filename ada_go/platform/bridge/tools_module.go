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
		call.SessionID, call.TurnID, call.StepID = cur.SessionID, cur.TurnID, cur.StepID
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
	payload := map[string]any{"status": res.Status, "content": res.Content}
	if len(res.Details) > 0 {
		payload["details"] = res.Details
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("ada:tools.invoke 编码失败: %w", err)
	}
	return string(body), nil
}
