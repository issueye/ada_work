package adaindex

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Engine 是索引进程本体：多工作区引用计数、模型状态、方法实现。
// root 只信宿主传入（宿主已校验权限），这里只做绝对路径规范化。

// Config 是进程入口参数。DataDir 为索引缓存根，空则用临时目录
// 并在 status 明示；ModelDir 为模型目录，空则模型缺失降级 BM25。
type Config struct {
	DataDir  string
	ModelDir string
}

// Engine 并发安全：方法可被 RPC 并发调用。
type Engine struct {
	cfg        Config
	dataDir    string
	model      *vecModel
	modelState string
	modelErr   string
	modelID    string

	mu     sync.Mutex
	spaces map[string]*workspace

	emit      func(event string, payload any)
	searchSem chan struct{}
}

// NewEngine 建引擎：准备缓存目录、加载模型（失败降级不报错）。
func NewEngine(cfg Config) (*Engine, error) {
	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		tmp, err := os.MkdirTemp("", "ada_index-*")
		if err != nil {
			return nil, fmt.Errorf("ada_index: 建临时缓存目录失败: %w", err)
		}
		dataDir = tmp
	} else {
		abs, err := filepath.Abs(dataDir)
		if err != nil {
			return nil, err
		}
		dataDir = abs
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return nil, fmt.Errorf("ada_index: 建缓存目录失败: %w", err)
		}
	}
	e := &Engine{
		cfg: cfg, dataDir: dataDir,
		spaces:    map[string]*workspace{},
		searchSem: make(chan struct{}, 8),
	}
	model, err := loadVecModel(cfg.ModelDir)
	switch {
	case err == nil:
		e.model, e.modelState, e.modelID = model, ModelReady, model.id
	case errors.Is(err, errModelMissing):
		e.modelState = ModelMissing
	default:
		e.modelState, e.modelErr = ModelError, err.Error()
		e.logf("模型加载失败，降级纯 BM25: %v", err)
	}
	return e, nil
}

func (e *Engine) logf(format string, args ...any) {
	log.Printf("ada_index: "+format, args...)
}

func (e *Engine) emitEvent(event string, payload any) {
	if e.emit != nil {
		e.emit(event, payload)
	}
}

// normalizeRoot 规范化 root：绝对路径 + Clean + 解析符号链接（存在时）。
func normalizeRoot(root string) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return "", errors.New("ada_index: root 不能为空")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return abs, nil
}

// getOrCreate 取已打开工作区或新建（载缓存、扫描、启动后台构建与轮询）。
// refDelta 为引用计数增量：open 传 1，search/touch 自动打开传 0。
func (e *Engine) getOrCreate(ctx context.Context, root string, refDelta int) (*workspace, error) {
	normalized, err := normalizeRoot(root)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if ws, ok := e.spaces[normalized]; ok {
		ws.mu.Lock()
		ws.refs += refDelta
		ws.mu.Unlock()
		e.mu.Unlock()
		return ws, nil
	}
	e.mu.Unlock()

	info, err := os.Stat(normalized)
	if err != nil {
		return nil, fmt.Errorf("ada_index: root 不可访问 %s: %w", normalized, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("ada_index: root 不是目录 %s", normalized)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ws := newWorkspace(e, normalized)
	ws.loadFromCache()
	scan := scanRoot(normalized)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := ws.prepareBuild(scan)

	e.mu.Lock()
	if existing, ok := e.spaces[normalized]; ok {
		// 并发打开竞态：丢弃未启动的副本，复用先到者。
		existing.mu.Lock()
		existing.refs += refDelta
		existing.mu.Unlock()
		e.mu.Unlock()
		return existing, nil
	}
	ws.refs = refDelta
	e.spaces[normalized] = ws
	e.mu.Unlock()

	ws.wg.Add(1)
	go ws.runWatch()
	if len(items) > 0 {
		ws.wg.Add(1)
		go ws.runBuild(items)
	} else {
		ws.emitProgress()
	}
	return ws, nil
}

// Open 实现 index.open：引用计数 +1，异步建索引立即返回当前状态。
func (e *Engine) Open(ctx context.Context, params OpenParams) (OpenResult, error) {
	ws, err := e.getOrCreate(ctx, params.Root, 1)
	if err != nil {
		return OpenResult{}, err
	}
	st := ws.status()
	return OpenResult{
		Root: st.Root, Generation: st.Generation, Files: st.Files,
		Chunks: st.Chunks, Coverage: st.Coverage, Model: st.Model,
		Pending: st.Pending,
	}, nil
}

// Rebuild 实现 index.rebuild：清该 root 缓存并按磁盘现状全量重扫
// 重建，异步构建、立即返回当前 RootStatus（building=true、
// pending 为待重建文件数，进度走 index.progress，完成以
// pending=0 且 building=false 为准）。refs 保留不变。
//
// 语义与并发：root 未打开或正在构建（初始构建/另一次重建）返回
// 错误明示，不自动打开、不排队；root 不可访问时不清缓存直接报错。
// 构建期轮询暂停，构建后首轮轮询兜底捕获期间变更；并发
// search 读当前快照（清缓存后为渐进恢复的 partial 快照，结果带
// coverage/pending 明示），并发 touch/验鲜的落盘与清缓存串行化、
// 条目按磁盘现状处理，不复活旧缓存。generation 只升不降（见
// resetForRebuild）。
func (e *Engine) Rebuild(ctx context.Context, params RebuildParams) (RootStatus, error) {
	normalized, err := normalizeRoot(params.Root)
	if err != nil {
		return RootStatus{}, err
	}
	e.mu.Lock()
	ws, ok := e.spaces[normalized]
	if !ok {
		e.mu.Unlock()
		return RootStatus{}, fmt.Errorf("ada_index: root 未打开，不能重建 %s（请先 index.open）", normalized)
	}
	ws.mu.Lock()
	if ws.building {
		ws.mu.Unlock()
		e.mu.Unlock()
		return RootStatus{}, fmt.Errorf("ada_index: root 正在构建，不能重建 %s（等 building=false 后重试）", normalized)
	}
	// 预留 building 并占 wg 名额：轮询随即暂停、并发重建被拒；
	// 并发 close 的 stopWorkspace 会等本次构建 goroutine 退出，
	// 不会出现 wg.Add 与 wg.Wait 竞态。
	ws.building = true
	ws.wg.Add(1)
	ws.mu.Unlock()
	e.mu.Unlock()
	fail := func(err error) (RootStatus, error) {
		ws.mu.Lock()
		ws.building = false
		ws.mu.Unlock()
		ws.wg.Done()
		return RootStatus{}, err
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	info, err := os.Stat(normalized)
	if err != nil {
		return fail(fmt.Errorf("ada_index: root 不可访问，未清缓存 %s: %w", normalized, err))
	}
	if !info.IsDir() {
		return fail(fmt.Errorf("ada_index: root 不是目录，未清缓存 %s", normalized))
	}
	scan := scanRoot(normalized)
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	items := make([]buildItem, 0, len(scan))
	for rel := range scan {
		items = append(items, buildItem{rel: rel})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })
	if err := ws.resetForRebuild(items); err != nil {
		return fail(err)
	}
	go ws.runBuild(items)
	ws.emitChanged()
	return ws.status(), nil
}

// CloseRoot 实现 index.close：引用计数 -1，归零才真正关闭并压实落盘。
// 关闭后可再 index.open：新工作区从压实后的缓存温启动。refs 为 0
// 的自动打开工作区（search/touch）close 即真关。未打开返回
// {closed:false, refs:0} 不报错。
func (e *Engine) CloseRoot(params CloseParams) (CloseResult, error) {
	normalized, err := normalizeRoot(params.Root)
	if err != nil {
		return CloseResult{}, err
	}
	e.mu.Lock()
	ws, ok := e.spaces[normalized]
	if !ok {
		e.mu.Unlock()
		return CloseResult{Closed: false, Refs: 0}, nil
	}
	ws.mu.Lock()
	if ws.refs > 0 {
		ws.refs--
	}
	refs := ws.refs
	ws.mu.Unlock()
	if refs > 0 {
		e.mu.Unlock()
		return CloseResult{Closed: false, Refs: refs}, nil
	}
	delete(e.spaces, normalized)
	e.mu.Unlock()
	ws.stopWorkspace(true)
	return CloseResult{Closed: true, Refs: 0}, nil
}

// Search 实现 index.search。root 未打开时自动打开（引用计数不变）。
// top 命中验鲜：文件已变则当场重编码并重搜，删除则落墓碑丢弃。
func (e *Engine) Search(ctx context.Context, params SearchParams) (SearchResult, error) {
	mode := strings.ToLower(strings.TrimSpace(params.Mode))
	if mode == "" {
		mode = ModeHybrid
	}
	if mode != ModeHybrid && mode != ModeBM25 && mode != ModeVector {
		return SearchResult{}, fmt.Errorf("ada_index: 未知 mode %q（可选 hybrid|bm25|vector）", params.Mode)
	}
	select {
	case e.searchSem <- struct{}{}:
		defer func() { <-e.searchSem }()
	case <-ctx.Done():
		return SearchResult{}, ctx.Err()
	}
	ws, err := e.getOrCreate(ctx, params.Root, 0)
	if err != nil {
		return SearchResult{}, err
	}
	var hits []Hit
	for attempt := 0; attempt < 3; attempt++ {
		snap := ws.snapshot()
		hits, err = snap.search(ctx, params.Query, params.Limit, mode, e.model)
		if err != nil {
			return SearchResult{}, err
		}
		stale := ws.verifyHits(snap, hits)
		if len(stale) == 0 {
			break
		}
		items := make([]buildItem, len(stale))
		for i, rel := range stale {
			items[i] = buildItem{rel: rel, checkExclude: true}
		}
		if changed := ws.applyOutcomes(ws.processMany(ctx, items)); changed > 0 {
			ws.emitChanged()
		}
		if attempt == 2 {
			staleSet := map[string]bool{}
			for _, rel := range stale {
				staleSet[rel] = true
			}
			kept := hits[:0]
			for _, h := range hits {
				if !staleSet[h.Path] {
					kept = append(kept, h)
				}
			}
			hits = kept
		}
	}
	if hits == nil {
		hits = []Hit{}
	}
	st := ws.status()
	return SearchResult{
		Hits: hits, Generation: st.Generation, Coverage: st.Coverage,
		Pending: st.Pending, Model: e.modelState,
	}, nil
}

// Touch 实现 index.touch：同步更新指定路径，返回后立即可搜。
// root 外路径与目录忽略；不存在路径落墓碑。
func (e *Engine) Touch(ctx context.Context, params TouchParams) (TouchResult, error) {
	ws, err := e.getOrCreate(ctx, params.Root, 0)
	if err != nil {
		return TouchResult{}, err
	}
	seen := map[string]bool{}
	var items []buildItem
	for _, p := range params.Paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(ws.root, abs)
		}
		abs = filepath.Clean(abs)
		rel, err := filepath.Rel(ws.root, abs)
		if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
			continue
		}
		rel = filepath.ToSlash(rel)
		if seen[rel] {
			continue
		}
		seen[rel] = true
		items = append(items, buildItem{rel: rel, checkExclude: true})
	}
	updated := 0
	if len(items) > 0 {
		if err := ctx.Err(); err != nil {
			return TouchResult{}, err
		}
		updated = ws.applyOutcomes(ws.processMany(ctx, items))
		if updated > 0 {
			ws.emitChanged()
		}
	}
	st := ws.status()
	return TouchResult{Updated: updated, Generation: st.Generation}, nil
}

// Status 实现 index.status：root 空列全部，指定 root 未打开返回空表。
func (e *Engine) Status(params StatusParams) StatusResult {
	result := StatusResult{
		Roots: []RootStatus{}, Model: e.modelState,
		DataDir: e.dataDir, ModelDir: e.cfg.ModelDir, ModelError: e.modelErr,
	}
	e.mu.Lock()
	var spaces []*workspace
	if strings.TrimSpace(params.Root) != "" {
		if normalized, err := normalizeRoot(params.Root); err == nil {
			if ws, ok := e.spaces[normalized]; ok {
				spaces = append(spaces, ws)
			}
		}
	} else {
		for _, ws := range e.spaces {
			spaces = append(spaces, ws)
		}
	}
	e.mu.Unlock()
	for _, ws := range spaces {
		result.Roots = append(result.Roots, ws.status())
	}
	sort.Slice(result.Roots, func(i, j int) bool { return result.Roots[i].Root < result.Roots[j].Root })
	return result
}

// Close 关闭全部工作区并压实落盘（进程正常退出路径）。
func (e *Engine) Close() {
	e.mu.Lock()
	spaces := make([]*workspace, 0, len(e.spaces))
	for _, ws := range e.spaces {
		spaces = append(spaces, ws)
	}
	e.spaces = map[string]*workspace{}
	e.mu.Unlock()
	for _, ws := range spaces {
		ws.stopWorkspace(true)
	}
}

// abandon 只停后台 goroutine 不压实，模拟进程被 Kill（测试用）。
// 日志每批已 fsync，恢复靠重放日志。
func (e *Engine) abandon() {
	e.mu.Lock()
	spaces := make([]*workspace, 0, len(e.spaces))
	for _, ws := range e.spaces {
		spaces = append(spaces, ws)
	}
	e.spaces = map[string]*workspace{}
	e.mu.Unlock()
	for _, ws := range spaces {
		ws.stopWorkspace(false)
	}
}
