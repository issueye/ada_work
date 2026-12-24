package hostmod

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
	m := &shellSessionManager{sessions: map[string]shell.Session{"s1": sess}}
	if _, err := m.handle(context.Background(), nil, "wait", `{"id":"s1","timeoutMs":120}`); err == nil {
		t.Fatal("wait 超时应返回错误")
	}
	if sess.killed.Load() {
		t.Fatal("wait 超时不应杀掉进程")
	}
	if _, err := m.get("s1"); err != nil {
		t.Fatalf("超时后会话应仍可继续使用: %v", err)
	}
	// close 才是终止点。
	if _, err := m.handle(context.Background(), nil, "close", `{"id":"s1"}`); err != nil {
		t.Fatalf("close 失败: %v", err)
	}
	if !sess.killed.Load() {
		t.Fatal("close 应终止会话")
	}
}

// TestShellInstanceDisposeClosesSessions:实例 Dispose(消费插件卸载)
// 必须终止全部交互子进程,状态不跨插件残留。
func TestShellInstanceDisposeClosesSessions(t *testing.T) {
	sess := newBlockingSession()
	inst := &shellInstance{sessions: &shellSessionManager{
		sessions: map[string]shell.Session{"s1": sess},
	}}
	if err := inst.Dispose(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !sess.killed.Load() {
		t.Fatal("Dispose 应终止交互子进程")
	}
	if _, err := inst.sessions.get("s1"); err == nil {
		t.Fatal("Dispose 后会话表应清空")
	}
}
