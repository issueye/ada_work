package bot

// rpc_link_live.go 让聚合网关在读会话/取消会话时优先找到桌面 Supervisor 真正持有该会话的
// 子进程 RPC 连接。网关自己另外拉起的 b.cli 子进程与桌面进程是两个独立的进程：
// 网关子进程的 session 内存事件表只在第一次 resume 时从磁盘读一次，之后桌面进程继续
// 追加的事件它看不到（导致手机端只能看到旧快照 + 刚收到的最新增量）；反过来只有桌面
// Supervisor 的子进程才持有正在运行轮次的 m.sess 与 m.cancel，能给出实时完整事件并支持取消。

import (
	"context"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

type liveSessionOps interface {
	loadSessionWithHistory(ctx context.Context, sessionID, cwd string) (control.LoadReply, error)
	cancelSessionRPC(ctx context.Context, sessionID string) (bool, error)
	injectSessionRPC(ctx context.Context, sessionID, text string) error
	closeSessionRPC(ctx context.Context, sessionID string) error
}

func (e *rpcEngine) loadSessionWithHistory(ctx context.Context, sessionID, cwd string) (control.LoadReply, error) {
	return e.cli.LoadSession(ctx, sessionID, cwd)
}

func (e *rpcEngine) cancelSessionRPC(ctx context.Context, sessionID string) (bool, error) {
	return e.cli.Cancel(ctx, sessionID)
}

func (e *rpcEngine) injectSessionRPC(ctx context.Context, sessionID, text string) error {
	return e.cli.Inject(ctx, sessionID, text)
}

func (e *rpcEngine) closeSessionRPC(ctx context.Context, sessionID string) error {
	return e.cli.CloseSession(ctx, sessionID)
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

// liveInjectSession 把注入送到真正持有进行中轮次的桌面子进程。
func (s *Supervisor) liveInjectSession(ctx context.Context, botID, appID int, rpcID, text string) (bool, error) {
	eng := s.liveSessionEngine(botID, appID, rpcID)
	if eng == nil {
		return false, nil
	}
	ops, ok := eng.(liveSessionOps)
	if !ok {
		return false, nil
	}
	return true, ops.injectSessionRPC(ctx, rpcID, text)
}

// invalidateLiveSession 在移动端经网关子进程续写了会话后,失效桌面
// Supervisor 子进程里的同会话快照:删 rpcSessions 缓存并让子进程关闭
// 控制层会话,桌面下次发送时 rpcSessionFor 会按落盘历史重新恢复,
// 移动端这一轮不会丢,两个进程也不会各写一份 seq。找不到活实例时无事可做。
func (s *Supervisor) invalidateLiveSession(ctx context.Context, botID, appID int, rpcID string) {
	if rpcID == "" {
		return
	}
	s.mu.Lock()
	var eng engine
	for _, r := range s.instances {
		if r == nil || r.rpc == nil {
			continue
		}
		if id, ok := r.rpcSessions[appID]; ok && id == rpcID {
			delete(r.rpcSessions, appID)
			eng = r.rpc
			break
		}
	}
	s.mu.Unlock()
	if eng == nil {
		return
	}
	if ops, ok := eng.(liveSessionOps); ok {
		_ = ops.closeSessionRPC(ctx, rpcID)
	}
}

// ForgetSession 作废某宿主会话的 agent 侧会话（摘要压缩/撤销压缩后，
// 见 app.BotSessionResetEngine）：删 rpcSessions 绑定并异步关闭旧
// agent 会话，下一轮 rpcSessionFor 新建会话、经 HistoryPrompt 喂
// 「摘要+最近消息」。只清落盘 RPC id 不够——进程内绑定还指向带
// 全量旧上下文的会话，压缩就只对界面生效。找不到活实例时无事可做
// （进程重建后落盘 id 已清，同样走新建）。
func (s *Supervisor) ForgetSession(sessionID int) {
	s.mu.Lock()
	var eng engine
	var rpcID string
	for _, r := range s.instances {
		if r == nil || r.rpc == nil {
			continue
		}
		if id, ok := r.rpcSessions[sessionID]; ok && id != "" {
			delete(r.rpcSessions, sessionID)
			eng, rpcID = r.rpc, id
			break
		}
	}
	s.mu.Unlock()
	if eng == nil {
		return
	}
	if ops, ok := eng.(liveSessionOps); ok {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = ops.closeSessionRPC(ctx, rpcID)
		}()
	}
}
