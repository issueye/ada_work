// Package hostmod 是 ada:session 的贡献者:shim 与方法实现随
// seam/session 一起维护,bridge 不再认识 session 命名空间。住 seam
// 的子包是为了守住「seam 包只放类型/错误/事件名」(AGENTS §5.1)。
// 提供会话身份与「插件自有事件」追加:写事件时由宿主加
// plugin:<id>/ 前缀并强制 Ignorable,脚本不能伪造模型可见事件。
// ctx.store / ada:store 的私有 KV 是插件机制,不在本模块内。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:session 的宿主模块贡献。模块始终可导入,
// 没有会话上下文时 current 返回 null、其余调用报错,与迁移前一致。
func HostModule() pluginhost.HostModule {
	return hostmod.Stateless("session", `const host = globalThis.__adaHost;
export function current() { return JSON.parse(host.dispatch("session", "current", "{}")); }
export function append(kind, data) { return JSON.parse(host.dispatch("session", "append", JSON.stringify({ kind: String(kind), data: data === undefined ? null : data }))).seq; }
export function history(from, limit) { return JSON.parse(host.dispatch("session", "history", JSON.stringify({ from: Number(from) || 0, limit: Number(limit) || 0 }))); }
export function recent(limit) { return JSON.parse(host.dispatch("session", "recent", JSON.stringify({ limit: Number(limit) || 0 }))); }
`, call)
}

// 会话追加与事件读取的边界。超出时明确报错,不静默截断。
const (
	maxKindBytes    = 64
	maxDataBytes    = 64 << 10
	defaultHistory  = 50
	maxHistoryLimit = 200
	defaultRecent   = 20
	maxHistoryBytes = 256 << 10
)

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	switch method {
	case "current":
		sess, ok := session.FromContext(ctx)
		if !ok || sess == nil {
			return []byte("null"), nil
		}
		meta := sess.Meta()
		// 模式感知只读投影(批 1):宿主声明过才带键,未声明/无契约
		// 缺省不伪造,插件据此按机器人/AGENT、主/旁聊分流。透出
		// 前枚举净化+限长:Meta 可能由旧数据/其它路径写入,非法
		// ExecMode/Kind 丢弃不透出,brief 走 Clipped 收口。
		out := map[string]any{
			"id": sess.ID(), "title": meta.Title, "workspace": meta.Workspace,
		}
		if mode := control.NormalizeExecMode(meta.ExecMode); mode != "" {
			out["execMode"] = mode
		}
		if kind := control.NormalizeKind(meta.Kind); kind != "" {
			out["kind"] = kind
		}
		if meta.Brief != nil {
			out["brief"] = meta.Brief.Clipped()
		}
		b, err := json.Marshal(out)
		if err != nil {
			return nil, fmt.Errorf("ada:session.current 编码失败: %w", err)
		}
		return b, nil
	case "append":
		var req struct {
			Kind string          `json:"kind"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("ada:session.append 参数非法: %w", err)
		}
		seq, err := appendEvent(info.PluginID, ctx, req.Kind, string(req.Data))
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Seq uint64 `json:"seq"`
		}{Seq: seq})
	case "history":
		var req struct {
			From  uint64 `json:"from"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("ada:session.history 参数非法: %w", err)
		}
		sess, err := historySession(ctx)
		if err != nil {
			return nil, err
		}
		limit := req.Limit
		if limit <= 0 {
			limit = defaultHistory
		}
		if limit > maxHistoryLimit {
			return nil, fmt.Errorf("ada:session.history 的 limit 不能超过 %d", maxHistoryLimit)
		}
		events, err := sess.Events(req.From, limit)
		if err != nil {
			return nil, fmt.Errorf("ada:session.history 读取失败: %w", err)
		}
		return encodeEvents(events)
	case "recent":
		var req struct {
			Limit int `json:"limit"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("ada:session.recent 参数非法: %w", err)
		}
		sess, err := historySession(ctx)
		if err != nil {
			return nil, err
		}
		limit := req.Limit
		if limit <= 0 {
			limit = defaultRecent
		}
		if limit > maxHistoryLimit {
			return nil, fmt.Errorf("ada:session.recent 的 limit 不能超过 %d", maxHistoryLimit)
		}
		events, err := sess.Events(0, 0)
		if err != nil {
			return nil, fmt.Errorf("ada:session.recent 读取失败: %w", err)
		}
		if len(events) > limit {
			events = events[len(events)-limit:]
		}
		return encodeEvents(events)
	default:
		return nil, fmt.Errorf("ada:session 没有方法 %q", method)
	}
}

// appendEvent 只允许写插件自有事件:事件类型固定为
// plugin:<插件 id>/<kind>,并强制 Ignorable=true,TS 插件不能伪造
// user/assistant/tool 这些模型可见事件。
func appendEvent(plugin string, ctx context.Context, kind, dataJSON string) (uint64, error) {
	sess, ok := session.FromContext(ctx)
	if !ok || sess == nil {
		return 0, fmt.Errorf("ada:session.append 只能在有会话上下文的工具调用里使用")
	}
	if kind == "" || len(kind) > maxKindBytes {
		return 0, fmt.Errorf("ada:session.append 的 kind 必须非空且不超过 %d 字节", maxKindBytes)
	}
	for _, r := range kind {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == '/' {
			continue
		}
		return 0, fmt.Errorf("ada:session.append 的 kind 含非法字符: %q", kind)
	}
	if len(dataJSON) == 0 {
		dataJSON = "null"
	}
	if len(dataJSON) > maxDataBytes {
		return 0, fmt.Errorf("ada:session.append 的 data 超过 %d 字节", maxDataBytes)
	}
	if !json.Valid([]byte(dataJSON)) {
		return 0, fmt.Errorf("ada:session.append 的 data 不是合法 JSON")
	}
	seqs, err := sess.Append(session.Event{
		Type: session.PluginEvent(plugin, kind), Data: json.RawMessage(dataJSON),
		Source: plugin, Ignorable: true,
	})
	if err != nil {
		return 0, fmt.Errorf("ada:session.append 写入失败: %w", err)
	}
	if len(seqs) == 0 {
		return 0, fmt.Errorf("ada:session.append 没有分配到 seq")
	}
	return seqs[0], nil
}

func historySession(ctx context.Context) (session.Session, error) {
	sess, ok := session.FromContext(ctx)
	if !ok || sess == nil {
		return nil, fmt.Errorf("ada:session 的事件读取只能在有会话上下文的工具调用里使用")
	}
	return sess, nil
}

// eventDTO 是暴露给脚本的事件形状;Data 保持原始 JSON。
type eventDTO struct {
	Seq       uint64          `json:"seq"`
	Type      string          `json:"type"`
	TS        time.Time       `json:"ts"`
	TurnID    string          `json:"turnId,omitempty"`
	StepID    string          `json:"stepId,omitempty"`
	Source    string          `json:"source"`
	Ignorable bool            `json:"ignorable,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
}

func encodeEvents(events []session.Event) ([]byte, error) {
	out := make([]eventDTO, 0, len(events))
	for _, ev := range events {
		out = append(out, eventDTO{
			Seq: ev.Seq, Type: ev.Type, TS: ev.TS,
			TurnID: ev.TurnID, StepID: ev.StepID, Source: ev.Source,
			Ignorable: ev.Ignorable, Data: ev.Data,
		})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("ada:session 事件编码失败: %w", err)
	}
	if len(b) > maxHistoryBytes {
		return nil, fmt.Errorf("ada:session 事件结果超过 %d 字节,请减小 limit 或使用 from 分页", maxHistoryBytes)
	}
	return b, nil
}
