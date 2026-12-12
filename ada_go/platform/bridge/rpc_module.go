package bridge

// ada:host 的宿主实现:宿主反向能力(读文件/写文件/扩展方法调用)。
//
// 术语说明:JS 模块名与回调名仍是 `ada:host` / `RPC*`(ada_jsrt 的宿主接口),
// 但它背后的服务已经从 `seam/rpc` 换成 `seam/host`(ADR 0026);terminal 能力
// 按该 ADR 删除,`ada:host.run` 不再提供。模块名统一改名放到 S5 的收尾提交,
// 这样这一轮只换实现、不动 ada_jsrt 的公开回调。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	tools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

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
