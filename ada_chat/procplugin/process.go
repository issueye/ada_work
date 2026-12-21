package procplugin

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
)

import wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"

// ProcessOptions 描述一个 stdio 独立进程 RPC 客户端。
type ProcessOptions struct {
	Executable string
	Args       []string
	// OnEvent 在连接读循环上同步执行；不要在里面阻塞。
	OnEvent func(event string, payload json.RawMessage)
	// OnLog 收到子进程 stderr 行；nil 时写宿主 log。
	OnLog func(line string)
}

// Process 是可重用的 RPC 子进程客户端：按需启动、hello 握手、读循环、
// 方法调用、事件回调、断后下次请求自动重启。它不含 PTY/SSH 等业务。
type Process struct {
	opts ProcessOptions
	mu   sync.Mutex
	cur  *running
}

type running struct {
	cmd     *exec.Cmd
	conn    *wire.Conn
	stdin   io.WriteCloser
	done    chan struct{}
	methods []MethodInfo
}

func NewProcess(opts ProcessOptions) *Process { return &Process{opts: opts} }

func (p *Process) start(ctx context.Context) (*running, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur != nil {
		select {
		case <-p.cur.done:
			p.cur = nil
		default:
			return p.cur, nil
		}
	}
	if p.opts.Executable == "" {
		return nil, errors.New("没有配置独立 RPC 进程可执行文件")
	}
	// 请求级 ctx 只约束握手等待；子进程生命周期不能绑在单次调用 ctx 上，
	// 否则第一个请求返回取消（defer cancel）就把常驻进程杀了。
	cmd := exec.Command(p.opts.Executable, p.opts.Args...)
	hideProcessWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("接入进程 stdin 失败: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("接入进程 stdout 失败: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("接入进程 stderr 失败: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 %s 失败: %w", p.opts.Executable, err)
	}
	conn := wire.NewConn(context.Background(), stdout, stdin)
	r := &running{cmd: cmd, conn: conn, stdin: stdin, done: make(chan struct{})}
	conn.SetEventHandler(func(event string, payload json.RawMessage) {
		if p.opts.OnEvent != nil {
			p.opts.OnEvent(event, payload)
		}
	})
	go func() {
		err := conn.Serve()
		_ = cmd.Wait()
		close(r.done)
		p.mu.Lock()
		if p.cur == r {
			p.cur = nil
		}
		p.mu.Unlock()
		if err != nil {
			log.Printf("[procplugin] %s RPC 已结束: %v", p.opts.Executable, err)
		}
	}()
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if p.opts.OnLog != nil {
				p.opts.OnLog(sc.Text())
			} else {
				log.Printf("[procplugin] %s", sc.Text())
			}
		}
	}()
	helloCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	raw, err := conn.Request(helloCtx, "hello", nil)
	if err != nil {
		_ = conn.Close()
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return nil, fmt.Errorf("RPC hello 失败: %w", err)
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
		return nil, fmt.Errorf("RPC hello 接口清单非法: %w", err)
	}
	r.methods = hello.Methods
	p.cur = r
	return r, nil
}

// Ensure 确保子进程已启动并完成 hello；主要供读取接口清单。
func (p *Process) Ensure(ctx context.Context) error {
	_, err := p.start(ctx)
	return err
}

// Methods 返回 hello.methods；进程尚未启动时需要先 Ensure。
func (p *Process) Methods() []MethodInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == nil {
		return nil
	}
	return append([]MethodInfo(nil), p.cur.methods...)
}

// Invoke 请求一个方法并返回原始结果 JSON；死连接会由下次 Ensure 自动重启。
func (p *Process) Invoke(ctx context.Context, method string, params any) (json.RawMessage, error) {
	r, err := p.start(ctx)
	if err != nil {
		return nil, err
	}
	return r.conn.Request(ctx, method, params)
}

// Call 是 Invoke + JSON 解码的便利封装。
func (p *Process) Call(ctx context.Context, method string, params, out any) error {
	raw, err := p.Invoke(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("RPC %s 响应非法: %w", method, err)
	}
	return nil
}

// Close 终止当前连接；下一次调用重新启动。先关闭连接/stdin 再杀进程兜底。
func (p *Process) Close() {
	p.mu.Lock()
	r := p.cur
	p.cur = nil
	p.mu.Unlock()
	if r == nil {
		return
	}
	_ = r.conn.Close()
	_ = r.stdin.Close()
	if r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
}

// PID 返回正在运行的子进程 PID，不触发启动。
func (p *Process) PID() (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == nil {
		return 0, false
	}
	select {
	case <-p.cur.done:
		return 0, false
	default:
	}
	if p.cur.cmd.Process == nil {
		return 0, false
	}
	return p.cur.cmd.Process.Pid, true
}
