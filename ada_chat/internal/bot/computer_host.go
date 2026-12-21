package bot

import (
	"context"
	"encoding/json"
)

// handleComputer 把独立 computer_use 进程 hello.methods 公布的接口动态注册为
// agent 反向 RPC host.computer.*。和 host.pty.* 同一套模式：方法表只在进程里，
// ada_chat 不写死 screenshot/mouse/... 的逐项 Handler。
func (s *Supervisor) handleComputer(r *instance) {
	h := s.terminal.Load()
	if h == nil {
		return
	}
	for _, method := range h.ComputerMethods() {
		name := method.Name
		r.rpc.Handle("host."+name, func(_ context.Context, params json.RawMessage) (any, error) {
			if _, err := s.terminalCallSession(r, params); err != nil {
				return nil, err
			}
			return h.ComputerInvoke(name, params)
		})
	}
}
