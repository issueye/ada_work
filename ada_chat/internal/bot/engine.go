package bot

// supervisor 对「一个 agent 进程」的传输抽象。自研 RPC 是唯一实现(ADR 0026);
// interface 保留是为了让 supervisor 的测试可以替换成假实现,不直接耦合具体客户端。

import (
	"context"
	"io"
	"os"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/rpcclient"
)

// engine 是 supervisor 使用的客户端接口;类型都来自 rpcclient/seam/control,
// 不再有 ACP 的形状。
type engine interface {
	Initialize(ctx context.Context) (*rpcclient.Capabilities, error)
	NewSession(ctx context.Context, cwd string) (string, error)
	LoadSession(ctx context.Context, sessionID, cwd string) error
	ListSessions(ctx context.Context, cwd string) ([]control.SessionInfo, error)
	PromptWithImages(ctx context.Context, sessionID, text string, images []rpcclient.Image) (rpcclient.TurnResult, error)
	Inject(ctx context.Context, sessionID, text string) error
	Cancel(ctx context.Context, sessionID string) error
	Handle(method string, h rpcclient.Handler)
	OnUpdate(fn func(control.Update))
	Done() <-chan struct{}
	Close() error
}

// newEngine 建客户端。协议唯一(自研 RPC);ADA_CONTROL_PROTOCOL 仍被桌面写入,
// 但这里不再有分支,保留读取只为兼容旧配置的日志/诊断语义。
func newEngine(r io.Reader, w io.WriteCloser) engine {
	_ = strings.TrimSpace(os.Getenv("ADA_CONTROL_PROTOCOL"))
	return &rpcEngine{cli: rpcclient.New(r, w)}
}

// rpcEngine 把 rpcclient 适配成 engine:类型转换与事件/反向请求注册。
type rpcEngine struct {
	cli *rpcclient.Client
}

func (e *rpcEngine) Initialize(ctx context.Context) (*rpcclient.Capabilities, error) {
	return e.cli.Hello(ctx)
}

func (e *rpcEngine) NewSession(ctx context.Context, cwd string) (string, error) {
	info, err := e.cli.NewSession(ctx, "", cwd)
	if err != nil {
		return "", err
	}
	return info.ID, nil
}

func (e *rpcEngine) LoadSession(ctx context.Context, sessionID, cwd string) error {
	// 历史已随 session.load 一次返回;supervisor 目前仍以本机消息为准,
	// 回放期没有绑定,界面继续用本机消息(与 update_map 的丢弃规则一致)。
	_, err := e.cli.LoadSession(ctx, sessionID, cwd)
	return err
}

func (e *rpcEngine) ListSessions(ctx context.Context, cwd string) ([]control.SessionInfo, error) {
	list, err := e.cli.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]control.SessionInfo, 0, len(list))
	for _, s := range list {
		if cwd != "" && s.Cwd != "" && s.Cwd != cwd {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func (e *rpcEngine) PromptWithImages(ctx context.Context, sessionID, text string, images []rpcclient.Image) (rpcclient.TurnResult, error) {
	return e.cli.Prompt(ctx, sessionID, text, images)
}

func (e *rpcEngine) Inject(ctx context.Context, sessionID, text string) error {
	return e.cli.Inject(ctx, sessionID, text)
}

func (e *rpcEngine) Cancel(ctx context.Context, sessionID string) error {
	_, err := e.cli.Cancel(ctx, sessionID)
	return err
}

func (e *rpcEngine) Handle(method string, h rpcclient.Handler) { e.cli.Handle(method, h) }

func (e *rpcEngine) OnUpdate(fn func(control.Update)) { e.cli.OnUpdate(fn) }

func (e *rpcEngine) Done() <-chan struct{} { return e.cli.Done() }

func (e *rpcEngine) Close() error { return e.cli.Close() }
