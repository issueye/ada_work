// Package computerguard 是 computer 的策略装饰器:截屏前征求用户授权。
//
// 截屏读到的是用户眼前的一切——聊天窗口、密码管理器、别的项目的代码——比读工作区
// 文件敏感得多,所以默认要问。判定顺序:
//
//	never                     → 不问
//	danger-full-access        → 不问(除非开了 askInDanger)
//	本会话已经授权过(session) → 不问
//	其余                       → 走 approval;没有审批服务、被拒绝、超时一律拒绝
//
// 列显示器不涉及屏幕内容,直接放行。
package computerguard

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sync"
	"time"

	seamapproval "github.com/issueye/ada_go_v2/plugins/seam/approval"
	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	seamsandbox "github.com/issueye/ada_go_v2/plugins/seam/sandbox"
	seamsession "github.com/issueye/ada_go_v2/plugins/seam/session"
)

// PolicyName 是插件 id。
const PolicyName = "computer-guard"

// Priority 是装饰器优先级(高者在外层)。
const Priority = 100

// Source 与 OpCapture 是审批请求里的来源与操作名;宿主据此归类审批卡。
const (
	Source    = "computer"
	OpCapture = "computer.capture"
)

// 审批粒度。
const (
	ApprovalSession = "session" // 每个会话首次截屏问一次
	ApprovalAlways  = "always"  // 每次截屏都问
	ApprovalNever   = "never"   // 不问
)

// DefaultApprovalTimeout 是等待用户决定的默认时长:截屏通常发生在用户正看着屏幕时,
// 给足两分钟,但不无限等。
const DefaultApprovalTimeout = 120 * time.Second

// MaxGranted 是记住的已授权会话数。会话没有结束事件,按先进先出淘汰;
// 被淘汰的会话下次截屏只是再被问一次,不会因此被放行。
const MaxGranted = 256

// Options 是装饰器的依赖;Registry 类字段为 nil 表示对应服务不可用。
type Options struct {
	Inner seamcomputer.Screen
	// Sandbox 用来读当前会话的沙箱模式;nil 时无法判断 danger 档,照常询问。
	Sandbox        *seamsandbox.Registry
	SandboxBackend string
	// Approval 是审批人注册表;nil 时需要询问的调用一律拒绝。
	Approval        *seamapproval.Registry
	ApprovalBackend string
	// Mode 是审批粒度:ApprovalSession(默认)/ ApprovalAlways / ApprovalNever。
	Mode string
	// Timeout 是单次审批的等待上限;<=0 用 DefaultApprovalTimeout。
	Timeout time.Duration
	// AskInDanger 为 true 时 danger-full-access 档也照常询问。
	AskInDanger bool
	// Emit 广播 approval/decided;可为 nil。
	Emit func(context.Context, string, any)
}

type guard struct {
	inner           seamcomputer.Screen
	sandbox         *seamsandbox.Registry
	sandboxBackend  string
	approval        *seamapproval.Registry
	approvalBackend string
	mode            string
	timeout         time.Duration
	askInDanger     bool
	emit            func(context.Context, string, any)

	mu      sync.Mutex
	granted map[string]bool
	order   []string
}

// New 构造装饰器。
func New(opt Options) seamcomputer.Screen {
	mode := opt.Mode
	if mode == "" {
		mode = ApprovalSession
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = DefaultApprovalTimeout
	}
	return &guard{
		inner: opt.Inner, sandbox: opt.Sandbox, sandboxBackend: opt.SandboxBackend,
		approval: opt.Approval, approvalBackend: opt.ApprovalBackend,
		mode: mode, timeout: timeout, askInDanger: opt.AskInDanger, emit: opt.Emit,
		granted: make(map[string]bool),
	}
}

// Monitors 透传:显示器清单里没有屏幕内容。
func (g *guard) Monitors(ctx context.Context) ([]seamcomputer.Monitor, error) {
	return g.inner.Monitors(ctx)
}

func (g *guard) Capture(ctx context.Context, req seamcomputer.Request) (seamcomputer.Capture, error) {
	if err := g.authorize(ctx, req); err != nil {
		return seamcomputer.Capture{}, err
	}
	return g.inner.Capture(ctx, req)
}

// authorize 决定这次截屏要不要问、问完放不放行。
func (g *guard) authorize(ctx context.Context, req seamcomputer.Request) error {
	if g.mode == ApprovalNever {
		return nil
	}
	sessionID := g.sessionID(ctx)
	if !g.askInDanger && g.danger(ctx, sessionID) {
		return nil
	}
	if g.mode == ApprovalSession && g.isGranted(sessionID) {
		return nil
	}

	target := describeRequest(req)
	// Details 让宿主把审批卡归到正确的会话与工具调用:sessionId 是授权归属,
	// toolCallId/toolName 是发起这次截屏的工具调用。
	details := map[string]any{}
	if sessionID != "" {
		details["sessionId"] = sessionID
	}
	if callID, toolName, ok := seamcomputer.CallFrom(ctx); ok {
		details["toolCallId"] = callID
		details["toolName"] = toolName
	}
	if len(details) == 0 {
		details = nil
	}
	dec, err := seamapproval.Ask(ctx, g.approval, g.approvalBackend, seamapproval.Request{
		Source: Source, Op: OpCapture, Target: target,
		Reason:  "模型请求截取你的屏幕",
		Details: details, Timeout: g.timeout,
	})
	g.emitDecided(ctx, target, dec, err)
	if err != nil {
		return seamcomputer.Denied("approval", "审批失败: "+err.Error())
	}
	if !dec.Allow {
		return seamcomputer.Denied("approval", dec.Reason)
	}
	g.remember(sessionID)
	return nil
}

// danger 判断会话是否处于 danger-full-access。沙箱不可用时按「不是」处理:
// 结果是去问用户,而不是放行。
func (g *guard) danger(ctx context.Context, sessionID string) bool {
	if g.sandbox == nil {
		return false
	}
	sb, err := g.sandbox.Get(g.sandboxBackend)
	if err != nil {
		return false
	}
	return sb.Mode(ctx, sessionID) == seamsandbox.ModeDanger
}

// sessionID 返回授权归属的会话:子代理的审批卡落在父会话上,所以先取审批归属,
// 再取运行所在的会话。都没有时返回空串,空串不会被记住,每次都会再问。
func (g *guard) sessionID(ctx context.Context) string {
	if id, _, ok := seamapproval.UISessionFrom(ctx); ok {
		return id
	}
	if sess, ok := seamsession.FromContext(ctx); ok && sess != nil {
		return sess.ID()
	}
	return ""
}

func (g *guard) isGranted(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.granted[sessionID]
}

// remember 记下已授权的会话;超出上限时淘汰最早的一个。
func (g *guard) remember(sessionID string) {
	if sessionID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.granted[sessionID] {
		g.order = append(g.order, sessionID)
	}
	g.granted[sessionID] = true
	for len(g.order) > MaxGranted {
		delete(g.granted, g.order[0])
		g.order = g.order[1:]
	}
}

func (g *guard) emitDecided(ctx context.Context, target string, dec seamapproval.Decision, err error) {
	if g.emit == nil {
		return
	}
	allow, reason := dec.Allow, dec.Reason
	if err != nil {
		allow, reason = false, err.Error()
	}
	// 用调用方 ctx 广播:监听器才能拿到 principal,并在取消时一起停。
	g.emit(ctx, "approval/decided", map[string]any{
		"source": Source, "target": target, "allow": allow, "approver": dec.Approver, "reason": reason,
	})
}

// describeRequest 生成审批卡标题:截哪块屏、是不是只截一块区域。
// 索引按请求原样描述,真正选屏发生在放行之后。
func describeRequest(req seamcomputer.Request) string {
	if req.Region != nil {
		return fmt.Sprintf("显示器 %d 的一块区域(%d×%d)", req.Monitor, req.Region.Width, req.Region.Height)
	}
	if req.Monitor == seamcomputer.MonitorActive {
		return "鼠标所在的显示器"
	}
	return fmt.Sprintf("显示器 %d", req.Monitor)
}

type config struct {
	Approval          string `json:"approval"`
	SandboxBackend    string `json:"sandboxBackend"`
	ApprovalBackend   string `json:"approvalBackend"`
	ApprovalTimeoutMs int    `json:"approvalTimeoutMs"`
	AskInDanger       bool   `json:"askInDanger"`
}

// Plugin 返回 computer-guard 插件:inject computer,按需读取 sandbox 与 approval。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "computer-guard: 解析配置失败: %v", err)
		}
		mode := conf.Approval
		if mode == "" {
			mode = ApprovalSession
		}
		switch mode {
		case ApprovalSession, ApprovalAlways, ApprovalNever:
		default:
			return nil, contract.Fail(contract.CodeInvalid, "computer-guard: approval 只支持 session/always/never,得到 %q", mode)
		}
		chain, err := contract.Service[*seamcomputer.Chain](ctx, "computer")
		if err != nil {
			return nil, err
		}
		var sandbox *seamsandbox.Registry
		if v, ok := ctx.TryService("sandbox"); ok {
			sandbox, _ = v.(*seamsandbox.Registry)
		}
		var approval *seamapproval.Registry
		if v, ok := ctx.TryService("approval"); ok {
			approval, _ = v.(*seamapproval.Registry)
		}
		return chain.Decorate(func(inner seamcomputer.Screen) seamcomputer.Screen {
			return New(Options{
				Inner: inner, Sandbox: sandbox, SandboxBackend: conf.SandboxBackend,
				Approval: approval, ApprovalBackend: conf.ApprovalBackend,
				Mode: mode, Timeout: time.Duration(conf.ApprovalTimeoutMs) * time.Millisecond,
				AskInDanger: conf.AskInDanger,
				Emit:        func(c context.Context, name string, payload any) { ctx.EmitContext(c, name, payload) },
			})
		}, Priority)
	}).WithInject("computer").WithOptional("sandbox", "approval")
}
