package bridge_test

// TS 投影(tool/session-stats)在 session-jsonl 上写出的检查点:
// 重启后打开同一会话,新进程的投影从检查点恢复并读到相同状态。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func mountJSONLStats(t *testing.T, dir string) *kernaltest.App {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-jsonl", map[string]any{"dir": dir})
	mountInto(t, app, "../../plugins/tool/session-stats", nil)
	return app
}

func statsTokenCount(t *testing.T, s session.Session) int {
	t.Helper()
	v, err := s.Project("turn-stats")
	if err != nil {
		t.Fatalf("投影失败: %v", err)
	}
	tv, ok := v.(interface{ TokenCount() int })
	if !ok {
		t.Fatalf("视图缺少 TokenCount: %T", v)
	}
	return tv.TokenCount()
}

func TestSessionStatsTSProjectionWritesCheckpoint(t *testing.T) {
	dir := t.TempDir()
	app1 := mountJSONLStats(t, dir)
	reg1, err := contract.Service[*session.Registry](app1.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	s1, err := reg1.Open(context.Background(), "", session.Meta{Title: "stats-cp"})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	id := s1.ID()
	if _, err := s1.Append(
		session.Event{Type: session.TypeTurnStart},
		session.Event{Type: session.TypeUserMessage, Data: []byte(`{"role":"user","content":[{"kind":"text","text":"hello"}]}`)},
	); err != nil {
		t.Fatal(err)
	}
	firstTokens := statsTokenCount(t, s1)
	if firstTokens == 0 {
		t.Fatalf("投影应有 token 估算,实际 %d", firstTokens)
	}
	cpPath := filepath.Join(dir, "projections", id, "turn-stats.json")
	if _, err := os.Stat(cpPath); err != nil {
		t.Fatalf("TS 投影应写出检查点 %s: %v", cpPath, err)
	}
	_ = app1.Stop(context.Background())

	// 新 app(新 session.Registry、新 ProjectionRegistry):按 id 恢复同一会话。
	app2 := mountJSONLStats(t, dir)
	reg2, err := contract.Service[*session.Registry](app2.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := reg2.Provider("")
	if err != nil {
		t.Fatal(err)
	}
	resumer, ok := provider.(session.Resumer)
	if !ok {
		t.Skip("当前 provider 不支持按 id 恢复")
	}
	s2, err := resumer.OpenID(context.Background(), id, session.Meta{})
	if err != nil {
		t.Fatalf("恢复会话失败: %v", err)
	}
	if got := statsTokenCount(t, s2); got != firstTokens {
		t.Fatalf("重启后从检查点读回的 token 估算应一致: got=%d want=%d", got, firstTokens)
	}
	// 再追加一条,增量仍可接上检查点的状态。
	if _, err := s2.Append(session.Event{Type: session.TypeTurnStart}); err != nil {
		t.Fatal(err)
	}
	if got := statsTokenCount(t, s2); got != firstTokens {
		t.Fatalf("turn/start 不改变 token 估算: got=%d want=%d", got, firstTokens)
	}
}
