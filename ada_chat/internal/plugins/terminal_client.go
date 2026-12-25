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

// terminalMinVersion 是宿主接受的 ada_kako 最低版本，与
// plugins/ada_kako/engine/worker.go 的 hello version 同步；更旧的
// sidecar 在 hello 阶段明确报错要求重新构建，不静默跑旧协议。
// 0.2.0 起协议 v3（proc.ping 看门狗 + proc.shutdown 优雅停机）。
const terminalMinVersion = "0.2.0"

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
		RequestTimeout: 30 * time.Second,
		OnEvent:        onEvent,
		OnExit: func(err error, restartCount int) {
			log.Printf("[pty] ada_kako 进程意外退出（连续第 %d 次）: %v", restartCount, err)
		},
	})}
}

// Methods 触发按需启动并返回子进程 hello.methods 公布的接口清单。
func (c *terminalClient) Methods() []MethodInfo {
	// hello 自带上限、退避期内快速失败，不再叠写死超时。
	if err := c.process.Ensure(context.Background()); err != nil {
		log.Printf("[pty] 读取 ada_kako 接口清单失败: %v", err)
		return nil
	}
	return c.process.Methods()
}

// Invoke 按接口清单里的方法名透传原始 JSON 入参/结果。
func (c *terminalClient) Invoke(method string, params json.RawMessage) (json.RawMessage, error) {
	// 请求超时在 ProcessOptions.RequestTimeout 声明，调用处不写死。
	return c.process.Invoke(context.Background(), method, params)
}

// CloseAll 优雅停机：proc.shutdown 钩子在 sidecar 内关全部 PTY
// 会话后回 ack，超时 Kill 兜底（旧 pty.closeAll 隐藏方法已删）。
func (c *terminalClient) CloseAll() {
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

// TerminalHealth 返回 ada_kako 的结构化健康状态（运行/退避/
// 最近退出错误/连续崩溃/丢事件数），供健康面与进程管理 Detail
// 展示；进程内后端或未配置时返回 idle 零值。
func (h *Host) TerminalHealth() procplugin.ProcessStatus {
	if h == nil || h.term == nil {
		return procplugin.ProcessStatus{State: "idle"}
	}
	if c, ok := h.term.(*terminalClient); ok {
		return c.process.Status()
	}
	return procplugin.ProcessStatus{State: "idle"}
}

// StopTerminalProcess 优雅结束独立 PTY 服务进程并释放它管理中的
// 全部 shell；下一次 terminal.open/list 仍会按需重新启动新的
// ada_kako 进程。人工停止同时清掉崩溃退避。
func (h *Host) StopTerminalProcess() {
	if h == nil || h.term == nil {
		return
	}
	h.term.CloseAll()
}
