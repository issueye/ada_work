package bridge

// TS 插件使用 ada:approval.ask(req, backend) 询问审批人(seam/approval)。
//
// 审批服务是否可用、有没有审批人、审批结果都放在结果 JSON 里返回:
//   - available=false:没有 approval 服务(没装 seam-approval/provider);
//   - error 非空:审批调用本身失败(没有审批人、超时、审批人报错);
//   - allow 为最终决定。
// 调用方(policy/approval-gate)在任何非 allow 的情况下都必须拒绝(fail-closed)。

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/approval"
)

// approvalAskRequest 是 TS 侧传给 ada:approval.ask 的请求形状。
type approvalAskRequest struct {
	ID        string         `json:"id"`
	Source    string         `json:"source"`
	Op        string         `json:"op"`
	Target    string         `json:"target"`
	Reason    string         `json:"reason"`
	Details   map[string]any `json:"details,omitempty"`
	TimeoutMs int            `json:"timeoutMs,omitempty"`
}

// approvalAskOutcome 是回给 TS 的结果;available/error 让脚本区分「没有服务」与「被拒绝」。
type approvalAskOutcome struct {
	Available bool   `json:"available"`
	Allow     bool   `json:"allow"`
	Reason    string `json:"reason,omitempty"`
	Approver  string `json:"approver,omitempty"`
	Error     string `json:"error,omitempty"`
}

// bridgeApprovalAsk 实现 ada:approval.ask:按 backend 选审批人并等待决定。
func bridgeApprovalAsk(ctx context.Context, reg *approval.Registry, backend, reqJSON string) (string, error) {
	var wire approvalAskRequest
	if err := json.Unmarshal([]byte(reqJSON), &wire); err != nil {
		return "", fmt.Errorf("approval.ask 的请求不是合法 JSON: %w", err)
	}
	if reg == nil {
		b, _ := json.Marshal(approvalAskOutcome{
			Available: false, Allow: false, Reason: "没有 approval 服务", Error: "没有 approval 服务",
		})
		return string(b), nil
	}
	req := approval.Request{
		ID: wire.ID, Source: wire.Source, Op: wire.Op, Target: wire.Target,
		Reason: wire.Reason, Details: wire.Details,
	}
	if wire.TimeoutMs > 0 {
		req.Timeout = time.Duration(wire.TimeoutMs) * time.Millisecond
	}
	dec, err := approval.Ask(ctx, reg, backend, req)
	out := approvalAskOutcome{
		Available: true, Allow: dec.Allow, Reason: dec.Reason, Approver: dec.Approver,
	}
	if err != nil {
		out.Allow = false
		out.Reason = err.Error()
		out.Error = err.Error()
	}
	body, merr := json.Marshal(out)
	if merr != nil {
		return "", fmt.Errorf("approval.ask 的结果编码失败: %w", merr)
	}
	return string(body), nil
}
