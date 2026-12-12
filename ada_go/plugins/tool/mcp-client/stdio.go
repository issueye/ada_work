package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// stdioTransport 按 MCP 的 stdio 传输读写:每行一个 JSON-RPC 消息,
// server 的 stderr 原样转给宿主日志(协议数据只走 stdout)。
type stdioTransport struct {
	name string
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.ReadCloser

	pending *pendingTable
	encMu   sync.Mutex
	closeMu sync.Once
	closed  chan struct{}
	waitErr error
}

// startStdio 启动一个 MCP server 进程。env 是显式环境变量;值里的 ${VAR}
// 已在插件配置层展开,不把父进程的全部环境变量无差别转给 server。
func startStdio(name, command string, args, env []string) (*stdioTransport, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("MCP server %q 缺少 command", name)
	}
	command, args = windowsBatch(command, args)
	cmd := exec.Command(command, args...)
	cmd.Env = append([]string(nil), env...)
	// server 的日志走 stderr:RPC 的 stdout 只留给协议。
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("MCP server %q stdin: %w", name, err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, fmt.Errorf("MCP server %q stdout: %w", name, err)
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, fmt.Errorf("启动 MCP server %q: %w", name, err)
	}
	t := &stdioTransport{
		name: name, cmd: cmd, in: in, out: out,
		pending: newPendingTable(), closed: make(chan struct{}),
	}
	go t.readLoop()
	return t, nil
}

func (t *stdioTransport) readLoop() {
	sc := bufio.NewScanner(t.out)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			// server 偶尔把日志写到 stdout;不把它当成协议错误。
			continue
		}
		if len(resp.ID) > 0 && t.pending.deliver(resp) {
			continue
		}
		// 未完成的请求/通知由 server 的 notifications 通道处理;
		// 本插件只消费 tools,不订阅列表变化。
	}
	if err := sc.Err(); err != nil {
		t.waitErr = err
	}
	t.pending.failAll(fmt.Errorf("MCP server %q 已关闭", t.name))
	<-t.closed
}

func (t *stdioTransport) call(ctx context.Context, method string, params any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := t.pending.newID()
	req := rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	raw, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("MCP 请求编码失败: %w", err)
	}
	ch := t.pending.add(id)
	if err := t.write(raw); err != nil {
		t.pending.drop(id)
		return err
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("MCP 结果解码失败(%s): %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		t.pending.drop(id)
		return ctx.Err()
	case <-t.closed:
		t.pending.drop(id)
		return fmt.Errorf("MCP server %q 已退出", t.name)
	}
}

func (t *stdioTransport) notify(ctx context.Context, method string, params any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("MCP 通知编码失败: %w", err)
	}
	return t.write(raw)
}

func (t *stdioTransport) write(raw []byte) error {
	t.encMu.Lock()
	defer t.encMu.Unlock()
	select {
	case <-t.closed:
		return fmt.Errorf("MCP server %q 已退出", t.name)
	default:
	}
	if _, err := t.in.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("写入 MCP server %q: %w", t.name, err)
	}
	return nil
}

func (t *stdioTransport) close() error {
	var err error
	t.closeMu.Do(func() {
		close(t.closed)
		_ = t.in.Close()
		_ = t.out.Close()
		if t.cmd != nil && t.cmd.Process != nil {
			err = t.cmd.Process.Kill()
			_, _ = t.cmd.Process.Wait()
		}
		t.pending.failAll(fmt.Errorf("MCP server %q 已停止", t.name))
	})
	return err
}

// windowsBatch 把 npx.cmd / .bat 包进 cmd.exe /c:Windows 的 CreateProcess
// 不能直接执行批处理脚本,而常见 MCP 配置写的是 "npx"。
func windowsBatch(command string, args []string) (string, []string) {
	if runtime.GOOS != "windows" {
		return command, args
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return command, args
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			comspec = "cmd.exe"
		}
		return comspec, append([]string{"/c", path}, args...)
	}
	return command, args
}
