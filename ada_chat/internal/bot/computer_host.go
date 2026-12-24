package bot

import (
	"context"
	"encoding/json"

	"ada_chat/internal/plugins"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
)

// handleComputer 把 computer_use 方法动态注册为 agent 反向 RPC
// host.computer.*。和 host.pty.* 同一套模式:方法表以进程 hello.methods
// 为准,协议表 plugins.ComputerMethodNames 兜底——进程启动瞬间缺失时
// handler 也在,调用拿到后端不可用的明确错误,而不是方法不存在。
func (s *Supervisor) handleComputer(r *instance) {
	h := s.terminal.Load()
	if h == nil {
		return
	}
	for _, name := range computerMethodNames(h) {
		r.rpc.Handle("host."+name, func(_ context.Context, params json.RawMessage) (any, error) {
			if _, err := s.terminalCallSession(r, params); err != nil {
				return nil, err
			}
			return h.ComputerInvoke(name, params)
		})
	}
}

// computerMethodNames 合并协议表与 hello.methods,去重保序。
func computerMethodNames(h *plugins.Host) []string {
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, name := range plugins.ComputerMethodNames() {
		add(name)
	}
	if h != nil {
		for _, method := range h.ComputerMethods() {
			add(method.Name)
		}
	}
	return names
}

// handleGatewayComputer 给网关子 agent 注册 host.computer.* 反向 handler。
// 网关 hello 声明 host.computer 扩展后必须有真 handler 承接,否则移动端
// 会话里 computer_* 工具只会报宿主未声明/方法不存在。会话身份已由网关
// 的 bot 绑定确定,这里只透传到桌面宿主的 computer_use 进程。
func (g *rpcLinkGateway) handleGatewayComputer(cli *client.Client) {
	for _, name := range computerMethodNames(g.s.terminal.Load()) {
		cli.Handle("host."+name, func(_ context.Context, params json.RawMessage) (any, error) {
			h := g.s.terminal.Load()
			if h == nil {
				return nil, errComputerHostUnavailable
			}
			return h.ComputerInvoke(name, params)
		})
	}
}

var errComputerHostUnavailable = computerHostUnavailableError{}

type computerHostUnavailableError struct{}

func (computerHostUnavailableError) Error() string { return "computer_use 桌面宿主未就绪" }
