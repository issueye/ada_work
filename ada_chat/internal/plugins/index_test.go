package plugins

// ada_index 宿主适配测试:用重执行测试二进制的 helper 进程当
// ada_index,守住 open-once、未启动不强行拉起、详情行与参数拼装。

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"ada_chat/internal/app"
	"ada_chat/procplugin"
)

const indexHelperEnv = "ADA_INDEX_HELPER"

// TestIndexHelperProcess 是 ada_index 替身:仅当 indexHelperEnv 置位
// 时运行,把每次方法调用追加到 stateFile(参数 "-- <stateFile>")。
func TestIndexHelperProcess(t *testing.T) {
	if os.Getenv(indexHelperEnv) == "" {
		t.Skip("helper 进程专用")
	}
	stateFile := ""
	for i, a := range os.Args {
		if a == "--" && i+1 < len(os.Args) {
			stateFile = os.Args[i+1]
		}
	}
	record := func(method string) {
		if f, err := os.OpenFile(stateFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.WriteString(method + "\n")
			_ = f.Close()
		}
	}
	srv := procplugin.NewServer(procplugin.ServerInfo{
		Server: "ada_index", Version: "0.1.0", Protocol: procplugin.Protocol,
		ProcessID: "ada_index", Extensions: []string{"index"},
	}, os.Stdin, os.Stdout)
	status := func(root string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{
			"root": root, "generation": 3, "files": 10, "chunks": 42,
			"coverage": 0.5, "pending": 0, "model": "missing",
		})
		return raw
	}
	rootOf := func(params json.RawMessage) string {
		var p struct {
			Root string `json:"root"`
		}
		_ = json.Unmarshal(params, &p)
		return p.Root
	}
	for _, method := range []string{"index.open", "index.close", "index.touch", "index.status"} {
		_ = srv.HandleMethod(procplugin.MethodInfo{Name: method},
			func(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
				record(method)
				return status(rootOf(params)), nil
			})
	}
	_ = srv.HandleMethod(procplugin.MethodInfo{Name: "index.search"},
		func(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
			record("index.search")
			raw, _ := json.Marshal(map[string]any{
				"hits": []any{}, "generation": 3, "coverage": 0.5,
				"pending": 0, "model": "missing",
			})
			return raw, nil
		})
	_ = srv.Serve()
	os.Exit(0)
}

func indexTestHost(t *testing.T, stateFile string) *Host {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(indexHelperEnv, "1")
	h := &Host{app: &app.App{}}
	h.index = &indexClient{
		exe: exe,
		process: procplugin.NewProcess(procplugin.ProcessOptions{
			Executable:     exe,
			Args:           []string{"-test.run=TestIndexHelperProcess", "--", stateFile},
			ExpectProtocol: procplugin.Protocol,
			OnEvent:        h.onIndexEvent,
		}),
	}
	h.indexOpened = map[string]bool{}
	h.indexOpening = map[string]chan struct{}{}
	t.Cleanup(h.StopIndexProcess)
	return h
}

// TestIndexOpenOnceAndDetail 守住:status/详情不强行拉起进程;
// 首次 search 自动 open,后续 search/touch 不重复 open;详情行
// 显示覆盖率/generation/模型。
func TestIndexOpenOnceAndDetail(t *testing.T) {
	stateFile := t.TempDir() + "/calls.log"
	h := indexTestHost(t, stateFile)
	root := t.TempDir()
	ctx := context.Background()

	if detail := h.IndexDetail(); !strings.Contains(detail, "未启动") ||
		!strings.Contains(detail, "模型:") {
		t.Fatalf("未启动详情不对: %q", detail)
	}
	raw, err := h.IndexStatus(ctx, root)
	if err != nil || !strings.Contains(string(raw), `"running":false`) {
		t.Fatalf("未启动 status 应合成未启动状态: %s err=%v", raw, err)
	}
	if _, running := h.IndexProcessStatus(); running {
		t.Fatal("status/详情不应强行拉起进程")
	}

	for i := 0; i < 2; i++ {
		if _, err := h.IndexSearch(ctx, root, "foo", 10, ""); err != nil {
			t.Fatalf("search %d 失败: %v", i, err)
		}
	}
	if _, err := h.IndexTouch(ctx, root, []string{"a.go"}); err != nil {
		t.Fatalf("touch 失败: %v", err)
	}
	calls, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(calls), "index.open\n"); got != 1 {
		t.Fatalf("index.open 应只发一次,实际 %d 次:\n%s", got, calls)
	}
	detail := h.IndexDetail()
	for _, want := range []string{"运行中", "覆盖率 50%", "generation 3", "模型:缺失(纯 BM25)"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("详情应含 %q: %q", want, detail)
		}
	}
}

// TestIndexArgsModelSwitch 守住启动参数:模型关/未就绪不传
// --model-dir(纯 BM25),--data-dir 必传。
func TestIndexArgsModelSwitch(t *testing.T) {
	h := &Host{app: &app.App{}}
	args := h.indexArgs()
	if len(args) != 2 || args[0] != "--data-dir" || args[1] == "" {
		t.Fatalf("关时参数应只有 --data-dir: %v", args)
	}
	h.app.Prefs.SemanticIndexModel = true // 开了但没下载就绪
	args = h.indexArgs()
	for _, a := range args {
		if a == "--model-dir" {
			t.Fatalf("未就绪不应传 --model-dir: %v", args)
		}
	}
}

// TestIndexUnavailableError 守住未配置时明确错误带回退提示。
func TestIndexUnavailableError(t *testing.T) {
	h := &Host{}
	if _, err := h.IndexSearch(context.Background(), t.TempDir(), "foo", 10, ""); err == nil ||
		!strings.Contains(err.Error(), "search_files") {
		t.Fatalf("未配置应报回退 search_files,实际 err=%v", err)
	}
	if detail := h.IndexDetail(); !strings.Contains(detail, "未配置") {
		t.Fatalf("未配置详情不对: %q", detail)
	}
}

// TestParseIndexStatusShapes 守住 status 形状容忍与 model 文案。
func TestParseIndexStatusShapes(t *testing.T) {
	st, ok := parseIndexStatus(json.RawMessage(
		`{"roots":[{"root":"/a","coverage":0.9,"generation":1},{"root":"/b","coverage":0.2,"generation":2}]}`))
	if !ok || st.Root != "/b" {
		t.Fatalf("列表形状应取覆盖率最低一份: %+v ok=%v", st, ok)
	}
	for raw, want := range map[string]string{
		"ready":   "已就绪",
		"missing": "缺失(纯 BM25)",
		"error":   "模型错误(纯 BM25)",
		"":        "",
		"bm25":    "bm25",
	} {
		if got := modelLabel(raw); got != want {
			t.Fatalf("modelLabel(%s) = %q, want %q", raw, got, want)
		}
	}
}
