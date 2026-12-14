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

// Apply 把一事件折叠进状态:调用 TS apply(state, ev),按 {state, changed} 解析。
// 失败时保持原状态(投影是派生数据,不应让宿主会话操作失败)。
func (p *tsProjection) Apply(state any, ev session.Event) (any, bool) {
	out, err := p.svc.Call(context.Background(), "apply", state, ev)
	if err != nil {
		return state, false
	}
	body, err := json.Marshal(out)
	if err != nil {
		return state, false
	}
	var res struct {
		State   any  `json:"state"`
		Changed bool `json:"changed"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return state, false
	}
	if !res.Changed {
		return state, false
	}
	return res.State, true
}

// View 返回包装后的视图,暴露 TokenCount/CompactedToSeq 可选接口。
func (p *tsProjection) View(state any) any {
	return &tsProjectionView{proj: p, state: state}
}

// tsProjectionView 是投影视图的 Go 包装:订阅方按可选接口取字段。
type tsProjectionView struct {
	proj  *tsProjection
	state any
}

// State 返回原始 JSON 状态(测试/调试用)。
func (v *tsProjectionView) State() any { return v.state }

// TokenCount 对应 agent-loop 的上下文预算接口;TS 没提供 tokenCount 时返回 0。
func (v *tsProjectionView) TokenCount() int {
	if v.proj == nil || !v.proj.hasTokenCount {
		return 0
	}
	out, err := v.proj.svc.Call(context.Background(), "tokenCount", v.state)
	if err != nil {
		return 0
	}
	f, ok := jsrtNumber(out)
	if !ok || f < 0 {
		return 0
	}
	return int(f)
}

// CompactedToSeq 对应 agent-loop 的压缩边界接口;TS 没提供时返回 0。
func (v *tsProjectionView) CompactedToSeq() uint64 {
	if v.proj == nil || !v.proj.hasCompactedTo {
		return 0
	}
	out, err := v.proj.svc.Call(context.Background(), "compactedToSeq", v.state)
	if err != nil {
		return 0
	}
	f, ok := jsrtNumber(out)
	if !ok || f < 0 {
		return 0
	}
	return uint64(f)
}
