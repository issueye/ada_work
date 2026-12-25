package controlrpc

// Server 是 agent 侧的端到端控制端点:宿主发来的请求分发给 seam/control,
// control/update 事件原样上线,审批请求则作为反向请求发回宿主。
//
// 它不认 RPC、不做词表转换:线方法名就是 control.Method* 常量,
// 事件载荷就是 control.Update(见 ADR 0026 §2.2/§2.3)。

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/plugins/seam/approval"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ApproverName 是控制端点在 approval 注册表里的名字。
//
// 调用方在 control.PermissionRequest.Backend 里指定它,避免与宿主自带审批人
// 按默认排序误选。
const ApproverName = "control-rpc"

// DefaultPermissionOptions 是未显式给选项时发回宿主的选项。
var defaultPermissionOptions = []control.PermissionOption{
	{ID: control.OptionAllowOnce, Label: "允许一次", Kind: control.OptionAllowOnce},
	{ID: control.OptionRejectOnce, Label: "拒绝一次", Kind: control.OptionRejectOnce},
}

// Server 把一条 Conn 分成两头:请求→Invoker,事件←kernel,审批→反向请求。
// plugin.health 是例外:它问的是装配快照,适配层拦截后走 BindHealth
// 注入的数据源,不进 Invoker(见 health.go)。
type Server struct {
	conn *Conn
	ctl  control.Invoker

	healthMu sync.RWMutex
	health   HealthSource
	// helloDone 标记握手已成功:plugin.health 在适配层拦截、不经
	// Invoker 的令牌认证(helloInvoker),必须自己守住「先 hello」
	// 这道门,否则网络监听下未认证连接也能读插件清单。
	helloDone bool
}

// NewServer 构造控制端点。ctl 必须是已装配的控制层(agent-control 或 TS 实现)。
func NewServer(conn *Conn, ctl control.Invoker) *Server {
	return &Server{conn: conn, ctl: ctl}
}

// Conn 返回底层连接(宿主侧关闭/诊断用)。
func (s *Server) Conn() *Conn { return s.conn }

// Serve 注册分发并进入读循环,直到对端关闭。
func (s *Server) Serve() error {
	s.conn.SetRequestHandler(s.handle)
	return s.conn.Serve()
}

// handle 把请求原样交给控制层;错误码由 Conn 统一按 seamerr 映射上线。
func (s *Server) handle(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == control.MethodPluginHealth {
		s.healthMu.RLock()
		helloDone := s.helloDone
		s.healthMu.RUnlock()
		if !helloDone {
			return nil, seamerr.New(seamerr.ErrAuth, "control-rpc", "请先完成 hello 握手", false)
		}
		return s.handleHealth(params)
	}
	if s.ctl == nil {
		return nil, seamerr.Unimplemented("control-rpc", "没有控制层实现")
	}
	res, err := s.ctl.Invoke(ctx, method, params)
	if method == control.MethodHello && err == nil {
		s.healthMu.Lock()
		s.helloDone = true
		s.healthMu.Unlock()
	}
	return res, err
}

// BindUpdates 订阅 control/update 并转发成线事件(零映射:载荷就是 control.Update)。
func (s *Server) BindUpdates(root contract.Context) contract.Dispose {
	if root == nil {
		return func(context.Context) error { return nil }
	}
	return root.On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		if u, ok := control.CoerceUpdate(args[0]); ok {
			_ = s.conn.Emit(EventUpdate, u)
		}
		return nil, nil
	})
}

// BindApproval 把控制端点注册成 approval 审批人:审批请求以反向
// session.permission 请求发回宿主,由宿主弹窗决定。
func (s *Server) BindApproval(root contract.Context) (contract.Dispose, error) {
	reg, err := contract.Service[*approval.Registry](root, "approval")
	if err != nil {
		return nil, fmt.Errorf("control-rpc: 没有 approval 服务: %w", err)
	}
	return reg.Register(&approver{conn: s.conn})
}

type approver struct{ conn *Conn }

// Name 是审批人名字;control.PermissionRequest.Backend 用它定向。
func (a *approver) Name() string { return ApproverName }

// Approve 把 approval.Request 映射成 control.PermissionRequest 发回宿主。
//
// 失败一律按拒绝处理(fail-closed):连接断了、宿主取消、选项不认识都不放行。
func (a *approver) Approve(ctx context.Context, req approval.Request) (approval.Decision, error) {
	sessionID := ""
	if v, ok := req.Details["sessionId"]; ok {
		sessionID, _ = v.(string)
	}
	pr := control.PermissionRequest{
		SessionID:  sessionID,
		Tool:       req.Op,
		ToolCallID: req.ID,
		Backend:    ApproverName,
		Title:      req.Source + ": " + req.Target,
		Detail:     req.Reason,
		Options:    defaultPermissionOptions,
	}
	out, err := a.conn.Request(ctx, control.MethodSessionPermission, pr)
	if err != nil {
		return approval.Decision{Allow: false, Reason: err.Error(), Approver: ApproverName}, err
	}
	var dec control.PermissionDecision
	if err := json.Unmarshal(out, &dec); err != nil {
		return approval.Decision{Allow: false, Reason: "权限响应非法: " + err.Error(), Approver: ApproverName},
			seamerr.New(seamerr.ErrInvalid, "control-rpc", "session.permission 响应非法", false)
	}
	if dec.Cancelled {
		return approval.Decision{Allow: false, Reason: "宿主取消了权限请求", Approver: ApproverName}, nil
	}
	// 只认自己发过的选项;按 Kind 判定放行,不靠文案猜。
	for _, o := range defaultPermissionOptions {
		if o.ID == dec.OptionID {
			return approval.Decision{
				Allow: strings.HasPrefix(o.Kind, "allow"), Reason: o.ID, Approver: ApproverName,
			}, nil
		}
	}
	return approval.Decision{Allow: false, Reason: "未知权限选项: " + dec.OptionID, Approver: ApproverName}, nil
}
