package plugins

// terminal.go 是 ada_chat 对独立插件 ada_kako 引擎的宿主适配层（公共部分）：
// 状态/输入类型别名来自 modules；Host 方法只做 UI/agent 到 engine.Backend 的
// 参数解析、cwd/会话身份校验与事件转发。

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ada_chat/ada_kako/engine"
)

type TerminalState = engine.TerminalState
type TerminalEvent = engine.TerminalEvent
type SftpListResult = engine.SftpListResult
type SftpEntry = engine.SftpEntry
type MethodInfo = engine.MethodInfo

type terminalBackend = engine.Backend

const (
	terminalPluginID = "pty-console"
	terminalEvent    = "terminal"
)

type terminalOpenInput = engine.OpenInput
type terminalIDInput = engine.IDInput
type terminalWriteInput = engine.WriteInput
type terminalReadInput = engine.ReadInput
type terminalResizeInput = engine.ResizeInput
type terminalSSHInput = engine.SSHOpenInput
type sftpPathInput = engine.PathInput
type sftpWriteInput = engine.WriteInputSftp

func (h *Host) terminalWorkspace() string {
	s := h.snapshot()
	for _, se := range s.Sessions {
		if se.ID != s.ActiveID {
			continue
		}
		for _, b := range s.Bots {
			if b.ID == se.BotID {
				if b.Resolved != "" {
					return b.Resolved
				}
				return b.Workspace
			}
		}
	}
	return ""
}

// withTerminalDefaultCwd 给 host.pty.open 的透传参数补默认 cwd：UI 留空目录
// 新建会话（以及首次开窗自动建首会话）时回落到当前活动会话绑定的工作区。
// 独立 ada_kako 引擎只接受显式 cwd，因此补默认值必须留在宿主适配层。
func (h *Host) withTerminalDefaultCwd(args json.RawMessage) (json.RawMessage, error) {
	var in terminalOpenInput
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, fmt.Errorf("pty.open 参数非法: %w", err)
		}
	}
	cwd := strings.TrimSpace(in.Cwd)
	if cwd == "" {
		cwd = strings.TrimSpace(h.terminalWorkspace())
	}
	if cwd == "" {
		return nil, errors.New("当前活动会话没有绑定工作区，请在「本地目录」填写绝对路径后新建")
	}
	in.Cwd = cwd
	return json.Marshal(in)
}

func (h *Host) terminalList() []TerminalState {
	if h == nil || h.term == nil {
		return []TerminalState{}
	}
	return h.term.List()
}

func (h *Host) terminalSnapshot(in terminalIDInput) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Snapshot(in.ID)
}

func (h *Host) terminalRead(in terminalReadInput) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Read(in.ID, time.Duration(in.WaitMs)*time.Millisecond)
}

func (h *Host) terminalWrite(in terminalWriteInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Write(in.ID, in.Text)
}

func (h *Host) terminalResize(in terminalResizeInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Resize(in.ID, in.Cols, in.Rows)
}

func (h *Host) terminalClose(in terminalIDInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Close(in.ID)
}

func (h *Host) terminalClear(in terminalIDInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.ClearTranscript(in.ID)
}

func (h *Host) terminalSSHOpen(in terminalSSHInput) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.OpenSSH(in)
}

func (h *Host) terminalSFTPList(in sftpPathInput) (SftpListResult, error) {
	if h == nil || h.term == nil {
		return SftpListResult{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.SftpList(in.ID, in.Path)
}

func (h *Host) terminalSFTPRead(in sftpPathInput) (string, error) {
	if h == nil || h.term == nil {
		return "", errors.New("PTY 宿主服务未就绪")
	}
	return h.term.SftpRead(in.ID, in.Path)
}

func (h *Host) terminalSFTPWrite(in sftpWriteInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.SftpWrite(in.ID, in.Path, in.Text)
}

// TerminalOpenAt 按指定工作区新建 PTY，供 supervisor 的 terminal 扩展调用；
// cwd 来自 RPC 会话绑定的机器人，不允许模型伪造。
func (h *Host) TerminalOpenAt(cwd string) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Open(cwd)
}

// TerminalSessions 返回所有 PTY 会话摘要（含自然退出但尚未关闭的）。
func (h *Host) TerminalSessions() []TerminalState {
	if h == nil || h.term == nil {
		return []TerminalState{}
	}
	return h.term.List()
}

// TerminalRead 读取指定会话尚未交给工具的输出（最多等待 waitMs 毫秒）。
func (h *Host) TerminalRead(id, waitMs int) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Read(id, time.Duration(waitMs)*time.Millisecond)
}

// TerminalWrite 写入指定会话；TerminalResize/TerminalClose 同样按 ID 作用。
func (h *Host) TerminalWrite(id int, text string) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Write(id, text)
}

func (h *Host) TerminalResize(id, cols, rows int) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Resize(id, cols, rows)
}

func (h *Host) TerminalClose(id int) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.Close(id)
}

func newTerminalManager(notify func(TerminalEvent)) *engine.Manager { return engine.NewManager(notify) }

// TerminalMethods 返回 ada_kako 进程通过 hello 公布的接口清单；UI/agent
// 桥都据此动态注册 host.pty.*，不在 ada_chat 里硬编码方法表。
func (h *Host) TerminalMethods() []MethodInfo {
	if h == nil || h.term == nil {
		return nil
	}
	return h.term.Methods()
}

// terminalInvoke 用接口清单里的方法名透传原始 JSON 参数/结果。fqn 是
// 独立进程 wire 的方法名（如 pty.open），所有业务参数校验仍在 engine 里。
func (h *Host) terminalInvoke(method string, args json.RawMessage) (json.RawMessage, error) {
	if h == nil || h.term == nil {
		return nil, errors.New("PTY 宿主服务未就绪")
	}
	if method == "pty.open" {
		var err error
		args, err = h.withTerminalDefaultCwd(args)
		if err != nil {
			return nil, err
		}
	}
	return h.term.Invoke(method, args)
}

// TerminalInvoke 是 agent 反向 RPC 使用的通用调用入口：方法名由
// TerminalMethods() 的接口清单得到，参数与结果保持原始 JSON 形状。
func (h *Host) TerminalInvoke(method string, args json.RawMessage) (json.RawMessage, error) {
	return h.terminalInvoke(method, args)
}
