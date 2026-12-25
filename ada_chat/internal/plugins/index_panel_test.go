package plugins

// 索引面板宿主通道测试:root/mode 校验、close 账本、openCacheDir
// 路径校验、copyPath 逃逸、setModel 同一事实源。ada_index 用
// index_test.go 的 helper 进程替身,打开目录/剪贴板注入假落点。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// panelTestHost 造一个当前会话绑定机器人工作区的宿主(helper 进程
// 已登记未启动)。
func panelTestHost(t *testing.T, workspace string) (*Host, string) {
	t.Helper()
	stateFile := filepath.Join(t.TempDir(), "calls.log")
	h := indexTestHost(t, stateFile)
	h.app = &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "机器人甲", Workspace: workspace}},
		Sessions: []*app.Session{{ID: 1, BotID: 1}},
		ActiveID: 1,
	}
	return h, stateFile
}

func countCalls(t *testing.T, stateFile, method string) int {
	t.Helper()
	calls, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(calls), method+"\n")
}

// TestIndexPanelGetUnstarted 守住 get 不强行拉起:未启动/未配置可
// 区分,模型与索引块为宿主合成口径,currentRoot 经校验推导。
func TestIndexPanelGetUnstarted(t *testing.T) {
	workspace := t.TempDir()
	h, _ := panelTestHost(t, workspace)

	info, err := h.indexPanelGet()
	if err != nil {
		t.Fatal(err)
	}
	if info.Process.State != "idle" || info.Process.Label != "未启动" ||
		info.Process.Running || info.Process.Version != "" ||
		info.Process.Protocol != 3 {
		t.Fatalf("未启动进程状态不对: %+v", info.Process)
	}
	if info.Model.Enabled || info.Model.State != "missing" ||
		info.Model.Label != "未启用" || info.Model.Percent != 0 {
		t.Fatalf("模型状态不对: %+v", info.Model)
	}
	if info.Index.Running || len(info.Index.Roots) != 0 ||
		info.Index.Model != "missing" ||
		info.Index.DataDir != h.app.IndexCacheDir() {
		t.Fatalf("索引块不对: %+v", info.Index)
	}
	if info.CurrentRoot != workspace || info.CurrentBotName != "机器人甲" {
		t.Fatalf("currentRoot 推导不对: %q %q", info.CurrentRoot, info.CurrentBotName)
	}
	if _, running := h.IndexProcessStatus(); running {
		t.Fatal("get 不应强行拉起进程")
	}

	// 未配置(没有进程代)与未启动可区分。
	bare := &Host{app: &app.App{}}
	info, err = bare.indexPanelGet()
	if err != nil {
		t.Fatal(err)
	}
	if info.Process.State != "unconfigured" || info.CurrentRoot != "" {
		t.Fatalf("未配置状态不对: %+v currentRoot=%q", info.Process, info.CurrentRoot)
	}

	// 工作区不存在时 currentRoot 为空(机器人名仍给)。
	h2, _ := panelTestHost(t, filepath.Join(t.TempDir(), "不存在"))
	info, err = h2.indexPanelGet()
	if err != nil {
		t.Fatal(err)
	}
	if info.CurrentRoot != "" || info.CurrentBotName != "机器人甲" {
		t.Fatalf("工作区不存在应 currentRoot 为空: %q %q",
			info.CurrentRoot, info.CurrentBotName)
	}
}

// TestIndexPanelRootAndModeValidation 守住任意路径与非法 mode
// 一律拒绝,已打开/currentRoot 才放行;close 后账本同步、下次
// search 自动重开,rebuild 后账本保持已打开。
func TestIndexPanelRootAndModeValidation(t *testing.T) {
	workspace := t.TempDir()
	other := t.TempDir()
	h, stateFile := panelTestHost(t, workspace)

	// 任意路径:search/rebuild/close/openCacheDir/copyPath 全拒绝。
	if _, err := h.indexPanelSearch(IndexPanelSearchInput{
		Root: other, Query: "foo",
	}); err == nil || !strings.Contains(err.Error(), "拒绝任意路径") {
		t.Fatalf("search 任意 root 应拒绝,实际 err=%v", err)
	}
	for name, call := range map[string]func() error{
		"rebuild": func() error {
			_, err := h.indexPanelRebuild(IndexPanelRootInput{Root: other})
			return err
		},
		"closeRoot": func() error {
			_, err := h.indexPanelCloseRoot(IndexPanelRootInput{Root: other})
			return err
		},
		"openCacheDir": func() error {
			_, err := h.indexPanelOpenCacheDir(IndexPanelRootInput{Root: other})
			return err
		},
		"copyPath": func() error {
			_, err := h.indexPanelCopyPath(IndexPanelCopyPathInput{
				Root: other, Path: "a.go",
			})
			return err
		},
	} {
		if err := call(); err == nil {
			t.Fatalf("%s 任意 root 应拒绝", name)
		}
	}
	// 当前工作区但尚未打开:rebuild/close/openCacheDir 拒绝。
	if _, err := h.indexPanelRebuild(IndexPanelRootInput{Root: workspace}); err == nil {
		t.Fatal("未打开的 currentRoot rebuild 应拒绝")
	}
	if _, err := h.indexPanelCloseRoot(IndexPanelRootInput{}); err == nil {
		t.Fatal("未打开的 currentRoot close 应拒绝")
	}
	// mode/query/limit 校验在拉起进程之前。
	for _, in := range []IndexPanelSearchInput{
		{Root: workspace, Query: "foo", Mode: "semantic"},
		{Root: workspace, Query: "  "},
		{Root: workspace, Query: "foo", Limit: -1},
	} {
		if _, err := h.indexPanelSearch(in); err == nil {
			t.Fatalf("非法 search 参数应拒绝: %+v", in)
		}
	}
	if _, running := h.IndexProcessStatus(); running {
		t.Fatal("校验拒绝不应拉起进程")
	}

	// search currentRoot 自动 open,hits 透传。
	raw, err := h.indexPanelSearch(IndexPanelSearchInput{
		Root: workspace, Query: "foo", Mode: "BM25", Limit: 500,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"path":"a.go"`) {
		t.Fatalf("hits 应透传: %s", raw)
	}
	// 运行中 get:进程 running+版本,roots 透传 0.3.0 字段。
	info, err := h.indexPanelGet()
	if err != nil {
		t.Fatal(err)
	}
	if info.Process.State != "running" || info.Process.Version != "0.3.0" ||
		!info.Index.Running || len(info.Index.Roots) != 1 ||
		!strings.Contains(string(info.Index.Roots[0]), `"cacheBytes":1234`) {
		t.Fatalf("运行中 get 不对: %+v roots=%s", info.Process, info.Index.Roots)
	}

	// rebuild 后账本保持已打开(可再次 rebuild/close)。
	if _, err := h.indexPanelRebuild(IndexPanelRootInput{Root: workspace}); err != nil {
		t.Fatal(err)
	}
	if got := countCalls(t, stateFile, "index.rebuild"); got != 1 {
		t.Fatalf("index.rebuild 应发一次,实际 %d", got)
	}
	// close 后账本清掉:rebuild 被拒,search 自动重开(open 第二次)。
	if _, err := h.indexPanelCloseRoot(IndexPanelRootInput{Root: workspace}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.indexPanelRebuild(IndexPanelRootInput{Root: workspace}); err == nil {
		t.Fatal("close 后 rebuild 应因账本已清被拒绝")
	}
	if _, err := h.indexPanelSearch(IndexPanelSearchInput{Query: "foo"}); err != nil {
		t.Fatal(err)
	}
	if got := countCalls(t, stateFile, "index.open"); got != 2 {
		t.Fatalf("close 后 search 应自动重开(open 共 2 次),实际 %d", got)
	}
}

// TestIndexPanelOpenCacheDir 守住 cacheDir 必须落在 IndexCacheDir
// 内才打开,打开走注入替身不真开文件管理器。
func TestIndexPanelOpenCacheDir(t *testing.T) {
	workspace := t.TempDir()
	h, _ := panelTestHost(t, workspace)
	inside := filepath.Join(h.app.IndexCacheDir(), "abc123")
	t.Setenv("ADA_INDEX_HELPER_CACHE_DIR", inside)

	var opened string
	oldOpen := indexPanelOpenPath
	indexPanelOpenPath = func(path string) error { opened = path; return nil }
	t.Cleanup(func() { indexPanelOpenPath = oldOpen })

	if _, err := h.indexPanelSearch(IndexPanelSearchInput{Query: "foo"}); err != nil {
		t.Fatal(err)
	}
	out, err := h.indexPanelOpenCacheDir(IndexPanelRootInput{Root: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if opened != inside || out["path"] != inside {
		t.Fatalf("应打开 cacheDir %q,实际 opened=%q out=%v", inside, opened, out)
	}

	// cacheDir 逃出缓存根:拒绝且不打开。
	outside := t.TempDir()
	h2, _ := panelTestHost(t, workspace)
	t.Setenv("ADA_INDEX_HELPER_CACHE_DIR", outside)
	opened = ""
	if _, err := h2.indexPanelSearch(IndexPanelSearchInput{Query: "foo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h2.indexPanelOpenCacheDir(IndexPanelRootInput{Root: workspace}); err == nil ||
		!strings.Contains(err.Error(), "拒绝打开") {
		t.Fatalf("cacheDir 在缓存根外应拒绝,实际 err=%v", err)
	}
	if opened != "" {
		t.Fatalf("拒绝时不应打开任何目录,实际 %q", opened)
	}
}

// TestIndexPanelCopyPath 守住相对路径拼绝对路径真写剪贴板(替身),
// 逃逸/绝对路径拒绝。
func TestIndexPanelCopyPath(t *testing.T) {
	workspace := t.TempDir()
	h, _ := panelTestHost(t, workspace)

	var copied string
	oldWrite := indexPanelWriteClipboard
	indexPanelWriteClipboard = func(text string) error { copied = text; return nil }
	t.Cleanup(func() { indexPanelWriteClipboard = oldWrite })

	out, err := h.indexPanelCopyPath(IndexPanelCopyPathInput{
		Root: workspace, Path: "pkg/a.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(workspace, "pkg", "a.go")
	if copied != want || out["path"] != want {
		t.Fatalf("剪贴板应为 %q,实际 copied=%q out=%v", want, copied, out)
	}
	for _, path := range []string{"../secret.txt", "pkg/../../secret.txt",
		"/etc/passwd", "", "."} {
		copied = ""
		if _, err := h.indexPanelCopyPath(IndexPanelCopyPathInput{
			Root: workspace, Path: path,
		}); err == nil {
			t.Fatalf("path %q 应拒绝", path)
		}
		if copied != "" {
			t.Fatalf("path %q 拒绝时不应写剪贴板", path)
		}
	}
}

// TestIndexPanelSetModelSameSource 守住面板开关写的是同一事实源
// Prefs.SemanticIndexModel 并落盘(开启方向与保存失败回滚在 app
// 层 TestSetSemanticIndexModelEnabled 覆盖,这里走关闭方向避免
// 测试里真下载模型)。
func TestIndexPanelSetModelSameSource(t *testing.T) {
	workspace := t.TempDir()
	h, _ := panelTestHost(t, workspace)
	configPath := filepath.Join(t.TempDir(), "config.json")
	restore := app.SetConfigPath(configPath)
	t.Cleanup(restore)

	h.app.Prefs.SemanticIndexModel = true
	info, err := h.indexPanelSetModel(IndexPanelSetModelInput{Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if h.app.Prefs.SemanticIndexModel || info.Model.Enabled {
		t.Fatalf("关开关应写回 Prefs 并反映在 get: prefs=%v model=%+v",
			h.app.Prefs.SemanticIndexModel, info.Model)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var prefs struct {
		SemanticIndexModel bool `json:"semanticIndexModel"`
	}
	if err := json.Unmarshal(data, &prefs); err != nil || prefs.SemanticIndexModel {
		t.Fatalf("落盘偏好应为关: %s err=%v", data, err)
	}
	// retryModel 关着时是空操作,返回 get 形状不报错。
	if _, err := h.indexPanelRetryModel(); err != nil {
		t.Fatal(err)
	}
}
