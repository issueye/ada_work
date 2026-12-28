// Package hostmod 是 ada:plan 的贡献者:shim 与方法实现随 seam/plan
// 一起维护,bridge 不再认识 plan 命名空间。住 seam 的子包是为了守住
// 「seam 包只放类型/错误/事件名」(AGENTS §5.1)。计划属于会话:
// 实现从调用 ctx 取会话(seam/session 的上下文约定),没有会话时
// 返回明确错误,而不是写到某个猜出来的会话;变更写成 session 事件,
// fork/resume/replay 都能恢复。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:plan 的宿主模块贡献。模块始终可导入,
// 没有会话上下文时调用报错,与迁移前一致。
func HostModule() pluginhost.HostModule {
	return hostmod.Stateless("plan", `const host = globalThis.__adaHost;
export function get() { return JSON.parse(host.dispatch("plan", "get", "{}")); }
export function set(plan) { return JSON.parse(host.dispatch("plan", "set", JSON.stringify(plan))); }
export function update(index, status, evidence, id) { return JSON.parse(host.dispatch("plan", "update", JSON.stringify({ index: Number(index) || 0, status: String(status), evidence: evidence == null ? "" : String(evidence), id: id == null ? "" : String(id) }))); }
`, call)
}

func call(ctx context.Context, _ pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	switch method {
	case "get":
		sess, err := planSession(ctx)
		if err != nil {
			return nil, err
		}
		p, ok := latest(sess)
		if !ok {
			return []byte("null"), nil
		}
		b, err := json.Marshal(p)
		if err != nil {
			return nil, fmt.Errorf("ada:plan.get 编码失败: %w", err)
		}
		return b, nil
	case "set":
		sess, err := planSession(ctx)
		if err != nil {
			return nil, err
		}
		var p plan.Plan
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil, fmt.Errorf("ada:plan.set 参数非法: %w", err)
		}
		// 缺 id 的步先按内容继承上一版同一步的 id(重排不丢身份),
		// 新步发新号不复用已删步 id;旧事件无 id 按位置隐含继承。
		if prev, ok := latest(sess); ok {
			p = plan.AssignStepIDs(p, prev)
		}
		normalized, err := plan.Normalize(p)
		if err != nil {
			return nil, err
		}
		if err := appendPlan(sess, normalized); err != nil {
			return nil, fmt.Errorf("ada:plan.set 写入失败: %w", err)
		}
		b, _ := json.Marshal(normalized)
		return b, nil
	case "update":
		var req struct {
			Index int `json:"index"`
			// ID 是步的稳定 id:给了就按 id 定位(重排后仍准),与
			// index 二选一,id 优先;旧调用只带 index 照常。
			ID       string `json:"id,omitempty"`
			Status   string `json:"status"`
			Evidence string `json:"evidence,omitempty"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("ada:plan.update 参数非法: %w", err)
		}
		sess, err := planSession(ctx)
		if err != nil {
			return nil, err
		}
		st := plan.Status(req.Status)
		if !st.Valid() {
			return nil, fmt.Errorf("ada:plan.update 的 status 非法: %s", req.Status)
		}
		p, ok := latest(sess)
		if !ok {
			return nil, fmt.Errorf("还没有计划,先调用 ada:plan.set")
		}
		if req.ID != "" {
			req.Index = 0
			for i := range p.Steps {
				if p.Steps[i].ID == req.ID {
					req.Index = i + 1
					break
				}
			}
			if req.Index == 0 {
				return nil, fmt.Errorf("ada:plan.update 的 id %q 不在当前计划里(旧计划可能还没 id,先 plan_set 一次或改用 index)", req.ID)
			}
		}
		if req.Index < 1 || req.Index > len(p.Steps) {
			return nil, fmt.Errorf("ada:plan.update 的 index 超出范围: %d(共 %d 步)", req.Index, len(p.Steps))
		}
		p.Steps[req.Index-1].Status = st
		if req.Evidence != "" {
			p.Steps[req.Index-1].Evidence = req.Evidence
		}
		normalized, err := plan.Normalize(p)
		if err != nil {
			return nil, err
		}
		p = normalized
		if err := appendPlan(sess, p); err != nil {
			return nil, fmt.Errorf("ada:plan.update 写入失败: %w", err)
		}
		b, _ := json.Marshal(p)
		return b, nil
	default:
		return nil, fmt.Errorf("ada:plan 没有方法 %q", method)
	}
}

// planSession 取调用作用域的会话;计划只能写在会话里。
func planSession(ctx context.Context) (session.Session, error) {
	sess, ok := session.FromContext(ctx)
	if !ok || sess == nil {
		return nil, fmt.Errorf("ada:plan 只能在有会话上下文的工具调用里使用")
	}
	return sess, nil
}

// latest 从会话历史倒序取最后一条计划事件。
func latest(sess session.Session) (plan.Plan, bool) {
	events, err := sess.Events(0, 0)
	if err != nil {
		return plan.Plan{}, false
	}
	for i := len(events) - 1; i >= 0; i-- {
		// 只认宿主实现写的计划事件:同名伪造(Source 不是
		// bridge/plan)不进计划真相。
		if events[i].Type != plan.EventUpdated || events[i].Source != plan.EventSource {
			continue
		}
		if p, derr := plan.Decode(events[i].Data); derr == nil {
			return p, true
		}
	}
	return plan.Plan{}, false
}

func appendPlan(sess session.Session, p plan.Plan) error {
	_, err := sess.Append(session.Event{
		Type: plan.EventUpdated, Data: plan.Encode(p),
		Source: plan.EventSource, Ignorable: true,
	})
	return err
}
