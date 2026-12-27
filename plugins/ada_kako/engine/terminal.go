package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	gopty "github.com/aymanbagabas/go-pty"
)

// pty-console 是桌面侧全栈插件：独立窗口画 UI，plugin.ts 暴露 pty_* 工具。
// 多个 PTY 会话由宿主统一管理；插件不能直接 exec，避免绕过宿主审批。
const (
	terminalPluginID = "pty-console"
	terminalEvent    = "terminal"

	// terminalCols/Rows 是 ConPTY 初始窗口大小；界面拿到窗口尺寸后会经
	// pty.resize 按等宽字宽估算列行并跟随调整，这里只是首帧前的默认值。
	terminalCols = 100
	terminalRows = 30

	terminalInputLimit = 256 << 10
	terminalReadLimit  = 128 << 10
	terminalOutputCap  = 192 << 10
	terminalReadWait   = 20 * time.Second
)

// TerminalState 是 pty-console 插件可读的控制台状态。没有活动会话时返回零值。
type TerminalState struct {
	ID       int    `json:"id,omitempty"`
	Kind     string `json:"kind,omitempty"` // local | ssh
	Title    string `json:"title,omitempty"`
	Running  bool   `json:"running"`
	PID      int    `json:"pid,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Shell    string `json:"shell,omitempty"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	Error    string `json:"error,omitempty"`
	// Output 只由 terminal.read 返回：它是该会话上次读取后尚未取走的输出。
	Output string `json:"output,omitempty"`
	// Transcript 是 terminal.snapshot 返回的最近输出，供重新打开窗口/切换标签回放。
	Transcript string `json:"transcript,omitempty"`
}

// TerminalEvent 是宿主推给 pty-console 的会话事件；ID 与 TerminalState.ID
// 对应。所有会话共用这个广播，插件必须按 ID 路由，不能只跟一个「当前」ID。
type TerminalEvent struct {
	Kind     string `json:"kind"` // output=输出；exit=退出；open=新建；closed=显式关闭
	ID       int    `json:"id"`
	Text     string `json:"text,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Backend 是 PTY 会话后端的共同接口:只保留通用通道——方法清单、原始 JSON
// 转发与整体关闭。类型化调用(Open/Read/Write/…)不再进接口,宿主一律经
// Invoke 按 hello.methods 清单调用;默认进程内管理器用于单元测试,桌面入口
// 用 terminalClient 经独立 ada_kako 进程的项目 RPC 转发同一组调用。
type Backend interface {
	Methods() []MethodInfo
	Invoke(method string, params json.RawMessage) (json.RawMessage, error)
	CloseAll()
}

// Manager 管理桌面进程里的多个交互式 PTY。会话用自增 ID 区分，
// 每个标签/工具调用可各自运行，互不抢占；仅显式关闭或宿主退出时回收。
type Manager struct {
	mu       sync.Mutex
	notify   func(TerminalEvent)
	nextID   int
	sessions map[int]*terminalSession
}

// Pty 是本地 go-pty 与 SSH session 的共同读写/窗口尺寸接口。
type Pty interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Resize(cols, rows int) error
	Close() error
}

type terminalSession struct {
	id       int
	pty      Pty
	cmd      *gopty.Cmd
	kind     string
	title    string
	pid      int
	waitExit func() (int, string)
	cwd      string
	shell    string
	cols     int
	rows     int
	running  bool
	exit     int
	err      string

	writeMu    sync.Mutex
	closeOnce  sync.Once
	readDone   chan struct{}
	readNotify chan struct{}
	pending    string
	pendingCut bool
	transcript string
}

func newManager(notify func(TerminalEvent)) *Manager {
	return &Manager{notify: notify, sessions: map[int]*terminalSession{}}
}

// NewManager 创建 PTY/SSH 会话管理器；notify 用于把 output/exit/open/closed
// 事件推给当前进程的 RPC 事件桥。
func NewManager(notify func(TerminalEvent)) *Manager { return newManager(notify) }

type OpenInput struct {
	Cwd string `json:"cwd,omitempty"`
}

type IDInput struct {
	ID int `json:"id"`
}

type WriteInput struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

type ReadInput struct {
	ID     int `json:"id"`
	WaitMs int `json:"waitMs"`
}

type ResizeInput struct {
	ID   int `json:"id"`
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// open 在 cwd 启动一个新的 PTY shell；已有会话不受影响，可以同时运行多个。
func (m *Manager) Open(cwd string) (TerminalState, error) {
	cwd = filepath.Clean(strings.TrimSpace(cwd))
	if cwd == "" || cwd == "." {
		return TerminalState{}, errors.New("当前会话没有绑定工作区目录")
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return TerminalState{}, fmt.Errorf("工作区目录不可用: %s", cwd)
	}
	shell, args, err := terminalShell()
	if err != nil {
		return TerminalState{}, err
	}
	m.mu.Lock()
	if m.sessions == nil {
		m.sessions = map[int]*terminalSession{}
	}
	// 新进程的启动和会话登记在同一把锁内完成：打开请求可能来自并发的
	// 工具调用，必须拿到的 ID 唯一且注册原子。
	term, err := gopty.New()
	if err != nil {
		m.mu.Unlock()
		return TerminalState{}, fmt.Errorf("创建 PTY 失败: %w", err)
	}
	cmd := term.Command(shell, args...)
	cmd.Dir = cwd
	cmd.Env = terminalEnv()
	if err := term.Resize(terminalCols, terminalRows); err != nil {
		_ = term.Close()
		m.mu.Unlock()
		return TerminalState{}, fmt.Errorf("设置 PTY 尺寸失败: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = term.Close()
		m.mu.Unlock()
		return TerminalState{}, fmt.Errorf("启动终端失败: %w", err)
	}
	m.nextID++
	s := &terminalSession{
		id: m.nextID, pty: term, cmd: cmd, kind: "local", pid: cmd.Process.Pid,
		waitExit: func() (int, string) {
			err := cmd.Wait()
			code := 0
			if cmd.ProcessState != nil {
				code = cmd.ProcessState.ExitCode()
			}
			msg := ""
			if err != nil {
				var ee *exec.ExitError
				if !errors.As(err, &ee) {
					msg = err.Error()
				}
			}
			return code, msg
		}, cwd: cwd, shell: shell,
		cols: terminalCols, rows: terminalRows, running: true,
		readDone: make(chan struct{}), readNotify: make(chan struct{}, 1),
	}
	m.sessions[s.id] = s
	st := m.stateLocked(s)
	m.mu.Unlock()

	go m.readLoop(s)
	go m.waitLoop(s)
	if m.notify != nil {
		m.notify(TerminalEvent{Kind: "open", ID: st.ID})
	}
	return st, nil
}

// write 把输入（包括 Enter、Ctrl+C 等控制字节）写入指定 PTY 会话。
func (m *Manager) Write(id int, text string) error {
	if len(text) > terminalInputLimit {
		return fmt.Errorf("单次终端输入过长（上限 %d 字节）", terminalInputLimit)
	}
	m.mu.Lock()
	s := m.sessions[id]
	if s == nil {
		m.mu.Unlock()
		return fmt.Errorf("PTY 会话 #%d 不存在或已关闭", id)
	}
	if !s.running {
		m.mu.Unlock()
		return errors.New("终端没有运行，请先重新打开或重启")
	}
	m.mu.Unlock()
	s.writeMu.Lock()
	_, err := s.pty.Write([]byte(text))
	s.writeMu.Unlock()
	if err != nil {
		return fmt.Errorf("写入终端失败: %w", err)
	}
	return nil
}

// read 返回指定会话上次读取后尚未取走的输出；没有输出时最多等 wait 毫秒，有输出
// 或进程退出的通知会立即唤醒。这段等待不是轮询：readLoop/waitLoop 会向
// readNotify 发一次非阻塞信号。
// Read 的等待尊重 ctx：取消时立即返回 ctx.Err()，不取走 pending 输出
// （下一次 Read 仍能读到），也不消费 readNotify 之外的状态。
func (m *Manager) Read(ctx context.Context, id int, wait time.Duration) (TerminalState, error) {
	if wait < 0 {
		wait = 0
	}
	if wait > terminalReadWait {
		wait = terminalReadWait
	}
	m.mu.Lock()
	s := m.sessions[id]
	if s == nil {
		m.mu.Unlock()
		return TerminalState{}, fmt.Errorf("PTY 会话 #%d 不存在或已关闭", id)
	}
	st := m.stateLocked(s)
	if s.pending != "" {
		st.Output = s.takePendingLocked()
		s.drainReadNotify()
		m.mu.Unlock()
		return st, nil
	}
	if !s.running || wait == 0 {
		m.mu.Unlock()
		return st, nil
	}
	m.mu.Unlock()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return TerminalState{}, ctx.Err()
	case <-s.readNotify:
	case <-timer.C:
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.sessions[s.id] != s {
			return TerminalState{}, fmt.Errorf("PTY 会话 #%d 已关闭", id)
		}
		return m.stateLocked(s), nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[s.id] != s {
		return TerminalState{}, fmt.Errorf("PTY 会话 #%d 已关闭", id)
	}
	st = m.stateLocked(s)
	if s.pending != "" {
		st.Output = s.takePendingLocked()
		s.drainReadNotify()
	}
	return st, nil
}

func (s *terminalSession) drainReadNotify() {
	for {
		select {
		case <-s.readNotify:
		default:
			return
		}
	}
}

func (s *terminalSession) takePendingLocked() string {
	out := s.pending
	if s.pendingCut {
		out = "……（更早的输出过长，已省略，仅保留尾部）\n" + out
	}
	s.pending = ""
	s.pendingCut = false
	return out
}

// trimTerminalTail 保留尾部并尽量从换行后开始，避免截断一行中的 UTF-8 字符。
func trimTerminalTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := len(s) - limit
	if i := strings.IndexByte(s[cut:], '\n'); i >= 0 {
		cut += i + 1
	}
	// 没有换行可对齐时至少退到 rune 边界，不把半个汉字留给回放。
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}

// splitUTF8Tail 把一块输出切成「完整 UTF-8 前缀 + 可能被分片切断的尾巴」。
// readLoop 按 4KiB 读，汉字/emoji 正好压在边界上时若直接 string() 转 JSON，
// 半个字符会被替换成 U+FFFD 且无法恢复；尾巴留到下一片拼接。
func splitUTF8Tail(b []byte) (head, tail []byte) {
	if len(b) == 0 || utf8.Valid(b) {
		return b, nil
	}
	// 只回看最后 3 字节：一个 rune 最多 4 字节，尾巴至多缺 3 字节。
	for i := 1; i <= 3 && i <= len(b); i++ {
		if utf8.FullRune(b[len(b)-i:]) {
			continue
		}
		// 尾部是不完整序列；它之前若整体合法就切在这里。
		if utf8.Valid(b[:len(b)-i]) {
			return b[:len(b)-i], b[len(b)-i:]
		}
	}
	return b, nil
}

// list 返回所有现存 PTY 会话的摘要（不含回放 transcript）；顺序稳定按 ID。
func (m *Manager) List() []TerminalState {
	m.mu.Lock()
	out := make([]TerminalState, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, m.stateLocked(s))
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// snapshot 返回会话状态和可回放的最近输出，用于打开窗口或切换标签。
func (m *Manager) Snapshot(id int) (TerminalState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return TerminalState{}, fmt.Errorf("PTY 会话 #%d 不存在或已关闭", id)
	}
	st := m.stateLocked(s)
	st.Transcript = s.transcript
	return st, nil
}

// clearTranscript 只清界面回放缓冲，不清未读输出（agent 的 pty_read 不丢数据）。
func (m *Manager) ClearTranscript(id int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return fmt.Errorf("PTY 会话 #%d 不存在或已关闭", id)
	}
	s.transcript = ""
	return nil
}

// resize 调整指定 PTY 会话的列数与行数。
func (m *Manager) Resize(id, cols, rows int) error {
	if cols < 20 || cols > 400 || rows < 5 || rows > 200 {
		return fmt.Errorf("终端尺寸非法: %d×%d", cols, rows)
	}
	m.mu.Lock()
	s := m.sessions[id]
	if s == nil {
		m.mu.Unlock()
		return fmt.Errorf("PTY 会话 #%d 不存在或已关闭", id)
	}
	if !s.running {
		m.mu.Unlock()
		return errors.New("终端没有运行")
	}
	err := s.pty.Resize(cols, rows)
	if err == nil {
		s.cols, s.rows = cols, rows
	}
	m.mu.Unlock()
	if err != nil {
		return fmt.Errorf("调整终端尺寸失败: %w", err)
	}
	return nil
}

// close 结束指定 PTY 并从会话表移除；其他会话继续运行。显式关闭后，旧读取
// goroutine 的事件因查不到会话而丢弃，并广播 closed 供窗口移除标签。
func (m *Manager) Close(id int) error {
	m.mu.Lock()
	s := m.sessions[id]
	if s != nil {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if s == nil {
		return fmt.Errorf("PTY 会话 #%d 不存在或已关闭", id)
	}
	s.signalAndTerminate()
	if m.notify != nil {
		m.notify(TerminalEvent{Kind: "closed", ID: id})
	}
	return nil
}

// closeAll 结束全部 PTY，用于停用插件与宿主退出。
func (m *Manager) CloseAll() {
	m.mu.Lock()
	old := m.sessions
	m.sessions = map[int]*terminalSession{}
	m.mu.Unlock()
	for id, s := range old {
		s.signalAndTerminate()
		if m.notify != nil {
			m.notify(TerminalEvent{Kind: "closed", ID: id})
		}
	}
}

func (s *terminalSession) signalAndTerminate() {
	select {
	case s.readNotify <- struct{}{}:
	default:
	}
	s.terminate()
}

func (m *Manager) stateLocked(s *terminalSession) TerminalState {
	if s == nil {
		return TerminalState{}
	}
	st := TerminalState{
		ID: s.id, Kind: s.kind, Title: s.title, Running: s.running, Cwd: s.cwd, Shell: s.shell,
		Cols: s.cols, Rows: s.rows, ExitCode: s.exit, Error: s.err,
	}
	if s.pid > 0 {
		st.PID = s.pid
	}
	return st
}

func (m *Manager) readLoop(s *terminalSession) {
	defer close(s.readDone)
	buf := make([]byte, 4096)
	var carry []byte // 上一片末尾被切断的 UTF-8 尾巴，拼到下一片头部
	for {
		n, err := s.pty.Read(buf)
		if n > 0 || (err != nil && len(carry) > 0) {
			raw := append(carry, buf[:n]...)
			head, tail := splitUTF8Tail(raw)
			if err != nil {
				head, tail = raw, nil // 流结束：残尾原样交付，不再等下一片
			}
			carry = append([]byte(nil), tail...)
			if len(head) > 0 {
				chunk := string(head)
				m.mu.Lock()
				current := m.sessions[s.id] == s
				if current {
					s.pending += chunk
					if len(s.pending) > terminalReadLimit {
						s.pending = trimTerminalTail(s.pending, terminalReadLimit)
						s.pendingCut = true
					}
					s.transcript += chunk
					if len(s.transcript) > terminalOutputCap {
						s.transcript = trimTerminalTail(s.transcript, terminalOutputCap)
					}
				}
				m.mu.Unlock()
				if current && m.notify != nil {
					m.notify(TerminalEvent{Kind: "output", ID: s.id, Text: chunk})
				}
				if current {
					select {
					case s.readNotify <- struct{}{}:
					default:
					}
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (m *Manager) waitLoop(s *terminalSession) {
	code, msg := s.waitExit()
	m.mu.Lock()
	current := m.sessions[s.id] == s
	if current {
		s.running = false
		s.exit = code
		s.err = msg
	}
	m.mu.Unlock()
	// 子进程已经结束；关闭 PTY 会打断仍在等 EOF 的 readLoop。先让读取侧
	// 一帧时间把管道里最后一段输出送完，再唤醒退出通知。
	select {
	case <-s.readDone:
	case <-time.After(20 * time.Millisecond):
	}
	s.terminate()
	select {
	case s.readNotify <- struct{}{}:
	default:
	}
	if current && m.notify != nil {
		m.notify(TerminalEvent{Kind: "exit", ID: s.id, ExitCode: code, Error: msg})
	}
}

func (s *terminalSession) terminate() {
	s.closeOnce.Do(func() {
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		_ = s.pty.Close()
	})
}

// terminalShell 选择当前平台的交互 shell。Windows 优先用系统自带的
// PowerShell（不读用户 profile，避免启动脚本改动工作目录），找不到时退回
// COMSPEC/cmd；其他平台优先用户的 SHELL。
func terminalShell() (string, []string, error) {
	if runtime.GOOS == "windows" {
		if root := strings.TrimSpace(os.Getenv("SystemRoot")); root != "" {
			p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, []string{"-NoLogo", "-NoProfile"}, nil
			}
		}
		if p, err := exec.LookPath("powershell.exe"); err == nil {
			return p, []string{"-NoLogo", "-NoProfile"}, nil
		}
		if p := strings.TrimSpace(os.Getenv("COMSPEC")); p != "" {
			return p, nil, nil
		}
		if p, err := exec.LookPath("cmd.exe"); err == nil {
			return p, nil, nil
		}
		return "", nil, errors.New("找不到可用的 shell（PowerShell 或 cmd.exe）")
	}
	if shell := strings.TrimSpace(os.Getenv("SHELL")); shell != "" {
		return shell, nil, nil
	}
	for _, p := range []string{"/bin/sh", "/bin/bash"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil, nil
		}
	}
	return "", nil, errors.New("找不到可用的 shell")
}

func terminalEnv() []string {
	env := os.Environ()
	if runtime.GOOS != "windows" {
		env = append(env, "TERM=xterm-256color")
	}
	return env
}

func sameTerminalDir(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
