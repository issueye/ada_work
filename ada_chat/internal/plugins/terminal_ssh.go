package plugins

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// terminalSSHInput 是 pty.ssh.open / host.pty.ssh.open 的参数：用户显式给出
// 主机、端口、用户名与密码（密码只走过内存，不落盘、不进日志）。
type terminalSSHInput struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Title    string `json:"title,omitempty"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
}

// SftpEntry / SftpListResult 是 SFTP 文件浏览的最小结构。
type SftpEntry struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size,omitempty"`
	ModTime string `json:"modTime,omitempty"`
}

type SftpListResult struct {
	Path    string      `json:"path"`
	Entries []SftpEntry `json:"entries"`
}

type sftpPathInput struct {
	ID   int    `json:"id"`
	Path string `json:"path"`
}

type sftpWriteInput struct {
	ID   int    `json:"id"`
	Path string `json:"path"`
	Text string `json:"text"`
}

// sshPty 把 x/crypto/ssh 的会话包装成 terminalPty：一个共享 ssh.Client
// 的远程 PTY（请求 xterm-256color），stdin/stdout 是 io.Pipe。
type sshPty struct {
	client  *ssh.Client
	session *ssh.Session
	inR     *io.PipeReader
	inW     *io.PipeWriter
	outR    *io.PipeReader
	outW    *io.PipeWriter
	once    sync.Once
}

func (p *sshPty) Read(b []byte) (int, error)  { return p.outR.Read(b) }
func (p *sshPty) Write(b []byte) (int, error) { return p.inW.Write(b) }
func (p *sshPty) Resize(cols, rows int) error { return p.session.WindowChange(rows, cols) }
func (p *sshPty) Close() error {
	p.once.Do(func() {
		_ = p.session.Close()
		_ = p.client.Close()
		_ = p.inW.Close()
		_ = p.outW.Close()
		_ = p.inR.Close()
		_ = p.outR.Close()
	})
	return nil
}

func (p *sshPty) wait() (int, string) {
	err := p.session.Wait()
	p.closePipes()
	_ = p.client.Close()
	if err != nil {
		var ee *ssh.ExitError
		if errors.As(err, &ee) {
			return ee.ExitStatus(), ""
		}
		if errors.Is(err, io.EOF) {
			return 0, ""
		}
		return 1, err.Error()
	}
	return 0, ""
}

func (p *sshPty) closePipes() {
	_ = p.inW.Close()
	_ = p.outW.Close()
	_ = p.inR.Close()
	_ = p.outR.Close()
}

func (m *terminalManager) openSSH(in terminalSSHInput) (TerminalState, error) {
	host := strings.TrimSpace(in.Host)
	user := strings.TrimSpace(in.User)
	if host == "" || user == "" {
		return TerminalState{}, errors.New("SSH 连接需要 host 与 user")
	}
	if in.Port == 0 {
		in.Port = 22
	}
	if in.Port < 1 || in.Port > 65535 {
		return TerminalState{}, fmt.Errorf("SSH 端口非法: %d", in.Port)
	}
	cols, rows := in.Cols, in.Rows
	if cols == 0 {
		cols = terminalCols
	}
	if rows == 0 {
		rows = terminalRows
	}
	cfg := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{ssh.Password(in.Password)},
		// 首版没有 known_hosts 管理；连接前由用户确认 host，不把密码发给其它地址。
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         12 * time.Second,
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(in.Port)), cfg)
	if err != nil {
		return TerminalState{}, fmt.Errorf("SSH 连接失败: %w", err)
	}
	sess, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return TerminalState{}, fmt.Errorf("SSH 会话创建失败: %w", err)
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{
		ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		_ = sess.Close()
		_ = client.Close()
		return TerminalState{}, fmt.Errorf("SSH 请求 PTY 失败: %w", err)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	sess.Stdin, sess.Stdout, sess.Stderr = inR, outW, outW
	if err := sess.Shell(); err != nil {
		_ = outR.Close()
		_ = outW.Close()
		_ = inR.Close()
		_ = inW.Close()
		_ = sess.Close()
		_ = client.Close()
		return TerminalState{}, fmt.Errorf("SSH 启动 shell 失败: %w", err)
	}
	remote := &sshPty{client: client, session: sess, inR: inR, inW: inW, outR: outR, outW: outW}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = user + "@" + host
	}

	m.mu.Lock()
	if m.sessions == nil {
		m.sessions = map[int]*terminalSession{}
	}
	m.nextID++
	s := &terminalSession{
		id: m.nextID, pty: remote, kind: "ssh", title: title,
		cwd: fmt.Sprintf("%s@%s:%d", user, host, in.Port), shell: "ssh",
		cols: cols, rows: rows, running: true, waitExit: remote.wait,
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

func (m *terminalManager) sshClientFor(id int) (*ssh.Client, error) {
	m.mu.Lock()
	s := m.sessions[id]
	m.mu.Unlock()
	if s == nil || s.kind != "ssh" {
		return nil, fmt.Errorf("会话 #%d 不是 SSH 会话", id)
	}
	remote, ok := s.pty.(*sshPty)
	if !ok {
		return nil, fmt.Errorf("会话 #%d 没有 SSH 连接", id)
	}
	return remote.client, nil
}

func (m *terminalManager) sftpList(id int, path string) (SftpListResult, error) {
	client, err := m.sshClientFor(id)
	if err != nil {
		return SftpListResult{}, err
	}
	cl, err := sftp.NewClient(client)
	if err != nil {
		return SftpListResult{}, fmt.Errorf("SFTP 连接失败: %w", err)
	}
	defer cl.Close()
	if strings.TrimSpace(path) == "" {
		path = "."
	}
	infos, err := cl.ReadDir(path)
	if err != nil {
		return SftpListResult{}, err
	}
	out := SftpListResult{Path: path, Entries: make([]SftpEntry, 0, len(infos))}
	for _, info := range infos {
		out.Entries = append(out.Entries, SftpEntry{
			Name: info.Name(), IsDir: info.IsDir(), Size: info.Size(),
			ModTime: info.ModTime().Format("2006-01-02 15:04"),
		})
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		if out.Entries[i].IsDir != out.Entries[j].IsDir {
			return out.Entries[i].IsDir
		}
		return strings.ToLower(out.Entries[i].Name) < strings.ToLower(out.Entries[j].Name)
	})
	return out, nil
}

func (m *terminalManager) sftpRead(id int, path string) (string, error) {
	client, err := m.sshClientFor(id)
	if err != nil {
		return "", err
	}
	cl, err := sftp.NewClient(client)
	if err != nil {
		return "", err
	}
	defer cl.Close()
	f, err := cl.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (m *terminalManager) sftpWrite(id int, path, text string) error {
	client, err := m.sshClientFor(id)
	if err != nil {
		return err
	}
	cl, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer cl.Close()
	f, err := cl.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, text); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
