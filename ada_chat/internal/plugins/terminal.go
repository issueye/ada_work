package plugins

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	gopty "github.com/aymanbagabas/go-pty"
)

// pty-console 是桌面侧的纯 UI 插件；它只负责画在 drawer.right 里，PTY 的
// 进程、输入与输出全部经宿主服务管理。插件不能直接 exec，避免绕过宿主审批。
const (
	terminalPluginID = "pty-console"
	terminalEvent    = "terminal"

	// terminalCols/Rows 是 ConPTY 初始窗口大小。抽屉暂未提供尺寸反馈，先用
	// 能完整呈现常用命令输出的 100×30；宿主仍暴露 terminal.resize 给界面。
	terminalCols = 100
	terminalRows = 30

	terminalInputLimit = 256 << 10
	terminalReadLimit  = 128 << 10
	terminalReadWait   = 20 * time.Second
)

// TerminalState 是 pty-console 插件可读的控制台状态。没有活动会话时返回零值。
type TerminalState struct {
	ID       int    `json:"id,omitempty"`
	Running  bool   `json:"running"`
	PID      int    `json:"pid,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Shell    string `json:"shell,omitempty"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	Error    string `json:"error,omitempty"`
	// Output 只由 terminal.read 返回：它是上次读取后尚未取走的输出。
	Output string `json:"output,omitempty"`
}

// TerminalEvent 是宿主推给 pty-console 的增量输出或退出通知；ID 与
// TerminalState.ID 对应，插件靠它丢弃已重启旧会话的迟到事件。
type TerminalEvent struct {
	Kind     string `json:"kind"` // output=输出；exit=退出
	ID       int    `json:"id"`
	Text     string `json:"text,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	Error    string `json:"error,omitempty"`
}

// terminalManager 管理桌面进程里的一个交互式 PTY。同一时间只保留一个会话：
// 打开另一个目录时旧会话先被结束，避免多个 shell 抢同一个工作区。
type terminalManager struct {
	mu     sync.Mutex
	notify func(TerminalEvent)
	nextID int
	active *terminalSession
}

type terminalSession struct {
	id      int
	pty     gopty.Pty
	cmd     *gopty.Cmd
	cwd     string
	shell   string
	cols    int
	rows    int
	running bool
	exit    int
	err     string

	writeMu    sync.Mutex
	closeOnce  sync.Once
	readDone   chan struct{}
	readNotify chan struct{}
	pending    string
	pendingCut bool
}

func newTerminalManager(notify func(TerminalEvent)) *terminalManager {
	return &terminalManager{notify: notify}
}

// open 在 cwd 启动一个新的 PTY shell。已有会话仍在同一目录运行时直接复用；
// 目录变化（例如切换了绑定的会话/机器人）会结束旧进程再启动新进程。
func (m *terminalManager) open(cwd string) (TerminalState, error) {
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
	if s := m.active; s != nil && s.running && sameTerminalDir(s.cwd, cwd) {
		st := m.stateLocked(s)
		m.mu.Unlock()
		return st, nil
	}
	old := m.active
	m.active = nil
	if old != nil {
		old.terminate()
	}
	// 新进程的启动和会话登记在同一把锁内完成：打开请求可能来自并发的
	// session 事件，不能两个请求都看到「没有会话」而各起一个 shell。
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
		id: m.nextID, pty: term, cmd: cmd, cwd: cwd, shell: shell,
		cols: terminalCols, rows: terminalRows, running: true,
		readDone: make(chan struct{}), readNotify: make(chan struct{}, 1),
	}
	m.active = s
	st := m.stateLocked(s)
	m.mu.Unlock()

	go m.readLoop(s)
	go m.waitLoop(s)
	return st, nil
}

// write 把用户的输入（包括 Enter、Ctrl+C 等控制字节）写入 PTY。
func (m *terminalManager) write(text string) error {
	if len(text) > terminalInputLimit {
		return fmt.Errorf("单次终端输入过长（上限 %d 字节）", terminalInputLimit)
	}
	m.mu.Lock()
	s := m.active
	if s == nil || !s.running {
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

// read 返回上次读取后尚未取走的输出；没有输出时最多等 wait 毫秒，有输出
// 或进程退出的通知会立即唤醒。这段等待不是轮询：readLoop/waitLoop 会向
// readNotify 发一次非阻塞信号。
func (m *terminalManager) read(wait time.Duration) (TerminalState, error) {
	if wait < 0 {
		wait = 0
	}
	if wait > terminalReadWait {
		wait = terminalReadWait
	}
	m.mu.Lock()
	s := m.active
	if s == nil {
		m.mu.Unlock()
		return TerminalState{}, errors.New("当前没有活动的 PTY 控制台，请先调用 pty_open")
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
	case <-s.readNotify:
	case <-timer.C:
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active != s {
			return TerminalState{}, errors.New("终端已切换，请重新调用 pty_open")
		}
		return m.stateLocked(s), nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != s {
		return TerminalState{}, errors.New("终端已切换，请重新调用 pty_open")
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

// resize 调整 PTY 的列数与行数（界面以后接入实际尺寸时调用）。
func (m *terminalManager) resize(cols, rows int) error {
	if cols < 20 || cols > 400 || rows < 5 || rows > 200 {
		return fmt.Errorf("终端尺寸非法: %d×%d", cols, rows)
	}
	m.mu.Lock()
	s := m.active
	if s == nil || !s.running {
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

// close 立即结束当前 PTY 并清空 active。它是幂等的，用于关抽屉、停用插件和
// 宿主退出；已经交给旧会话的读取 goroutine 会因 active 不匹配丢弃后续事件。
func (m *terminalManager) close() {
	m.mu.Lock()
	s := m.active
	m.active = nil
	m.mu.Unlock()
	if s != nil {
		select {
		case s.readNotify <- struct{}{}:
		default:
		}
		s.terminate()
	}
}

func (m *terminalManager) stateLocked(s *terminalSession) TerminalState {
	if s == nil {
		return TerminalState{}
	}
	st := TerminalState{
		ID: s.id, Running: s.running, Cwd: s.cwd, Shell: s.shell,
		Cols: s.cols, Rows: s.rows, ExitCode: s.exit, Error: s.err,
	}
	if s.cmd != nil && s.cmd.Process != nil {
		st.PID = s.cmd.Process.Pid
	}
	return st
}

func (m *terminalManager) readLoop(s *terminalSession) {
	defer close(s.readDone)
	buf := make([]byte, 4096)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			m.mu.Lock()
			current := m.active == s
			if current {
				s.pending += string(buf[:n])
				if len(s.pending) > terminalReadLimit {
					s.pending = s.pending[len(s.pending)-terminalReadLimit:]
					s.pendingCut = true
				}
			}
			m.mu.Unlock()
			if current && m.notify != nil {
				m.notify(TerminalEvent{Kind: "output", ID: s.id, Text: string(buf[:n])})
			}
			if current {
				select {
				case s.readNotify <- struct{}{}:
				default:
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (m *terminalManager) waitLoop(s *terminalSession) {
	err := s.cmd.Wait()
	code := 0
	if s.cmd.ProcessState != nil {
		code = s.cmd.ProcessState.ExitCode()
	}
	msg := ""
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			msg = err.Error()
		}
	}
	m.mu.Lock()
	current := m.active == s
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

// terminalWorkspace 从最新快照找活动会话对应的有效工作区目录。用 Resolved
// 而不是用户填写的 Workspace：后者可能为空，EffectiveWorkspace 会给家目录兜底，
// 也是机器人进程实际拿到的 cwd。
func (h *Host) terminalWorkspace() string {
	s := h.snapshot()
	for _, se := range s.Sessions {
		if se.ID != s.ActiveID {
			continue
		}
		for _, b := range s.Bots {
			if b.ID == se.BotID {
				if b.Resolved != "" {
					return b.Resolved
				}
				return b.Workspace
			}
		}
	}
	return ""
}

func (h *Host) terminalOpen() (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	cwd := h.terminalWorkspace()
	if cwd == "" {
		h.term.close()
		return TerminalState{}, errors.New("当前会话没有绑定工作区目录，先选择一个机器人的会话")
	}
	st, err := h.term.open(cwd)
	if err != nil {
		h.term.close()
	}
	return st, err
}

// TerminalOpenAt 按指定的工作区目录打开/复用桌面共享的 PTY 控制台，供桌面
// 宿主转发给 agent 的 pty 工具使用；cwd 必须来自会话绑定的有效工作区。
func (h *Host) TerminalOpenAt(cwd string) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	st, err := h.term.open(cwd)
	if err != nil {
		h.term.close()
	}
	return st, err
}

// TerminalRead 读取控制台尚未交给工具的输出（最多等待 waitMs 毫秒）。
func (h *Host) TerminalRead(waitMs int) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.read(time.Duration(waitMs) * time.Millisecond)
}

func (h *Host) terminalWrite(text string) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.write(text)
}

func (h *Host) terminalResize(cols, rows int) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.resize(cols, rows)
}

// TerminalWrite / TerminalResize / TerminalClose 是宿主给 agent 的 pty 工具
// 复用的内部入口；它们与 UI 插件使用同一个控制台会话。
func (h *Host) TerminalWrite(text string) error     { return h.terminalWrite(text) }
func (h *Host) TerminalResize(cols, rows int) error { return h.terminalResize(cols, rows) }
func (h *Host) TerminalClose() error                { return h.terminalClose() }

func (h *Host) terminalClose() error {
	if h != nil && h.term != nil {
		h.term.close()
	}
	return nil
}
