package engine

// terminal_worker.go 是独立进程 ada_pty 的入口实现：用项目同一套 control-rpc
// 线格式（wire）在 stdin/stdout 上提供 PTY 会话方法，并广播 terminal 事件。
// 它不靠界面宿主做进程内 Manager，本文件由 cmd/ada_pty 调用。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"ada_chat/procplugin"
)

const (
	terminalProcessID       = "pty"
	terminalWorkerEventName = "terminal"
)

// MethodInfo 是通用 procplugin 契约里的接口清单项。
type MethodInfo = procplugin.MethodInfo

// Methods 是 ada_kako 当前发布的 RPC 接口。宿主收尾走协议隐藏方法
// proc.shutdown（见 RunTerminalWorker 的 OnShutdown 钩子）。
func Methods() []MethodInfo {
	return []MethodInfo{
		{Name: "pty.open", Title: "打开本地会话", Input: `{"cwd":"目录（必填）"}`},
		{Name: "pty.list", Title: "列出会话", Input: "{}"},
		{Name: "pty.snapshot", Title: "会话快照", Input: `{"id":1}`},
		{Name: "pty.read", Title: "读取新输出", Input: `{"id":1,"waitMs":500}`},
		{Name: "pty.write", Title: "写入会话", Input: `{"id":1,"text":"命令\\r"}`},
		{Name: "pty.resize", Title: "调整终端尺寸", Input: `{"id":1,"cols":100,"rows":30}`},
		{Name: "pty.close", Title: "关闭会话", Input: `{"id":1}`},
		{Name: "pty.clear", Title: "清空显示回放", Input: `{"id":1}`},
		{Name: "pty.ssh.open", Title: "打开 SSH 会话", Input: `{"host":"127.0.0.1","port":22,"user":"u","password":"…"}`},
		{Name: "pty.sftp.list", Title: "浏览 SFTP 目录", Input: `{"id":1,"path":"."}`},
		{Name: "pty.sftp.read", Title: "读取 SFTP 文件", Input: `{"id":1,"path":"./a.txt"}`},
		{Name: "pty.sftp.write", Title: "写入 SFTP 文件", Input: `{"id":1,"path":"./a.txt","text":"…"}`},
		{Name: "pty.sftp.download", Title: "下载 SFTP 文件到本机", Input: `{"id":1,"path":"./a.txt","localPath":"D:\\a.txt","overwrite":false}`},
		{Name: "pty.sftp.upload", Title: "上传本机文件到 SFTP", Input: `{"id":1,"path":"./a.txt","localPath":"D:\\a.txt","overwrite":false}`},
	}
}

// RunTerminalWorker 在 in/out 上服务 PTY 会话 RPC，直到对端关闭。返回时
// 结束所有 PTY shell；命令行入口把 os.Stdin/os.Stdout 传进来。
func RunTerminalWorker(in io.Reader, out io.Writer) error {
	m := NewManager(nil)
	srv := procplugin.NewServer(procplugin.ServerInfo{
		Server: "ada_kako", Version: "0.2.0", Protocol: procplugin.Protocol,
		ProcessID: terminalProcessID, Extensions: []string{"host.pty"},
	}, in, out)
	for _, info := range Methods() {
		info := info
		if err := srv.HandleMethod(info, func(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
			return terminalWorkerHandle(ctx, m, info.Name, params)
		}); err != nil {
			return err
		}
	}
	// 优雅停机钩子：proc.shutdown 时关全部 PTY 会话后才回 ack；
	// stdin EOF 时 Serve 返回前同样补跑（只跑一次）。
	srv.OnShutdown(m.CloseAll)
	m.notify = func(ev TerminalEvent) {
		_ = srv.Emit(terminalWorkerEventName, ev)
	}
	// Serve 返回前保证 OnShutdown 钩子已跑（关全部 PTY），不再补清理。
	return srv.Serve()
}

// terminalWorkerHandle 是 ada_pty 的方法表。方法名和桌面宿主对 UI 暴露的
// host.pty.* 同名但省去 host.pty. 前缀（进程边界由 client 托管）。
// ctx 取消：pty.read 的等待真正尊重；其余为短操作只在入口检查已取消，
// pty.ssh.open/sftp.* 不感知（SSH 拨号自带 12s 超时），取消后仍跑完、
// 结果被宿主丢弃。
func terminalWorkerHandle(ctx context.Context, m *Manager, method string, params json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch method {
	case "pty.open":
		var in OpenInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.open 参数非法: %w", err)
		}
		st, err := m.Open(in.Cwd)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "pty.list":
		return json.Marshal(m.List())
	case "pty.snapshot":
		var in IDInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.snapshot 参数非法: %w", err)
		}
		st, err := m.Snapshot(in.ID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "pty.read":
		var in ReadInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.read 参数非法: %w", err)
		}
		st, err := m.Read(ctx, in.ID, time.Duration(in.WaitMs)*time.Millisecond)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "pty.write":
		var in WriteInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.write 参数非法: %w", err)
		}
		if err := m.Write(in.ID, in.Text); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.resize":
		var in ResizeInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.resize 参数非法: %w", err)
		}
		if err := m.Resize(in.ID, in.Cols, in.Rows); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.close":
		var in IDInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.close 参数非法: %w", err)
		}
		if err := m.Close(in.ID); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.clear":
		var in IDInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.clear 参数非法: %w", err)
		}
		if err := m.ClearTranscript(in.ID); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	// 对外公布的 pty.* 名字是唯一接口口径；旧的无前缀别名仅用于兼容旧宿主调用。
	case "pty.ssh.open", "ssh.open":
		var in SSHOpenInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.ssh.open 参数非法: %w", err)
		}
		st, err := m.OpenSSH(in)
		if err != nil {
			return nil, err
		}
		return json.Marshal(st)
	case "pty.sftp.list", "sftp.list":
		var in PathInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.sftp.list 参数非法: %w", err)
		}
		out, err := m.SftpList(in.ID, in.Path)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	case "pty.sftp.read", "sftp.read":
		var in PathInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.sftp.read 参数非法: %w", err)
		}
		out, err := m.SftpRead(in.ID, in.Path)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	case "pty.sftp.write", "sftp.write":
		var in WriteInputSftp
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.sftp.write 参数非法: %w", err)
		}
		if err := m.SftpWrite(in.ID, in.Path, in.Text); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"ok": true})
	case "pty.sftp.download":
		var in SftpTransferInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.sftp.download 参数非法: %w", err)
		}
		out, err := m.SftpDownload(in)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	case "pty.sftp.upload":
		var in SftpTransferInput
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("pty.sftp.upload 参数非法: %w", err)
		}
		out, err := m.SftpUpload(in)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	default:
		return nil, fmt.Errorf("unknown ada_pty method %q", method)
	}
}

// Invoke 是动态路由的统一入口：ada_chat 从 hello.methods 得到名字后，
// 按名字透传原始 JSON 参数；不再为每个终端方法写一个 Go 转发函数。
// Invoke 是进程内 Backend 入口：宿主进程内调用没有单请求取消语义，
// 故用 Background；独立进程路径经 RunTerminalWorker 拿到可取消 ctx。
func (m *Manager) Invoke(method string, params json.RawMessage) (json.RawMessage, error) {
	return terminalWorkerHandle(context.Background(), m, method, params)
}

func (m *Manager) Methods() []MethodInfo { return Methods() }
