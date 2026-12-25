package app

// 语义索引模型下载测试:全部走 httptest,不真连外网。覆盖校验成功、
// 哈希不符删文件报错、中断后整文件重下、开关关时不下载。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testModelFiles 造一份小文件清单(内容与锁定哈希自洽)。
func testModelFiles() ([]indexModelFile, map[string][]byte) {
	contents := map[string][]byte{
		"config.json":       []byte(`{"model":"test"}`),
		"modules.json":      []byte(`[]`),
		"tokenizer.json":    []byte(`{"vocab":{}}`),
		"model.safetensors": []byte(strings.Repeat("weights-", 4096)),
	}
	var files []indexModelFile
	for _, name := range []string{"config.json", "modules.json", "tokenizer.json", "model.safetensors"} {
		sum := sha256.Sum256(contents[name])
		files = append(files, indexModelFile{Name: name, SHA256: hex.EncodeToString(sum[:])})
	}
	return files, contents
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

func newTestModelManager(t *testing.T, baseURL string, files []indexModelFile) *indexModelManager {
	t.Helper()
	m := newIndexModelManager(filepath.Join(t.TempDir(), "models", IndexModelName), nil)
	m.baseURL = baseURL
	m.files = files
	return m
}

// TestIndexModelDownloadVerified 守住成功路径:流式下载 + 整文件
// SHA256 校验 + 原子改名,就绪后无 .part 残留,重复启动是空操作。
func TestIndexModelDownloadVerified(t *testing.T) {
	files, contents := testModelFiles()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := contents[filepath.Base(r.URL.Path)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	m := newTestModelManager(t, srv.URL, files)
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
	for name, want := range contents {
		got, err := os.ReadFile(filepath.Join(m.dir, name))
		if err != nil || string(got) != string(want) {
			t.Fatalf("文件 %s 落盘不对: err=%v len=%d", name, err, len(got))
		}
		if _, err := os.Stat(filepath.Join(m.dir, name+".part")); !os.IsNotExist(err) {
			t.Fatalf("不应留 .part: %s", name)
		}
	}
	if m.startDownload() {
		t.Fatal("已就绪时重复启动应是空操作")
	}
}

// TestIndexModelHashMismatchDeleted 守住校验不符:文件被删除、状态
// 明示失败可重试;源修好后重试只补缺的文件并就绪。
func TestIndexModelHashMismatchDeleted(t *testing.T) {
	files, contents := testModelFiles()
	bad := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		if bad && name == "tokenizer.json" {
			_, _ = w.Write([]byte(`{"vocab":{"tampered":1}}`))
			return
		}
		_, _ = w.Write(contents[name])
	}))
	defer srv.Close()

	m := newTestModelManager(t, srv.URL, files)
	m.startDownload()
	st := waitModelState(t, m, IndexModelFailed)
	if !strings.Contains(st.Err, "校验不符") || !strings.Contains(st.Err, "tokenizer.json") {
		t.Fatalf("失败原因应明示校验不符与文件名: %q", st.Err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "tokenizer.json")); !os.IsNotExist(err) {
		t.Fatal("校验不符的文件应被删除")
	}
	if _, err := os.Stat(filepath.Join(m.dir, "tokenizer.json.part")); !os.IsNotExist(err) {
		t.Fatal("校验不符不应留 .part")
	}
	// 已就绪的前两个文件保留,重试不重下它们也能就绪。
	bad = false
	m.startDownload()
	waitModelState(t, m, IndexModelReady)
}

// TestIndexModelInterruptedRetry 守住中断:连接中途断掉整文件作废
// (不续传、不留 .part),重试整文件重下成功。
func TestIndexModelInterruptedRetry(t *testing.T) {
	files, contents := testModelFiles()
	interrupt := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		data := contents[name]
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
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	m := newTestModelManager(t, srv.URL, files)
	m.startDownload()
	st := waitModelState(t, m, IndexModelFailed)
	if !strings.Contains(st.Err, "model.safetensors") {
		t.Fatalf("中断应报文件名: %q", st.Err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "model.safetensors.part")); !os.IsNotExist(err) {
		t.Fatal("中断不应留 .part")
	}
	if _, err := os.Stat(filepath.Join(m.dir, "model.safetensors")); !os.IsNotExist(err) {
		t.Fatal("中断的半成品不应改名成正式文件")
	}
	interrupt = false
	m.startDownload()
	waitModelState(t, m, IndexModelReady)
}

// TestSemanticIndexModelSwitch 守住开关口径:默认关不下载、
// IndexModelDirIfReady 为空(纯 BM25);开启才下载,就绪后才给目录;
// 关掉后目录立即收回。
func TestSemanticIndexModelSwitch(t *testing.T) {
	files, contents := testModelFiles()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write(contents[filepath.Base(r.URL.Path)])
	}))
	defer srv.Close()

	a := &App{}
	m := newTestModelManager(t, srv.URL, files)
	a.indexModelMgr = m

	if a.Prefs.SemanticIndexModel {
		t.Fatal("语义索引模型应默认关")
	}
	a.ApplySemanticIndexModelSetting()
	if hits != 0 {
		t.Fatalf("关着时不应下载,实际请求 %d 次", hits)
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
	before := hits
	a.RetryIndexModelDownload()
	if hits != before {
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
