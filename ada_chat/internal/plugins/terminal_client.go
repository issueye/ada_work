package plugins

// terminal_client.go 把桌面侧原先进程内的 terminalManager 换成独立 ada_pty
// 可执行程序：stdin/stdout 上传的是项目现有 control-rpc/wire 的行式 JSON RPC，
// 方法名是 host.pty.* 对应的 pty.open/list/read/...，事件名是 terminal。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"sync"
	"time"

	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

const terminalRequestTimeout = 30 * time.Second

// terminalClient 实现 terminalBackend；进程按需启动，连接断开后下一次请求
// 会重新启动。原桌面程序的 terminalManager 代码仍是独立进程里的实现本体，
// 两边共用同一张 TerminalState/事件契约。
type terminalClient struct {
	exe    string
	notify func(TerminalEvent)

	mu   sync.Mutex
	proc *terminalProcess
}

type terminalProcess struct {
	cmd     *exec.Cmd
	conn    *wire.Conn
	stdin   io.WriteCloser
	done    chan struct{}
	methods []MethodInfo
}

func newTerminalClient(exe string, notify func(TerminalEvent)) *terminalClient {
	return &terminalClient{exe: exe, notify: notify}
}

func (c *terminalClient) ensure() (*terminalProcess, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc != nil {
		select {
		case <-c.proc.done:
			c.proc = nil
		default:
			return c.proc, nil
		}
	}
	if c.exe == "" {
		return nil, errors.New("没有配置独立 PTY 进程可执行文件")
	}
	p, err := startTerminalProcess(c.exe, c.notify)
	if err != nil {
		return nil, err
	}
	c.proc = p
	return p, nil
}

func startTerminalProcess(exe string, notify func(TerminalEvent)) (*terminalProcess, error) {
	cmd := exec.Command(exe)
	configureTerminalCmd(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("接入 ada_pty stdin 失败: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("接入 ada_pty stdout 失败: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("接入 ada_pty stderr 失败: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 ada_pty 失败: %w", err)
	}
	conn := wire.NewConn(context.Background(), stdout, stdin)
	conn.SetEventHandler(func(ev string, payload json.RawMessage) {
		if ev != terminalEvent || notify == nil {
			return
		}
		var event TerminalEvent
		if err := json.Unmarshal(payload, &event); err == nil && event.Kind != "" {
			notify(event)
		}
	})
	p := &terminalProcess{cmd: cmd, conn: conn, stdin: stdin, done: make(chan struct{})}
	go func() {
		err := conn.Serve()
		_ = cmd.Wait()
		close(p.done)
		if err != nil {
			log.Printf("[pty] ada_pty RPC 已结束: %v", err)
		}
	}()
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			log.Printf("[pty] %s", sc.Text())
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), terminalRequestTimeout)
	defer cancel()
	raw, err := conn.Request(ctx, "hello", nil)
	if err != nil {
		_ = conn.Close()
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return nil, fmt.Errorf("ada_pty 握手失败: %w", err)
	}
	var hello struct {
		Methods []MethodInfo `json:"methods"`
	}
	if err := json.Unmarshal(raw, &hello); err != nil {
		_ = conn.Close()
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return nil, fmt.Errorf("ada_pty 接口清单非法: %w", err)
	}
	p.methods = hello.Methods
	return p, nil
}

func (c *terminalClient) request(method string, params any, out any) error {
	p, err := c.ensure()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), terminalRequestTimeout)
	defer cancel()
	raw, err := p.conn.Request(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("ada_pty %s 响应非法: %w", method, err)
	}
	return nil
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
	err := c.request("ssh.open", in, &out)
	return out, err
}

func (c *terminalClient) SftpList(id int, path string) (SftpListResult, error) {
	var out SftpListResult
	err := c.request("sftp.list", sftpPathInput{ID: id, Path: path}, &out)
	return out, err
}

func (c *terminalClient) SftpRead(id int, path string) (string, error) {
	var out string
	err := c.request("sftp.read", sftpPathInput{ID: id, Path: path}, &out)
	return out, err
}

func (c *terminalClient) SftpWrite(id int, path, text string) error {
	return c.request("sftp.write", sftpWriteInput{ID: id, Path: path, Text: text}, nil)
}

// Methods 返回独立进程 hello 公布的接口清单；不在这里写死任何方法名。
func (c *terminalClient) Methods() []MethodInfo {
	p, err := c.ensure()
	if err != nil {
		return nil
	}
	return append([]MethodInfo(nil), p.methods...)
}

// Invoke 按 hello.methods 里的方法名透传原始 JSON 参数/结果；宿主据此
// 动态映射 host.pty.<后缀>，不再为每个方法写 Go 转发函数。
func (c *terminalClient) Invoke(method string, params json.RawMessage) (json.RawMessage, error) {
	p, err := c.ensure()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), terminalRequestTimeout)
	defer cancel()
	return p.conn.Request(ctx, method, params)
}

func (c *terminalClient) CloseAll() {
	c.mu.Lock()
	p := c.proc
	c.proc = nil
	c.mu.Unlock()
	if p == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _ = p.conn.Request(ctx, "pty.closeAll", nil)
	cancel()
	_ = p.conn.Close()
	_ = p.stdin.Close()
}

// status 返回独立 ada_pty 进程的 PID 与是否在运行，供进程管理页展示；
// 不触发按需启动。
func (c *terminalClient) status() (pid int, running bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc == nil {
		return 0, false
	}
	select {
	case <-c.proc.done:
		return 0, false
	default:
	}
	if c.proc.cmd != nil && c.proc.cmd.Process != nil {
		return c.proc.cmd.Process.Pid, true
	}
	return 0, false
}

// UseTerminalProcess 将桌面宿主的 PTY 后端切换到独立 ada_pty 程序。应在界面
// 打开前的主线程启动阶段调用；未调用时保持进程内 manager（测试与嵌入兼容）。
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
// 下一次 terminal.open/list 仍会按需重新启动新的 ada_pty 进程。
func (h *Host) StopTerminalProcess() {
	if h == nil || h.term == nil {
		return
	}
	h.term.CloseAll()
}
