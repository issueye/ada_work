package engine

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SSHOpenInput 是 pty.ssh.open / host.pty.ssh.open 的参数：用户显式给出
// 主机、端口、用户名与密码（密码只走过内存，不落盘、不进日志）。
type SSHOpenInput struct {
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

type PathInput struct {
	ID   int    `json:"id"`
	Path string `json:"path"`
}

type WriteInputSftp struct {
	ID   int    `json:"id"`
	Path string `json:"path"`
	Text string `json:"text"`
}

// SftpTransferInput 是 pty.sftp.download / pty.sftp.upload 的参数：Path 是
// 远程路径，LocalPath 是本机路径（ada_pty 进程所在机器）。Overwrite 为
// false 且目标已存在时返回带「已存在」的错误，界面确认后再带 true 重试，
// 避免静默覆盖。
type SftpTransferInput struct {
	ID        int    `json:"id"`
	Path      string `json:"path"`
	LocalPath string `json:"localPath"`
	Overwrite bool   `json:"overwrite,omitempty"`
}

// SftpTransferResult 回报实际传输的字节数与落点，界面据此提示完成。
type SftpTransferResult struct {
	Bytes int64  `json:"bytes"`
	Path  string `json:"path"`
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

func (m *Manager) OpenSSH(in SSHOpenInput) (TerminalState, error) {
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

func (m *Manager) sshClientFor(id int) (*ssh.Client, error) {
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

func (m *Manager) SftpList(id int, path string) (SftpListResult, error) {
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

func (m *Manager) SftpRead(id int, path string) (string, error) {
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

func (m *Manager) SftpWrite(id int, path, text string) error {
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

// sftpClientFor 在会话的 SSH 连接上开一个 SFTP 子通道；调用方负责 Close。
func (m *Manager) sftpClientFor(id int) (*sftp.Client, error) {
	client, err := m.sshClientFor(id)
	if err != nil {
		return nil, err
	}
	cl, err := sftp.NewClient(client)
	if err != nil {
		return nil, fmt.Errorf("SFTP 连接失败: %w", err)
	}
	return cl, nil
}

// SftpDownload 把远程文件流式下载到本机 LocalPath。目标已存在且未确认
// 覆盖时拒绝；下载中途失败删除半成品，不留假文件。
func (m *Manager) SftpDownload(in SftpTransferInput) (SftpTransferResult, error) {
	local := strings.TrimSpace(in.LocalPath)
	remote := strings.TrimSpace(in.Path)
	if remote == "" || local == "" {
		return SftpTransferResult{}, errors.New("SFTP 下载需要远程路径与本机保存路径")
	}
	if !in.Overwrite {
		if _, err := os.Stat(local); err == nil {
			return SftpTransferResult{}, fmt.Errorf("本机目标已存在: %s", local)
		}
	}
	cl, err := m.sftpClientFor(in.ID)
	if err != nil {
		return SftpTransferResult{}, err
	}
	defer cl.Close()
	src, err := cl.Open(remote)
	if err != nil {
		return SftpTransferResult{}, err
	}
	defer src.Close()
	if dir := filepath.Dir(local); dir != "" && dir != "." {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return SftpTransferResult{}, fmt.Errorf("本机保存目录不可用: %s", dir)
		}
	}
	dst, err := os.Create(local)
	if err != nil {
		return SftpTransferResult{}, err
	}
	n, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(local)
		if copyErr != nil {
			return SftpTransferResult{}, fmt.Errorf("SFTP 下载失败: %w", copyErr)
		}
		return SftpTransferResult{}, fmt.Errorf("SFTP 下载失败: %w", closeErr)
	}
	return SftpTransferResult{Bytes: n, Path: local}, nil
}

// SftpUpload 把本机 LocalPath 流式上传到远程 Path。远程目标已存在且未
// 确认覆盖时拒绝。
func (m *Manager) SftpUpload(in SftpTransferInput) (SftpTransferResult, error) {
	local := strings.TrimSpace(in.LocalPath)
	remote := strings.TrimSpace(in.Path)
	if remote == "" || local == "" {
		return SftpTransferResult{}, errors.New("SFTP 上传需要本机文件路径与远程保存路径")
	}
	src, err := os.Open(local)
	if err != nil {
		return SftpTransferResult{}, fmt.Errorf("本机文件不可用: %w", err)
	}
	defer src.Close()
	if st, err := src.Stat(); err != nil || st.IsDir() {
		return SftpTransferResult{}, fmt.Errorf("本机路径不是文件: %s", local)
	}
	cl, err := m.sftpClientFor(in.ID)
	if err != nil {
		return SftpTransferResult{}, err
	}
	defer cl.Close()
	if !in.Overwrite {
		if _, err := cl.Stat(remote); err == nil {
			return SftpTransferResult{}, fmt.Errorf("远程目标已存在: %s", remote)
		}
	}
	dst, err := cl.Create(remote)
	if err != nil {
		return SftpTransferResult{}, err
	}
	n, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return SftpTransferResult{}, fmt.Errorf("SFTP 上传失败: %w", copyErr)
	}
	if closeErr != nil {
		return SftpTransferResult{}, fmt.Errorf("SFTP 上传失败: %w", closeErr)
	}
	return SftpTransferResult{Bytes: n, Path: remote}, nil
}
