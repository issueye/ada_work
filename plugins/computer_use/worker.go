package computeruse

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"ada_chat/procplugin"
)

// RunWorker 是 computer_use.exe 的 stdio RPC 服务入口。
func RunWorker(in io.Reader, out io.Writer) error {
	e := NewEngine()
	srv := procplugin.NewServer(procplugin.ServerInfo{
		Server: "computer_use", Version: "0.1.0", Protocol: 1,
		ProcessID: "computer_use", Extensions: []string{"host.computer"},
	}, in, out)
	for _, m := range Methods() {
		name := m.Name
		info := procplugin.MethodInfo{Name: m.Name, Title: m.Title, Input: m.Input}
		if err := srv.HandleMethod(info, func(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
			return e.Handle(name, params)
		}); err != nil {
			return err
		}
	}
	if err := srv.Serve(); err != nil {
		return fmt.Errorf("computer_use RPC: %w", err)
	}
	return nil
}
