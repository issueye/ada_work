// 大文件资产(assets)下载与缓存引擎:内容寻址缓存 + 断点续传 + 配额淘汰。
//
// 分工:插件 zip 是小包(见 artifact.go,16MiB 上限、整包读入解包),assets
// 是模型/运行时这类大文件——声明进清单受签名与同意覆盖(ada_plugin.Asset),
// 本体安装时按声明流式下载进共享缓存,再硬链接/复制落到插件目录。
// 本文件属 L2 基础设施(install),只懂「按哈希取文件」,不懂插件语义。
package install

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	plugin "github.com/issueye/ada_plugin"
)

// ErrAssetHashMismatch 是下载内容与声明 sha256 不符。此时 .part 已删除,
// 调用方重试 Ensure 会从零重下;不自动重试是因为哈希不符多半是声明或
// 源站内容错了,盲目重下只会重复烧流量。
var ErrAssetHashMismatch = errors.New("install: 资产哈希不符")

const (
	// assetDefaultRetries 是网络错误/5xx 的默认额外重试次数。
	assetDefaultRetries = 3
	// assetDefaultRetryBase 是退避基数,逐次翻倍、上限 assetRetryCap。
	assetDefaultRetryBase = 500 * time.Millisecond
	assetRetryCap         = 30 * time.Second
	// assetMaxRestarts 是「服务端状态与本地 .part 对不上」(416/Content-Range
	// 起点不符)时清掉 .part 从零重来的次数上限,防病态服务端死循环。
	assetMaxRestarts = 3
	// 进度节流:距上次回调满 100ms 或新增满 256KiB 才再回调,终态必回调。
	assetProgressInterval = 100 * time.Millisecond
	assetProgressBytes    = 256 << 10
)

// AssetProgress 是一次资产下载的进度快照。Total 是声明大小;Done 含断点
// 续传已有的前缀;BytesPerSecond 只按本次 Ensure 实际收到的字节算,
// 续传前缀不冒充速率。缓存命中时只回调一次 Done==Total、速率为 0。
type AssetProgress struct {
	Name           string
	Done, Total    int64
	BytesPerSecond float64
}

// AssetStore 是内容寻址资产缓存:Dir/<sha256 前2位>/<sha256>。
// 同一哈希跨插件、跨版本只存一份;Materialize 用硬链接(跨卷复制)把
// 本体落进插件目录,所以缓存淘汰不影响已落盘插件。
//
// 零值除 Dir 外可用。Store 含进程内单飞与钉住表,不要复制使用。
type AssetStore struct {
	// Dir 是缓存根目录(必填),不存在时自动创建。
	Dir string
	// Quota 是缓存总字节上限,<=0 不限。Ensure 后按 LRU(访问时间)
	// 淘汰超额部分;正在下载的 .part、本次刚 Ensure 的与被 Materialize
	// 钉住的不淘汰,所以单项大于 Quota 时缓存可暂时超额(软上限)。
	Quota int64
	// Client 为空用 http.DefaultClient。宿主应在此设 Transport 级超时
	// (拨号/TLS/响应头);大文件总时长不设默认上限,靠调用方 ctx。
	Client *http.Client
	// Retries 是网络错误/5xx/不完整响应的额外重试次数(4xx 不重试):
	// 0 用默认 3,负数不重试。
	Retries int
	// RetryBase 是退避基数,<=0 用默认 500ms,逐次翻倍、上限 30s;
	// 服务端给 Retry-After 时取较大者(同样封顶 30s)。
	RetryBase time.Duration
	// Timeout 是单次尝试的超时,0 不限(只靠 ctx)。超时按可重试处理,
	// .part 保留,下一次尝试续传。
	Timeout time.Duration
	// VerifyOnHit 为真时缓存命中也全量校验哈希,不符删缓存重下。
	// 默认只查大小:哈希在落盘时已校验,命中再全量读一遍大文件会让
	// 每次启动都付 O(size) 成本;代价是缓存静默损坏要到使用时才暴露。
	// 对缓存目录不可信的宿主可打开。
	VerifyOnHit bool

	mu      sync.Mutex
	flights map[string]*assetFlight // sha256 → 进行中的下载(单飞)
	pins    map[string]int          // sha256 → Materialize 钉住计数(淘汰豁免)
}

// assetFlight 是一次进行中的下载:等待者共享结果与进度。
type assetFlight struct {
	done  chan struct{}
	path  string
	err   error
	subs  []func(AssetProgress)
	last  AssetProgress
	hasIn bool
}

// cachePath 返回哈希在缓存内的路径。
func (s *AssetStore) cachePath(sha string) string {
	return filepath.Join(s.Dir, sha[:2], sha)
}

func (s *AssetStore) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return http.DefaultClient
}

// validateAsset 做引擎侧的最低限度校验。清单层(ada_plugin)已强制
// https、大小上限与 Path 规范;引擎只守自己依赖的不变量(哈希形状、
// 大小为正、URL 可请求),http 允许给本地镜像/测试——https 强制是
// 清单与同意层的职责,不在机制层重复。
func validateAsset(a plugin.Asset) error {
	if !isLowerHex64(a.SHA256) {
		return fmt.Errorf("install: 资产 %q sha256 必须是 64 位小写十六进制", a.Name)
	}
	if a.Size <= 0 {
		return fmt.Errorf("install: 资产 %q size 必须为正,得到 %d", a.Name, a.Size)
	}
	u, err := url.Parse(a.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("install: 资产 %q url 必须是 http/https 绝对地址,得到 %q", a.Name, a.URL)
	}
	return nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// Ensure 保证资产本体在缓存内,返回缓存文件路径。
//
// 命中(大小相符,默认不重验哈希,见 VerifyOnHit)直接返回;未命中流式
// 下载到 .part、校验大小与哈希后原子改名。并发同哈希单飞:后来者等
// 同一结果并共享进度,其 ctx 取消只退出等待、不打断下载;下载者 ctx
// 取消则全体拿到该错误,.part 保留,下次 Ensure 续传。
// progress 可为 nil;回调在下载 goroutine 上同步执行,必须快、不阻塞。
func (s *AssetStore) Ensure(ctx context.Context, a plugin.Asset, progress func(AssetProgress)) (string, error) {
	if s.Dir == "" {
		return "", fmt.Errorf("install: AssetStore.Dir 不能为空")
	}
	if err := validateAsset(a); err != nil {
		return "", err
	}
	if progress != nil {
		orig := progress
		progress = func(p AssetProgress) {
			if ctx.Err() == nil { // 已取消的等待者不再收进度
				orig(p)
			}
		}
	}
	dst := s.cachePath(a.SHA256)
	if s.cacheHit(dst, a) {
		s.touch(dst)
		if progress != nil {
			progress(AssetProgress{Name: a.Name, Done: a.Size, Total: a.Size})
		}
		s.evict(map[string]bool{a.SHA256: true})
		return dst, nil
	}

	// 单飞:已有同哈希下载就搭车,否则自己当下载者。
	s.mu.Lock()
	if s.flights == nil {
		s.flights = map[string]*assetFlight{}
	}
	if f, ok := s.flights[a.SHA256]; ok {
		if progress != nil {
			f.subs = append(f.subs, progress)
		}
		last, has := f.last, f.hasIn
		s.mu.Unlock()
		if progress != nil && has {
			progress(last) // 补发最近进度,等待者不用从 0 猜
		}
		select {
		case <-f.done:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if f.err != nil {
			return "", f.err
		}
		return s.checkSize(f.path, a)
	}
	f := &assetFlight{done: make(chan struct{})}
	if progress != nil {
		f.subs = append(f.subs, progress)
	}
	s.flights[a.SHA256] = f
	s.mu.Unlock()

	path, err := s.downloadAsset(ctx, a, dst, func(p AssetProgress) {
		s.mu.Lock()
		f.last, f.hasIn = p, true
		subs := make([]func(AssetProgress), len(f.subs))
		copy(subs, f.subs)
		s.mu.Unlock()
		for _, sub := range subs {
			sub(p)
		}
	})
	if err == nil {
		s.touch(dst)
		s.evict(map[string]bool{a.SHA256: true})
	}
	s.mu.Lock()
	f.path, f.err = path, err
	delete(s.flights, a.SHA256)
	close(f.done)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	return s.checkSize(path, a)
}

// checkSize 守单飞的边角:同哈希但声明大小不同(清单冲突)时,搭车者
// 不能把大小对不上的文件当自己的资产返回。
func (s *AssetStore) checkSize(path string, a plugin.Asset) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("install: 资产 %q 缓存文件不可用: %w", a.Name, err)
	}
	if fi.Size() != a.Size {
		return "", fmt.Errorf("install: 资产 %q 声明大小 %d 与缓存 %d 不符(同哈希声明冲突?)", a.Name, a.Size, fi.Size())
	}
	return path, nil
}

// cacheHit 报告缓存文件可直接用。大小不符视为损坏,删掉走重下;
// VerifyOnHit 时再全量验哈希,不符同样删掉。
func (s *AssetStore) cacheHit(dst string, a plugin.Asset) bool {
	fi, err := os.Stat(dst)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	if fi.Size() != a.Size {
		_ = os.Remove(dst)
		return false
	}
	if s.VerifyOnHit {
		sum, err := hashFile(dst)
		if err != nil || sum != a.SHA256 {
			_ = os.Remove(dst)
			return false
		}
	}
	return true
}

// touch 更新访问时间(LRU 时钟)。用 mtime 而非 atime:atime 常被
// relatime/noatime 挂载吞掉,mtime 语义由我们自己维护——内容寻址文件
// 本来不变,改 mtime 不丢信息。硬链接落盘的插件文件会共享这个时间,
// 无害。
func (s *AssetStore) touch(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// downloadAsset 把资产下到缓存路径:先下 .part(同目录,改名才原子),
// 校验通过后改名。双检命中防单飞登记前刚被别的 Store/进程下完。
func (s *AssetStore) downloadAsset(ctx context.Context, a plugin.Asset, dst string, emit func(AssetProgress)) (string, error) {
	if s.cacheHit(dst, a) {
		emit(AssetProgress{Name: a.Name, Done: a.Size, Total: a.Size})
		return dst, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", fmt.Errorf("install: 创建资产缓存目录失败: %w", err)
	}
	part := dst + ".part"
	err := s.fetch(ctx, fetchSpec{
		name: a.Name, url: a.URL, partPath: part,
		size: a.Size, sha256: a.SHA256, emit: emit,
	})
	if err != nil {
		return "", fmt.Errorf("install: 资产 %q 下载失败: %w", a.Name, err)
	}
	if err := os.Rename(part, dst); err != nil {
		return "", fmt.Errorf("install: 资产 %q 落入缓存失败: %w", a.Name, err)
	}
	return dst, nil
}

// Materialize 把资产逐项 Ensure 后落到 destDir/Path(硬链接优先、跨卷
// 复制)。逐项落盘而非先全下完再落:后一项的配额淘汰可能删掉前一项的
// 缓存条目,但已硬链接/复制的落点不受影响。落盘期间钉住该哈希,
// 本 Store 的淘汰不会在 Ensure 与链接之间把它删掉。
//
// 全部 Path 先校验再动手(越界/保留名/重复直接拒绝,不下任何文件);
// 中途失败时已落盘的项保留——调用方应在临时目录装配、成功后整体
// 改名,不要直接往已安装目录里 Materialize。
func (s *AssetStore) Materialize(ctx context.Context, assets []plugin.Asset, destDir string, progress func(AssetProgress)) error {
	if destDir == "" {
		return fmt.Errorf("install: Materialize destDir 不能为空")
	}
	seen := map[string]string{}
	for _, a := range assets {
		if err := validateAsset(a); err != nil {
			return err
		}
		if err := validateAssetPath(a.Path); err != nil {
			return fmt.Errorf("install: 资产 %q %w", a.Name, err)
		}
		if prev, dup := seen[strings.ToLower(a.Path)]; dup {
			return fmt.Errorf("install: 资产 path %q 与 %q 重复(大小写折叠后同名)", a.Path, prev)
		}
		seen[strings.ToLower(a.Path)] = a.Path
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("install: 创建资产落点目录失败: %w", err)
	}
	destEval, err := filepath.EvalSymlinks(destDir)
	if err != nil {
		return fmt.Errorf("install: 解析资产落点目录失败: %w", err)
	}
	for _, a := range assets {
		if err := s.materializeOne(ctx, a, destDir, destEval, progress); err != nil {
			return err
		}
	}
	return nil
}

// assetReservedNames 与 ada_plugin 的保留名一致:清单层已拒绝,这里是
// 落盘边界的第二道——下载内容覆盖 plugin.json 等于换掉插件身份。
var assetReservedNames = map[string]bool{
	"plugin.json":      true,
	"plugin.sig.json":  true,
	"ui.manifest.json": true,
}

// validateAssetPath 校验落点是规范相对路径(与清单层同一口径:
// Clean 后与原文一致,一次拒绝 ./、//、a/../b、尾斜杠)。
func validateAssetPath(p string) error {
	if p == "" {
		return fmt.Errorf("path 不能为空")
	}
	if strings.Contains(p, `\`) {
		return fmt.Errorf("path %q 含反斜杠,跨平台归一会撞名(用正斜杠)", p)
	}
	if path.IsAbs(p) || (len(p) >= 2 && p[1] == ':' && isASCIILetter(p[0])) {
		return fmt.Errorf("path %q 必须是相对路径(落点只在插件目录内)", p)
	}
	if path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("path %q 不是规范相对路径(不许 ./、..、重复斜杠或尾斜杠)", p)
	}
	if assetReservedNames[strings.ToLower(path.Base(p))] {
		return fmt.Errorf("path %q 落在保留名上(plugin.json/plugin.sig.json/ui.manifest.json 不许被资产覆盖)", p)
	}
	return nil
}

func isASCIILetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// materializeOne 落一项:钉住 → Ensure → 链接/复制。缓存条目若被
// 别的 Store/进程淘汰(链接时不存在),重 Ensure 一次再落。
func (s *AssetStore) materializeOne(ctx context.Context, a plugin.Asset, destDir, destEval string, progress func(AssetProgress)) error {
	s.pin(a.SHA256, 1)
	defer s.pin(a.SHA256, -1)
	dst := filepath.Join(destDir, filepath.FromSlash(a.Path))
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("install: 资产 %q 创建落点目录失败: %w", a.Name, err)
	}
	// 父目录链里若有预置符号链接指向 destDir 外,Join 的字面路径看不
	// 出来,必须按解析后路径守界。
	parentEval, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("install: 资产 %q 解析落点目录失败: %w", a.Name, err)
	}
	if parentEval != destEval && !strings.HasPrefix(parentEval, destEval+string(filepath.Separator)) {
		return fmt.Errorf("install: 资产 %q path %q 经符号链接逃出落点目录", a.Name, a.Path)
	}
	for attempt := 0; attempt < 2; attempt++ {
		src, err := s.Ensure(ctx, a, progress)
		if err != nil {
			return err
		}
		err = linkOrCopy(src, dst)
		if err == nil {
			return nil
		}
		if errors.Is(err, os.ErrNotExist) && attempt == 0 {
			continue // 缓存条目刚被淘汰,重下再落
		}
		return fmt.Errorf("install: 资产 %q 落盘到 %q 失败: %w", a.Name, a.Path, err)
	}
	return nil
}

// Adopt 把已在盘上的文件按声明认领进缓存:大小与 sha256 都对上才
// 硬链接(跨卷复制)进内容寻址位置,src 本身保留不动——调用方随后
// Materialize 会把落点换成指向缓存的链接。给「旧版私有下载目录
// 迁到 assets 缓存」用,免得已下载的大文件重下。
//
// 返回 false 表示没认领:缓存已有(此时返回 true,src 不必再验)、
// src 不存在/大小不符/哈希不符都不是错误,调用方照常 Ensure 下载
// 兜底;只有读 src 或写缓存的 IO 失败才返回 error,调用方同样可
// 忽略并走下载。认领不做配额淘汰,随后的 Ensure 命中会做。
func (s *AssetStore) Adopt(a plugin.Asset, src string) (bool, error) {
	if s.Dir == "" {
		return false, fmt.Errorf("install: AssetStore.Dir 不能为空")
	}
	if err := validateAsset(a); err != nil {
		return false, err
	}
	dst := s.cachePath(a.SHA256)
	if s.cacheHit(dst, a) {
		s.touch(dst)
		return true, nil
	}
	fi, err := os.Stat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("install: 资产 %q 认领源不可用: %w", a.Name, err)
	}
	if !fi.Mode().IsRegular() || fi.Size() != a.Size {
		return false, nil
	}
	sum, err := hashFile(src)
	if err != nil {
		return false, err
	}
	if sum != a.SHA256 {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, fmt.Errorf("install: 创建资产缓存目录失败: %w", err)
	}
	if err := linkOrCopy(src, dst); err != nil {
		return false, fmt.Errorf("install: 资产 %q 认领进缓存失败: %w", a.Name, err)
	}
	s.touch(dst)
	return true, nil
}

func (s *AssetStore) pin(sha string, delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pins == nil {
		s.pins = map[string]int{}
	}
	s.pins[sha] += delta
	if s.pins[sha] <= 0 {
		delete(s.pins, sha)
	}
}

// linkOrCopy 把 src 落到 dst:硬链接优先(零复制、淘汰缓存不影响落点),
// 失败(跨卷等)复制。先落同目录临时名再改名覆盖,避免半成品占着
// 正式路径;dst 是符号链接时先摘掉,不顺着链接写到别处。
func linkOrCopy(src, dst string) error {
	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := dst + ".ada-tmp-" + hex.EncodeToString(rnd[:])
	defer os.Remove(tmp)
	if err := os.Link(src, tmp); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := copyAssetFile(src, tmp); err != nil {
			return err
		}
	}
	if fi, err := os.Lstat(dst); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(dst); err != nil {
			return err
		}
	}
	return os.Rename(tmp, dst)
}

// copyAssetFile 流式复制并落盘同步,模式 0644(资产声明不带权限位,
// 需要可执行位的资产由宿主落盘后自行 chmod)。
func copyAssetFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// evict 在 Quota>0 时按 LRU 淘汰超额缓存。只数正式条目(.part 是
// 在途下载,不计数也不淘汰);protect、钉住中、单飞下载中的豁免。
// 淘汰是尽力而为:失败不让 Ensure 陪葬,下次 Ensure 再试。
func (s *AssetStore) evict(protect map[string]bool) {
	if s.Quota <= 0 {
		return
	}
	type entry struct {
		sha  string
		path string
		size int64
		used time.Time
	}
	var entries []entry
	var total int64
	shards, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, shard := range shards {
		if !shard.IsDir() || len(shard.Name()) != 2 {
			continue
		}
		files, err := os.ReadDir(filepath.Join(s.Dir, shard.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if !isLowerHex64(f.Name()) || !strings.HasPrefix(f.Name(), shard.Name()) {
				continue // .part 与杂文件不进配额账
			}
			fi, err := f.Info()
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			entries = append(entries, entry{f.Name(), filepath.Join(s.Dir, shard.Name(), f.Name()), fi.Size(), fi.ModTime()})
			total += fi.Size()
		}
	}
	if total <= s.Quota {
		return
	}
	s.mu.Lock()
	exempt := map[string]bool{}
	for sha := range protect {
		exempt[sha] = true
	}
	for sha := range s.pins {
		exempt[sha] = true
	}
	for sha := range s.flights {
		exempt[sha] = true
	}
	s.mu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].used.Before(entries[j].used) })
	for _, e := range entries {
		if total <= s.Quota {
			break
		}
		if exempt[e.sha] {
			continue
		}
		if err := os.Remove(e.path); err == nil {
			total -= e.size
		}
	}
}

// fetchSpec 是一次流式下载的规格,资产与插件 zip 共用同一引擎:
// 资产带 size+sha256 校验与续传,zip 只带大小上限(见 FetchArtifact)。
type fetchSpec struct {
	name     string
	url      string
	partPath string
	size     int64 // 期望总大小,0 未知
	limit    int64 // 硬顶,0 不限;超限删 .part 报错
	sha256   string
	emit     func(AssetProgress)
}

// fetch 把 spec.url 流式下到 spec.partPath(不进内存),成功时 partPath
// 即完整且校验通过的文件,改名/读入由调用方决定。已有 .part 时
// Range 续传;失败保留 .part 供下次续,唯哈希不符/超限/大小对不上
// 这类「内容本身错了」的情况删 .part。
func (s *AssetStore) fetch(ctx context.Context, spec fetchSpec) error {
	retries := s.Retries
	if retries == 0 {
		retries = assetDefaultRetries
	}
	base := s.RetryBase
	if base <= 0 {
		base = assetDefaultRetryBase
	}
	prog := &fetchProgress{spec: spec, start: time.Now()}
	restarts := 0
	var lastErr error
	for attempt := 0; ; attempt++ {
		retryable, retryAfter, err := s.fetchAttempt(ctx, spec, prog)
		if err == nil {
			prog.final()
			return nil
		}
		if errors.Is(err, errFetchRestart) {
			// 服务端状态与 .part 对不上:清掉从零来,不消耗重试预算
			// (这不是网络抖动),但封顶防死循环。
			restarts++
			if restarts > assetMaxRestarts {
				return fmt.Errorf("服务端与本地断点反复不一致,放弃续传")
			}
			_ = os.Remove(spec.partPath)
			prog.reset()
			attempt--
			continue
		}
		lastErr = err
		if !retryable || attempt >= retries {
			return lastErr
		}
		wait := assetRetryCap
		if attempt < 6 {
			wait = base << attempt
		}
		if retryAfter > wait {
			wait = retryAfter
		}
		if wait > assetRetryCap {
			wait = assetRetryCap
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// errFetchRestart 是内部信号:删 .part 从零重下(416 且未完整、
// Content-Range 起点与断点不符)。
var errFetchRestart = errors.New("install: 断点不一致需重下")

// fetchAttempt 是单次尝试:返回是否可重试、Retry-After 建议等待与错误。
func (s *AssetStore) fetchAttempt(ctx context.Context, spec fetchSpec, prog *fetchProgress) (bool, time.Duration, error) {
	var offset int64
	if fi, err := os.Stat(spec.partPath); err == nil && fi.Mode().IsRegular() {
		offset = fi.Size()
	}
	if spec.size > 0 && offset > spec.size {
		_ = os.Remove(spec.partPath) // 比声明还大,不可能是这份内容的前缀
		offset = 0
	}
	if spec.limit > 0 && offset > spec.limit {
		_ = os.Remove(spec.partPath)
		offset = 0
	}
	if spec.size > 0 && offset == spec.size {
		// .part 已完整:哈希是权威,本地校验即可,不必发 Range 请求
		// 再等服务端 416。哈希不符删 .part 明示(见 ErrAssetHashMismatch)。
		if spec.sha256 != "" {
			sum, err := hashFile(spec.partPath)
			if err != nil {
				return false, 0, err
			}
			if sum != spec.sha256 {
				_ = os.Remove(spec.partPath)
				return false, 0, fmt.Errorf("%w: 期望 %s,实际 %s", ErrAssetHashMismatch, spec.sha256, sum)
			}
		}
		prog.done = offset
		return false, 0, nil
	}

	actx := ctx
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		actx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(actx, http.MethodGet, spec.url, nil)
	if err != nil {
		return false, 0, fmt.Errorf("构造请求失败: %w", err)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := s.client().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, 0, ctx.Err()
		}
		return true, 0, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		offset = 0 // 服务端不支持 Range 或忽略了它:整文件重下
	case http.StatusPartialContent:
		start, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || start != offset {
			return false, 0, errFetchRestart
		}
		if spec.size > 0 && total >= 0 && total != spec.size {
			_ = os.Remove(spec.partPath)
			return false, 0, fmt.Errorf("服务端文件大小 %d 与声明 %d 不符", total, spec.size)
		}
	case http.StatusRequestedRangeNotSatisfiable:
		// 断点已达/超过服务端文件尾。已知大小且断点未完整(完整情形
		// 已在发请求前本地校验)说明服务端内容变短或不支持续传,
		// 清掉重下;大小未知时只能靠哈希判完整。
		if spec.sha256 != "" && spec.size == 0 && offset > 0 {
			sum, herr := hashFile(spec.partPath)
			if herr == nil && sum == spec.sha256 {
				prog.done = offset
				return false, 0, nil
			}
			_ = os.Remove(spec.partPath)
			return false, 0, fmt.Errorf("%w: 期望 %s,本地断点实际 %s", ErrAssetHashMismatch, spec.sha256, sum)
		}
		return false, 0, errFetchRestart
	default:
		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return retryable, parseRetryAfter(resp.Header.Get("Retry-After")),
			fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	// 打开 .part:续传先把已有前缀喂给哈希,增量校验不重读第二遍;
	// 整文件重下则截断、哈希从零。
	h := sha256.New()
	flags := os.O_CREATE | os.O_WRONLY
	if offset == 0 {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_APPEND
		if spec.sha256 != "" {
			if err := hashInto(spec.partPath, h); err != nil {
				return false, 0, err
			}
		}
	}
	f, err := os.OpenFile(spec.partPath, flags, 0o644)
	if err != nil {
		return false, 0, fmt.Errorf("打开断点文件失败: %w", err)
	}
	done := offset
	prog.done = done
	prog.report(true)
	buf := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return false, 0, fmt.Errorf("写断点文件失败: %w", werr)
			}
			if spec.sha256 != "" {
				h.Write(buf[:n])
			}
			done += int64(n)
			prog.received += int64(n)
			prog.done = done
			if spec.size > 0 && done > spec.size {
				_ = f.Close()
				_ = os.Remove(spec.partPath)
				return false, 0, fmt.Errorf("服务端内容超过声明大小 %d", spec.size)
			}
			if spec.limit > 0 && done > spec.limit {
				_ = f.Close()
				_ = os.Remove(spec.partPath)
				return false, 0, fmt.Errorf("内容超过 %d 字节上限", spec.limit)
			}
			prog.report(false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			if ctx.Err() != nil {
				return false, 0, ctx.Err() // 取消保留 .part,可续
			}
			return true, 0, fmt.Errorf("读取响应失败: %w", rerr)
		}
	}
	if spec.size > 0 && done < spec.size {
		_ = f.Close()
		return true, 0, fmt.Errorf("响应不完整:已收 %d/%d 字节", done, spec.size)
	}
	if spec.sha256 != "" {
		if sum := hex.EncodeToString(h.Sum(nil)); sum != spec.sha256 {
			_ = f.Close()
			_ = os.Remove(spec.partPath)
			return false, 0, fmt.Errorf("%w: 期望 %s,实际 %s", ErrAssetHashMismatch, spec.sha256, sum)
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return false, 0, fmt.Errorf("同步断点文件失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return false, 0, fmt.Errorf("关闭断点文件失败: %w", err)
	}
	prog.done = done
	return false, 0, nil
}

// fetchProgress 做进度节流与速率计算(跨尝试累计,续传前缀不计速率)。
type fetchProgress struct {
	spec     fetchSpec
	start    time.Time
	done     int64
	received int64
	lastAt   time.Time
	lastDone int64
}

func (p *fetchProgress) reset() {
	p.done, p.received, p.lastDone = 0, 0, 0
	p.start = time.Now()
}

// report 按节流规则回调;force 时必回调(尝试开始报断点位置)。
func (p *fetchProgress) report(force bool) {
	if p.spec.emit == nil {
		return
	}
	now := time.Now()
	if !force && now.Sub(p.lastAt) < assetProgressInterval && p.done-p.lastDone < assetProgressBytes {
		return
	}
	p.lastAt, p.lastDone = now, p.done
	p.spec.emit(p.snapshot(now))
}

// final 是终态回调,不受节流限制。
func (p *fetchProgress) final() {
	if p.spec.emit == nil {
		return
	}
	if p.spec.size > 0 {
		p.done = p.spec.size
	}
	p.spec.emit(p.snapshot(time.Now()))
}

func (p *fetchProgress) snapshot(now time.Time) AssetProgress {
	var rate float64
	if elapsed := now.Sub(p.start).Seconds(); elapsed > 0 && p.received > 0 {
		rate = float64(p.received) / elapsed
	}
	return AssetProgress{Name: p.spec.name, Done: p.done, Total: p.spec.size, BytesPerSecond: rate}
}

// parseContentRange 解析 "bytes start-end/total",total 可为 *(返回 -1)。
func parseContentRange(v string) (start, total int64, ok bool) {
	rest, found := strings.CutPrefix(v, "bytes ")
	if !found {
		return 0, 0, false
	}
	rng, tot, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, false
	}
	startStr, _, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	if tot == "*" {
		return start, -1, true
	}
	total, err = strconv.ParseInt(tot, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return start, total, true
}

// parseRetryAfter 只认秒数形态(HTTP 日期形态不解析,退避基数兜底)。
func parseRetryAfter(v string) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return 0
}

// hashFile 流式算文件 sha256(十六进制)。
func hashFile(path string) (string, error) {
	h := sha256.New()
	if err := hashInto(path, h); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashInto(path string, h io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打开文件算哈希失败: %w", err)
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("读文件算哈希失败: %w", err)
	}
	return nil
}
