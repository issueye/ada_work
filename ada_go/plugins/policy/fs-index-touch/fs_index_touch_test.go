package fsindextouch

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"

	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamsession "github.com/issueye/ada_go_v2/plugins/seam/session"
)

// fakeFS 是可控的 fs 底座:写/编辑可注入失败。
type fakeFS struct {
	writeErr error
	editErr  error
	writes   int
}

func (f *fakeFS) Stat(context.Context, seamfs.Path) (seamfs.FileInfo, error) {
	return seamfs.FileInfo{}, nil
}
func (f *fakeFS) List(context.Context, seamfs.ListRequest) ([]seamfs.DirEntry, error) {
	return nil, nil
}
func (f *fakeFS) Read(context.Context, seamfs.ReadRequest) (seamfs.ReadResult, error) {
	return seamfs.ReadResult{}, nil
}
func (f *fakeFS) Write(context.Context, seamfs.WriteRequest) (seamfs.WriteResult, error) {
	f.writes++
	if f.writeErr != nil {
		return seamfs.WriteResult{}, f.writeErr
	}
	return seamfs.WriteResult{Version: "v"}, nil
}
func (f *fakeFS) Edit(context.Context, seamfs.EditRequest) (seamfs.EditResult, error) {
	f.writes++
	if f.editErr != nil {
		return seamfs.EditResult{}, f.editErr
	}
	return seamfs.EditResult{Version: "v"}, nil
}
func (f *fakeFS) Search(context.Context, seamfs.SearchRequest) (seamfs.SearchResult, error) {
	return seamfs.SearchResult{}, nil
}

// 1. Write/Edit 成功才通知,传虚拟路径;读不通知。
func TestTouchOnWriteAndEditOnly(t *testing.T) {
	var got []string
	fsys := New(&fakeFS{}, func(_ context.Context, path string) error {
		got = append(got, path)
		return nil
	})
	ctx := context.Background()
	if _, err := fsys.Write(ctx, seamfs.WriteRequest{Path: "/workspace/a.go"}); err != nil {
		t.Fatalf("写失败: %v", err)
	}
	if _, err := fsys.Edit(ctx, seamfs.EditRequest{Path: "/workspace/b.go"}); err != nil {
		t.Fatalf("编辑失败: %v", err)
	}
	if _, err := fsys.Read(ctx, seamfs.ReadRequest{Path: "/workspace/a.go"}); err != nil {
		t.Fatalf("读失败: %v", err)
	}
	if len(got) != 2 || got[0] != "/workspace/a.go" || got[1] != "/workspace/b.go" {
		t.Fatalf("通知路径不符: %v", got)
	}
}

// 2. 写本身失败(被策略拒绝/落盘错误)不通知。
func TestNoTouchOnFailedWrite(t *testing.T) {
	called := false
	fsys := New(&fakeFS{writeErr: errors.New("denied")}, func(context.Context, string) error {
		called = true
		return nil
	})
	if _, err := fsys.Write(context.Background(), seamfs.WriteRequest{Path: "/workspace/a.go"}); err == nil {
		t.Fatal("应返回写错误")
	}
	if called {
		t.Fatal("失败的写不应通知索引")
	}
}

// 3. 通知失败不拖垮写操作:结果原样返回。
func TestTouchFailureDoesNotBreakWrite(t *testing.T) {
	fsys := New(&fakeFS{}, func(context.Context, string) error {
		return errors.New("index down")
	})
	res, err := fsys.Write(context.Background(), seamfs.WriteRequest{Path: "/workspace/a.go"})
	if err != nil || res.Version != "v" {
		t.Fatalf("通知失败不应影响写结果: %+v, %v", res, err)
	}
}

// fakeHost 是宿主反向能力替身,记录 index.touch 调用。
type fakeHost struct {
	exts    []string
	err     error
	block   bool
	calls   int
	session string
	method  string
	paths   []string
}

func (f *fakeHost) Capabilities() seamhost.Capabilities {
	return seamhost.Capabilities{Extensions: f.exts}
}
func (f *fakeHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeHost) WriteTextFile(context.Context, string, string, string) error { return nil }
func (f *fakeHost) Invoke(ctx context.Context, sessionID, method string,
	params map[string]any, _ any) error {
	f.calls++
	f.session, f.method = sessionID, method
	f.paths, _ = params["paths"].([]string)
	if f.block {
		<-ctx.Done()
		return ctx.Err()
	}
	return f.err
}

// fakeSession 只提供 ID;touch 只用会话身份,不读会话内容。
type fakeSession struct{ id string }

func (s fakeSession) ID() string             { return s.id }
func (s fakeSession) Meta() seamsession.Meta { return seamsession.Meta{} }
func (s fakeSession) Append(...seamsession.Event) ([]uint64, error) {
	return nil, nil
}
func (s fakeSession) Events(from uint64, limit int) ([]seamsession.Event, error) {
	return nil, nil
}
func (s fakeSession) Subscribe(from uint64) (<-chan seamsession.Event, contract.Dispose) {
	return nil, nil
}
func (s fakeSession) Turn() seamsession.TurnInfo { return seamsession.TurnInfo{} }
func (s fakeSession) Fork(uint64) (seamsession.Session, contract.Dispose, error) {
	return nil, nil, nil
}
func (s fakeSession) Compact(context.Context, uint64, seamsession.Event) error {
	return nil
}
func (s fakeSession) Project(string) (any, error) { return nil, nil }

func sessionCtx() context.Context {
	return seamsession.WithSession(context.Background(), fakeSession{id: "s1"})
}

func boundRegistry(t *testing.T, client seamhost.Client) *seamhost.Registry {
	t.Helper()
	reg := seamhost.NewRegistry()
	if _, err := reg.Set(client); err != nil {
		t.Fatal(err)
	}
	return reg
}

// 4. 宿主在场且声明 index 扩展:按会话调 index.touch,传虚拟路径。
func TestHostTouchInvokesIndexTouch(t *testing.T) {
	fake := &fakeHost{exts: []string{"bot", "index"}}
	toucher := &hostToucher{reg: boundRegistry(t, fake), timeout: time.Second}
	if err := toucher.touch(sessionCtx(), "/workspace/a.go"); err != nil {
		t.Fatalf("touch 失败: %v", err)
	}
	if fake.calls != 1 || fake.method != "index.touch" || fake.session != "s1" ||
		len(fake.paths) != 1 || fake.paths[0] != "/workspace/a.go" {
		t.Fatalf("调用不符: %+v", fake)
	}
}

// 5. 未启用/无扩展/无会话/无连接一律静默跳过:不调用、不记日志。
func TestHostTouchSkipsSilently(t *testing.T) {
	logged := 0
	logf := func(string) { logged++ }

	// 没有 host 服务。
	(&hostToucher{timeout: time.Second, logf: logf}).touch(sessionCtx(), "/workspace/a.go")
	// 有注册表但没有宿主连接。
	(&hostToucher{reg: seamhost.NewRegistry(), timeout: time.Second, logf: logf}).
		touch(sessionCtx(), "/workspace/a.go")
	// 宿主声明了扩展清单但没有 index。
	noIndex := &fakeHost{exts: []string{"bot"}}
	(&hostToucher{reg: boundRegistry(t, noIndex), timeout: time.Second, logf: logf}).
		touch(sessionCtx(), "/workspace/a.go")
	if noIndex.calls != 0 {
		t.Fatal("宿主无 index 扩展时不应发起调用")
	}
	// 没有会话身份:宿主无法解析 root,跳过。
	withIndex := &fakeHost{exts: []string{"index"}}
	(&hostToucher{reg: boundRegistry(t, withIndex), timeout: time.Second, logf: logf}).
		touch(context.Background(), "/workspace/a.go")
	if withIndex.calls != 0 {
		t.Fatal("无会话时不应发起调用")
	}
	if logged != 0 {
		t.Fatalf("静默跳过不应记日志,实际 %d 条", logged)
	}
}

// 6. 调用失败只记一次日志;宿主卡住时短超时截断,不拖住写路径。
func TestHostTouchFailureLogsOnceAndTimesOut(t *testing.T) {
	logged := 0
	failing := &fakeHost{exts: []string{"index"}, err: errors.New("boom")}
	toucher := &hostToucher{
		reg: boundRegistry(t, failing), timeout: time.Second,
		logf: func(string) { logged++ },
	}
	_ = toucher.touch(sessionCtx(), "/workspace/a.go")
	_ = toucher.touch(sessionCtx(), "/workspace/b.go")
	if failing.calls != 2 || logged != 1 {
		t.Fatalf("失败应每次尝试、只记一次日志: calls=%d logged=%d", failing.calls, logged)
	}

	blocking := &fakeHost{exts: []string{"index"}, block: true}
	slow := &hostToucher{reg: boundRegistry(t, blocking), timeout: 20 * time.Millisecond}
	start := time.Now()
	if err := slow.touch(sessionCtx(), "/workspace/a.go"); err == nil {
		t.Fatal("超时应返回错误(由装饰器吞掉)")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("touch 未被短超时截断: %v", elapsed)
	}
}
