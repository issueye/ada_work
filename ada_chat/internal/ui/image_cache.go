package ui

// 图片位图缓存(卡顿修复批5):LRU 上限+负缓存+异步解码。
// 旧口径:成功缓存无上限 map;坏图片(读不到/格式不支持)每帧
// 重读盘重试解码——长会话里一张坏图让每帧都付一次读盘+解码
// 失败;大图解码在 UI 线程同步跑,首帧卡顿。
//
// 新口径:
//   - LRU:至多 imageCacheMaxEntries 条、估算字节至多
//     imageCacheMaxBytes(w*h*4),超限淘汰最久未用;
//   - 负缓存:失败记 negUntil(TTL 内直接报不可用,不读盘),
//     TTL 过后重试一次(文件后出现/被修复能自愈);
//   - 异步解码:文件大于 imageAsyncMinBytes 时后台 goroutine
//     解码(并发上限 2,同 key 去重),界面先画「图片加载中」
//     占位,完成经 dispatch 回 UI 线程失效重绘;小图同步解
//     (占位闪烁比解码本身更贵),stat 失败立即负缓存。

import (
	"container/list"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	imageCacheMaxEntries = 128
	imageCacheMaxBytes   = 64 << 20
	imageNegTTL          = 30 * time.Second
	imageAsyncMinBytes   = 256 << 10
	imageDecodeWorkers   = 2
)

// bitmapState 是位图查询结果态。
type bitmapState int

const (
	bitmapReady bitmapState = iota
	bitmapPending
	bitmapMissing
)

type imageCacheEntry struct {
	key      string
	bmp      *ui.Bitmap
	bytes    int64
	negUntil time.Time
	pending  bool
	elem     *list.Element
}

type imageCache struct {
	mu      sync.Mutex
	entries map[string]*imageCacheEntry
	lru     *list.List // front=最久未用,值 *imageCacheEntry
	total   int64
	now     func() time.Time
	// decode 读盘+解码(测试可注入计数/阻塞)。
	decode func(path string, side int) (*ui.Bitmap, error)
	// onReady 异步解码完成回调(任意 goroutine,宿主投递回 UI)。
	onReady func()
	sem     chan struct{}
	// reads 统计真实读盘解码次数(基准/守卫)。
	reads int
}

func newImageCache(onReady func()) *imageCache {
	return &imageCache{
		entries: map[string]*imageCacheEntry{},
		lru:     list.New(),
		now:     time.Now,
		decode:  decodeBitmapFile,
		onReady: onReady,
		sem:     make(chan struct{}, imageDecodeWorkers),
	}
}

func decodeBitmapFile(path string, side int) (*ui.Bitmap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ui.DecodeBitmapScaled(data, side)
}

func imageCacheKey(path string, side int) string {
	return path + "\x00" + strconv.Itoa(side)
}

// get 查询位图:命中 ready/负缓存/pending 直接返回;未命中按
// 文件大小同步解或异步解。path 为空报 missing。
func (c *imageCache) get(path string, side int) (*ui.Bitmap, bitmapState) {
	if path == "" {
		return nil, bitmapMissing
	}
	key := imageCacheKey(path, side)
	c.mu.Lock()
	if e, ok := c.entries[key]; ok {
		c.lru.MoveToBack(e.elem)
		switch {
		case e.pending:
			c.mu.Unlock()
			return nil, bitmapPending
		case e.bmp != nil:
			bmp := e.bmp
			c.mu.Unlock()
			return bmp, bitmapReady
		case c.now().Before(e.negUntil):
			c.mu.Unlock()
			return nil, bitmapMissing
		}
		// 负缓存过期:落到重试。
	}
	c.mu.Unlock()

	// stat 定同步/异步与立即负缓存:stat 失败不进 goroutine。
	fi, err := os.Stat(path)
	if err != nil {
		c.store(key, nil)
		return nil, bitmapMissing
	}
	if fi.Size() <= imageAsyncMinBytes {
		bmp, derr := c.decodeCounted(path, side)
		if derr != nil || bmp == nil {
			c.store(key, nil)
			return nil, bitmapMissing
		}
		c.store(key, bmp)
		return bmp, bitmapReady
	}
	// 异步:先占 pending 防重复解码,后台完成回填+通知。
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && (e.pending || e.bmp != nil) {
		c.lru.MoveToBack(e.elem)
		bmp, pending := e.bmp, e.pending
		c.mu.Unlock()
		if pending {
			return nil, bitmapPending
		}
		return bmp, bitmapReady
	}
	e := c.entryLocked(key)
	e.pending = true
	e.bmp = nil
	e.negUntil = time.Time{}
	c.mu.Unlock()
	go func() {
		c.sem <- struct{}{}
		bmp, derr := c.decodeCounted(path, side)
		<-c.sem
		if derr != nil {
			bmp = nil
		}
		c.store(key, bmp)
		if c.onReady != nil {
			c.onReady()
		}
	}()
	return nil, bitmapPending
}

func (c *imageCache) decodeCounted(path string, side int) (*ui.Bitmap, error) {
	c.mu.Lock()
	c.reads++
	c.mu.Unlock()
	return c.decode(path, side)
}

// entryLocked 取或建条目并置 LRU 尾。调用方持 mu。
func (c *imageCache) entryLocked(key string) *imageCacheEntry {
	if e, ok := c.entries[key]; ok {
		c.lru.MoveToBack(e.elem)
		return e
	}
	e := &imageCacheEntry{key: key}
	e.elem = c.lru.PushBack(e)
	c.entries[key] = e
	return e
}

// store 回填解码结果(bmp nil=负缓存)并按上限淘汰。
func (c *imageCache) store(key string, bmp *ui.Bitmap) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entryLocked(key)
	c.total -= e.bytes
	e.pending = false
	e.bmp = bmp
	e.bytes = 0
	if bmp != nil {
		w, h := ui.ImageSize(bmp)
		e.bytes = int64(w) * int64(h) * 4
		e.negUntil = time.Time{}
	} else {
		e.negUntil = c.now().Add(imageNegTTL)
	}
	c.total += e.bytes
	c.evictLocked(e)
}

// evictLocked 超条数/字节上限时从 LRU 头淘汰(pending 不淘汰,
// keep 本条不淘汰——单图超字节上限也保留,免得永远解不出)。
func (c *imageCache) evictLocked(keep *imageCacheEntry) {
	for len(c.entries) > imageCacheMaxEntries || c.total > imageCacheMaxBytes {
		var victim *imageCacheEntry
		for el := c.lru.Front(); el != nil; el = el.Next() {
			e := el.Value.(*imageCacheEntry)
			if e == keep || e.pending {
				continue
			}
			victim = e
			break
		}
		if victim == nil {
			return
		}
		c.lru.Remove(victim.elem)
		delete(c.entries, victim.key)
		c.total -= victim.bytes
	}
}

// stats 返回条数/估算字节/真实解码次数(基准/守卫)。
func (c *imageCache) stats() (entries int, bytes int64, reads int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries), c.total, c.reads
}
