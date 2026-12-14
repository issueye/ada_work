package bridge

// TS 插件实现压缩服务:`ctx.provide("compaction", { compact(req) })`。
//
// TS 约定只暴露一个 compact(req) 方法;bridge 负责把 session 侧的读写留在 Go:
//   - 调用前从 session 读事件(JSON 化后传入);
//   - 调用后按结果调用 session.Compact 追加 compact/summary。
//
// session.Session 是 Go 接口,不能进 JSON 边界,所以这里像 control_ts 一样做适配。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_jsrt/jsrt"
)

// compactionServiceName 是 agent-loop 查找压缩器的服务名。
const compactionServiceName = "compaction"

// tsCompaction 把 TS 插件提供的压缩能力包装成 agent-loop 认识的形状:
//
//	interface{ Compact(context.Context, session.Session, any) error }
type tsCompaction struct {
	svc    *jsrt.Service
	plugin string
}

// wrapCompactionService 校验 TS 服务形状并包装成 tsCompaction。
func wrapCompactionService(svc *jsrt.Service, plugin string) (*tsCompaction, error) {
	if svc == nil {
		return nil, fmt.Errorf("compaction 服务不能为 nil")
	}
	found := false
	for _, name := range svc.Methods() {
		if name == "compact" {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("TS compaction 服务必须暴露 compact(req) 方法")
	}
	return &tsCompaction{svc: svc, plugin: plugin}, nil
}

// compactRequest 是传给 TS compact(req) 的入参。
type compactRequest struct {
	SessionID string          `json:"sessionId"`
	Events    []session.Event `json:"events"`
}

// compactReply 是 TS compact(req) 的返回;upTo 为 0 或 skip=true 表示不压缩。
type compactReply struct {
	UpTo   uint64          `json:"upTo"`
	Source string          `json:"source,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	Skip   bool            `json:"skip,omitempty"`
}

// Compact 实现压缩服务:读事件 → 调 TS → 追加 compact/summary 事件。
func (t *tsCompaction) Compact(ctx context.Context, sess session.Session, _ any) error {
	if sess == nil {
		return fmt.Errorf("compaction: session 不能为 nil")
	}
	events, err := sess.Events(0, 0)
	if err != nil {
		return err
	}
	out, err := t.svc.Call(ctx, "compact", compactRequest{SessionID: sess.ID(), Events: events})
	if err != nil {
		return fmt.Errorf("TS compaction 调用失败: %w", err)
	}
	if out == nil {
		return nil
	}
	body, err := json.Marshal(out)
	if err != nil {
		return fmt.Errorf("TS compaction 结果无法序列化: %w", err)
	}
	var reply compactReply
	if err := json.Unmarshal(body, &reply); err != nil {
		return fmt.Errorf("TS compaction 结果无法解析: %w", err)
	}
	if reply.Skip || reply.UpTo == 0 {
		return nil
	}
	source := strings.TrimSpace(reply.Source)
	if source == "" {
		source = t.plugin
	}
	data := reply.Data
	if len(data) == 0 {
		data = json.RawMessage("{}")
	}
	return sess.Compact(ctx, reply.UpTo, session.Event{
		Type:   session.TypeCompactSummary,
		Data:   data,
		Source: source,
	})
}
