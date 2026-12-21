package plugins

import (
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

	gopty "github.com/aymanbagabas/go-pty"
)

// pty-console 是桌面侧全栈插件：独立窗口画 UI，plugin.ts 暴露 pty_* 工具。
// 多个 PTY 会话由宿主统一管理；插件不能直接 exec，避免绕过宿主审批。
const (
	terminalPluginID = "pty-console"
	terminalEvent    = "terminal"

	// terminalCols/Rows 是 ConPTY 初始窗口大小。抽屉暂未提供尺寸反馈，先用
	// 能完整呈现常用命令输出的 100×30；宿主仍暴露 terminal.resize 给界面。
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

// terminalBackend 是 PTY 会话后端的共同接口：默认进程内管理器用于单元测试，
// 桌面入口用 terminalClient 经独立 ada_pty 进程的项目 RPC 转发同一组调用。
type terminalBackend interface {
	open(cwd string) (TerminalState, error)
	list() []TerminalState
	snapshot(id int) (TerminalState, error)
	read(id int, wait time.Duration) (TerminalState, error)
	write(id int, text string) error
	resize(id, cols, rows int) error
	close(id int) error
	clearTranscript(id int) error
	closeAll()
	openSSH(in terminalSSHInput) (TerminalState, error)
	sftpList(id int, path string) (SftpListResult, error)
	sftpRead(id int, path string) (string, error)
	sftpWrite(id int, path, text string) error
}

// terminalManager 管理桌面进程里的多个交互式 PTY。会话用自增 ID 区分，
// 每个标签/工具调用可各自运行，互不抢占；仅显式关闭或宿主退出时回收。
type terminalManager struct {
	mu       sync.Mutex
	notify   func(TerminalEvent)
	nextID   int
	sessions map[int]*terminalSession
}

// terminalPty 是本地 go-pty 与 SSH session 的共同读写/窗口尺寸接口。
type terminalPty interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Resize(cols, rows int) error
	Close() error
}

type terminalSession struct {
	id       int
	pty      terminalPty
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

func newTerminalManager(notify func(TerminalEvent)) *terminalManager {
	return &terminalManager{notify: notify, sessions: map[int]*terminalSession{}}
}

// open 在 cwd 启动一个新的 PTY shell；已有会话不受影响，可以同时运行多个。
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
func (m *terminalManager) write(id int, text string) error {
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
func (m *terminalManager) read(id int, wait time.Duration) (TerminalState, error) {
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
	return s[cut:]
}

// list 返回所有现存 PTY 会话的摘要（不含回放 transcript）；顺序稳定按 ID。
func (m *terminalManager) list() []TerminalState {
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
func (m *terminalManager) snapshot(id int) (TerminalState, error) {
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
func (m *terminalManager) clearTranscript(id int) error {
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
func (m *terminalManager) resize(id, cols, rows int) error {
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
func (m *terminalManager) close(id int) error {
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
func (m *terminalManager) closeAll() {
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

func (m *terminalManager) stateLocked(s *terminalSession) TerminalState {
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

func (m *terminalManager) readLoop(s *terminalSession) {
	defer close(s.readDone)
	buf := make([]byte, 4096)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			m.mu.Lock()
			current := m.sessions[s.id] == s
			if current {
				chunk := string(buf[:n])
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

type terminalOpenInput struct {
	Cwd string `json:"cwd,omitempty"`
}

type terminalIDInput struct {
	ID int `json:"id"`
}

type terminalWriteInput struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

type terminalReadInput struct {
	ID     int `json:"id"`
	WaitMs int `json:"waitMs"`
}

type terminalResizeInput struct {
	ID   int `json:"id"`
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// terminalOpen 是 host.pty.open：每次新建一个会话；不传 cwd 时默认当前
// 活动会话绑定的机器人工作区。UI 的「重启」用当前标签的 cwd 调它。
func (h *Host) terminalOpen(in terminalOpenInput) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	cwd := strings.TrimSpace(in.Cwd)
	if cwd == "" {
		return TerminalState{}, errors.New("host.pty.open 需要显式传入 cwd（目录）")
	}
	return h.TerminalOpenAt(cwd)
}

func (h *Host) terminalList() []TerminalState {
	if h == nil || h.term == nil {
		return []TerminalState{}
	}
	return h.term.list()
}

func (h *Host) terminalSnapshot(in terminalIDInput) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.snapshot(in.ID)
}

func (h *Host) terminalRead(in terminalReadInput) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.read(in.ID, time.Duration(in.WaitMs)*time.Millisecond)
}

func (h *Host) terminalWrite(in terminalWriteInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.write(in.ID, in.Text)
}

func (h *Host) terminalResize(in terminalResizeInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.resize(in.ID, in.Cols, in.Rows)
}

func (h *Host) terminalClose(in terminalIDInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.close(in.ID)
}

func (h *Host) terminalClear(in terminalIDInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.clearTranscript(in.ID)
}

func (h *Host) terminalSSHOpen(in terminalSSHInput) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.openSSH(in)
}

func (h *Host) terminalSFTPList(in sftpPathInput) (SftpListResult, error) {
	if h == nil || h.term == nil {
		return SftpListResult{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.sftpList(in.ID, in.Path)
}

func (h *Host) terminalSFTPRead(in sftpPathInput) (string, error) {
	if h == nil || h.term == nil {
		return "", errors.New("PTY 宿主服务未就绪")
	}
	return h.term.sftpRead(in.ID, in.Path)
}

func (h *Host) terminalSFTPWrite(in sftpWriteInput) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.sftpWrite(in.ID, in.Path, in.Text)
}

// TerminalOpenAt 按指定工作区新建 PTY，供 supervisor 的 terminal 扩展调用；
// cwd 来自 RPC 会话绑定的机器人，不允许模型伪造。
func (h *Host) TerminalOpenAt(cwd string) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.open(cwd)
}

// TerminalSessions 返回所有 PTY 会话摘要（含自然退出但尚未关闭的）。
func (h *Host) TerminalSessions() []TerminalState {
	if h == nil || h.term == nil {
		return []TerminalState{}
	}
	return h.term.list()
}

// TerminalRead 读取指定会话尚未交给工具的输出（最多等待 waitMs 毫秒）。
func (h *Host) TerminalRead(id, waitMs int) (TerminalState, error) {
	if h == nil || h.term == nil {
		return TerminalState{}, errors.New("PTY 宿主服务未就绪")
	}
	return h.term.read(id, time.Duration(waitMs)*time.Millisecond)
}

// TerminalWrite 写入指定会话；TerminalResize/TerminalClose 同样按 ID 作用。
func (h *Host) TerminalWrite(id int, text string) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.write(id, text)
}

func (h *Host) TerminalResize(id, cols, rows int) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.resize(id, cols, rows)
}

func (h *Host) TerminalClose(id int) error {
	if h == nil || h.term == nil {
		return errors.New("PTY 宿主服务未就绪")
	}
	return h.term.close(id)
}
