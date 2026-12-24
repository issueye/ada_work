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
		Executable: exe,
		OnEvent:    onEvent,
	})}
}

func (c *terminalClient) request(method string, params any, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), terminalRequestTimeout)
	defer cancel()
	return c.process.Call(ctx, method, params, out)
}

func (c *terminalClient) Open(cwd string) (TerminalState, error) {
	var out TerminalState
	err := c.request("pty.open", terminalOpenInput{Cwd: cwd}, &out)
	return out, err
}

func (c *terminalClient) List() []TerminalState {
	var out []TerminalState
	if err := c.request("pty.list", nil, &out); err != nil {
		log.Printf("[pty] 读取 PTY 会话列表失败: %v", err)
		return []TerminalState{}
	}
	return out
}

func (c *terminalClient) Snapshot(id int) (TerminalState, error) {
	var out TerminalState
	err := c.request("pty.snapshot", terminalIDInput{ID: id}, &out)
	return out, err
}

func (c *terminalClient) Read(id int, wait time.Duration) (TerminalState, error) {
	var out TerminalState
	err := c.request("pty.read", terminalReadInput{ID: id, WaitMs: int(wait / time.Millisecond)}, &out)
	return out, err
}

func (c *terminalClient) Write(id int, text string) error {
	return c.request("pty.write", terminalWriteInput{ID: id, Text: text}, nil)
}

func (c *terminalClient) Resize(id, cols, rows int) error {
	return c.request("pty.resize", terminalResizeInput{ID: id, Cols: cols, Rows: rows}, nil)
}

func (c *terminalClient) Close(id int) error {
	return c.request("pty.close", terminalIDInput{ID: id}, nil)
}

func (c *terminalClient) ClearTranscript(id int) error {
	return c.request("pty.clear", terminalIDInput{ID: id}, nil)
}

func (c *terminalClient) OpenSSH(in terminalSSHInput) (TerminalState, error) {
	var out TerminalState
	err := c.request("pty.ssh.open", in, &out)
	return out, err
}

func (c *terminalClient) SftpList(id int, path string) (SftpListResult, error) {
	var out SftpListResult
	err := c.request("pty.sftp.list", sftpPathInput{ID: id, Path: path}, &out)
	return out, err
}

func (c *terminalClient) SftpRead(id int, path string) (string, error) {
	var out string
	err := c.request("pty.sftp.read", sftpPathInput{ID: id, Path: path}, &out)
	return out, err
}

func (c *terminalClient) SftpWrite(id int, path, text string) error {
	return c.request("pty.sftp.write", sftpWriteInput{ID: id, Path: path, Text: text}, nil)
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
