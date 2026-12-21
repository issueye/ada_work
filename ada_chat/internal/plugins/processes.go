package plugins

import (
	"errors"
	"strings"
)

// ProcessInfo 是进程管理页的一行：由 ada_chat 实际管理的进程汇总通过
// host.processes.list 暴露。ID 是后续 stop 的稳定定位串，不直接当 PID 用。
type ProcessInfo struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // self / agent / pty-worker / pty-shell
	Name      string `json:"name"`
	PID       int    `json:"pid"`
	State     string `json:"state"`
	Workspace string `json:"workspace,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Stoppable bool   `json:"stoppable"`
}

// ProcessStopInput 是 host.processes.stop 的参数。
type ProcessStopInput struct {
	ID string `json:"id"`
}

// SetProcessHooks 注入桌面入口的进程枚举与停止操作；进程管理插件只经
// host.processes.* 读/操作，不自己扫系统进程或猜测 PID。
func (h *Host) SetProcessHooks(list func() []ProcessInfo, stop func(id string) error) {
	if h == nil {
		return
	}
	h.procList, h.procStop = list, stop
}

func (h *Host) processesList() ([]ProcessInfo, error) {
	if h == nil || h.procList == nil {
		return []ProcessInfo{}, nil
	}
	out := h.procList()
	if out == nil {
		return []ProcessInfo{}, nil
	}
	return out, nil
}

func (h *Host) processesStop(in ProcessStopInput) (map[string]any, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return nil, errors.New("缺少进程 id")
	}
	if h == nil || h.procStop == nil {
		return nil, errors.New("进程管理未就绪")
	}
	if err := h.procStop(id); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id}, nil
}
