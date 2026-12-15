package bridge

// TS 插件实现会话投影:ctx.provide("session.projection", { name, version, apply, tokenCount?, compactedToSeq? })。
//
// 投影缓存与重放属于 seam/session 的 ProjectionRegistry;这里把它要的
// session.Projection 接口适配到 JS 服务:
//   - apply(state, ev) 返回 {state, changed};state 是经 JSON 边界传递的派生状态;
//   - tokenCount(state) / compactedToSeq(state) 是可选方法,让 Go 侧消费者能用
//     `interface{ TokenCount() int }` / `interface{ CompactedToSeq() uint64 }`
//     读视图,而不用在 bridge 里硬编码统计字段名。

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_jsrt/jsrt"
)

// projectionServiceName 是 TS 插件注册会话投影时的服务名(不进入 kernel 服务表)。
const projectionServiceName = "session.projection"

// tsProjection 把 JS 服务包装成 seam/session 的 Projection。
type tsProjection struct {
	svc            *jsrt.Service
	name           string
	version        int
	hasTokenCount  bool
	hasCompactedTo bool
	hasApplyMany   bool
	// applyErr 由 ProjectionRegistry 在持有其互斥锁时读取(Apply 也只在锁内调用)。
	// 跨 JSON 边界的失败不能吞成 changed=false,否则 registry 会推进游标、永久漏掉事件。
	applyErr error
}

// wrapProjectionService 校验 TS 投影服务的形状。
func wrapProjectionService(svc *jsrt.Service) (*tsProjection, error) {
	if svc == nil {
		return nil, fmt.Errorf("session.projection 服务不能为 nil")
	}
	data := svc.Data()
	name, _ := data["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("TS projection 服务必须暴露非空的 name 字段")
	}
	version := 0
	if raw, ok := data["version"]; ok && raw != nil {
		f, ok := jsrtNumber(raw)
		if !ok || f != math.Trunc(f) {
			return nil, fmt.Errorf("TS projection 的 version 必须是整数")
		}
		version = int(f)
	}
	p := &tsProjection{svc: svc, name: name, version: version}
	hasApply := false
	for _, m := range svc.Methods() {
		switch m {
		case "apply":
			hasApply = true
		case "applyMany":
			p.hasApplyMany = true
		case "tokenCount":
			p.hasTokenCount = true
		case "compactedToSeq":
			p.hasCompactedTo = true
		}
	}
	if !hasApply {
		return nil, fmt.Errorf("TS projection 服务必须暴露 apply(state, ev) 方法")
	}
	return p, nil
}

// jsrtNumber 把 JSON 解码来的数字转成 float64。
func jsrtNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// Name 返回投影的稳定名字。
func (p *tsProjection) Name() string { return p.name }

// Version 返回投影版本。
func (p *tsProjection) Version() int { return p.version }

// Checkpointable 声明 TS 投影的状态是 JSON 值(可经 JSON 往返保型),可以持久化检查点。
func (p *tsProjection) Checkpointable() bool { return true }

// ProjectionError 实现 seam/session 的可选错误上报接口:返回最近一次 Apply 的失败。
func (p *tsProjection) ProjectionError() error { return p.applyErr }

// Apply 把一事件折叠进状态:调用 TS apply(state, ev),按 {state, changed} 解析。
// 失败时保持原状态并记录错误,由 ProjectionRegistry 阻止游标前进(下次重试)。
func (p *tsProjection) Apply(state any, ev session.Event) (any, bool) {
	p.applyErr = nil
	out, err := p.svc.Call(context.Background(), "apply", state, ev)
	if err != nil {
		p.applyErr = fmt.Errorf("TS projection %q 的 apply 调用失败: %w", p.name, err)
		return state, false
	}
	body, err := json.Marshal(out)
	if err != nil {
		p.applyErr = fmt.Errorf("TS projection %q 的 apply 结果无法序列化: %w", p.name, err)
		return state, false
	}
	var res struct {
		State   any  `json:"state"`
		Changed bool `json:"changed"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		p.applyErr = fmt.Errorf("TS projection %q 的 apply 结果无法解析: %w", p.name, err)
		return state, false
	}
	if !res.Changed {
		return state, false
	}
	return res.State, true
}

// ApplyBatch 折叠一批事件:TS 提供 applyMany 时一次跨边界,否则退回逐条 Apply。
//
// 两条路径必须等价(batchApplier 的契约):逐条路径直接复用 Apply,
// 所以「有没有 applyMany」只改变往返次数,不改变状态语义。
func (p *tsProjection) ApplyBatch(state any, events []session.Event) (any, bool) {
	if len(events) == 0 {
		p.applyErr = nil
		return state, false
	}
	if !p.hasApplyMany {
		cur, changedAny := state, false
		for _, ev := range events {
			next, changed := p.Apply(cur, ev)
			if p.applyErr != nil {
				// 失败时不提交半截状态:registry 会以原状态重试整批。
				return state, false
			}
			if changed {
				cur = next
				changedAny = true
			}
		}
		return cur, changedAny
	}
	p.applyErr = nil
	out, err := p.svc.Call(context.Background(), "applyMany", state, events)
	if err != nil {
		p.applyErr = fmt.Errorf("TS projection %q 的 applyMany 调用失败: %w", p.name, err)
		return state, false
	}
	body, err := json.Marshal(out)
	if err != nil {
		p.applyErr = fmt.Errorf("TS projection %q 的 applyMany 结果无法序列化: %w", p.name, err)
		return state, false
	}
	var res struct {
		State   any  `json:"state"`
		Changed bool `json:"changed"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		p.applyErr = fmt.Errorf("TS projection %q 的 applyMany 结果无法解析: %w", p.name, err)
		return state, false
	}
	if !res.Changed {
		return state, false
	}
	return res.State, true
}

// View 返回包装后的视图,暴露 TokenCount/CompactedToSeq 可选接口。
//
// tokenCount/compactedToSeq 的结果在这里一次取回并缓存:Go 侧消费者会反复
// 读 TokenCount(),不能每次再进一次 JS;失败也必须在 View 阶段上报,不能
// 静默变成 0(0 会让上下文预算检查直接通过)。
func (p *tsProjection) View(state any) any {
	v := &tsProjectionView{proj: p, state: state}
	if p.hasTokenCount {
		f, err := p.callCount("tokenCount", state)
		if err != nil {
			v.err = err
		} else {
			v.tokenCount = int(f)
		}
	}
	if v.err == nil && p.hasCompactedTo {
		f, err := p.callCount("compactedToSeq", state)
		if err != nil {
			v.err = err
		} else {
			v.compactedTo = uint64(f)
		}
	}
	return v
}

// tsProjectionView 是投影视图的 Go 包装:订阅方按可选接口取字段。
type tsProjectionView struct {
	proj        *tsProjection
	state       any
	tokenCount  int
	compactedTo uint64
	err         error
}

// State 返回原始 JSON 状态(测试/调试用)。
func (v *tsProjectionView) State() any { return v.state }

// ProjectionError 实现 seam/session 的可选错误上报接口:View 构造阶段的失败。
func (v *tsProjectionView) ProjectionError() error { return v.err }

// TokenCount 对应 agent-loop 的上下文预算接口;TS 没提供 tokenCount 时是 0。
func (v *tsProjectionView) TokenCount() int { return v.tokenCount }

// CompactedToSeq 对应 agent-loop 的压缩边界接口;TS 没提供时是 0。
func (v *tsProjectionView) CompactedToSeq() uint64 { return v.compactedTo }

// callCount 调用 tokenCount/compactedToSeq 并要求非负数字结果。
func (p *tsProjection) callCount(method string, state any) (float64, error) {
	out, err := p.svc.Call(context.Background(), method, state)
	if err != nil {
		return 0, fmt.Errorf("TS projection %q 的 %s 调用失败: %w", p.name, method, err)
	}
	f, ok := jsrtNumber(out)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, fmt.Errorf("TS projection %q 的 %s 必须返回非负数字", p.name, method)
	}
	return f, nil
}
