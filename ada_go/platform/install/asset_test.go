package install_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/install"
	plugin "github.com/issueye/ada_plugin"
)

// assetData 造确定性伪随机内容(不同 seed 内容不同)。
func assetData(seed, n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i*31 + seed*17 + 7)
	}
	return data
}

func makeAsset(name, url string, data []byte, path string) plugin.Asset {
	sum := sha256.Sum256(data)
	return plugin.Asset{
		Name: name, URL: url, SHA256: hex.EncodeToString(sum[:]),
		Size: int64(len(data)), Path: path,
	}
}

func newStore(t *testing.T) *install.AssetStore {
	t.Helper()
	return &install.AssetStore{Dir: t.TempDir(), RetryBase: time.Millisecond}
}

func cacheFile(store *install.AssetStore, a plugin.Asset) string {
	return filepath.Join(store.Dir, a.SHA256[:2], a.SHA256)
}

// rangeServer 是支持 Range 的静态服务(ServeContent 自带 206/416),
// 记录每次请求的 Range 头。
type rangeServer struct {
	*httptest.Server
	mu     sync.Mutex
	ranges []string
}

func newRangeServer(t *testing.T, data []byte) *rangeServer {
	t.Helper()
	rs := &rangeServer{}
	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		rs.ranges = append(rs.ranges, r.Header.Get("Range"))
		rs.mu.Unlock()
		http.ServeContent(w, r, "asset.bin", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(rs.Close)
	return rs
}

func (rs *rangeServer) requests() []string {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return append([]string(nil), rs.ranges...)
}

func seedPart(t *testing.T, store *install.AssetStore, a plugin.Asset, prefix []byte) {
	t.Helper()
	part := cacheFile(store, a) + ".part"
	if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, prefix, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// 正常下载:内容寻址落盘、进度终态、二次 Ensure 命中不发请求。
func TestAssetEnsureDownloadAndHit(t *testing.T) {
	data := assetData(1, 300_000)
	srv := newRangeServer(t, data)
	store := newStore(t)
	a := makeAsset("model", srv.URL+"/model.bin", data, "models/model.bin")

	var progresses []install.AssetProgress
	path, err := store.Ensure(context.Background(), a, func(p install.AssetProgress) {
		progresses = append(progresses, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != cacheFile(store, a) {
		t.Fatalf("缓存路径应为内容寻址 %s,得到 %s", cacheFile(store, a), path)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("缓存内容与源不一致")
	}
	if len(progresses) == 0 {
		t.Fatal("应有进度回调")
	}
	for i := 1; i < len(progresses); i++ {
		if progresses[i].Done < progresses[i-1].Done {
			t.Fatalf("进度应单调不减: %+v", progresses)
		}
	}
	last := progresses[len(progresses)-1]
	if last.Done != a.Size || last.Total != a.Size || last.Name != "model" {
		t.Fatalf("终态进度不对: %+v", last)
	}
	// 节流:300KB 不该每个 32KB 读块都回调。
	if len(progresses) > 10 {
		t.Fatalf("进度回调未节流: %d 次", len(progresses))
	}

	path2, err := store.Ensure(context.Background(), a, nil)
	if err != nil || path2 != path {
		t.Fatalf("二次 Ensure 应命中: %s %v", path2, err)
	}
	if got := srv.requests(); len(got) != 1 {
		t.Fatalf("命中不应再发请求,共 %d 次", len(got))
	}
}

// 断点续传:预置 .part 前缀,请求带 Range 且只补尾部。
func TestAssetResume(t *testing.T) {
	data := assetData(2, 200_000)
	srv := newRangeServer(t, data)
	store := newStore(t)
	a := makeAsset("model", srv.URL, data, "model.bin")
	seedPart(t, store, a, data[:80_000])

	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("续传结果内容不一致")
	}
	reqs := srv.requests()
	if len(reqs) != 1 || reqs[0] != "bytes=80000-" {
		t.Fatalf("应发一次 Range 续传请求,得到 %v", reqs)
	}
	if _, err := os.Stat(cacheFile(store, a) + ".part"); !os.IsNotExist(err) {
		t.Fatal("成功后 .part 应已改名消失")
	}
}

// .part 已完整:本地验哈希直接落盘,不发请求(不等服务端 416)。
func TestAssetCompletePartNoRequest(t *testing.T) {
	data := assetData(3, 50_000)
	srv := newRangeServer(t, data)
	store := newStore(t)
	a := makeAsset("model", srv.URL, data, "model.bin")
	seedPart(t, store, a, data)

	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("内容不一致")
	}
	if got := srv.requests(); len(got) != 0 {
		t.Fatalf("完整 .part 不应发请求,发了 %d 次", len(got))
	}
}

// 服务端不支持 Range(回 200 整文件):截断 .part 重下。
func TestAssetRangeUnsupported(t *testing.T) {
	data := assetData(4, 120_000)
	var ranges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		_, _ = w.Write(data) // 忽略 Range
	}))
	defer srv.Close()
	store := newStore(t)
	a := makeAsset("model", srv.URL, data, "model.bin")
	seedPart(t, store, a, data[:50_000])

	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("整文件重下结果不一致")
	}
	if len(ranges) != 1 || ranges[0] != "bytes=50000-" {
		t.Fatalf("应先试续传,请求记录 %v", ranges)
	}
}

// 服务端对 Range 回 416(断点与服务端对不上):清 .part 从零重下。
func TestAssetRangeNotSatisfiableRestarts(t *testing.T) {
	data := assetData(5, 90_000)
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Header.Get("Range") != "" {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	store := newStore(t)
	a := makeAsset("model", srv.URL, data, "model.bin")
	seedPart(t, store, a, data[:40_000])

	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("416 后重下结果不一致")
	}
	if count.Load() != 2 {
		t.Fatalf("应 416 后重发一次,共 %d 次", count.Load())
	}
}

// 哈希不符:明示错误、删 .part、不进缓存。
func TestAssetHashMismatch(t *testing.T) {
	declared := assetData(6, 60_000)
	served := assetData(7, 60_000) // 同大小、不同内容
	srv := newRangeServer(t, served)
	store := newStore(t)
	a := makeAsset("model", srv.URL, declared, "model.bin")

	_, err := store.Ensure(context.Background(), a, nil)
	if !errors.Is(err, install.ErrAssetHashMismatch) {
		t.Fatalf("应报哈希不符,得到 %v", err)
	}
	if _, err := os.Stat(cacheFile(store, a)); !os.IsNotExist(err) {
		t.Fatal("哈希不符不应进缓存")
	}
	if _, err := os.Stat(cacheFile(store, a) + ".part"); !os.IsNotExist(err) {
		t.Fatal("哈希不符应删 .part")
	}
}

// 中断后恢复:首次响应中途断开(声明长度未发满),.part 保留;
// 第二次 Ensure 续传成功。
func TestAssetInterruptThenResume(t *testing.T) {
	data := assetData(8, 200_000)
	var broken atomic.Bool
	broken.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() {
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			_, _ = w.Write(data[:70_000])
			return // 未发满就结束,客户端读到意外 EOF
		}
		http.ServeContent(w, r, "asset.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	store := newStore(t)
	store.Retries = -1 // 关重试,看单次中断的落点
	a := makeAsset("model", srv.URL, data, "model.bin")

	if _, err := store.Ensure(context.Background(), a, nil); err == nil {
		t.Fatal("中断应报错")
	}
	fi, err := os.Stat(cacheFile(store, a) + ".part")
	if err != nil || fi.Size() == 0 || fi.Size() >= a.Size {
		t.Fatalf(".part 应保留已收部分: %v %+v", err, fi)
	}

	broken.Store(false)
	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("恢复续传结果不一致")
	}
}

// ctx 取消:保留 .part 可续,错误是 ctx 的。
func TestAssetCancelKeepsPart(t *testing.T) {
	data := assetData(9, 300_000)
	wrote := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			http.ServeContent(w, r, "asset.bin", time.Time{}, bytes.NewReader(data))
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		_, _ = w.Write(data[:100_000])
		w.(http.Flusher).Flush()
		once.Do(func() { close(wrote) })
		<-r.Context().Done() // 挂住,等客户端取消
	}))
	defer srv.Close()
	store := newStore(t)
	a := makeAsset("model", srv.URL, data, "model.bin")

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := store.Ensure(ctx, a, nil)
		errCh <- err
	}()
	<-wrote
	time.Sleep(100 * time.Millisecond) // 等客户端把已发部分落进 .part
	cancel()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应报 context.Canceled,得到 %v", err)
	}
	fi, err := os.Stat(cacheFile(store, a) + ".part")
	if err != nil || fi.Size() == 0 {
		t.Fatalf("取消后 .part 应保留已收部分: %v %+v", err, fi)
	}

	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("取消后恢复续传结果不一致")
	}
}

// 并发同资产去重:只发一次请求,全体共享结果与终态进度。
func TestAssetConcurrentDedup(t *testing.T) {
	data := assetData(10, 150_000)
	var count atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		once.Do(func() { close(started) })
		<-release
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	store := newStore(t)
	a := makeAsset("model", srv.URL, data, "model.bin")

	const n = 8
	paths := make([]string, n)
	errs := make([]error, n)
	finals := make([]install.AssetProgress, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			paths[i], errs[i] = store.Ensure(context.Background(), a, func(p install.AssetProgress) {
				finals[i] = p
			})
		}(i)
	}
	<-started
	time.Sleep(50 * time.Millisecond) // 让其余 goroutine 都搭上单飞
	close(release)
	wg.Wait()

	if count.Load() != 1 {
		t.Fatalf("并发同资产只应下载一次,发了 %d 次请求", count.Load())
	}
	for i := 0; i < n; i++ {
		if errs[i] != nil || paths[i] != cacheFile(store, a) {
			t.Fatalf("第 %d 个 Ensure 结果不对: %s %v", i, paths[i], errs[i])
		}
		if finals[i].Done != a.Size {
			t.Fatalf("第 %d 个应收到终态进度,得到 %+v", i, finals[i])
		}
	}
}

// 4xx 不重试,5xx 退避重试后成功。
func TestAssetRetryPolicy(t *testing.T) {
	data := assetData(11, 10_000)
	var count404 atomic.Int32
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count404.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()
	store := newStore(t)
	a := makeAsset("model", srv404.URL, data, "model.bin")
	if _, err := store.Ensure(context.Background(), a, nil); err == nil {
		t.Fatal("404 应报错")
	}
	if count404.Load() != 1 {
		t.Fatalf("4xx 不应重试,发了 %d 次", count404.Load())
	}

	var count500 atomic.Int32
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count500.Add(1) <= 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv500.Close()
	a.URL = srv500.URL
	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) || count500.Load() != 3 {
		t.Fatalf("5xx 应重试到成功: 请求 %d 次", count500.Load())
	}
}

// 配额淘汰:LRU 最旧先走,刚 Ensure 的不淘汰;单项超配额也保留(软上限)。
func TestAssetQuotaEviction(t *testing.T) {
	const size = 40_000
	datas := map[string][]byte{"a": assetData(21, size), "b": assetData(22, size), "c": assetData(23, size)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(datas[r.URL.Path[1:]])
	}))
	defer srv.Close()
	store := newStore(t)
	store.Quota = 2 * size // 只容两项
	assets := map[string]plugin.Asset{}
	for name, data := range datas {
		assets[name] = makeAsset(name, srv.URL+"/"+name, data, name+".bin")
	}
	ctx := context.Background()
	for _, name := range []string{"a", "b"} {
		if _, err := store.Ensure(ctx, assets[name], nil); err != nil {
			t.Fatal(err)
		}
	}
	// 明确 LRU 次序:a 最旧,b 次之(不靠时钟分辨率)。
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(cacheFile(store, assets["a"]), old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure(ctx, assets["c"], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cacheFile(store, assets["a"])); !os.IsNotExist(err) {
		t.Fatal("超额应淘汰最久未用的 a")
	}
	for _, name := range []string{"b", "c"} {
		if _, err := os.Stat(cacheFile(store, assets[name])); err != nil {
			t.Fatalf("%s 不应被淘汰: %v", name, err)
		}
	}

	// 命中刷新访问时间:b 命中后变最新,再下 a 应淘汰 c。
	if _, err := store.Ensure(ctx, assets["b"], nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(cacheFile(store, assets["c"]), old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure(ctx, assets["a"], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cacheFile(store, assets["c"])); !os.IsNotExist(err) {
		t.Fatal("应淘汰最久未用的 c")
	}

	// 单项大于配额:刚 Ensure 的不淘汰自己。
	tiny := newStore(t)
	tiny.Quota = size / 2
	path, err := tiny.Ensure(ctx, assets["a"], nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("单项超配额应保留(软上限): %v", err)
	}
}

// VerifyOnHit:默认命中只查大小(损坏不察觉),打开后验哈希并重下修复。
func TestAssetVerifyOnHit(t *testing.T) {
	data := assetData(12, 30_000)
	srv := newRangeServer(t, data)
	store := newStore(t)
	a := makeAsset("model", srv.URL, data, "model.bin")
	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := assetData(13, len(data))
	if err := os.WriteFile(path, corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
	if got := srv.requests(); len(got) != 1 {
		t.Fatalf("默认命中只查大小,不应重下,请求 %d 次", len(got))
	}
	store.VerifyOnHit = true
	path, err = store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("VerifyOnHit 应发现损坏并重下修复")
	}
	if got := srv.requests(); len(got) != 2 {
		t.Fatalf("VerifyOnHit 应重下一次,请求 %d 次", len(got))
	}
}

// Materialize:嵌套落点、硬链接同 inode、覆盖重落、淘汰不影响落点。
func TestAssetMaterialize(t *testing.T) {
	dataA := assetData(31, 50_000)
	dataB := assetData(32, 50_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			_, _ = w.Write(dataA)
		} else {
			_, _ = w.Write(dataB)
		}
	}))
	defer srv.Close()
	store := newStore(t)
	assets := []plugin.Asset{
		makeAsset("a", srv.URL+"/a", dataA, "models/a.bin"),
		makeAsset("b", srv.URL+"/b", dataB, "b.bin"),
	}
	dest := t.TempDir()
	if err := store.Materialize(context.Background(), assets, dest, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, filepath.Join(dest, "models", "a.bin")), dataA) {
		t.Fatal("落点 a 内容不一致")
	}
	if !bytes.Equal(readFile(t, filepath.Join(dest, "b.bin")), dataB) {
		t.Fatal("落点 b 内容不一致")
	}
	// 同卷应硬链接:落点与缓存同一 inode。
	cacheInfo, err := os.Stat(cacheFile(store, assets[0]))
	if err != nil {
		t.Fatal(err)
	}
	destInfo, err := os.Stat(filepath.Join(dest, "models", "a.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(cacheInfo, destInfo) {
		t.Fatal("同卷 Materialize 应硬链接")
	}
	// 重落覆盖不报错。
	if err := store.Materialize(context.Background(), assets, dest, nil); err != nil {
		t.Fatalf("重落应覆盖成功: %v", err)
	}
	// 缓存淘汰(手动删条目模拟)不影响已落盘文件。
	if err := os.Remove(cacheFile(store, assets[0])); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, filepath.Join(dest, "models", "a.bin")), dataA) {
		t.Fatal("缓存淘汰不应影响已落盘资产")
	}
}

// Materialize 路径越界/保留名/重复:全部先校验拒绝,不发任何请求。
func TestAssetMaterializeRejectsBadPaths(t *testing.T) {
	data := assetData(41, 1_000)
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	store := newStore(t)
	bad := []string{"../evil.bin", "a/../../evil.bin", "/abs.bin", "a//b.bin", "./a.bin",
		"a\\b.bin", "plugin.json", "sub/Plugin.JSON", "", ".", "C:/evil.bin"}
	for _, p := range bad {
		a := makeAsset("x", srv.URL, data, p)
		if err := store.Materialize(context.Background(), []plugin.Asset{a}, t.TempDir(), nil); err == nil {
			t.Fatalf("path %q 应拒绝", p)
		}
	}
	dup := []plugin.Asset{
		makeAsset("x", srv.URL, data, "a.bin"),
		makeAsset("y", srv.URL, data, "A.BIN"),
	}
	if err := store.Materialize(context.Background(), dup, t.TempDir(), nil); err == nil {
		t.Fatal("大小写折叠重复 path 应拒绝")
	}
	if count.Load() != 0 {
		t.Fatalf("校验拒绝不应下载,发了 %d 次请求", count.Load())
	}
}

// Materialize 父目录符号链接逃逸:字面路径在界内、解析后在界外,拒绝。
func TestAssetMaterializeSymlinkEscape(t *testing.T) {
	data := assetData(42, 1_000)
	srv := newRangeServer(t, data)
	store := newStore(t)
	dest := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dest, "sub")); err != nil {
		t.Skipf("本机不能建符号链接: %v", err)
	}
	a := makeAsset("x", srv.URL, data, "sub/evil.bin")
	if err := store.Materialize(context.Background(), []plugin.Asset{a}, dest, nil); err == nil {
		t.Fatal("符号链接逃逸应拒绝")
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.bin")); !os.IsNotExist(err) {
		t.Fatal("不应写到落点目录外")
	}
}

// FetchArtifact 走引擎:5xx 重试、超 16MiB 上限拒绝。
func TestFetchArtifactViaEngine(t *testing.T) {
	payload := assetData(51, 20_000)
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	data, err := install.FetchArtifact(context.Background(), srv.URL+"/p.zip")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, payload) || count.Load() != 2 {
		t.Fatalf("artifact 应重试后成功: 请求 %d 次", count.Load())
	}

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1<<20)
		for i := int64(0); i <= install.ArtifactLimit; i += int64(len(chunk)) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer big.Close()
	if _, err := install.FetchArtifact(context.Background(), big.URL+"/big.zip"); err == nil {
		t.Fatal("超过 ArtifactLimit 应拒绝")
	}
}

// Adopt 认领旧文件:哈希对上进缓存且源保留,Ensure 不再发请求;
// 不存在/大小不符/哈希不符都返回 false 不报错,走下载兜底。
func TestAssetAdopt(t *testing.T) {
	data := assetData(61, 50_000)
	srv := newRangeServer(t, data)
	store := newStore(t)
	a := makeAsset("model.bin", srv.URL+"/model.bin", data, "model.bin")

	legacyDir := t.TempDir()
	legacy := filepath.Join(legacyDir, "model.bin")
	if ok, err := store.Adopt(a, legacy); ok || err != nil {
		t.Fatalf("源不存在应 (false,nil),得到 (%v,%v)", ok, err)
	}
	if err := os.WriteFile(legacy, assetData(62, len(data)), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.Adopt(a, legacy); ok || err != nil {
		t.Fatalf("哈希不符应 (false,nil),得到 (%v,%v)", ok, err)
	}
	if err := os.WriteFile(legacy, data[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.Adopt(a, legacy); ok || err != nil {
		t.Fatalf("大小不符应 (false,nil),得到 (%v,%v)", ok, err)
	}
	if err := os.WriteFile(legacy, data, 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err := store.Adopt(a, legacy)
	if err != nil || !ok {
		t.Fatalf("认领应成功: (%v,%v)", ok, err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal("认领后源文件应保留")
	}
	path, err := store.Ensure(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if path != cacheFile(store, a) || len(srv.requests()) != 0 {
		t.Fatalf("认领后 Ensure 应命中缓存零请求: path=%s 请求=%v", path, srv.requests())
	}
	// 缓存已有时再认领直接 true,不看源。
	if ok, err := store.Adopt(a, filepath.Join(legacyDir, "gone.bin")); !ok || err != nil {
		t.Fatalf("缓存已有应 (true,nil),得到 (%v,%v)", ok, err)
	}
}
