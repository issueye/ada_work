// Package hostmod 是 ada:host 的贡献者:shim 与方法实现随 seam/host
// 一起维护,bridge 不再认识 host 命名空间。住 seam 的子包是为了守住
// 「seam 包只放类型/错误/事件名」(AGENTS §5.1)。实例无状态:
// 反向能力注册表在调用时经 CallInfo.Services 查,扩展调用的进度
// 心跳按次起停。
//
// 术语说明:JS 模块名仍是 ada:host,背后服务是 seam/host(ADR 0026);
// terminal/run 已删除,不再提供。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	tools "github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_jsrt/pluginhost"
	"github.com/issueye/ada_plugin"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:host 的宿主模块贡献。host 服务缺席时模块
// 不进模块表(静态 import 失败),与迁移前一致。
func HostModule() pluginhost.HostModule {
	return hostmod.Stateless("host", `const host = globalThis.__adaHost;
export function read(path, line, limit) { return JSON.parse(host.dispatch("host", "read", JSON.stringify({ path: String(path), line: Number(line) || 0, limit: Number(limit) || 0 }))).value; }
export function write(path, content) { return JSON.parse(host.dispatch("host", "write", JSON.stringify({ path: String(path), content: String(content) }))).value; }
export function caps() { return JSON.parse(host.dispatch("host", "caps", "{}")); }
export function invoke(method, params, options) { return JSON.parse(host.dispatch("host", "invoke", JSON.stringify({ method: String(method), params: params === undefined ? {} : params, progress: options && options.progress ? String(options.progress) : "" }))); }
`, call,
		hostmod.RequireService[*seamhost.Registry](seamhost.ServiceName))
}

// identitySessionID 解析宿主反向调用的身份会话:子代理会话继承
// 根会话的机器人绑定(search_code/memory 等按根会话认机器人),
// 否则宿主只登记了主会话绑定,子会话一律「没有绑定机器人」。
// 只认 ctx 里与调用会话一致的当前会话 meta,脚本改不了归属。
func identitySessionID(ctx context.Context, sessionID string) string {
	if sess, ok := session.FromContext(ctx); ok && sess != nil && sess.ID() == sessionID {
		return sess.Meta().HostIdentityID(sessionID)
	}
	return sessionID
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	reg, _ := hostmod.Service[*seamhost.Registry](info, seamhost.ServiceName)
	toolsReg, _ := hostmod.Service[*tools.Registry](info, "tools")
	identity := identitySessionID(ctx, info.SessionID)
	switch method {
	case "read":
		var req struct {
			Path  string `json:"path"`
			Line  int    `json:"line"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("host.read 的参数不是合法 JSON: %w", err)
		}
		out, err := hostRPCRead(ctx, reg, identity, req.Path, req.Line, req.Limit)
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Value string `json:"value"`
		}{Value: out})
	case "write":
		var req struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("host.write 的参数不是合法 JSON: %w", err)
		}
		out, err := hostRPCWrite(ctx, reg, identity, req.Path, req.Content)
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Value string `json:"value"`
		}{Value: out})
	case "caps":
		out, err := hostRPCCaps(reg)
		return []byte(out), err
	case "invoke":
		var req struct {
			Method   string          `json:"method"`
			Params   json.RawMessage `json:"params"`
			Progress string          `json:"progress"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("host.invoke 的参数不是合法 JSON: %w", err)
		}
		// 方法级授权:清单 hostMethods 未声明的方法直接拒绝,含内置
		// 插件一律如此——声明 host:["host"] 只开放 ada:host 入口,
		// 不等于可调全部反向方法。直调 dispatch 同样走这里。
		if method := strings.TrimSpace(req.Method); !ada_plugin.HostMethodAllowed(info.HostMethods, method) {
			return nil, seamhost.Denied(fmt.Sprintf(
				"插件 %s 未在清单 hostMethods 声明反向方法 %q,拒绝调用(已声明: %s)",
				info.PluginID, method, declaredOrNone(info.HostMethods)))
		}
		// 外层工具调用坐标经 CallInfo 机制字段重建(心跳归因)。
		hasCall := info.CallAttrs != nil
		cur := tools.CallInfo{
			ID: info.CallID, SessionID: info.SessionID,
			TurnID: info.CallAttrs["turnId"], StepID: info.CallAttrs["stepId"],
		}
		out, err := hostRPCInvoke(ctx, reg, toolsReg, cur, hasCall, identity, req.Method, string(req.Params), req.Progress)
		return []byte(out), err
	default:
		return nil, fmt.Errorf("ada:host 没有方法 %q", method)
	}
}

// rpcInvokeHeartbeat 是扩展调用阻塞期间的进度心跳间隔。
// 测试可以调小它;生产固定 20 秒,小于宿主的 2 分钟空闲超时。
var rpcInvokeHeartbeat = 20 * time.Second

func hostClient(reg *seamhost.Registry) (seamhost.Client, error) {
	if reg == nil {
		return nil, fmt.Errorf("host 反向能力不可用: 请挂载 seam-host")
	}
	return reg.Get()
}

func hostRPCRead(ctx context.Context, reg *seamhost.Registry, sessionID, path string, line, limit int) (string, error) {
	client, err := hostClient(reg)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", fmt.Errorf("缺少会话上下文(sessionId)")
	}
	if !client.Capabilities().ReadTextFile {
		return "", fmt.Errorf("宿主未声明 fs.read")
	}
	return client.ReadTextFile(ctx, sessionID, path, line, limit)
}

func hostRPCWrite(ctx context.Context, reg *seamhost.Registry, sessionID, path, content string) (string, error) {
	client, err := hostClient(reg)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", fmt.Errorf("缺少会话上下文(sessionId)")
	}
	if !client.Capabilities().WriteTextFile {
		return "", fmt.Errorf("宿主未声明 fs.write")
	}
	if err := client.WriteTextFile(ctx, sessionID, path, content); err != nil {
		return "", err
	}
	return fmt.Sprintf("已写入 %s(%d 字节)", path, len(content)), nil
}

func hostRPCCaps(reg *seamhost.Registry) (string, error) {
	client, err := hostClient(reg)
	if err != nil {
		return "", err
	}
	body, merr := json.Marshal(client.Capabilities())
	if merr != nil {
		return "", fmt.Errorf("ada:host.caps 编码失败: %w", merr)
	}
	return string(body), nil
}

// hostRPCInvoke 调用宿主扩展方法。
//
// 工具逻辑可以完全留在 TS;这里只补「脚本够不到」的 HostInvoker 通道,
// 并在阻塞期间用当前工具调用发进度心跳,避免 leader 的 2 分钟空闲超时。
//
// sessionID 由调用方给出:工具调用取 CallInfo,llm/request 等没有工具调用的
// 场景取 ctx 上的会话(agent-loop 用 session.WithSession 挂上去)。它不信任
// 脚本传入的 sessionId,脚本也不能借参数覆盖归属。
func hostRPCInvoke(ctx context.Context, reg *seamhost.Registry, toolsReg *tools.Registry,
	call tools.CallInfo, hasCall bool, sessionID, method, paramsJSON, progressText string) (string, error) {
	client, err := hostClient(reg)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", fmt.Errorf("缺少会话上下文(sessionId)")
	}
	inv, ok := client.(seamhost.HostInvoker)
	if !ok {
		return "", fmt.Errorf("宿主不支持扩展调用")
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return "", fmt.Errorf("扩展方法名不能为空")
	}
	var params map[string]any
	if strings.TrimSpace(paramsJSON) != "" {
		if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
			return "", fmt.Errorf("扩展参数不是合法 JSON 对象: %w", err)
		}
	}
	if params == nil {
		params = map[string]any{}
	}
	if _, bad := params["sessionId"]; bad {
		return "", fmt.Errorf("扩展参数不能自带 sessionId")
	}

	if hasCall && toolsReg != nil && call.ID != "" {
		text := strings.TrimSpace(progressText)
		if text == "" {
			text = "等待宿主扩展 " + method + "…"
		}
		done := make(chan struct{})
		go func() {
			interval := rpcInvokeHeartbeat
			if interval <= 0 {
				interval = 20 * time.Second
			}
			t := time.NewTicker(interval)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case <-t.C:
					toolsReg.ReportProgress(ctx, call, text, nil)
				}
			}
		}()
		defer close(done)
	}

	var out any
	if err := inv.Invoke(ctx, sessionID, method, params, &out); err != nil {
		return "", err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("扩展结果编码失败: %w", err)
	}
	if len(body) == 0 {
		body = []byte("null")
	}
	return string(body), nil
}

// declaredOrNone 把已声明的反向方法列进拒绝文案,方便作者对照补声明。
func declaredOrNone(declared []string) string {
	if len(declared) == 0 {
		return "(无)"
	}
	return strings.Join(declared, ", ")
}
