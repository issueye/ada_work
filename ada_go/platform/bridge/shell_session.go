package bridge

// 交互式 shell 会话的 TS 宿主实现(ada:shell.open):走同一条 shell seam,
// 沙箱/guard/审批等装饰器照常生效;每个插件运行时持有自己的会话表,
// 插件卸载时由 closeAll 终止全部子进程。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/shell"
)

type shellSessionManager struct {
	chain    *shell.Chain
	mu       sync.Mutex
	seq      int64
	sessions map[string]shell.Session
	closed   bool
}

func newShellSessionManager(chain *shell.Chain) *shellSessionManager {
	return &shellSessionManager{chain: chain, sessions: map[string]shell.Session{}}
}

type shellSessionOpen struct {
	Program       string            `json:"program"`
	Args          []string          `json:"args"`
	Dir           string            `json:"dir"`
	Env           map[string]string `json:"env"`
	TimeoutMs     int64             `json:"timeoutMs"`
	NoIdleTimeout bool              `json:"noIdleTimeout"`
}

type shellSessionWrite struct {
	ID   string `json:"id"`
	Data string `json:"data"`
}

type shellSessionRead struct {
	ID        string `json:"id"`
	MaxBytes  int    `json:"maxBytes"`
	TimeoutMs int64  `json:"timeoutMs"`
}

type shellSessionWait struct {
	ID        string `json:"id"`
	TimeoutMs int64  `json:"timeoutMs"`
}

// handle 执行一次 ada:shell.open 的会话操作,返回 JSON 文本。
func (m *shellSessionManager) handle(ctx context.Context, op, payloadJSON string) (string, error) {
	switch op {
	case "open":
		var p shellSessionOpen
		if err := json.Unmarshal([]byte(payloadJSON), &p); err != nil {
			return "", fmt.Errorf("shellSession open 参数非法: %w", err)
		}
		if strings.TrimSpace(p.Program) == "" {
			return "", fmt.Errorf("shellSession open 缺少 program")
		}
		if m.chain == nil {
			return "", fmt.Errorf("shell 服务不可用")
		}
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			return "", fmt.Errorf("shellSession 管理器已关闭")
		}
		sh, err := m.chain.Get()
		if err != nil {
			return "", err
		}
		timeout := time.Duration(p.TimeoutMs) * time.Millisecond
		if p.NoIdleTimeout || p.TimeoutMs < 0 {
			timeout = shell.NoIdleTimeout
		}
		sess, err := sh.Open(ctx, shell.Command{
			Program: p.Program, Args: p.Args, Dir: shell.Path(p.Dir), Env: p.Env, Timeout: timeout,
		})
		if err != nil {
			return "", err
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			_ = sess.Kill()
			_ = sess.Close()
			return "", fmt.Errorf("shellSession 管理器已关闭")
		}
		m.seq++
		id := fmt.Sprintf("s%d", m.seq)
		m.sessions[id] = sess
		m.mu.Unlock()
		return jsonText(map[string]string{"id": id})
	case "write":
		var p shellSessionWrite
		if err := json.Unmarshal([]byte(payloadJSON), &p); err != nil {
			return "", fmt.Errorf("shellSession write 参数非法: %w", err)
		}
		sess, err := m.get(p.ID)
		if err != nil {
			return "", err
		}
		// 跨 JSON 边界的单次写上限:正常 MCP/交互输入远小于它,同时避免把
		// 大字符串通过 base64/JSON 塞进 JS 运行时。
		if len(p.Data) > 1<<20 {
			return "", fmt.Errorf("shellSession write 数据超过 1 MiB")
		}
		n, werr := sess.Write(ctx, []byte(p.Data))
		if werr != nil {
			return "", werr
		}
		return jsonText(map[string]any{"written": n})
	case "read":
		var p shellSessionRead
		if err := json.Unmarshal([]byte(payloadJSON), &p); err != nil {
			return "", fmt.Errorf("shellSession read 参数非法: %w", err)
		}
		sess, err := m.get(p.ID)
		if err != nil {
			return "", err
		}
		maxBytes := p.MaxBytes
		if maxBytes <= 0 {
			maxBytes = shell.MaxChunkBytes
		}
		// 单次 Read 的返回会 base64 后跨 JSON:夹在 256 KiB 以内,守住
		// 「大对象不进 JSON 边界」的预算。调用方需要更多就多次 Read。
		if maxBytes > 256<<10 {
			maxBytes = 256 << 10
		}
		rctx, cancel := sessionContext(ctx, p.TimeoutMs)
		defer cancel()
		buf := make([]byte, maxBytes)
		n, rerr := sess.Read(rctx, buf)
		if errors.Is(rerr, io.EOF) {
			return jsonText(map[string]any{"data": "", "eof": true})
		}
		if rerr != nil {
			return "", rerr
		}
		return jsonText(map[string]any{
			"data": base64.StdEncoding.EncodeToString(buf[:n]), "eof": false,
		})
	case "stderr":
		var p shellSessionWrite
		if err := json.Unmarshal([]byte(payloadJSON), &p); err != nil {
			return "", fmt.Errorf("shellSession stderr 参数非法: %w", err)
		}
		sess, err := m.get(p.ID)
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"text": string(sess.Stderr())})
	case "kill":
		var p shellSessionWrite
		if err := json.Unmarshal([]byte(payloadJSON), &p); err != nil {
			return "", fmt.Errorf("shellSession kill 参数非法: %w", err)
		}
		sess, err := m.get(p.ID)
		if err != nil {
			return "", err
		}
		_ = sess.Kill()
		return "{}", nil
	case "close":
		var p shellSessionWrite
		if err := json.Unmarshal([]byte(payloadJSON), &p); err != nil {
			return "", fmt.Errorf("shellSession close 参数非法: %w", err)
		}
		m.mu.Lock()
		sess, ok := m.sessions[p.ID]
		if ok {
			delete(m.sessions, p.ID)
		}
		m.mu.Unlock()
		if ok {
			_ = sess.Kill()
			_ = sess.Close()
		}
		return "{}", nil
	case "wait":
		var p shellSessionWait
		if err := json.Unmarshal([]byte(payloadJSON), &p); err != nil {
			return "", fmt.Errorf("shellSession wait 参数非法: %w", err)
		}
		sess, err := m.get(p.ID)
		if err != nil {
			return "", err
		}
		// wait 是「观察是否已经退出」,超时不能杀掉进程:调用方可能只是想先看一眼,
		// 后面还要继续读输出或让 server 活着。旧实现把超时 ctx 直接交给 Wait,
		// 而 provider 的 Wait 在 ctx 取消时会 Kill,等于把探针变成破坏性操作。
		if p.TimeoutMs > 0 {
			type waitResult struct {
				res shell.Result
				err error
			}
			done := make(chan waitResult, 1)
			// 等待本身不跟随调用 ctx 取消:否则 return 之后 ctx 一取消仍会把进程杀掉。
			go func() {
				res, werr := sess.Wait(context.WithoutCancel(ctx))
				done <- waitResult{res: res, err: werr}
			}()
			timer := time.NewTimer(time.Duration(p.TimeoutMs) * time.Millisecond)
			defer timer.Stop()
			select {
			case out := <-done:
				if out.err != nil {
					return "", out.err
				}
				return jsonText(waitPayload(out.res))
			case <-timer.C:
				return "", shell.Timeout("wait 超时,进程仍在运行", nil)
			case <-ctx.Done():
				return "", seamerr.Wrap(seamerr.ErrCanceled, "shell", "等待会话退出被取消", ctx.Err())
			}
		}
		res, werr := sess.Wait(ctx)
		if werr != nil {
			return "", werr
		}
		return jsonText(waitPayload(res))
	default:
		return "", fmt.Errorf("未知的 shellSession 操作: %s", op)
	}
}

func waitPayload(res shell.Result) map[string]any {
	return map[string]any{
		"exitCode": res.ExitCode, "durationMs": res.Duration.Milliseconds(), "truncated": res.Truncated,
	}
}

func (m *shellSessionManager) get(id string) (shell.Session, error) {
	if strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("shellSession 缺少 id")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[id]
	if !ok {
		return nil, fmt.Errorf("shellSession %q 不存在或已关闭", id)
	}
	return sess, nil
}

// closeAll 终止并释放全部会话(插件卸载/装配失败回滚)。
func (m *shellSessionManager) closeAll() {
	m.mu.Lock()
	m.closed = true
	sessions := m.sessions
	m.sessions = map[string]shell.Session{}
	m.mu.Unlock()
	for _, sess := range sessions {
		_ = sess.Kill()
		_ = sess.Close()
	}
}

func sessionContext(ctx context.Context, timeoutMs int64) (context.Context, context.CancelFunc) {
	if timeoutMs > 0 {
		return context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	}
	return context.WithCancel(ctx)
}

func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
