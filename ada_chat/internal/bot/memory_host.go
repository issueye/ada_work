package bot

// agent 侧 host.memory.* 的实现:统一记忆的宿主入口。
//
// 身份只认会话绑定(agent sessionId → 机器人),解析不到就拒绝;可见范围由宿主
// 按机器人算好,agent 不能自己声明作用域。写入仅允许自己的 bot 作用域——global
// 与 team 由宿主/用户维护。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"ada_chat/internal/memory"
)

// memSearchParams 是 memory.search 的参数。
type memSearchParams struct {
	SessionID string `json:"sessionId"`
	Query     string `json:"query"`
	Limit     int    `json:"limit,omitempty"`
}

// memWriteParams 是 memory.write 的参数。
type memWriteParams struct {
	SessionID  string   `json:"sessionId"`
	Text       string   `json:"text"`
	Tags       []string `json:"tags,omitempty"`
	Importance int      `json:"importance,omitempty"`
	Scope      string   `json:"scope,omitempty"`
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

// memoryIdentity 解析调用方并返回可见作用域。
func (s *Supervisor) memoryIdentity(sessionID string) (int, []string, error) {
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
func (s *Supervisor) rpcMemorySearch(_ *instance, params json.RawMessage) (any, error) {
	in, err := decodeMemoryParams[memSearchParams](params)
	if err != nil {
		return nil, err
	}
	_, scopes, err := s.memoryIdentity(in.SessionID)
	if err != nil {
		return nil, err
	}
	return s.app.Memory().Search(in.Query, scopes, in.Limit)
}

// rpcMemoryWrite 处理 memory.write:只能写自己的 bot 作用域。
func (s *Supervisor) rpcMemoryWrite(_ *instance, params json.RawMessage) (any, error) {
	in, err := decodeMemoryParams[memWriteParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID)
	if err != nil {
		return nil, err
	}
	scope := strings.TrimSpace(in.Scope)
	switch {
	case scope == "" || scope == "bot":
		scope = string(memory.BotScope(botID))
	case scope == "global" || scope == "team" || strings.HasPrefix(scope, "team:"):
		return nil, fmt.Errorf("作用域 %s 只能由宿主写入", scope)
	case !memory.ValidScope(scope):
		return nil, fmt.Errorf("记忆作用域非法: %s", scope)
	}
	if scope != string(memory.BotScope(botID)) {
		return nil, fmt.Errorf("只能写入自己的记忆作用域")
	}
	rec, deduped, err := s.app.Memory().Write(memory.Scope(scope), in.Text, in.Tags, in.Importance, "agent")
	if err != nil {
		return nil, err
	}
	return map[string]any{"record": rec, "deduped": deduped}, nil
}

// rpcMemoryRead 处理 memory.read。
func (s *Supervisor) rpcMemoryRead(_ *instance, params json.RawMessage) (any, error) {
	in, err := decodeMemoryParams[memIDParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID)
	if err != nil {
		return nil, err
	}
	return s.ownedMemoryRecord(botID, in.ID, false)
}

// rpcMemoryUpdate 处理 memory.update:只能改自己的 bot 记忆。
func (s *Supervisor) rpcMemoryUpdate(_ *instance, params json.RawMessage) (any, error) {
	in, err := decodeMemoryParams[memUpdateParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID)
	if err != nil {
		return nil, err
	}
	if _, err := s.ownedMemoryRecord(botID, in.ID, true); err != nil {
		return nil, err
	}
	return s.app.Memory().Update(in.ID, in.Text, in.Tags, in.Importance)
}

// rpcMemoryForget 处理 memory.forget:只能删自己的 bot 记忆。
func (s *Supervisor) rpcMemoryForget(_ *instance, params json.RawMessage) (any, error) {
	in, err := decodeMemoryParams[memIDParams](params)
	if err != nil {
		return nil, err
	}
	botID, _, err := s.memoryIdentity(in.SessionID)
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
func (s *Supervisor) rpcMemoryList(_ *instance, params json.RawMessage) (any, error) {
	in, err := decodeMemoryParams[memListParams](params)
	if err != nil {
		return nil, err
	}
	_, scopes, err := s.memoryIdentity(in.SessionID)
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
func (s *Supervisor) rpcMemoryStats(_ *instance, params json.RawMessage) (any, error) {
	in, err := decodeMemoryParams[struct {
		SessionID string `json:"sessionId"`
	}](params)
	if err != nil {
		return nil, err
	}
	_, scopes, err := s.memoryIdentity(in.SessionID)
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
		return memory.Record{}, fmt.Errorf("只能修改或删除自己的记忆")
	}
	if !memory.Visible(rec.Scope, s.app.ScopesForBot(botID)) {
		return memory.Record{}, fmt.Errorf("记忆不可见: %s", id)
	}
	return rec, nil
}

// handleMemory 把 host.memory.* 注册到这条连接上。
func (s *Supervisor) handleMemory(r *instance) {
	r.rpc.Handle("memory.search", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcMemorySearch(r, params)
	})
	r.rpc.Handle("memory.write", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcMemoryWrite(r, params)
	})
	r.rpc.Handle("memory.read", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcMemoryRead(r, params)
	})
	r.rpc.Handle("memory.update", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcMemoryUpdate(r, params)
	})
	r.rpc.Handle("memory.forget", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcMemoryForget(r, params)
	})
	r.rpc.Handle("memory.list", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcMemoryList(r, params)
	})
	r.rpc.Handle("memory.stats", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcMemoryStats(r, params)
	})
}
