package plugins

// terminal.go 是 ada_chat 对独立插件 ada_kako 引擎的宿主适配层（公共部分）：
// 状态/输入类型别名来自 modules；Host 方法只做 UI/agent 到 engine.Backend 的
// 参数解析、cwd/会话身份校验与事件转发。

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"ada_chat/ada_kako/engine"
)

type TerminalState = engine.TerminalState
type TerminalEvent = engine.TerminalEvent
type MethodInfo = engine.MethodInfo

type terminalBackend = engine.Backend

const (
	terminalPluginID = "pty-console"
	terminalEvent    = "terminal"
)

type terminalOpenInput = engine.OpenInput
type terminalIDInput = engine.IDInput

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

// TerminalSessions 返回所有 PTY 会话摘要（含自然退出但尚未关闭的）。
// 经通用 Invoke 通道取,不再保留类型化包装层。
func (h *Host) TerminalSessions() []TerminalState {
	raw, err := h.terminalInvoke("pty.list", nil)
	if err != nil {
		return []TerminalState{}
	}
	var out []TerminalState
	if err := json.Unmarshal(raw, &out); err != nil {
		return []TerminalState{}
	}
	return out
}

// TerminalClose 关闭指定 PTY 会话,同样经通用 Invoke 通道。
func (h *Host) TerminalClose(id int) error {
	params, _ := json.Marshal(terminalIDInput{ID: id})
	_, err := h.terminalInvoke("pty.close", params)
	return err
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

// ptyClipboardWrite 是 host.pty.copy 写系统剪贴板的落点，包级变量供
// 测试注入替身（口径同 index_panel 的 indexPanelWriteClipboard）。
var ptyClipboardWrite = func(text string) error {
	return mygo.Clipboard.Write(transfer.TextData(text))
}

type ptyCopyInput struct {
	Text string `json:"text"`
}

// ptyCopy 把 PTY 控制台的输出纯文本写进系统剪贴板。插件 UI 没有剪贴板
// 通道，选中复制走这条宿主服务；空文本明确拒绝，不清空用户剪贴板。
func (h *Host) ptyCopy(in ptyCopyInput) (bool, error) {
	if strings.TrimSpace(in.Text) == "" {
		return false, errors.New("没有可复制的终端输出")
	}
	if err := ptyClipboardWrite(in.Text); err != nil {
		return false, fmt.Errorf("写入剪贴板失败: %w", err)
	}
	return true, nil
}
