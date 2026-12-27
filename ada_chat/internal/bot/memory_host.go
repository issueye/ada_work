package bot

// agent 侧 host.memory.* 的实现:统一记忆的宿主入口。
//
// 身份只认会话绑定(agent sessionId → 机器人),解析不到就拒绝;可见范围由宿主
// 按机器人算好。写入允许自己的 bot 作用域与它所在名单的 leader 作用域
// (scope="leader" 或 "leader:<leaderId>");global 由宿主/用户维护。

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
	"ada_chat/internal/memory"
)

// memSearchParams 是 memory.search 的参数。
type memSearchParams struct {
	SessionID string `json:"sessionId"`
	Query     string `json:"query"`
	Limit     int    `json:"limit,omitempty"`
}

// memWriteParams 是 memory.write 的参数。Block 非空时写记忆块（批 D，
// user/project/task）而不是统一记忆 Store；Origin=retrospect 时来源
// 记「回顾」，其余记「机器人」。persona 块宿主拒绝（只许用户写）。
type memWriteParams struct {
	SessionID  string   `json:"sessionId"`
	Text       string   `json:"text"`
	Tags       []string `json:"tags,omitempty"`
	Importance int      `json:"importance,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	Block      string   `json:"block,omitempty"`
	Origin     string   `json:"origin,omitempty"`
}

// memIDParams 是按 id 操作的参数。
type memIDParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
}

// memUpdateParams 是 memory.update 的参数。
type memUpdateParams struct {
	SessionID  string   `json:"sessionId"`
	ID         string   `json:"id"`
	Text       string   `json:"text,omitempty"`
	Tags       []string `json:"tags"`
	Importance int      `json:"importance,omitempty"`
}

// memListParams 是 memory.list 的参数。
type memListParams struct {
	SessionID string `json:"sessionId"`
	Scope     string `json:"scope,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
}

// memoryIdentity 解析调用方并返回可见作用域。botOverride>0 时身份已由
// 连接绑定确定(网关子 agent 一条连接只服务一个机器人),不再按 sessionId
// 查桌面实例绑定——网关会话不在桌面绑定表里,查了只会误报未知会话;
// sessionId 仍须非空,证明调用确实发生在会话内。
func (s *Supervisor) memoryIdentity(sessionID string, botOverride int) (int, []string, error) {
	if botOverride > 0 {
		if strings.TrimSpace(sessionID) == "" {
			return 0, nil, fmt.Errorf("无法识别调用方会话: %s", sessionID)
		}
		return botOverride, s.app.ScopesForBot(botOverride), nil
	}
	botID, ok := s.BotForAgentSession(sessionID)
	if !ok || botID <= 0 {
		return 0, nil, fmt.Errorf("无法识别调用方会话: %s", sessionID)
	}
	return botID, s.app.ScopesForBot(botID), nil
}

func decodeMemoryParams[T any](params json.RawMessage) (T, error) {
	var v T
	if err := json.Unmarshal(params, &v); err != nil {
		return v, fmt.Errorf("参数非法: %w", err)
	}
	return v, nil
}

// rpcMemorySearch 处理 memory.search。
func (s *Supervisor) rpcMemorySearch(params json.RawMessage, botOverride int) (any, error) {
	in, err := decodeMemoryParams[memSearchParams](params)
	if err != nil {
		return nil, err
	}
	_, scopes, err := s.memoryIdentity(in.SessionID, botOverride)
	if err != nil {
		return nil, err
	}
	return s.app.Memory().Search(in.Query, scopes, in.Limit)
}

// rpcMemoryWrite 处理 memory.write:写自己的 bot 作用域,或所在名单的
// leader 共享作用域。scope="leader" 时:自己有编排就写自己的;只在一个
// 名单里就写那个 leader 的;多个名单必须写明 leader:<leaderId>。
func (s *Supervisor) rpcMemoryWrite(params json.RawMessage, botOverride int) (any, error) {
	in, err := decodeMemoryParams[memWriteParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID, botOverride)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Block) != "" {
		kind, ok := app.ValidBlockKind(in.Block)
		if !ok {
			return nil, fmt.Errorf("记忆块非法: %s（只能是 user/project/task，persona 只许用户写）", in.Block)
		}
		source := "机器人"
		if strings.TrimSpace(in.Origin) == "retrospect" {
			source = "回顾"
		}
		res, err := s.app.AppendMemoryBlock(botID, kind, in.Text, source, in.Importance, "")
		if err != nil {
			return nil, err
		}
		return map[string]any{"block": string(kind), "deduped": res.Deduped,
			"evicted": res.Evicted, "used": res.Used, "cap": res.Cap,
			"importanceDowngraded": res.ImportanceDowngraded}, nil
	}
	// 生成侧门禁（批 C）：Store 写入同样过密钥/PII 与块↔Store
	// 近重复校验，同一事实不落两处。
	if err := s.app.CheckGeneratedMemory(botID, in.Text, ""); err != nil {
		return nil, err
	}
	scope, err := s.resolveWriteScope(botID, strings.TrimSpace(in.Scope))
	if err != nil {
		return nil, err
	}
	var meta map[string]string
	if strings.HasPrefix(scope, "leader:") {
		// 记作者:改/删时只有作者或该 leader 本人可以动。
		meta = map[string]string{"botId": strconv.Itoa(botID)}
	}
	rec, deduped, err := s.app.Memory().Write(memory.Scope(scope), in.Text, in.Tags, in.Importance, "agent", meta)
	if err != nil {
		return nil, err
	}
	return map[string]any{"record": rec, "deduped": deduped}, nil
}

// resolveWriteScope 把 memory.write 的 scope 解析成可写作用域并校验权限。
func (s *Supervisor) resolveWriteScope(botID int, scope string) (string, error) {
	switch {
	case scope == "" || scope == "bot":
		return string(memory.BotScope(botID)), nil
	case scope == "global":
		return "", fmt.Errorf("作用域 global 只能由宿主写入")
	case scope == "leader":
		leaders := s.app.LeadersOf(botID)
		for _, id := range leaders {
			if id == botID {
				return string(memory.LeaderScope(botID)), nil
			}
		}
		switch len(leaders) {
		case 0:
			return "", fmt.Errorf("当前机器人不在任何编排名单里,没有 leader 共享作用域可写")
		case 1:
			return string(memory.LeaderScope(leaders[0])), nil
		default:
			return "", fmt.Errorf("当前机器人在 %d 个名单里,请写明 scope=leader:<leaderId>", len(leaders))
		}
	case strings.HasPrefix(scope, "leader:"):
		kind, leaderID, ok := memory.ParseScope(scope)
		if !ok || kind != "leader" {
			return "", fmt.Errorf("记忆作用域非法: %s", scope)
		}
		for _, id := range s.app.LeadersOf(botID) {
			if id == leaderID {
				return string(memory.LeaderScope(leaderID)), nil
			}
		}
		return "", fmt.Errorf("只能写入自己所在名单的 leader 作用域")
	case !memory.ValidScope(scope):
		return "", fmt.Errorf("记忆作用域非法: %s", scope)
	default:
		return "", fmt.Errorf("只能写入自己的记忆作用域或所在名单的 leader 作用域")
	}
}

// rpcMemoryRead 处理 memory.read。
func (s *Supervisor) rpcMemoryRead(params json.RawMessage, botOverride int) (any, error) {
	in, err := decodeMemoryParams[memIDParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID, botOverride)
	if err != nil {
		return nil, err
	}
	return s.ownedMemoryRecord(botID, in.ID, false)
}

// rpcMemoryUpdate 处理 memory.update:改自己的 bot 记忆,或自己写的/自己编排的 leader 共享记忆。
func (s *Supervisor) rpcMemoryUpdate(params json.RawMessage, botOverride int) (any, error) {
	in, err := decodeMemoryParams[memUpdateParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID, botOverride)
	if err != nil {
		return nil, err
	}
	if _, err := s.ownedMemoryRecord(botID, in.ID, true); err != nil {
		return nil, err
	}
	return s.app.Memory().Update(in.ID, in.Text, in.Tags, in.Importance)
}

// rpcMemoryForget 处理 memory.forget:删自己的 bot 记忆,或自己写的/自己编排的 leader 共享记忆。
func (s *Supervisor) rpcMemoryForget(params json.RawMessage, botOverride int) (any, error) {
	in, err := decodeMemoryParams[memIDParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID, botOverride)
	if err != nil {
		return nil, err
	}
	if _, err := s.ownedMemoryRecord(botID, in.ID, true); err != nil {
		return nil, err
	}
	ok, err := s.app.Memory().Forget(in.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": ok}, nil
}

// rpcMemoryList 处理 memory.list:只列可见作用域。
func (s *Supervisor) rpcMemoryList(params json.RawMessage, botOverride int) (any, error) {
	in, err := decodeMemoryParams[memListParams](params)
	if err != nil {
		return nil, err
	}
	_, scopes, err := s.memoryIdentity(in.SessionID, botOverride)
	if err != nil {
		return nil, err
	}
	all, _, err := s.app.Memory().List(in.Scope, 0, 0)
	if err != nil {
		return nil, err
	}
	visible := make([]memory.Record, 0, len(all))
	for _, r := range all {
		if memory.Visible(r.Scope, scopes) {
			visible = append(visible, r)
		}
	}
	total := len(visible)
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= len(visible) {
		return map[string]any{"records": []memory.Record{}, "total": total}, nil
	}
	visible = visible[offset:]
	if in.Limit > 0 && len(visible) > in.Limit {
		visible = visible[:in.Limit]
	}
	return map[string]any{"records": visible, "total": total}, nil
}

// rpcMemoryStats 处理 memory.stats:返回可见范围内的统计。
func (s *Supervisor) rpcMemoryStats(params json.RawMessage, botOverride int) (any, error) {
	in, err := decodeMemoryParams[struct {
		SessionID string `json:"sessionId"`
	}](params)
	if err != nil {
		return nil, err
	}
	_, scopes, err := s.memoryIdentity(in.SessionID, botOverride)
	if err != nil {
		return nil, err
	}
	st, err := s.app.Memory().Stats()
	if err != nil {
		return nil, err
	}
	out := memory.Stats{ByScope: map[string]int{}, Bytes: st.Bytes, LastWriteAt: st.LastWriteAt}
	for _, s := range scopes {
		out.ByScope[s] = st.ByScope[s]
		out.Total += st.ByScope[s]
	}
	return out, nil
}

// ownedMemoryRecord 读取并按可见性/所有权校验。
func (s *Supervisor) ownedMemoryRecord(botID int, id string, ownOnly bool) (memory.Record, error) {
	rec, ok, err := s.app.Memory().Read(id)
	if err != nil {
		return memory.Record{}, err
	}
	if !ok {
		return memory.Record{}, fmt.Errorf("记忆不存在: %s", id)
	}
	if ownOnly && rec.Scope != memory.BotScope(botID) {
		// leader 共享记忆:作者本人或该 leader 本人可改/删。
		kind, leaderID, ok := memory.ParseScope(string(rec.Scope))
		author, _ := strconv.Atoi(rec.Meta["botId"])
		if !ok || kind != "leader" || (author != botID && leaderID != botID) {
			return memory.Record{}, fmt.Errorf("只能修改或删除自己的记忆(共享记忆仅作者或 leader 可动)")
		}
	}
	if !memory.Visible(rec.Scope, s.app.ScopesForBot(botID)) {
		return memory.Record{}, fmt.Errorf("记忆不可见: %s", id)
	}
	return rec, nil
}

// handleMemory 把 memory.* 注册到桌面连接上:身份按会话绑定解析。
func (s *Supervisor) handleMemory(reg helloRegistrar) {
	s.registerMemoryHandlers(func(method string, h func(json.RawMessage) (any, error)) {
		reg.Handle(method, func(_ context.Context, params json.RawMessage) (any, error) { return h(params) })
	}, 0)
}

// registerMemoryHandlers 注册全部 memory.* 方法。botOverride>0 表示连接已
// 绑定机器人(网关),身份不再查桌面绑定表。
func (s *Supervisor) registerMemoryHandlers(handle func(string, func(json.RawMessage) (any, error)), botOverride int) {
	handle(control.MethodMemorySearch, func(params json.RawMessage) (any, error) { return s.rpcMemorySearch(params, botOverride) })
	handle(control.MethodMemoryWrite, func(params json.RawMessage) (any, error) { return s.rpcMemoryWrite(params, botOverride) })
	handle(control.MethodMemoryRead, func(params json.RawMessage) (any, error) { return s.rpcMemoryRead(params, botOverride) })
	handle(control.MethodMemoryUpdate, func(params json.RawMessage) (any, error) { return s.rpcMemoryUpdate(params, botOverride) })
	handle(control.MethodMemoryForget, func(params json.RawMessage) (any, error) { return s.rpcMemoryForget(params, botOverride) })
	handle(control.MethodMemoryList, func(params json.RawMessage) (any, error) { return s.rpcMemoryList(params, botOverride) })
	handle(control.MethodMemoryStats, func(params json.RawMessage) (any, error) { return s.rpcMemoryStats(params, botOverride) })
}
