package computeruse

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"ada_chat/procplugin"
)

// RunWorker 保留给旧的进程内调用方，默认交互桌面；computer_use.exe 入口改用
// RunWorkerMode 并默认 virtual。
func RunWorker(in io.Reader, out io.Writer) error {
	return RunWorkerMode(in, out, "interactive")
}

// RunWorkerMode 按指定桌面模式启动 stdio RPC 服务；worker 入口默认 virtual，
// 显式 interactive 时保留对用户真实桌面的旧行为。
func RunWorkerMode(in io.Reader, out io.Writer, mode string) error {
	e, err := NewEngineWithMode(mode)
	if err != nil {
		return err
	}
	srv := procplugin.NewServer(procplugin.ServerInfo{
		Server: "computer_use", Version: "0.3.0", Protocol: procplugin.Protocol,
		ProcessID: "computer_use", Extensions: []string{"host.computer"},
	}, in, out)
	// 优雅停机钩子：proc.shutdown 时释放虚拟桌面后才回 ack；
	// stdin EOF 时 Serve 返回前同样补跑（只跑一次）。
	srv.OnShutdown(e.Close)
	for _, m := range Methods() {
		name := m.Name
		info := procplugin.MethodInfo{Name: m.Name, Title: m.Title, Input: m.Input}
		if err := srv.HandleMethod(info, func(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
			return e.Handle(ctx, name, params)
		}); err != nil {
			e.Close()
			return err
		}
	}
	if err := srv.Serve(); err != nil {
		return fmt.Errorf("computer_use RPC: %w", err)
	}
	return nil
}
