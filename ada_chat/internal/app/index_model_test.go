package app

// 语义索引模型下载测试:全部走 httptest,不真连外网。下载本体归
// assets 引擎(install.AssetStore),这里覆盖宿主口径:声明锁定值、
// Materialize 落盘、哈希不符明示失败、中断断点续传、旧目录认领
// 免重下、开关关时不下载。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	plugin "github.com/issueye/ada_plugin"
)

// testModelAssets 造一份小文件 assets 声明(内容与锁定哈希/大小
// 自洽),URL 指向 httptest 服务;生产声明值不变。
func testModelAssets(baseURL string) ([]plugin.Asset, map[string][]byte) {
	contents := map[string][]byte{
		"config.json":       []byte(`{"model":"test"}`),
		"modules.json":      []byte(`[]`),
		"tokenizer.json":    []byte(`{"vocab":{}}`),
		"model.safetensors": []byte(strings.Repeat("weights-", 4096)),
	}
	var assets []plugin.Asset
	for _, name := range []string{"config.json", "modules.json", "tokenizer.json", "model.safetensors"} {
		sum := sha256.Sum256(contents[name])
		assets = append(assets, plugin.Asset{
			Name: name, URL: baseURL + "/" + name,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(contents[name])), Path: name,
		})
	}
	return assets, contents
}

// modelServer 是支持 Range 的模型文件服务(ServeContent 自带
// 206/416),记录请求路径与 Range 头,供续传/零请求断言。
type modelServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string // "path range=..."
}

func newModelServer(t *testing.T, contents map[string][]byte) *modelServer {
	t.Helper()
	ms := &modelServer{}
	ms.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ms.mu.Lock()
		ms.requests = append(ms.requests, r.URL.Path+" range="+r.Header.Get("Range"))
		ms.mu.Unlock()
		data, ok := contents[filepath.Base(r.URL.Path)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, filepath.Base(r.URL.Path), time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(ms.Close)
	return ms
}

func (ms *modelServer) hits() int {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return len(ms.requests)
}

func (ms *modelServer) sawRange() bool {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for _, r := range ms.requests {
		if !strings.HasSuffix(r, "range=") {
			return true
		}
	}
	return false
}

func waitModelState(t *testing.T, m *indexModelManager, want IndexModelState) IndexModelStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st := m.status(true)
		if st.State == want {
			return st
		}
		if want != IndexModelFailed && st.State == IndexModelFailed {
			t.Fatalf("下载失败: %s", st.Err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等不到状态 %v,当前 %+v", want, m.status(true))
	return IndexModelStatus{}
}

func newTestModelManager(t *testing.T, baseURL string, assets []plugin.Asset) *indexModelManager {
	t.Helper()
	root := t.TempDir()
	m := newIndexModelManager(
		filepath.Join(root, "models", IndexModelName),
		filepath.Join(root, "assets-cache"), nil)
	m.assets = assets
	// 测试不走引擎重试退避:失败立刻明示,重试由状态机驱动。
	m.store.Retries = -1
	m.store.RetryBase = time.Millisecond
	return m
}

// TestIndexModelAssetsDeclaration 守住生产声明:四文件、https、
// 大小与 SHA256 锁定值(探针实测),改声明必须连这里一起改。
func TestIndexModelAssetsDeclaration(t *testing.T) {
	want := map[string]struct {
		sha  string
		size int64
	}{
		"config.json":       {"148e5691a6fcc553437156859701fba017a1ba5d340b170f17e0f3668fb861a7", 59},
		"modules.json":      {"a68dcbed0429dcdd5bfdca92b0b03cc30d09122c0a3fcf4758787d4b244e45b2", 278},
		"tokenizer.json":    {"107bbdcbad4bff1d299b7a4c3a2fb17c52890688b7dd0e4c9deab79d3c4f3d45", 1024340},
		"model.safetensors": {"75cf7a6c2171b230ad19b1e7d8e0b1aee86da5a02af8e7cacedd9921d227623c", 32490072},
	}
	if len(indexModelAssets) != len(want) {
		t.Fatalf("声明应为四文件,实际 %d 项", len(indexModelAssets))
	}
	for _, a := range indexModelAssets {
		w, ok := want[a.Name]
		if !ok || a.Path != a.Name || a.SHA256 != w.sha || a.Size != w.size {
			t.Fatalf("声明 %q 与锁定值不符: %+v", a.Name, a)
		}
		if a.URL != indexModelBaseURL+"/"+a.Name || !strings.HasPrefix(a.URL, "https://huggingface.co/") {
			t.Fatalf("声明 %q URL 不对: %s", a.Name, a.URL)
		}
	}
}

// TestIndexModelDownloadVerified 守住成功路径:引擎下载校验后
// Materialize 硬链接落盘,就绪后模型目录无 .part 残留、本体在
// assets 缓存里,重复启动是空操作。
func TestIndexModelDownloadVerified(t *testing.T) {
	_, contents := testModelAssets("")
	srv := newModelServer(t, contents)
	assets, _ := testModelAssets(srv.URL)

	m := newTestModelManager(t, srv.URL, assets)
	if st := m.status(true); st.State != IndexModelMissing {
		t.Fatalf("初始状态 = %v, want 未下载", st.State)
	}
	if !m.startDownload() {
		t.Fatal("应启动下载")
	}
	st := waitModelState(t, m, IndexModelReady)
	if st.Label() != "已就绪" {
		t.Fatalf("就绪文案 = %q", st.Label())
	}
	for _, a := range assets {
		got, err := os.ReadFile(filepath.Join(m.dir, a.Path))
		if err != nil || !bytes.Equal(got, contents[a.Name]) {
			t.Fatalf("文件 %s 落盘不对: err=%v len=%d", a.Name, err, len(got))
		}
		if _, err := os.Stat(filepath.Join(m.dir, a.Path+".part")); !os.IsNotExist(err) {
			t.Fatalf("模型目录不应留 .part: %s", a.Name)
		}
		cache := filepath.Join(m.store.Dir, a.SHA256[:2], a.SHA256)
		cacheInfo, err := os.Stat(cache)
		if err != nil {
			t.Fatalf("缓存本体应存在 %s: %v", a.Name, err)
		}
		modelInfo, err := os.Stat(filepath.Join(m.dir, a.Path))
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(cacheInfo, modelInfo) {
			t.Fatalf("文件 %s 应为缓存硬链接(不复制)", a.Name)
		}
	}
	if m.startDownload() {
		t.Fatal("已就绪时重复启动应是空操作")
	}
}

// TestIndexModelHashMismatchDeleted 守住校验不符:坏文件不落盘、
// 状态明示失败可重试;源修好后重试只补缺的文件并就绪。
func TestIndexModelHashMismatchDeleted(t *testing.T) {
	_, contents := testModelAssets("")
	bad := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		if bad && name == "tokenizer.json" {
			// 与声明同大小、内容不同,走哈希不符路径。
			_, _ = w.Write([]byte(`{"vocab":1 }`))
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(contents[name]))
	}))
	defer srv.Close()
	assets, _ := testModelAssets(srv.URL)

	m := newTestModelManager(t, srv.URL, assets)
	m.startDownload()
	st := waitModelState(t, m, IndexModelFailed)
	if !strings.Contains(st.Err, "哈希不符") || !strings.Contains(st.Err, "tokenizer.json") {
		t.Fatalf("失败原因应明示哈希不符与文件名: %q", st.Err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "tokenizer.json")); !os.IsNotExist(err) {
		t.Fatal("校验不符的文件不应落盘")
	}
	// 已就绪的前两个文件保留,重试不重下它们也能就绪。
	bad = false
	m.startDownload()
	waitModelState(t, m, IndexModelReady)
}

// TestIndexModelInterruptedResume 守住中断续传:连接中途断掉后
// 半成品只留在缓存 .part(模型目录无正式文件),重试带 Range
// 续传补齐,不整文件重下。
func TestIndexModelInterruptedResume(t *testing.T) {
	_, contents := testModelAssets("")
	interrupt := true
	var mu sync.Mutex
	var ranges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		data := contents[name]
		mu.Lock()
		ranges = append(ranges, name+" range="+r.Header.Get("Range"))
		mu.Unlock()
		if interrupt && name == "model.safetensors" {
			// 声明完整长度只写一半就断连接,模拟下载中断。
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			_, _ = w.Write(data[:len(data)/2])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			if hijacker, ok := w.(http.Hijacker); ok {
				conn, _, err := hijacker.Hijack()
				if err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	assets, _ := testModelAssets(srv.URL)

	m := newTestModelManager(t, srv.URL, assets)
	m.startDownload()
	st := waitModelState(t, m, IndexModelFailed)
	if !strings.Contains(st.Err, "model.safetensors") {
		t.Fatalf("中断应报文件名: %q", st.Err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "model.safetensors")); !os.IsNotExist(err) {
		t.Fatal("中断的半成品不应落盘成正式文件")
	}
	var safetensors plugin.Asset
	for _, a := range assets {
		if a.Name == "model.safetensors" {
			safetensors = a
		}
	}
	part := filepath.Join(m.store.Dir, safetensors.SHA256[:2], safetensors.SHA256+".part")
	if info, err := os.Stat(part); err != nil || info.Size() == 0 || info.Size() >= safetensors.Size {
		t.Fatalf("断点应保留在缓存 .part: err=%v info=%v", err, info)
	}
	interrupt = false
	m.startDownload()
	waitModelState(t, m, IndexModelReady)
	mu.Lock()
	defer mu.Unlock()
	resumed := false
	for _, r := range ranges {
		if strings.HasPrefix(r, "model.safetensors range=bytes=") && !strings.HasSuffix(r, "range=bytes=0-") {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("重试应带 Range 续传,请求记录: %v", ranges)
	}
}

// TestIndexModelLegacyAdopt 守住旧目录认领:旧版已下载文件哈希
// 对上直接进缓存、零网络请求就绪;损坏的旧文件不认领,只重下它。
func TestIndexModelLegacyAdopt(t *testing.T) {
	_, contents := testModelAssets("")
	srv := newModelServer(t, contents)
	assets, _ := testModelAssets(srv.URL)
	m := newTestModelManager(t, srv.URL, assets)

	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range contents {
		if err := os.WriteFile(filepath.Join(m.dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 旧实现中断残留的 .part 应被清掉。
	if err := os.WriteFile(filepath.Join(m.dir, "model.safetensors.part"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.startDownload()
	waitModelState(t, m, IndexModelReady)
	if srv.hits() != 0 {
		t.Fatalf("旧文件齐全应零请求认领,实际 %d 次", srv.hits())
	}
	if _, err := os.Stat(filepath.Join(m.dir, "model.safetensors.part")); !os.IsNotExist(err) {
		t.Fatal("旧 .part 应被清理")
	}

	// 损坏旧文件 + 清空缓存:只重下损坏的那一个。
	m2 := newTestModelManager(t, srv.URL, assets)
	if err := os.MkdirAll(m2.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range contents {
		if name == "tokenizer.json" {
			data = []byte(`{"vocab":1 }`)
		}
		if err := os.WriteFile(filepath.Join(m2.dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := srv.hits()
	m2.startDownload()
	waitModelState(t, m2, IndexModelReady)
	if got := srv.hits() - before; got != 1 {
		t.Fatalf("只应重下损坏文件,实际请求 %d 次", got)
	}
	got, err := os.ReadFile(filepath.Join(m2.dir, "tokenizer.json"))
	if err != nil || !bytes.Equal(got, contents["tokenizer.json"]) {
		t.Fatalf("损坏文件应被正确内容覆盖: err=%v got=%s", err, got)
	}
}

// TestSemanticIndexModelSwitch 守住开关口径:默认关不下载、
// IndexModelDirIfReady 为空(纯 BM25);开启才下载,就绪后才给目录;
// 关掉后目录立即收回。
func TestSemanticIndexModelSwitch(t *testing.T) {
	_, contents := testModelAssets("")
	srv := newModelServer(t, contents)
	assets, _ := testModelAssets(srv.URL)

	a := &App{}
	m := newTestModelManager(t, srv.URL, assets)
	a.indexModelMgr = m

	if a.Prefs.SemanticIndexModel {
		t.Fatal("语义索引模型应默认关")
	}
	a.ApplySemanticIndexModelSetting()
	if srv.hits() != 0 {
		t.Fatalf("关着时不应下载,实际请求 %d 次", srv.hits())
	}
	if dir := a.IndexModelDirIfReady(); dir != "" {
		t.Fatalf("关着时不应传 model-dir,实际 %q", dir)
	}

	a.Prefs.SemanticIndexModel = true
	if dir := a.IndexModelDirIfReady(); dir != "" {
		t.Fatalf("未就绪时不应传 model-dir,实际 %q", dir)
	}
	a.ApplySemanticIndexModelSetting()
	waitModelState(t, m, IndexModelReady)
	if dir := a.IndexModelDirIfReady(); dir != m.dir {
		t.Fatalf("就绪后 model-dir = %q, want %q", dir, m.dir)
	}

	a.Prefs.SemanticIndexModel = false
	a.ApplySemanticIndexModelSetting()
	if dir := a.IndexModelDirIfReady(); dir != "" {
		t.Fatalf("关掉后应收回 model-dir,实际 %q", dir)
	}
	// 重试入口在关着时同样不下载。
	before := srv.hits()
	a.RetryIndexModelDownload()
	if srv.hits() != before {
		t.Fatal("关着时重试不应下载")
	}
}

// TestIndexHelperTriState 守住批 B 三态覆盖对 index-helper 生效:
// 全局停用、每机器人显式关、显式开覆盖全局关。
func TestIndexHelperTriState(t *testing.T) {
	bot := &Bot{ID: 1, Workspace: t.TempDir()}
	a := &App{Bots: []*Bot{bot}}
	if !a.EffectivePluginEnabled(bot, IndexHelperPluginID) {
		t.Fatal("默认应启用")
	}
	a.Prefs.DisabledPlugins = []string{IndexHelperPluginID}
	if a.EffectivePluginEnabled(bot, IndexHelperPluginID) {
		t.Fatal("全局停用应生效")
	}
	bot.PluginOverrides = map[string]bool{IndexHelperPluginID: true}
	if !a.EffectivePluginEnabled(bot, IndexHelperPluginID) {
		t.Fatal("机器人显式开应覆盖全局关")
	}
	a.Prefs.DisabledPlugins = nil
	bot.PluginOverrides = map[string]bool{IndexHelperPluginID: false}
	if a.EffectivePluginEnabled(bot, IndexHelperPluginID) {
		t.Fatal("每机器人显式关应生效")
	}
	if got := a.EffectiveDisabledPluginIDs(bot); len(got) != 1 || got[0] != IndexHelperPluginID {
		t.Fatalf("有效停用集应含 index-helper: %v", got)
	}
}

// TestIsConfiguredWorkspace 守住已配置工作区集合判定。
func TestIsConfiguredWorkspace(t *testing.T) {
	ws := t.TempDir()
	orch := t.TempDir()
	a := &App{Bots: []*Bot{
		{ID: 1, Workspace: ws},
		{ID: 2, Workspace: t.TempDir(), Orchestration: &Orchestration{Workspace: orch}},
	}}
	if !a.IsConfiguredWorkspace(ws) || !a.IsConfiguredWorkspace(orch) {
		t.Fatal("机器人/编排工作区应在已配置集合内")
	}
	if a.IsConfiguredWorkspace(t.TempDir()) || a.IsConfiguredWorkspace("") {
		t.Fatal("未配置目录/空串不应通过")
	}
}

// TestSetSemanticIndexModelEnabled 守住同一事实源入口:改
// Prefs.SemanticIndexModel 并落盘,保存失败回滚内存值。管理器预置
// 数据目录不可用,开启不真下载。
func TestSetSemanticIndexModelEnabled(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	restore := SetConfigPath(configPath)
	t.Cleanup(restore)

	a := &App{}
	a.indexModelMgr = newIndexModelManager("", "", nil)

	if err := a.SetSemanticIndexModelEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !a.Prefs.SemanticIndexModel || !a.IndexModelStatus().Enabled {
		t.Fatal("开启应写回 Prefs 同一事实源")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"semanticIndexModel": true`) {
		t.Fatalf("开启应落盘: %s", data)
	}

	if err := a.SetSemanticIndexModelEnabled(false); err != nil {
		t.Fatal(err)
	}
	if a.Prefs.SemanticIndexModel {
		t.Fatal("关闭应写回 Prefs")
	}

	// 保存失败(偏好路径父级是文件)回滚,不应用新值。
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	restoreBlocked := SetConfigPath(filepath.Join(blocker, "config.json"))
	defer restoreBlocked()
	if err := a.SetSemanticIndexModelEnabled(true); err == nil {
		t.Fatal("保存失败应报错")
	}
	if a.Prefs.SemanticIndexModel {
		t.Fatal("保存失败应回滚内存偏好")
	}
}
