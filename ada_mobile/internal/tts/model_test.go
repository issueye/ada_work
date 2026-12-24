package tts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"time"
)

// fakeModelPackage 返回结构同真实包的 tar.bz2（顶层模型目录 +
// 关键文件）与 SHA256。标准库 compress/bzip2 只有解压没有压缩，
// 夹具预先生成后 base64 内嵌，避免为测试新增直接依赖。
// traversal=true 的夹具额外含 ../evil.txt 穿越条目。
func fakeModelPackage(t *testing.T, traversal bool) ([]byte, string) {
	t.Helper()
	encoded := "QlpoOTFBWSZTWYg/5FoAASJfgcrAQAP/0iolCAD/799QADEICDABGAGNDQ0AGQ0AAAAAMaGhoAMhoAAAAAIpJkpPaeqTyaYRlNoBlPU02p5qh7Uwv5fuNf3SgQkUmUsBJ2oqZZdufP/EhKiW6TTPKlxckKJAJA7uKfCSNaR+kjsK8jiWnzZEbU2J1p4aJIORIEHy8ifdQEiEpvTbJIL01V8564u7aRakUmk7LpGOLpWRCWHVr2rNw3cN/537uFUxJfyDxTrTYep8we558w5kHMxGgNyf4nVMRxLz0TIZAodML4wmnE+ybIwSUh0lC5ILSxew/qYHwZjUmczEk6VSqVMZkTQEl5p3pmzVDKmCWJOOouMoWHioH0LuSKcKEhEH/ItA"
	if traversal {
		encoded = "QlpoOTFBWSZTWYg7ah4AAT/fgcuCQAP/0iolCgD/799QADEICDABONsBpINQwmQwEYCYCNGjADRCCYBMIaYRkBkZA00YRURpTT0JsRkmmgNA0AyekNqYcPv5hrhmGSQGEpiU84BPQqpXPottu3jEcoN2KRplYOMxjAFIAMF27k+Eia0h7pDOYdPNebzEbppoxsogHWOYZroitQwBXZsJ9XpQAoMEuN1pDekgYxITPcFUG5Isa4I1lESktoDhtISZgj8EwaE8xEcnq7rLbK7uK5AwLH8BIQXBQigfDCoT/wXkC8qpLQ2p+ksqUn0bOB3pWVhQccOEMJ03F3KmeGCRiMxIpSBQTLYfiYFRYaU0FhFOOQciZDGZhtSK3jqSyzIlSYDMlMo4jonK0nOwQP8XckU4UJCIO2oe"
	}
	pkg, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pkg)
	return pkg, hex.EncodeToString(sum[:])
}

func newTestManager(t *testing.T, url string, pkg []byte, sha string) *ModelManager {
	t.Helper()
	m := NewModelManager(t.TempDir())
	m.url = url
	m.size = int64(len(pkg))
	m.sha256 = sha
	m.status.Total = m.size
	return m
}

func waitState(t *testing.T, m *ModelManager, want ModelState) ModelStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := m.Status(); st.State == want {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待模型状态 %v 超时，当前 %+v", want, m.Status())
	return ModelStatus{}
}

func TestModelConstants(t *testing.T) {
	if ModelSize != 147052523 {
		t.Fatalf("ModelSize = %d", ModelSize)
	}
	if ModelSHA256 != "259c9c8bc906d6078e4e0570421885dabb68b539c2f970fcbb890a58eeaf3e9c" {
		t.Fatalf("ModelSHA256 = %s", ModelSHA256)
	}
	if !strings.HasSuffix(ModelURL, "/tts-models/kokoro-int8-multi-lang-v1_1.tar.bz2") {
		t.Fatalf("ModelURL = %s", ModelURL)
	}
	m := NewModelManager("/cfg")
	if got, want := m.ModelDir(), filepath.Join("/cfg", "tts", ModelName); got != want {
		t.Fatalf("ModelDir = %s，期望 %s", got, want)
	}
}

func TestDownloadExtractReady(t *testing.T) {
	pkg, sha := fakeModelPackage(t, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, modelArchive, time.Time{}, bytes.NewReader(pkg))
	}))
	defer srv.Close()
	m := newTestManager(t, srv.URL, pkg, sha)
	var progress []ModelStatus
	if err := m.Start(func(st ModelStatus) { progress = append(progress, st) }); err != nil {
		t.Fatal(err)
	}
	st := waitState(t, m, StateReady)
	if st.Percent() != 100 || !ModelReady(m.ModelDir()) {
		t.Fatalf("就绪判定不对: %+v ready=%v", st, ModelReady(m.ModelDir()))
	}
	if _, err := os.Stat(m.partPath()); !os.IsNotExist(err) {
		t.Fatalf("就绪后 .part 应删除，stat err = %v", err)
	}
	if len(progress) == 0 || progress[len(progress)-1].State != StateReady {
		t.Fatalf("进度回调未收到就绪: %v", progress)
	}
	// 已就绪再 Start 直接回就绪，不重复下载。
	if err := m.Start(nil); err != nil {
		t.Fatal(err)
	}
	if m.Refresh().State != StateReady {
		t.Fatal("Refresh 应保持就绪")
	}
}

func TestDownloadResumeWithRange(t *testing.T) {
	pkg, sha := fakeModelPackage(t, false)
	var gotRange string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRange = r.Header.Get("Range")
		http.ServeContent(w, r, modelArchive, time.Time{}, bytes.NewReader(pkg))
	}))
	defer srv.Close()
	m := newTestManager(t, srv.URL, pkg, sha)
	// 预置一半 .part，下载应发 Range 续传而不是重下。
	half := len(pkg) / 2
	if err := os.MkdirAll(filepath.Dir(m.partPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.partPath(), pkg[:half], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.download(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "bytes=" + strconv.Itoa(half) + "-"
	if gotRange != want {
		t.Fatalf("Range = %q，期望 %q", gotRange, want)
	}
	if !ModelReady(m.ModelDir()) {
		t.Fatal("续传后应就绪")
	}
}

func TestDownloadServerIgnoresRangeRestarts(t *testing.T) {
	pkg, sha := fakeModelPackage(t, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 不支持 Range：忽略请求头，整包 200 返回。
		_, _ = w.Write(pkg)
	}))
	defer srv.Close()
	m := newTestManager(t, srv.URL, pkg, sha)
	if err := os.MkdirAll(filepath.Dir(m.partPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.partPath(), []byte("stale-partial-junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.download(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !ModelReady(m.ModelDir()) {
		t.Fatal("重下后应就绪")
	}
}

func TestDownloadHashMismatchDeletesPartAndFails(t *testing.T) {
	pkg, _ := fakeModelPackage(t, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(pkg)
	}))
	defer srv.Close()
	m := newTestManager(t, srv.URL, pkg, strings.Repeat("0", 64))
	if err := m.Start(nil); err != nil {
		t.Fatal(err)
	}
	st := waitState(t, m, StateFailed)
	if !strings.Contains(st.Err, "SHA256") {
		t.Fatalf("失败原因应提 SHA256: %q", st.Err)
	}
	if _, err := os.Stat(m.partPath()); !os.IsNotExist(err) {
		t.Fatalf("哈希不符应删包，stat err = %v", err)
	}
	if ModelReady(m.ModelDir()) {
		t.Fatal("哈希不符不应就绪")
	}
}

func TestExtractRejectsPathTraversal(t *testing.T) {
	pkg, sha := fakeModelPackage(t, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(pkg)
	}))
	defer srv.Close()
	m := newTestManager(t, srv.URL, pkg, sha)
	err := m.download(context.Background())
	if err == nil || !strings.Contains(err.Error(), "穿越") {
		t.Fatalf("穿越条目应被拒绝，实际 err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.baseDir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("穿越文件不应落盘")
	}
	if _, err := os.Stat(filepath.Join(m.baseDir, "tts", "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("穿越文件不应落盘到 tts 目录")
	}
}

func TestStateReadyRequiresKeyFiles(t *testing.T) {
	dir := t.TempDir()
	if ModelReady(dir) {
		t.Fatal("空目录不应就绪")
	}
	for _, name := range ModelKeyFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !ModelReady(dir) {
		t.Fatal("关键文件齐全应就绪")
	}
	if err := os.WriteFile(filepath.Join(dir, "voices.bin"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if ModelReady(dir) {
		t.Fatal("关键文件为空不应就绪")
	}
	if ModelReady("") {
		t.Fatal("空路径不应就绪")
	}
}
