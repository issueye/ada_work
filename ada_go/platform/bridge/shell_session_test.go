package bridge

// shellSession 的语义测试:wait 超时只应报告超时,不应把子进程杀掉。

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/shell"
)

type blockingSession struct {
	killed atomic.Bool
	once   sync.Once
	done   chan struct{}
}

func newBlockingSession() *blockingSession {
	return &blockingSession{done: make(chan struct{})}
}

func (s *blockingSession) Write(context.Context, []byte) (int, error) { return 0, nil }
func (s *blockingSession) Read(ctx context.Context, _ []byte) (int, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}
func (s *blockingSession) Stderr() []byte { return nil }
func (s *blockingSession) Wait(ctx context.Context) (shell.Result, error) {
	select {
	case <-s.done:
		return shell.Result{ExitCode: 0}, nil
	case <-ctx.Done():
		return shell.Result{}, ctx.Err()
	}
}
func (s *blockingSession) Kill() error {
	s.killed.Store(true)
	s.once.Do(func() { close(s.done) })
	return nil
}
func (s *blockingSession) Close() error { return nil }

func TestShellSessionWaitTimeoutKeepsProcess(t *testing.T) {
	sess := newBlockingSession()
	m := &shellSessionManager{chain: nil, sessions: map[string]shell.Session{"s1": sess}}
	if _, err := m.handle(context.Background(), "wait", `{"id":"s1","timeoutMs":120}`); err == nil {
		t.Fatal("wait 超时应返回错误")
	}
	if sess.killed.Load() {
		t.Fatal("wait 超时不应杀掉进程")
	}
	if _, err := m.get("s1"); err != nil {
		t.Fatalf("超时后会话应仍可继续使用: %v", err)
	}
	// close 才是终止点。
	if _, err := m.handle(context.Background(), "close", `{"id":"s1"}`); err != nil {
		t.Fatalf("close 失败: %v", err)
	}
	if !sess.killed.Load() {
		t.Fatal("close 应终止会话")
	}
}
