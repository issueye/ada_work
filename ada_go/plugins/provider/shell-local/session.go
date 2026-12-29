// 本文件是 shell seam 的「交互式 stdio」形态(ADR 0024):Open 起一条受管子进程,
// 调用方按自己的协议读写字节流。分帧、协议、超时策略都不在这里 —— 这里只保证
// 字节流、空闲上限与进程树生命周期。
package shelllocal

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// chunkQueue 是 stdout 泵与 Read 之间的缓冲段数:一段 64 KiB,16 段 ≈ 1 MiB,
// 足够吸收一次突发,又能让「调用方不读」时尽快形成回压。
const chunkQueue = 16

// Open 启动一条交互式会话(见 seamshell.Session)。
//
// 与 Run 的门禁同源:prepare 里的校验/目录/环境/shell 模式/白名单一律相同;
// 策略层的拒绝发生在装饰器里,provider 只做「一次 Start」。
func (s *Shell) Open(ctx context.Context, cmd seamshell.Command) (seamshell.Session, error) {
	if len(cmd.Stdin) > 0 {
		return nil, seamshell.Invalid("shell-local: Open 不接受初始 stdin(交互式会话没有初始输入)")
	}
	noIdle := cmd.Timeout == seamshell.NoIdleTimeout
	if noIdle {
		cmd.Timeout = seamshell.MaxTimeout
	}
	return s.open(ctx, cmd, noIdle)
}

func (s *Shell) open(ctx context.Context, cmd seamshell.Command, noIdle bool) (seamshell.Session, error) {
	inv, err := s.prepare(ctx, cmd)
	if err != nil {
		return nil, err
	}
	sess := &session{
		idle:     inv.idle,
		activity: make(chan struct{}, 1),
		chunks:   make(chan []byte, chunkQueue),
		done:     make(chan struct{}),
		stderr:   &tailBuffer{max: seamshell.SessionStderrBytes},
		facts:    seamshell.Facts{Enforced: false, Backend: "none"},
	}
	if noIdle {
		sess.idle = 0
	}

	command := exec.Command(inv.program, inv.args...)
	command.Dir = inv.dir
	command.Env = inv.env
	configure(command)
	// 进程退出后仍可能残留的管道写端会拖住 Wait;给个确定的上限(与 Run 一致)。
	command.WaitDelay = 2 * time.Second

	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := command.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := afterStart(command); err != nil {
		terminate(command)
		_ = stdin.Close()
		return nil, err
	}

	sess.cmd = command
	sess.stdin = stdin
	sess.start = time.Now()

	// stderr 只要尾部:失败诊断用,不参与协议。
	go func() { _, _ = io.Copy(sess.stderr, stderr) }()
	// stdout 泵:Read 从 channel 取;进程结束后管道 EOF → channel 关闭。
	go func() {
		defer close(sess.chunks)
		buf := make([]byte, seamshell.MaxChunkBytes)
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				sess.chunks <- chunk
			}
			if rerr != nil {
				return
			}
		}
	}()
	go sess.watchIdle()
	go sess.settle()
	return sess, nil
}

// session 是 Session 的实现:一个进程 + 一个 stdout 泵 + 有界 stderr 尾部。
type session struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	start  time.Time
	idle   time.Duration
	facts  seamshell.Facts
	stderr *tailBuffer

	chunks   chan []byte
	activity chan struct{}
	done     chan struct{}

	writeMu sync.Mutex
	readMu  sync.Mutex
	pending []byte

	mu       sync.Mutex
	result   seamshell.Result
	waitErr  error
	closed   bool
	timedOut atomic.Bool
}

// Write 写 stdin。管道写本身不可取消,所以 ctx 结束只保证「调用方不再等」。
func (s *session) Write(ctx context.Context, p []byte) (int, error) {
	if err := s.check(ctx); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	type outcome struct {
		n   int
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		n, err := s.stdin.Write(p)
		ch <- outcome{n: n, err: err}
	}()
	select {
	case got := <-ch:
		if got.err == nil {
			s.touch()
		}
		return got.n, got.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// Read 读 stdout 的下一段;进程结束且输完返回 io.EOF。
func (s *session) Read(ctx context.Context, p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.readMu.Lock()
	defer s.readMu.Unlock()
	for len(s.pending) == 0 {
		select {
		case chunk, ok := <-s.chunks:
			if !ok {
				return 0, io.EOF
			}
			s.pending = chunk
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	if n > 0 {
		s.touch()
	}
	return n, nil
}

// Stderr 返回有界 stderr 尾部。
func (s *session) Stderr() []byte { return s.stderr.bytes() }

// Wait 等进程退出;ctx 取消时先 Kill 再收尾(与 ADR 0024 的约定一致)。
func (s *session) Wait(ctx context.Context) (seamshell.Result, error) {
	select {
	case <-s.done:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.result, s.waitErr
	case <-ctx.Done():
		_ = s.Kill()
		// 进程已收到终止信号:等它真的退出(有 WaitDelay 兜底),避免返回时还在泄漏句柄。
		<-s.done
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.waitErr != nil {
			return s.result, s.waitErr
		}
		return s.result, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "会话被取消", ctx.Err())
	}
}

// Kill 终止整棵进程树(幂等)。
func (s *session) Kill() error {
	if s.cmd == nil {
		return nil
	}
	terminate(s.cmd)
	return nil
}

// Close 释放管道(不隐式 Kill):调用方决定 Kill/Wait/Close 的顺序。
func (s *session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	if s.stdin != nil {
		return s.stdin.Close()
	}
	return nil
}

func (s *session) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.isDone() {
		return io.EOF
	}
	return nil
}

// touch 重置空闲计时(读或写成功都算「活着」)。
func (s *session) touch() {
	select {
	case s.activity <- struct{}{}:
	default:
	}
}

// watchIdle 是空闲上限:连续 idle 没有任何读写就终止会话。
//
// 为什么不是总时长:交互式进程本来就活得久(ADR 0024 §2);总时长交给调用方 ctx。
func (s *session) watchIdle() {
	if s.idle <= 0 {
		return
	}
	timer := time.NewTimer(s.idle)
	defer timer.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-s.activity:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(s.idle)
		case <-timer.C:
			s.timedOut.Store(true)
			_ = s.Kill()
			return
		}
	}
}

// settle 收尾一次:等进程退出、落结果、关管道、释放句柄。
func (s *session) settle() {
	waitErr := s.cmd.Wait()
	res := seamshell.Result{
		Stderr:   s.stderr.bytes(),
		Duration: time.Since(s.start),
		// 交互/PTY 长驻会话除外口径:Timeout 是空闲上限,
		// NoIdleTimeout 时为 0 明示不设空闲上限(总时长归调用方)。
		Timeout:  s.idle,
		TimedOut: s.timedOut.Load(),
		Facts:    s.facts,
	}
	if ps := s.cmd.ProcessState; ps != nil {
		res.ExitCode = ps.ExitCode()
	} else {
		res.ExitCode = -1
	}
	s.mu.Lock()
	s.result, s.waitErr = res, s.mapWaitErr(waitErr)
	s.mu.Unlock()
	cleanup(s.cmd)
	_ = s.stdin.Close()
	close(s.done)
}

// mapWaitErr 把「进程怎么结束的」翻译成 seam 错误。
//
// 非零退出码不是错误:退出码就是结果(与 Run 一致);只有空闲超时才算 ETIMEOUT。
func (s *session) mapWaitErr(waitErr error) error {
	if s.timedOut.Load() {
		return seamshell.Timeout(fmt.Sprintf(
			"会话空闲超时被终止(空闲上限 %s,进程树已杀;交互长驻会话传 NoIdleTimeout 明示除外)",
			s.idle.Round(time.Millisecond)), nil)
	}
	if waitErr == nil {
		return nil
	}
	if _, ok := waitErr.(*exec.ExitError); ok {
		return nil
	}
	return waitErr
}

func (s *session) isDone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// tailBuffer 保留最近 max 字节(stderr 尾部诊断)。
type tailBuffer struct {
	mu   sync.Mutex
	data []byte
	max  int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if over := len(t.data) - t.max; over > 0 {
		t.data = append([]byte(nil), t.data[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.data...)
}
