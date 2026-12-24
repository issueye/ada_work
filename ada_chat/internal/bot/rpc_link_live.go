package bot

// rpc_link_live.go 让聚合网关在读会话/取消会话时优先找到桌面 Supervisor 真正持有该会话的
// 子进程 RPC 连接。网关自己另外拉起的 b.cli 子进程与桌面进程是两个独立的进程：
// 网关子进程的 session 内存事件表只在第一次 resume 时从磁盘读一次，之后桌面进程继续
// 追加的事件它看不到（导致手机端只能看到旧快照 + 刚收到的最新增量）；反过来只有桌面
// Supervisor 的子进程才持有正在运行轮次的 m.sess 与 m.cancel，能给出实时完整事件并支持取消。

import (
	"context"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

type liveSessionOps interface {
	loadSessionWithHistory(ctx context.Context, sessionID, cwd string) (control.LoadReply, error)
	cancelSessionRPC(ctx context.Context, sessionID string) (bool, error)
}

func (e *rpcEngine) loadSessionWithHistory(ctx context.Context, sessionID, cwd string) (control.LoadReply, error) {
	return e.cli.LoadSession(ctx, sessionID, cwd)
}

func (e *rpcEngine) cancelSessionRPC(ctx context.Context, sessionID string) (bool, error) {
	return e.cli.Cancel(ctx, sessionID)
}

// liveSessionEngine 在 Supervisor 的实例表里定位拥有该会话的子进程引擎。
// 优先匹配正在进行的绑定或 rpcSessions 缓存，其次匹配已结束的绑定（仍能读同一份内存历史）。
func (s *Supervisor) liveSessionEngine(botID, appID int, rpcID string) engine {
	if rpcID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var fallback engine
	for _, r := range s.instances {
		if r == nil || r.rpc == nil {
			continue
		}
		if id, ok := r.rpcSessions[appID]; ok && id == rpcID {
			return r.rpc
		}
		if bind, ok := r.rpcBindings[rpcID]; ok && bind.BotID == botID {
			if !bind.Ended {
				return r.rpc
			}
			if fallback == nil {
				fallback = r.rpc
			}
		}
	}
	return fallback
}

func (s *Supervisor) liveLoadSession(ctx context.Context, botID, appID int, rpcID string) (control.LoadReply, bool, error) {
	eng := s.liveSessionEngine(botID, appID, rpcID)
	if eng == nil {
		return control.LoadReply{}, false, nil
	}
	ops, ok := eng.(liveSessionOps)
	if !ok {
		return control.LoadReply{}, false, nil
	}
	rep, err := ops.loadSessionWithHistory(ctx, rpcID, "")
	return rep, true, err
}

func (s *Supervisor) liveCancelSession(ctx context.Context, botID, appID int, rpcID string) (bool, bool, error) {
	eng := s.liveSessionEngine(botID, appID, rpcID)
	if eng == nil {
		return false, false, nil
	}
	ops, ok := eng.(liveSessionOps)
	if !ok {
		return false, false, nil
	}
	okCancel, err := ops.cancelSessionRPC(ctx, rpcID)
	return okCancel, true, err
}
