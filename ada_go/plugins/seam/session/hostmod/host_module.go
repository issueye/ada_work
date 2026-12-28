// Package hostmod 是 ada:session 的贡献者:shim 与方法实现随
// seam/session 一起维护,bridge 不再认识 session 命名空间。住 seam
// 的子包是为了守住「seam 包只放类型/错误/事件名」(AGENTS §5.1)。
// 提供会话身份与「插件自有事件」追加:写事件时由宿主加
// plugin:<id>/ 前缀并强制 Ignorable,脚本不能伪造模型可见事件。
// 契约修订不在 ada:session 内（评审中 8）：它单独占 ada:brief
// 命名空间，插件须在清单 host 声明 "brief" 才拿得到，权限面
// 扩大走 consent——只声明 session 的插件不再静默获得契约写能力。
// ctx.store / ada:store 的私有 KV 是插件机制,不在本模块内。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() {
	hostmod.MustRegister(HostModule())
	hostmod.MustRegister(BriefHostModule())
}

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

// BriefHostModule 返回 ada:brief 的宿主模块贡献（评审中 8）：
// 契约修订是写能力，单独命名空间使它进插件权限面——清单
// host 未声明 "brief" 的插件拿不到模块，声明扩大走 consent
// 同意面，不再随 ada:session 静默开放给所有 session 声明者。
func BriefHostModule() pluginhost.HostModule {
	return hostmod.Stateless("brief", `const host = globalThis.__adaHost;
export function amendBrief(spec) { return JSON.parse(host.dispatch("brief", "amendBrief", JSON.stringify(spec || {}))); }
`, briefCall)
}

// briefCall 只分发 ada:brief 的方法。
func briefCall(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	if method != "amendBrief" {
		return nil, fmt.Errorf("ada:brief 没有方法 %q", method)
	}
	return amendBrief(ctx, payload)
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
	case "amendBrief":
		// 已移至 ada:brief 独立命名空间（权限面/consent），
		// ada:session 不再提供契约写能力。
		return nil, fmt.Errorf("ada:session.amendBrief 已移至 ada:brief.amendBrief：请在清单 host 声明 \"brief\" 并经同意面批准后使用")
	default:
		return nil, fmt.Errorf("ada:session 没有方法 %q", method)
	}
}

// amendBriefMu 串行化契约修订的「折事件→校验→分配 id→写事件」
// 全过程（评审中 8）：同轮并行工具调用若各折同一份事件快照，
// 会分配同一新 id 报成功，宿主复核时只能改号，模型拿到的 id
// 与契约真相不一致（假 id）。修订是低频短操作，全局串行可接受。
var amendBriefMu sync.Mutex

// amendBrief 是契约修订的 agent 侧入口（批 G，append-only，
// ada:brief 命名空间）：按本轮契约投影（Meta.Brief）+ 本轮已写
// 修订事件折算现行条目，校验只能新增或 supersede 同段现行
// 条目，分配新条目 id 后写 plugin:brief/amended 会话事件，
// 宿主据此修订契约真相并在汇报明示。校验口径与宿主
// applyBriefAmendment 等价（投影限长已与修订上限对齐、
// SupersededBy 不再被投影丢弃），分配的 id 即宿主落契约的 id。
// 删改类尝试在此报错且写被拒留痕事件（Rejected 非空，宿主
// 落汇报风险，兑现文档「被拒留痕」承诺，评审中 8）；事件
// 读取失败明示报错不静默忽略——折算不全时分配的 id 不可信。
// 不拒绝其它工具、不停轮。
func amendBrief(ctx context.Context, payload []byte) ([]byte, error) {
	amendBriefMu.Lock()
	defer amendBriefMu.Unlock()
	var req session.BriefAmendment
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("ada:brief.amendBrief 参数非法: %w", err)
	}
	sess, ok := session.FromContext(ctx)
	if !ok || sess == nil {
		return nil, fmt.Errorf("ada:brief.amendBrief 只能在有会话上下文的工具调用里使用")
	}
	brief := sess.Meta().Brief
	if brief == nil {
		return nil, fmt.Errorf("本轮没有任务契约，不能修订（AGENT 模式不强制契约）")
	}
	req.Section = strings.ToLower(strings.TrimSpace(req.Section))
	req.Text = strings.TrimSpace(req.Text)
	req.Reason = strings.TrimSpace(req.Reason)
	req.Supersedes = strings.ToUpper(strings.TrimSpace(req.Supersedes))
	req.ID, req.RunID, req.Rejected = "", 0, ""
	turnID := sess.Turn().ID
	// reject 写被拒留痕事件后返回原校验错误：模型当场知道口径
	// 没变，宿主据事件把被拒尝试落进汇报风险。留痕写失败时
	// 两个错误一并明示，不静默吞。
	reject := func(err error) ([]byte, error) {
		rec := req
		rec.ID = ""
		rec.Rejected = err.Error()
		data, merr := json.Marshal(rec)
		if merr == nil {
			_, merr = sess.Append(session.Event{
				Type: session.EventBriefAmended, TurnID: turnID, Data: data,
				Source: session.BriefAmendSource, Ignorable: true,
			})
		}
		if merr != nil {
			return nil, fmt.Errorf("%w（被拒留痕写入失败: %v）", err, merr)
		}
		return nil, err
	}
	var items []session.BriefItem
	switch req.Section {
	case "deliverable":
		items = append(items, brief.Deliverables...)
	case "acceptance":
		items = append(items, brief.Acceptance...)
	default:
		return reject(fmt.Errorf("brief_amend 的 section 必须是 deliverable 或 acceptance，收到 %q", req.Section))
	}
	// 折入本轮已写修订：投影是轮次开始时的快照，同轮多次修订
	// 靠事件折算现行条目；上一轮修订已在投影里，不重复折。
	// 被拒留痕事件（ID 为空）不折。读取失败明示报错：折算
	// 不全时校验与 id 分配都不可信，不能静默按投影硬算。
	events, err := sess.Events(0, 0)
	if err != nil {
		return nil, fmt.Errorf("ada:brief.amendBrief 读取本轮修订事件失败，不能可靠校验与分配条目 id: %w", err)
	}
	for _, ev := range events {
		// 只折宿主实现写的修订事件:同名伪造事件(Source 不是
		// bridge/brief,如 id=brief 的插件 append 伪造)不进
		// 折算,否则能污染条目 id 分配与 supersede 判定。
		if ev.Type != session.EventBriefAmended || ev.Source != session.BriefAmendSource || ev.TurnID != turnID {
			continue
		}
		var prev session.BriefAmendment
		if json.Unmarshal(ev.Data, &prev) != nil || prev.Section != req.Section || prev.ID == "" {
			continue
		}
		items = append(items, session.BriefItem{ID: prev.ID, Text: prev.Text})
		if prev.Supersedes != "" {
			for i := range items {
				if strings.EqualFold(items[i].ID, prev.Supersedes) {
					items[i].SupersededBy = prev.ID
				}
			}
		}
	}
	if req.Text == "" {
		return reject(fmt.Errorf("brief_amend 的 text 不能为空：修订只能新增条目，不能删改已有验收"))
	}
	if len([]rune(req.Text)) > 200 {
		return reject(fmt.Errorf("brief_amend 的 text 不能超过 200 字（不静默截断验收口径）"))
	}
	if req.Reason == "" {
		return reject(fmt.Errorf("brief_amend 必须带 reason 说明为什么修订，汇报要明示"))
	}
	if len([]rune(req.Reason)) > 200 {
		return reject(fmt.Errorf("brief_amend 的 reason 不能超过 200 字"))
	}
	if len(items) >= 16 {
		return reject(fmt.Errorf("契约%s条目已达上限 16 条，不能再修订新增；先按现行契约汇报，未完成明示", req.Section))
	}
	if req.Supersedes != "" {
		found := false
		for _, it := range items {
			if !strings.EqualFold(it.ID, req.Supersedes) {
				continue
			}
			found = true
			if it.SupersededBy != "" {
				return reject(fmt.Errorf("契约条目 %s 已被 %s 取代，不能重复取代；要改口径请 supersede 现行条目 %s", it.ID, it.SupersededBy, it.SupersededBy))
			}
			if it.Text == req.Text {
				return reject(fmt.Errorf("brief_amend 的新条目与 %s 原文相同，无需修订", it.ID))
			}
		}
		if !found {
			return reject(fmt.Errorf("brief_amend 的 supersedes %q 不在契约 %s 段，不能取代不存在或跨段的条目", req.Supersedes, req.Section))
		}
	}
	for _, it := range items {
		if it.SupersededBy == "" && it.Text == req.Text {
			return reject(fmt.Errorf("契约现行条目 %s 已是同一文案，不能重复新增", it.ID))
		}
	}
	prefix, maxN := "D", 0
	if req.Section == "acceptance" {
		prefix = "A"
	}
	for _, it := range items {
		if n, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(it.ID), prefix)); err == nil && n > maxN {
			maxN = n
		}
	}
	req.ID = prefix + strconv.Itoa(maxN+1)
	data, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("ada:brief.amendBrief 编码失败: %w", err)
	}
	if _, err := sess.Append(session.Event{
		Type: session.EventBriefAmended, TurnID: turnID, Data: data,
		Source: session.BriefAmendSource, Ignorable: true,
	}); err != nil {
		return nil, fmt.Errorf("ada:brief.amendBrief 写入失败: %w", err)
	}
	return data, nil
}

// appendEvent 只允许写插件自有事件:事件类型固定为
// plugin:<插件 id>/<kind>,并强制 Ignorable=true,TS 插件不能伪造
// user/assistant/tool 这些模型可见事件。
func appendEvent(plugin string, ctx context.Context, kind, dataJSON string) (uint64, error) {
	// 保留命名空间(brief/plan/subagent-local)的事件由宿主
	// 实现写入并被宿主消费,append 不许用这些 id 写事件:
	// id=brief 的外部插件只声明 session 时 append("amended")
	// 曾能拼出 plugin:brief/amended 伪造契约修订,绕过
	// ada:brief 的 consent(赵云复核残余批 1)。
	if session.ReservedPluginEventNamespace(plugin) {
		return 0, fmt.Errorf("ada:session.append 的插件 id %q 落在宿主保留事件命名空间(brief/plan/subagent-local),不能写插件事件;请换插件 id", plugin)
	}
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
