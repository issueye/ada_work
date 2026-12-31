package ui

// 卡顿修复批5:图片 LRU+负缓存+异步解码守卫。

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func fakeBitmap(w, h int) *ui.Bitmap {
	return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, w, h)))
}

func writeSizedFile(t *testing.T, dir, name string, size int) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestImageCacheNegativeCache:坏图片负缓存,重复查询不重读盘;
// TTL 过期后重试一次自愈。
func TestImageCacheNegativeCache(t *testing.T) {
	dir := t.TempDir()
	bad := writeSizedFile(t, dir, "bad.png", 64)
	now := time.Unix(1000, 0)
	var decodes atomic.Int32
	c := newImageCache(nil)
	c.now = func() time.Time { return now }
	c.decode = func(path string, side int) (*ui.Bitmap, error) {
		decodes.Add(1)
		return nil, errors.New("decode fail")
	}
	for i := 0; i < 20; i++ {
		if bmp, st := c.get(bad, 640); bmp != nil || st != bitmapMissing {
			t.Fatalf("坏图应 missing: bmp=%v st=%v", bmp, st)
		}
	}
	if n := decodes.Load(); n != 1 {
		t.Fatalf("负缓存期内只应解码一次,实际 %d", n)
	}
	if _, _, reads := c.stats(); reads != 1 {
		t.Fatalf("负缓存期内只应读盘一次,实际 %d", reads)
	}
	// TTL 过期:重试一次(文件修好即自愈)。
	now = now.Add(imageNegTTL + time.Second)
	c.decode = func(path string, side int) (*ui.Bitmap, error) {
		decodes.Add(1)
		return fakeBitmap(10, 10), nil
	}
	if bmp, st := c.get(bad, 640); bmp == nil || st != bitmapReady {
		t.Fatalf("TTL 过期应重试自愈: bmp=%v st=%v", bmp, st)
	}
	if n := decodes.Load(); n != 2 {
		t.Fatalf("过期后应再解码一次,实际 %d", n)
	}
	// 不存在的文件:stat 失败即负缓存,不进解码。
	missing := filepath.Join(dir, "nope.png")
	for i := 0; i < 5; i++ {
		c.get(missing, 640)
	}
	if n := decodes.Load(); n != 2 {
		t.Fatalf("不存在文件不应进解码,实际 %d", n)
	}
}

// TestImageCacheLRU:条数上限淘汰最旧,命中刷新次序。
func TestImageCacheLRU(t *testing.T) {
	dir := t.TempDir()
	c := newImageCache(nil)
	c.decode = func(path string, side int) (*ui.Bitmap, error) {
		return fakeBitmap(4, 4), nil
	}
	total := imageCacheMaxEntries + 2
	paths := make([]string, total)
	for i := range paths {
		paths[i] = writeSizedFile(t, dir, fmt.Sprintf("p%d.png", i), 32)
	}
	for i := 0; i < imageCacheMaxEntries; i++ {
		c.get(paths[i], 640)
	}
	c.get(paths[0], 640) // 刷新 p0,p1 变最旧
	c.get(paths[imageCacheMaxEntries], 640)
	c.get(paths[imageCacheMaxEntries+1], 640)
	if n, _, _ := c.stats(); n > imageCacheMaxEntries {
		t.Fatalf("条数超上限: %d", n)
	}
	_, _, readsBefore := c.stats()
	c.get(paths[0], 640)
	if _, _, reads := c.stats(); reads != readsBefore {
		t.Fatal("p0 命中刷新后不应被淘汰")
	}
	c.get(paths[1], 640)
	if _, _, reads := c.stats(); reads != readsBefore+1 {
		t.Fatal("p1 应已被 LRU 淘汰并重新读盘")
	}
}

// TestImageCacheAsyncDecode:大图异步解码先 pending,完成经
// onReady 通知;同 key 并发查询只解一次。
func TestImageCacheAsyncDecode(t *testing.T) {
	dir := t.TempDir()
	big := writeSizedFile(t, dir, "big.png", imageAsyncMinBytes+1)
	release := make(chan struct{})
	var decodes atomic.Int32
	ready := make(chan struct{}, 4)
	c := newImageCache(func() { ready <- struct{}{} })
	c.decode = func(path string, side int) (*ui.Bitmap, error) {
		decodes.Add(1)
		<-release
		return fakeBitmap(100, 80), nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if bmp, st := c.get(big, 640); bmp != nil || st != bitmapPending {
				t.Errorf("大图解码中应 pending: bmp=%v st=%v", bmp, st)
			}
		}()
	}
	wg.Wait()
	close(release)
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("异步解码完成应通知 onReady")
	}
	if n := decodes.Load(); n != 1 {
		t.Fatalf("同 key 只应解码一次,实际 %d", n)
	}
	if bmp, st := c.get(big, 640); bmp == nil || st != bitmapReady {
		t.Fatalf("完成后应 ready: bmp=%v st=%v", bmp, st)
	}
}
