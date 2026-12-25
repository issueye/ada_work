package plugins

// terminal_client.go 是 ada_kako 的 terminalBackend 适配器：进程启动、wire
// 连接、hello 接口清单与方法调用全部委托给通用 procplugin.Process，不再
// 在插件里手写一套 stdio/RPC 生命周期。

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"ada_chat/procplugin"
)

const terminalRequestTimeout = 30 * time.Second

// terminalMinVersion 是宿主接受的 ada_kako 最低版本，与
// plugins/ada_kako/engine/worker.go 的 hello version 同步；更旧的
// sidecar 在 hello 阶段明确报错要求重新构建，不静默跑旧协议。
const terminalMinVersion = "0.1.0"

type terminalClient struct {
	process *procplugin.Process
}

func newTerminalClient(exe string, notify func(TerminalEvent)) *terminalClient {
	var onEvent func(string, json.RawMessage)
	if notify != nil {
		onEvent = func(event string, payload json.RawMessage) {
			if event != terminalEvent {
				return
			}
			var ev TerminalEvent
			if err := json.Unmarshal(payload, &ev); err == nil && ev.Kind != "" {
				notify(ev)
			}
		}
	}
	return &terminalClient{process: procplugin.NewProcess(procplugin.ProcessOptions{
		Executable:     exe,
		ExpectProtocol: procplugin.Protocol,
		MinVersion:     terminalMinVersion,
		OnEvent:        onEvent,
	})}
}

// Methods 触发按需启动并返回子进程 hello.methods 公布的接口清单。
func (c *terminalClient) Methods() []MethodInfo {
	ctx, cancel := context.WithTimeout(context.Background(), terminalRequestTimeout)
	defer cancel()
	if err := c.process.Ensure(ctx); err != nil {
		log.Printf("[pty] 读取 ada_kako 接口清单失败: %v", err)
		return nil
	}
	return c.process.Methods()
}

// Invoke 按接口清单里的方法名透传原始 JSON 入参/结果。
func (c *terminalClient) Invoke(method string, params json.RawMessage) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), terminalRequestTimeout)
	defer cancel()
	return c.process.Invoke(ctx, method, params)
}

func (c *terminalClient) CloseAll() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _ = c.process.Invoke(ctx, "pty.closeAll", nil)
	cancel()
	c.process.Close()
}

// status 返回独立 ada_kako 进程 PID 与是否在运行（不触发启动）。
func (c *terminalClient) status() (int, bool) { return c.process.PID() }

// UseTerminalProcess 将桌面宿主的 PTY 后端切换到独立 ada_kako 进程。
func (h *Host) UseTerminalProcess(exe string) {
	if h == nil {
		return
	}
	var notify func(TerminalEvent)
	if h.adat != nil {
		notify = func(ev TerminalEvent) {
			_ = h.adat.EmitTo(terminalPluginID, terminalEvent, ev)
		}
	}
	h.term = newTerminalClient(exe, notify)
}

// TerminalProcessStatus 返回独立 PTY 服务进程的 PID/运行状态。
func (h *Host) TerminalProcessStatus() (pid int, running bool) {
	if h == nil || h.term == nil {
		return 0, false
	}
	if c, ok := h.term.(*terminalClient); ok {
		return c.status()
	}
	return 0, false
}

// StopTerminalProcess 结束独立 PTY 服务进程并释放它管理中的全部 shell；
// 下一次 terminal.open/list 仍会按需重新启动新的 ada_kako 进程。
func (h *Host) StopTerminalProcess() {
	if h == nil || h.term == nil {
		return
	}
	h.term.CloseAll()
}
