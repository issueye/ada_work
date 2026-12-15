package jsonl

// 投影检查点持久化:新进程(新 registry)打开同一 JSONL 会话时,
// 从检查点恢复状态并只重放增量,而不是把全部事件重新折叠一遍。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// checkpointProjection 的状态是 JSON 可往返的 map;calls 记录真实 Apply 次数。
type checkpointProjection struct {
	name    string
	version int
	calls   *int
}

func (p *checkpointProjection) Name() string         { return p.name }
func (p *checkpointProjection) Version() int         { return p.version }
func (p *checkpointProjection) Checkpointable() bool { return true }

func (p *checkpointProjection) Apply(state any, ev session.Event) (any, bool) {
	*p.calls++
	n := 0
	if m, ok := state.(map[string]any); ok {
		if f, ok := m["n"].(float64); ok {
			n = int(f)
		}
	}
	return map[string]any{"n": float64(n + 1)}, true
}

func (p *checkpointProjection) View(state any) any { return state }

func mountCheckpointProjection(t *testing.T, p *Provider, version int, calls *int) {
	t.Helper()
	reg := session.NewProjectionRegistry()
	p.BindProjections(reg)
	if _, err := reg.Register(&checkpointProjection{name: "cp-count", version: version, calls: calls}); err != nil {
		t.Fatalf("注册投影失败: %v", err)
	}
}

func appendCheckpointEvents(t *testing.T, s session.Session, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := s.Append(session.Event{Type: session.TypeUserMessage}); err != nil {
			t.Fatalf("追加失败: %v", err)
		}
	}
}

func checkpointNum(t *testing.T, v any) int {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("投影状态不是 JSON 对象: %T %+v", v, v)
	}
	f, _ := m["n"].(float64)
	return int(f)
}

func TestProjectionCheckpointPersistsAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	p1 := New(NewFileStore(dir, true))
	calls1 := 0
	mountCheckpointProjection(t, p1, 1, &calls1)
	s1, err := p1.Open(context.Background(), session.Meta{Title: "cp"})
	if err != nil {
		t.Fatal(err)
	}
	appendCheckpointEvents(t, s1, 3)
	v, err := s1.Project("cp-count")
	if err != nil {
		t.Fatalf("投影失败: %v", err)
	}
	if calls1 != 3 || checkpointNum(t, v) != 3 {
		t.Fatalf("首次投影应折叠 3 条事件: calls=%d state=%v", calls1, v)
	}
	id := s1.ID()
	p1.CloseAll()

	// 同一目录重开:新 Provider、新 ProjectionRegistry(模拟进程重启)。
	p2 := New(NewFileStore(dir, true))
	defer p2.CloseAll()
	calls2 := 0
	mountCheckpointProjection(t, p2, 1, &calls2)
	s2, err := p2.OpenID(context.Background(), id, session.Meta{Title: "cp"})
	if err != nil {
		t.Fatalf("重开会话失败: %v", err)
	}
	v, err = s2.Project("cp-count")
	if err != nil {
		t.Fatalf("重开后的投影失败: %v", err)
	}
	if calls2 != 0 {
		t.Fatalf("应从检查点恢复,不应重放旧事件: Apply 调用了 %d 次", calls2)
	}
	if checkpointNum(t, v) != 3 {
		t.Fatalf("检查点状态应为 n=3: %v", v)
	}

	// 增量:新增一条只重放这一条。
	appendCheckpointEvents(t, s2, 1)
	v, err = s2.Project("cp-count")
	if err != nil {
		t.Fatal(err)
	}
	if calls2 != 1 || checkpointNum(t, v) != 4 {
		t.Fatalf("增量应只 Apply 1 次并得到 n=4: calls=%d state=%v", calls2, v)
	}
}

func TestProjectionCheckpointVersionMismatchReplays(t *testing.T) {
	dir := t.TempDir()
	p1 := New(NewFileStore(dir, true))
	calls1 := 0
	mountCheckpointProjection(t, p1, 1, &calls1)
	s1, err := p1.Open(context.Background(), session.Meta{Title: "cp"})
	if err != nil {
		t.Fatal(err)
	}
	appendCheckpointEvents(t, s1, 3)
	if _, err := s1.Project("cp-count"); err != nil {
		t.Fatal(err)
	}
	id := s1.ID()
	p1.CloseAll()

	// 版本升到 2:旧检查点必须作废,从头重放。
	p2 := New(NewFileStore(dir, true))
	defer p2.CloseAll()
	calls2 := 0
	mountCheckpointProjection(t, p2, 2, &calls2)
	s2, err := p2.OpenID(context.Background(), id, session.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s2.Project("cp-count")
	if err != nil {
		t.Fatal(err)
	}
	if calls2 != 3 || checkpointNum(t, v) != 3 {
		t.Fatalf("版本变化应重放全部 3 条事件: calls=%d state=%v", calls2, v)
	}
}

func TestProjectionCheckpointCorruptFallsBackToReplay(t *testing.T) {
	dir := t.TempDir()
	p1 := New(NewFileStore(dir, true))
	calls1 := 0
	mountCheckpointProjection(t, p1, 1, &calls1)
	s1, err := p1.Open(context.Background(), session.Meta{Title: "cp"})
	if err != nil {
		t.Fatal(err)
	}
	appendCheckpointEvents(t, s1, 2)
	if _, err := s1.Project("cp-count"); err != nil {
		t.Fatal(err)
	}
	id := s1.ID()
	p1.CloseAll()

	cpPath := filepath.Join(dir, "projections", id, "cp-count.json")
	if _, err := os.Stat(cpPath); err != nil {
		t.Fatalf("应写出检查点文件 %s: %v", cpPath, err)
	}
	if err := os.WriteFile(cpPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	p2 := New(NewFileStore(dir, true))
	defer p2.CloseAll()
	calls2 := 0
	mountCheckpointProjection(t, p2, 1, &calls2)
	s2, err := p2.OpenID(context.Background(), id, session.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s2.Project("cp-count")
	if err != nil {
		t.Fatalf("损坏的检查点不应让投影失败: %v", err)
	}
	if calls2 != 2 || checkpointNum(t, v) != 2 {
		t.Fatalf("损坏检查点应回退到全量重放: calls=%d state=%v", calls2, v)
	}
}

// 检查点比会话现有事件还新(例如会话被截断):不可信,丢弃重来。
func TestProjectionCheckpointAheadOfLogDiscarded(t *testing.T) {
	dir := t.TempDir()
	p1 := New(NewFileStore(dir, true))
	calls1 := 0
	mountCheckpointProjection(t, p1, 1, &calls1)
	s1, err := p1.Open(context.Background(), session.Meta{Title: "cp"})
	if err != nil {
		t.Fatal(err)
	}
	appendCheckpointEvents(t, s1, 2)
	if _, err := s1.Project("cp-count"); err != nil {
		t.Fatal(err)
	}
	id := s1.ID()
	p1.CloseAll()

	cpPath := filepath.Join(dir, "projections", id, "cp-count.json")
	raw, err := os.ReadFile(cpPath)
	if err != nil {
		t.Fatal(err)
	}
	var cp map[string]any
	if err := json.Unmarshal(raw, &cp); err != nil {
		t.Fatal(err)
	}
	cp["last"] = 999
	cp["state"] = map[string]any{"n": 999}
	bad, _ := json.Marshal(cp)
	if err := os.WriteFile(cpPath, bad, 0o644); err != nil {
		t.Fatal(err)
	}

	p2 := New(NewFileStore(dir, true))
	defer p2.CloseAll()
	calls2 := 0
	mountCheckpointProjection(t, p2, 1, &calls2)
	s2, err := p2.OpenID(context.Background(), id, session.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s2.Project("cp-count")
	if err != nil {
		t.Fatal(err)
	}
	if calls2 != 2 || checkpointNum(t, v) != 2 {
		t.Fatalf("领先于日志的检查点应丢弃重放: calls=%d state=%v", calls2, v)
	}
}
