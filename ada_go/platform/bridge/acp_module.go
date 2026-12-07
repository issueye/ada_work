package bridge

// ada:acp 的宿主实现:ACP client 的反向能力(读文件 / 写文件 / 终端)。
//
// ACP 的会话 id 就是父会话 id;能力未声明时宿主直接拒绝,不把「客户端不支持」
// 变成静默失败。终端生命周期:创建 → 等待 → 读取输出 → 释放,超时/失败时补一次 kill。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	acp "github.com/issueye/ada_go_v2/plugins/seam/acp"
	tools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

const (
	acpDefaultTimeout = 120 * time.Second
	acpMaxTimeout     = 600 * time.Second
)

// acpInvokeHeartbeat 是扩展调用阻塞期间的进度心跳间隔。
// 测试可以调小它;生产固定 20 秒,小于宿主的 2 分钟空闲超时。
var acpInvokeHeartbeat = 20 * time.Second

// acpRunSpec 是 ada:acp.run 的参数。
type acpRunSpec struct {
	Command         string            `json:"command"`
	Args            []string          `json:"args,omitempty"`
	Cwd             string            `json:"cwd,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	TimeoutMs       int64             `json:"timeoutMs,omitempty"`
	OutputByteLimit int               `json:"outputByteLimit,omitempty"`
}

func acpClient(reg *acp.Registry) (acp.Client, error) {
	if reg == nil {
		return nil, fmt.Errorf("ACP client 不可用: 请挂载 seam-acp 与 control-acp")
	}
	return reg.Get()
}

func hostAcpRead(ctx context.Context, reg *acp.Registry, sessionID, path string, line, limit int) (string, error) {
	client, err := acpClient(reg)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", fmt.Errorf("缺少会话上下文(sessionId)")
	}
	if !client.Capabilities().ReadTextFile {
		return "", fmt.Errorf("ACP client 未声明 fs.readTextFile")
	}
	return client.ReadTextFile(ctx, sessionID, path, line, limit)
}

func hostAcpWrite(ctx context.Context, reg *acp.Registry, sessionID, path, content string) (string, error) {
	client, err := acpClient(reg)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", fmt.Errorf("缺少会话上下文(sessionId)")
	}
	if !client.Capabilities().WriteTextFile {
		return "", fmt.Errorf("ACP client 未声明 fs.writeTextFile")
	}
	if err := client.WriteTextFile(ctx, sessionID, path, content); err != nil {
		return "", err
	}
	return fmt.Sprintf("已写入 %s(%d 字节)", path, len(content)), nil
}

func hostAcpCaps(reg *acp.Registry) (string, error) {
	client, err := acpClient(reg)
	if err != nil {
		return "", err
	}
	body, merr := json.Marshal(client.Capabilities())
	if merr != nil {
		return "", fmt.Errorf("ada:acp.caps 编码失败: %w", merr)
	}
	return string(body), nil
}

// hostAcpInvoke 调用 client 声明的扩展方法。
//
// 工具逻辑可以完全留在 TS;这里只补「脚本够不到」的 HostInvoker 通道,
// 并在阻塞期间用当前工具调用发进度心跳,避免 leader 的 2 分钟空闲超时。
func hostAcpInvoke(ctx context.Context, reg *acp.Registry, toolsReg *tools.Registry,
	call tools.CallInfo, hasCall bool, method, paramsJSON, progressText string) (string, error) {
	client, err := acpClient(reg)
	if err != nil {
		return "", err
	}
	if !hasCall || call.SessionID == "" {
		return "", fmt.Errorf("缺少会话上下文(sessionId)")
	}
	inv, ok := client.(acp.HostInvoker)
	if !ok {
		return "", fmt.Errorf("ACP client 不支持扩展调用")
	}
	method = strings.TrimSpace(method)
	if method == "" || !strings.Contains(method, "/") {
		return "", fmt.Errorf("扩展方法名必须带命名空间: %s", method)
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
			interval := acpInvokeHeartbeat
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
	if err := inv.Invoke(ctx, call.SessionID, method, params, &out); err != nil {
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

// hostAcpRun 执行一次终端命令,返回结构化结果(由脚本决定文案与状态)。
func hostAcpRun(ctx context.Context, reg *acp.Registry, sessionID, specJSON string) (string, error) {
	client, err := acpClient(reg)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", fmt.Errorf("缺少会话上下文(sessionId)")
	}
	if !client.Capabilities().Terminal {
		return "", fmt.Errorf("ACP client 未声明 terminal")
	}
	var spec acpRunSpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return "", fmt.Errorf("终端参数不是合法 JSON: %w", err)
	}
	spec.Command = strings.TrimSpace(spec.Command)
	if spec.Command == "" {
		return "", fmt.Errorf("command 不能为空")
	}
	timeout := time.Duration(spec.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = acpDefaultTimeout
	}
	if timeout > acpMaxTimeout {
		timeout = acpMaxTimeout
	}
	term, err := client.CreateTerminal(ctx, sessionID, acp.TerminalRequest{
		Command: spec.Command, Args: spec.Args, Cwd: spec.Cwd,
		Env: spec.Env, OutputByteLimit: spec.OutputByteLimit,
	})
	if err != nil {
		return "", fmt.Errorf("创建终端失败: %w", err)
	}
	// 调用方取消后仍要释放终端,所以清理用脱离取消的 ctx。
	cleanup := context.WithoutCancel(ctx)
	defer func() { _ = client.ReleaseTerminal(cleanup, sessionID, term) }()

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	status, waitErr := client.WaitForExit(runCtx, sessionID, term)
	if waitErr != nil {
		_ = client.KillTerminal(cleanup, sessionID, term)
		out, _ := client.TerminalOutput(cleanup, sessionID, term)
		payload := map[string]any{
			"status": "failed", "output": out.Output, "truncated": out.Truncated,
			"timedOut": runCtx.Err() == context.DeadlineExceeded, "error": waitErr.Error(),
		}
		return marshalACP(payload)
	}
	out, oerr := client.TerminalOutput(ctx, sessionID, term)
	if oerr != nil {
		return "", fmt.Errorf("读取终端输出失败: %w", oerr)
	}
	payload := map[string]any{"status": "exited", "output": out.Output, "truncated": out.Truncated}
	if status.ExitCode != nil {
		payload["exitCode"] = *status.ExitCode
	}
	if status.Signal != nil {
		payload["signal"] = *status.Signal
	}
	return marshalACP(payload)
}

func marshalACP(v map[string]any) (string, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("ada:acp 输出编码失败: %w", err)
	}
	return string(body), nil
}
