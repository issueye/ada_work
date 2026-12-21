package bot

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"ada_chat/internal/plugins"
)

// SetTerminalHost 让 Supervisor 的 RPC 反向扩展可以访问桌面插件宿主里的
// 共享 PTY 会话表。只能通过 host.invoke("host.pty.*") 调用，模型不能直接
// 触碰插件宿主对象。
func (s *Supervisor) SetTerminalHost(h *plugins.Host) {
	if s == nil {
		return
	}
	s.terminal.Store(h)
}

// handleTerminal 注册桌面宿主的 host.pty 扩展；进程名 ID 是 pty，它是
// pty-console 插件 plugin.ts 暴露给 agent 工具的宿主通道。多会话用 id 区分。
func (s *Supervisor) handleTerminal(r *instance) {
	h := s.terminal.Load()
	if h == nil {
		return
	}
	// 类似 MCP tools/list：注册的方法来自 ada_kako 进程 hello.methods 的接口
	// 清单；ada_chat 不再写死 host.pty.open/list/read/... 的 Handler 表。
	for _, method := range h.TerminalMethods() {
		wireName := method.Name
		rpcName := "host.pty." + strings.TrimPrefix(wireName, "pty.")
		r.rpc.Handle(rpcName, func(_ context.Context, params json.RawMessage) (any, error) {
			return s.rpcTerminalInvoke(r, wireName, params)
		})
	}
}

// rpcTerminalInvoke 只做身份/相对 cwd 的公共校验，随后按 hello.methods 的
// 方法名与原始 JSON 参数转发给独立进程；接口参数语义由 engine 自己定义。
func (s *Supervisor) rpcTerminalInvoke(r *instance, method string, params json.RawMessage) (any, error) {
	if _, err := s.terminalCallSession(r, params); err != nil {
		return nil, err
	}
	h := s.terminal.Load()
	if h == nil {
		return nil, errors.New("桌面终端扩展未就绪")
	}
	if method == "pty.open" {
		var p struct {
			SessionID string `json:"sessionId"`
			Cwd       string `json:"cwd"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, errors.New("host.pty.open 参数非法")
		}
		cwd := strings.TrimSpace(p.Cwd)
		if cwd == "" {
			return nil, errors.New("host.pty.open 需要显式传入 cwd（本地目录；相对路径按当前会话工作区解析）")
		}
		if !filepath.IsAbs(cwd) {
			base, err := s.terminalCallerWorkspace(r, p.SessionID)
			if err != nil {
				return nil, err
			}
			cwd = filepath.Join(base, cwd)
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(params, &obj); err != nil {
			return nil, errors.New("host.pty.open 参数非法")
		}
		raw, _ := json.Marshal(cwd)
		obj["cwd"] = raw
		params, _ = json.Marshal(obj)
	}
	return h.TerminalInvoke(method, params)
}

// terminalCallSession 读取 host.invoke 由桥自动补的 sessionId；身份只能来自
// 这条 RPC 会话，不能由模型参数覆盖。返回的检查只验证会话属于当前进程。
func (s *Supervisor) terminalCallSession(r *instance, params json.RawMessage) (string, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || strings.TrimSpace(p.SessionID) == "" {
		return "", errors.New("terminal 扩展缺少会话上下文")
	}
	if _, err := s.bindingBot(r, p.SessionID); err != nil {
		return "", err
	}
	return p.SessionID, nil
}

func (s *Supervisor) terminalCallerWorkspace(r *instance, sessionID string) (string, error) {
	botID, err := s.bindingBot(r, sessionID)
	if err != nil {
		return "", err
	}
	var cwd string
	if !s.app.OnUI(func() {
		if b := s.app.BotByID(botID); b != nil {
			cwd = s.app.EffectiveWorkspace(b)
		}
	}) {
		return "", errors.New("界面线程未响应")
	}
	if strings.TrimSpace(cwd) == "" {
		return "", errors.New("当前会话没有绑定机器人的工作区")
	}
	return cwd, nil
}

func (s *Supervisor) terminalHost(r *instance, params json.RawMessage) (*plugins.Host, error) {
	if _, err := s.terminalCallSession(r, params); err != nil {
		return nil, err
	}
	h := s.terminal.Load()
	if h == nil {
		return nil, errors.New("桌面终端扩展未就绪")
	}
	return h, nil
}

func (s *Supervisor) rpcTerminalOpen(r *instance, params json.RawMessage) (any, error) {
	sessionID, err := s.terminalCallSession(r, params)
	if err != nil {
		return nil, err
	}
	h := s.terminal.Load()
	if h == nil {
		return nil, errors.New("桌面终端扩展未就绪")
	}
	var in struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, errors.New("host.pty.open 参数非法")
	}
	cwd := strings.TrimSpace(in.Cwd)
	if cwd == "" {
		return nil, errors.New("host.pty.open 需要显式传入 cwd（本地目录；相对路径按当前会话工作区解析）")
	}
	if !filepath.IsAbs(cwd) {
		base, err := s.terminalCallerWorkspace(r, sessionID)
		if err != nil {
			return nil, err
		}
		cwd = filepath.Join(base, cwd)
	}
	return h.TerminalOpenAt(cwd)
}

func (s *Supervisor) rpcTerminalList(r *instance, params json.RawMessage) (any, error) {
	h, err := s.terminalHost(r, params)
	if err != nil {
		return nil, err
	}
	return map[string]any{"sessions": h.TerminalSessions()}, nil
}

func (s *Supervisor) rpcTerminalRead(r *instance, params json.RawMessage) (any, error) {
	h, err := s.terminalHost(r, params)
	if err != nil {
		return nil, err
	}
	var p struct {
		ID     int `json:"id"`
		WaitMs int `json:"waitMs"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("host.pty.read 参数非法")
	}
	if p.ID <= 0 {
		return nil, errors.New("host.pty.read 需要 PTY 会话 id（先用 pty_list / pty_open 取得）")
	}
	if p.WaitMs < 0 {
		p.WaitMs = 0
	}
	if p.WaitMs > 20000 {
		p.WaitMs = 20000
	}
	return h.TerminalRead(p.ID, p.WaitMs)
}

func (s *Supervisor) rpcTerminalWrite(r *instance, params json.RawMessage) (any, error) {
	h, err := s.terminalHost(r, params)
	if err != nil {
		return nil, err
	}
	var p struct {
		ID   int    `json:"id"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("host.pty.write 参数非法")
	}
	if p.ID <= 0 {
		return nil, errors.New("host.pty.write 需要 PTY 会话 id")
	}
	return nil, h.TerminalWrite(p.ID, p.Text)
}

func (s *Supervisor) rpcTerminalResize(r *instance, params json.RawMessage) (any, error) {
	h, err := s.terminalHost(r, params)
	if err != nil {
		return nil, err
	}
	var p struct {
		ID   int `json:"id"`
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("host.pty.resize 参数非法")
	}
	if p.ID <= 0 {
		return nil, errors.New("host.pty.resize 需要 PTY 会话 id")
	}
	if err := h.TerminalResize(p.ID, p.Cols, p.Rows); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": p.ID, "cols": p.Cols, "rows": p.Rows}, nil
}

func (s *Supervisor) rpcTerminalClose(r *instance, params json.RawMessage) (any, error) {
	h, err := s.terminalHost(r, params)
	if err != nil {
		return nil, err
	}
	var p struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("host.pty.close 参数非法")
	}
	if p.ID <= 0 {
		return nil, errors.New("host.pty.close 需要 PTY 会话 id")
	}
	if err := h.TerminalClose(p.ID); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": p.ID}, nil
}
