package plugins

// terminal_worker.go 是独立进程 ada_pty 的入口实现：用项目同一套 control-rpc
// 线格式（wire）在 stdin/stdout 上提供 PTY 会话方法，并广播 terminal 事件。
// 它不靠界面宿主做进程内 terminalManager，本文件由 cmd/ada_pty 调用。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

const (
	terminalProcessID       = "pty"
	terminalWorkerProtocol  = 1
	terminalWorkerEventName = "terminal"
)

// RunTerminalWorker 在 in/out 上服务 PTY 会话 RPC，直到对端关闭。返回时
// 结束所有 PTY shell；命令行入口把 os.Stdin/os.Stdout 传进来。
func RunTerminalWorker(in io.Reader, out io.Writer) error {
	m := newTerminalManager(nil)
	conn := wire.NewConn(context.Background(), in, out)
	conn.SetRequestHandler(func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		return terminalWorkerHandle(m, method, params)
	})
	m.notify = func(ev TerminalEvent) {
		_ = conn.Emit(terminalWorkerEventName, ev)
	}
	err := conn.Serve()
	m.closeAll()
	return err
}

// terminalWorkerHandle 是 ada_pty 的方法表。方法名和桌面宿主对 UI 暴露的
// host.pty.* 同名但省去 host.pty. 前缀（进程边界由 client 托管）。
func terminalWorkerHandle(m *terminalManager, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case "hello":
		return json.Marshal(map[string]any{
			"server": "ada_pty", "protocol": terminalWorkerProtocol,
			"processId": terminalProcessID, "extensions": []string{"host.pty"},
		})
	case "pty.open":
		var in terminalOpenInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.open 参数非法: %w", err)
		}
		st, err := m.open(in.Cwd)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "pty.list":
		return json.Marshal(m.list())
	case "pty.snapshot":
		var in terminalIDInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.snapshot 参数非法: %w", err)
		}
		st, err := m.snapshot(in.ID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "pty.read":
		var in terminalReadInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.read 参数非法: %w", err)
		}
		st, err := m.read(in.ID, time.Duration(in.WaitMs)*time.Millisecond)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "pty.write":
		var in terminalWriteInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.write 参数非法: %w", err)
		}
		if err := m.write(in.ID, in.Text); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.resize":
		var in terminalResizeInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.resize 参数非法: %w", err)
		}
		if err := m.resize(in.ID, in.Cols, in.Rows); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.close":
		var in terminalIDInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.close 参数非法: %w", err)
		}
		if err := m.close(in.ID); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.clear":
		var in terminalIDInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.clear 参数非法: %w", err)
		}
		if err := m.clearTranscript(in.ID); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.closeAll":
		m.closeAll()
		return json.Marshal(map[string]bool{"ok": true})
	case "ssh.open":
		var in terminalSSHInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("ssh.open 参数非法: %w", err)
		}
		st, err := m.openSSH(in)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "sftp.list":
		var in sftpPathInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("sftp.list 参数非法: %w", err)
		}
		out, err := m.sftpList(in.ID, in.Path)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	case "sftp.read":
		var in sftpPathInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("sftp.read 参数非法: %w", err)
		}
		out, err := m.sftpRead(in.ID, in.Path)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	case "sftp.write":
		var in sftpWriteInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("sftp.write 参数非法: %w", err)
		}
		if err := m.sftpWrite(in.ID, in.Path, in.Text); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	default:
		return nil, fmt.Errorf("unknown ada_pty method %q", method)
	}
}
