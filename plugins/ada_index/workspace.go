package adaindex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"
)

// workspace 是一个已打开的索引根：base 不可变基线 + delta 内存层
// （含墓碑）双层结构。查询走合并快照（delta 优先），变更只写 delta
// 并追加日志；delta 超过基线约 5% 或空闲时后台压实成新基线。
// generation 在每次内容变更批次后递增，快照按 version 缓存。

const (
	pollInterval    = 400 * time.Millisecond // stat 轮询间隔（不用 fsnotify）
	debounceDelay   = 150 * time.Millisecond // 变更防抖
	idleCompactWait = 10 * time.Second       // 空闲压实等待
	buildBatchSize  = 32                     // 建索引每批应用文件数
)

type workspace struct {
	engine   *Engine
	root     string
	storeDir string

	// maintMu 串行化一切缓存目录写入：delta 日志追加、压实写基线/
	// 重写日志、重建清缓存。锁序固定 maintMu → mu → vecMu，不得反转。
	maintMu      sync.Mutex
	mu           sync.RWMutex
	refs         int
	base         *layer
	delta        map[string]*deltaEntry
	generation   uint64
	version      uint64 // 快照缓存键，delta 任何变化都递增
	modelID      string // 当前向量所用模型指纹（构建完成才更新）
	building     bool
	buildPending int
	watchPending int
	failed       map[string]scannedFile // 读失败文件（stat 未变不重试）
	skipped      map[string]scannedFile // 二进制等跳过文件（stat 未变不重试）
	snap         *snapshot
	snapVersion  uint64
	lastChange   time.Time
	compacting   bool

	vecMu        sync.Mutex
	vecCache     map[string][]float32 // 块内容 hash → 向量，改名复用
	vecCacheHits int

	stop      chan struct{}
	stopOnce  sync.Once
	stopWatch chan struct{}
	watchOnce sync.Once
	wg        sync.WaitGroup
}

func newWorkspace(e *Engine, root string) *workspace {
	return &workspace{
		engine:    e,
		root:      root,
		storeDir:  storeDirFor(e.dataDir, root),
		base:      newLayer(),
		delta:     map[string]*deltaEntry{},
		failed:    map[string]scannedFile{},
		skipped:   map[string]scannedFile{},
		vecCache:  map[string][]float32{},
		stop:      make(chan struct{}),
		stopWatch: make(chan struct{}),
	}
}

// loadFromCache 载入基线+日志并填充向量缓存。目录不存在则建目录。
func (ws *workspace) loadFromCache() {
	if err := os.MkdirAll(ws.storeDir, 0o755); err != nil {
		ws.engine.logf("建缓存目录失败 %s: %v", ws.storeDir, err)
	}
	writeMeta(ws.storeDir, ws.root)
	base, delta, generation, modelID, note := loadCache(ws.storeDir, ws.root)
	if note != "" {
		ws.engine.logf("%s: %s", ws.root, note)
	}
	ws.base, ws.delta, ws.generation, ws.modelID = base, delta, generation, modelID
	ws.lastChange = cacheUpdatedAt(ws.storeDir)
	for _, chunks := range base.Chunks {
		ws.cacheVecs(chunks)
	}
	for _, e := range delta {
		ws.cacheVecs(e.Chunks)
	}
}

func (ws *workspace) cacheVecs(chunks []*chunk) {
	ws.vecMu.Lock()
	defer ws.vecMu.Unlock()
	if len(ws.vecCache) > 200000 {
		ws.vecCache = map[string][]float32{}
	}
	for _, c := range chunks {
		if len(c.Vec) > 0 {
			ws.vecCache[c.Hash] = c.Vec
		}
	}
}

// encodeChunkVec 取块向量：先查内容 hash 缓存（改名/复制复用），
// 未命中才用模型编码。模型不可用返回 nil。
func (ws *workspace) encodeChunkVec(hash, text string) []float32 {
	if ws.engine.model == nil {
		return nil
	}
	ws.vecMu.Lock()
	if vec, ok := ws.vecCache[hash]; ok {
		ws.vecCacheHits++
		ws.vecMu.Unlock()
		return vec
	}
	ws.vecMu.Unlock()
	vec := ws.engine.model.encode(text)
	if vec != nil {
		ws.vecMu.Lock()
		ws.vecCache[hash] = vec
		ws.vecMu.Unlock()
	}
	return vec
}

// mergedFile 查合并视图中某路径的状态与块。
func (ws *workspace) mergedFile(rel string) (fileState, []*chunk, bool) {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.mergedFileLocked(rel)
}

func (ws *workspace) mergedFileLocked(rel string) (fileState, []*chunk, bool) {
	if e, ok := ws.delta[rel]; ok {
		if e.Deleted {
			return fileState{}, nil, false
		}
		return e.State, e.Chunks, true
	}
	st, ok := ws.base.Files[rel]
	if !ok {
		return fileState{}, nil, false
	}
	return st, ws.base.Chunks[rel], true
}

// countsLocked 统计合并视图的文件/块数。调用方持有 mu。
func (ws *workspace) countsLocked() (files, chunks int) {
	for p := range ws.base.Files {
		if _, overridden := ws.delta[p]; !overridden {
			files++
			chunks += len(ws.base.Chunks[p])
		}
	}
	for _, e := range ws.delta {
		if !e.Deleted {
			files++
			chunks += len(e.Chunks)
		}
	}
	return files, chunks
}

func (ws *workspace) pendingLocked() int { return ws.buildPending + ws.watchPending }

// status 组装 RootStatus。cacheBytes 需读目录，在锁外现算，避免
// status 轮询的 IO 挡住写入方；与锁内字段有瞬时偏差可接受。
func (ws *workspace) status() RootStatus {
	ws.mu.RLock()
	files, chunks := ws.countsLocked()
	pending := ws.pendingLocked()
	buildTotal := files + pending + len(ws.failed)
	coverage := 1.0
	if buildTotal > 0 {
		coverage = float64(files) / float64(buildTotal)
		if coverage > 1 {
			coverage = 1
		}
	}
	var updatedAt int64
	if !ws.lastChange.IsZero() {
		updatedAt = ws.lastChange.UnixMilli()
	}
	st := RootStatus{
		Root:       ws.root,
		Generation: ws.generation,
		Files:      files,
		Chunks:     chunks,
		Coverage:   coverage,
		Pending:    pending,
		Model:      ws.engine.modelState,
		Refs:       ws.refs,
		CacheDir:   ws.storeDir,
		UpdatedAt:  updatedAt,
		Building:   ws.building,
		BuildDone:  files,
		BuildTotal: buildTotal,
	}
	ws.mu.RUnlock()
	st.CacheBytes = cacheDirBytes(ws.storeDir)
	return st
}

// snapshot 取当前合并快照，按 version 缓存。
func (ws *workspace) snapshot() *snapshot {
	ws.mu.RLock()
	if ws.snap != nil && ws.snapVersion == ws.version {
		snap := ws.snap
		ws.mu.RUnlock()
		return snap
	}
	base, version, generation := ws.base, ws.version, ws.generation
	delta := make(map[string]*deltaEntry, len(ws.delta))
	for p, e := range ws.delta {
		delta[p] = e
	}
	ws.mu.RUnlock()
	snap := buildSnapshot(base, delta, generation)
	ws.mu.Lock()
	if ws.version == version {
		ws.snap, ws.snapVersion = snap, version
	}
	ws.mu.Unlock()
	return snap
}

// ---- 文件处理 ----

type buildItem struct {
	rel          string
	reencode     bool // 只重编码向量（模型变更），不读文件
	checkExclude bool // 处理前查 .gitignore 等排除（touch/删除/验鲜路径）
}

type processOutcome struct {
	rel            string
	entry          *deltaEntry // nil 表示无条目变更
	contentChanged bool
	statOnly       bool
	skipped        *scannedFile
	failed         *scannedFile
	clearMarks     bool
}

// processFile 处理单个文件：stat → 排除判定 → 读 → hash 确认 →
// 切块/分词/编码。hash 未变只回 statOnly 条目。
func (ws *workspace) processFile(item buildItem) processOutcome {
	rel := item.rel
	if item.reencode {
		return ws.reencodeFile(rel)
	}
	abs := filepath.Join(ws.root, filepath.FromSlash(rel))
	existingState, existingChunks, exists := ws.mergedFile(rel)
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			if exists {
				return processOutcome{rel: rel, entry: &deltaEntry{Path: rel, Deleted: true}, contentChanged: true}
			}
			return processOutcome{rel: rel, clearMarks: true}
		}
		return processOutcome{rel: rel, failed: &scannedFile{}}
	}
	if info.IsDir() {
		return processOutcome{rel: rel}
	}
	sf := scannedFile{size: info.Size(), modTime: info.ModTime().UnixNano()}
	excluded := info.Size() > maxFileBytes || excludedFileName(filepath.Base(abs)) ||
		(item.checkExclude && pathExcluded(ws.root, rel, false))
	if excluded {
		out := processOutcome{rel: rel, skipped: &sf}
		if exists {
			out.entry = &deltaEntry{Path: rel, Deleted: true}
			out.contentChanged = true
		}
		return out
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return processOutcome{rel: rel, failed: &sf}
	}
	if isBinaryContent(data) {
		out := processOutcome{rel: rel, skipped: &sf}
		if exists {
			out.entry = &deltaEntry{Path: rel, Deleted: true}
			out.contentChanged = true
		}
		return out
	}
	hash := contentHash(data)
	state := fileState{Hash: hash, Size: info.Size(), ModTime: info.ModTime().UnixNano()}
	if exists && existingState.Hash == hash {
		if existingState.Size == state.Size && existingState.ModTime == state.ModTime {
			return processOutcome{rel: rel, clearMarks: true}
		}
		return processOutcome{rel: rel, statOnly: true,
			entry: &deltaEntry{Path: rel, State: state, Chunks: existingChunks}}
	}
	raw := chunkFile(rel, data)
	chunks := make([]*chunk, 0, len(raw))
	for _, rc := range raw {
		ch := contentHash([]byte(rc.text))
		tf, docLen := buildTF(rc.text, rc.symbol, rel)
		chunks = append(chunks, &chunk{
			ID: chunkID(rel, rc.symbol, ch), Path: rel,
			Line: rc.line, EndLine: rc.endLine, Symbol: rc.symbol,
			Text: rc.text, Hash: ch, TF: tf, DocLen: docLen,
			Vec: ws.encodeChunkVec(ch, rc.text),
		})
	}
	return processOutcome{rel: rel, contentChanged: true,
		entry: &deltaEntry{Path: rel, State: state, Chunks: chunks}}
}

// reencodeFile 用缓存块文本重编码向量（模型新增/更换/消失时），不读文件。
func (ws *workspace) reencodeFile(rel string) processOutcome {
	state, chunks, exists := ws.mergedFile(rel)
	if !exists {
		return processOutcome{rel: rel}
	}
	cloned := make([]*chunk, len(chunks))
	for i, c := range chunks {
		nc := *c
		if ws.engine.model == nil {
			nc.Vec = nil
		} else {
			// 绕过 vecCache：旧缓存向量来自旧模型。
			nc.Vec = ws.engine.model.encode(c.Text)
		}
		cloned[i] = &nc
	}
	return processOutcome{rel: rel, contentChanged: true,
		entry: &deltaEntry{Path: rel, State: state, Chunks: cloned}}
}

// processMany 并发处理一批文件（上限 4），尊重 ctx 取消与工作区停止。
func (ws *workspace) processMany(ctx context.Context, items []buildItem) []processOutcome {
	if len(items) == 0 {
		return nil
	}
	workers := 4
	if len(items) < workers {
		workers = len(items)
	}
	jobs := make(chan buildItem)
	results := make(chan processOutcome, len(items))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				results <- ws.processFile(item)
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, item := range items {
			select {
			case jobs <- item:
			case <-ctx.Done():
				return
			case <-ws.stop:
				return
			}
		}
	}()
	wg.Wait()
	close(results)
	out := make([]processOutcome, 0, len(items))
	for r := range results {
		out = append(out, r)
	}
	return out
}

// applyOutcomes 把一批处理结果写入 delta 并追加日志（内容变更才入
// 日志、才升 generation）。返回内容变更文件数。持 maintMu 与压实、
// 重建清缓存互斥：重建期间到达的 touch/验鲜/轮询结果在清缓存后
// 才落盘，条目均按磁盘现状处理，不会复活旧缓存。
func (ws *workspace) applyOutcomes(outcomes []processOutcome) int {
	if len(outcomes) == 0 {
		return 0
	}
	ws.maintMu.Lock()
	defer ws.maintMu.Unlock()
	ws.mu.Lock()
	defer ws.mu.Unlock()
	var journalEntries []*deltaEntry
	changed := 0
	applied := false
	for _, o := range outcomes {
		if o.clearMarks {
			delete(ws.failed, o.rel)
			delete(ws.skipped, o.rel)
		}
		if o.failed != nil {
			ws.failed[o.rel] = *o.failed
		}
		if o.skipped != nil {
			ws.skipped[o.rel] = *o.skipped
			delete(ws.failed, o.rel)
		}
		if o.entry == nil {
			continue
		}
		// 防旧覆盖新：已有 delta 条目 stat 更新且内容不同，说明
		// touch 已写入更新版本，本批的旧读结果丢弃。
		if cur, ok := ws.delta[o.rel]; ok && !cur.Deleted && !o.entry.Deleted &&
			cur.State.ModTime > o.entry.State.ModTime && cur.State.Hash != o.entry.State.Hash {
			continue
		}
		ws.delta[o.rel] = o.entry
		applied = true
		if o.contentChanged {
			changed++
			journalEntries = append(journalEntries, o.entry)
			if o.skipped == nil {
				delete(ws.failed, o.rel)
				delete(ws.skipped, o.rel)
			}
		}
	}
	if applied {
		ws.version++
		ws.lastChange = time.Now()
	}
	if changed > 0 {
		ws.generation++
		if err := appendJournal(ws.storeDir, journalRecord{
			Generation: ws.generation, ModelID: ws.modelID, Entries: journalEntries,
		}); err != nil {
			ws.engine.logf("%s 写 delta 日志失败（内存索引不受影响）: %v", ws.root, err)
		}
	}
	for _, e := range journalEntries {
		ws.cacheVecs(e.Chunks)
	}
	return changed
}

// emitChanged 发 index.changed 事件。
func (ws *workspace) emitChanged() {
	st := ws.status()
	ws.engine.emitEvent("index.changed", ChangedEvent{
		Root: ws.root, Generation: st.Generation, Pending: st.Pending,
	})
}

func (ws *workspace) emitProgress() {
	st := ws.status()
	ws.engine.emitEvent("index.progress", ProgressEvent{
		Root: ws.root, Done: st.BuildDone, Total: st.BuildTotal,
	})
}

// ---- 初始构建 ----

// prepareBuild 对照扫描结果与缓存，算出待处理队列（温启动只补差：
// stat 未变跳过、stat 变了 hash 确认、模型变更只重编码向量）。
func (ws *workspace) prepareBuild(scan map[string]scannedFile) []buildItem {
	modelMismatch := ws.engine.modelID != ws.modelID
	ws.mu.RLock()
	merged := map[string]fileState{}
	for p, st := range ws.base.Files {
		if _, overridden := ws.delta[p]; !overridden {
			merged[p] = st
		}
	}
	for p, e := range ws.delta {
		if !e.Deleted {
			merged[p] = e.State
		}
	}
	ws.mu.RUnlock()
	var items []buildItem
	for rel, sf := range scan {
		st, exists := merged[rel]
		switch {
		case !exists:
			items = append(items, buildItem{rel: rel})
		case st.Size != sf.size || st.ModTime != sf.modTime:
			items = append(items, buildItem{rel: rel})
		case modelMismatch:
			items = append(items, buildItem{rel: rel, reencode: true})
		}
	}
	for rel := range merged {
		if _, ok := scan[rel]; !ok {
			// 已删除或变为排除：处理时查排除并落墓碑。
			items = append(items, buildItem{rel: rel, checkExclude: true})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })
	ws.mu.Lock()
	ws.buildPending = len(items)
	ws.building = len(items) > 0
	if len(items) == 0 && modelMismatch {
		ws.modelID = ws.engine.modelID
	}
	ws.mu.Unlock()
	return items
}

// runBuild 后台执行初始构建：并发处理、批量应用、发进度事件。
func (ws *workspace) runBuild(items []buildItem) {
	defer ws.wg.Done()
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan buildItem)
	results := make(chan processOutcome, buildBatchSize*2)
	var workerWG sync.WaitGroup
	for i := 0; i < workers; i++ {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			for item := range jobs {
				select {
				case <-ws.stop:
					return
				default:
				}
				results <- ws.processFile(item)
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, item := range items {
			select {
			case jobs <- item:
			case <-ws.stop:
				return
			}
		}
	}()
	go func() {
		workerWG.Wait()
		close(results)
	}()
	ws.emitProgress()
	var batch []processOutcome
	flush := func() {
		if len(batch) == 0 {
			return
		}
		changed := ws.applyOutcomes(batch)
		ws.mu.Lock()
		ws.buildPending -= len(batch)
		if ws.buildPending < 0 {
			ws.buildPending = 0
		}
		ws.mu.Unlock()
		batch = batch[:0]
		ws.emitProgress()
		if changed > 0 {
			ws.emitChanged()
		}
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
loop:
	for {
		select {
		case outcome, ok := <-results:
			if !ok {
				break loop
			}
			batch = append(batch, outcome)
			if len(batch) >= buildBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
	flush()
	ws.mu.Lock()
	ws.building = false
	ws.buildPending = 0
	modelChanged := ws.modelID != ws.engine.modelID
	ws.modelID = ws.engine.modelID
	generation := ws.generation
	ws.mu.Unlock()
	if modelChanged {
		// 模型指纹落日志：此前批次的日志仍记旧指纹，Kill 后重开
		// 会重新排重编码，不会误认向量已是新模型。持 maintMu 与
		// 压实重写日志互斥（building 已清零，压实可能已启动）。
		ws.maintMu.Lock()
		if err := appendJournal(ws.storeDir, journalRecord{
			Generation: generation, ModelID: ws.engine.modelID,
			Entries: []*deltaEntry{},
		}); err != nil {
			ws.engine.logf("%s 写模型指纹日志失败: %v", ws.root, err)
		}
		ws.maintMu.Unlock()
	}
	ws.emitProgress()
	ws.maybeCompact(false)
}

// resetForRebuild 清该 root 的缓存目录并重置内存索引状态，为全量
// 重扫做准备。调用方已预留 building=true（轮询暂停、并发重建被拒）
// 且已 wg.Add(1) 预留构建 goroutine。refs 不动。generation 只升
// 不降：清缓存即内容变更，先 +1 并落一条空日志记录持久化，后续
// 构建批次照常递增，客户端不会看到代际回退。清缓存失败时内存
// 状态保持原样并返回错误，由调用方回滚 building 预留。
func (ws *workspace) resetForRebuild(items []buildItem) error {
	// 防误删：缓存目录必须是 dataDir 的直接子目录（hash 分目录）。
	if filepath.Dir(ws.storeDir) != ws.engine.dataDir {
		return fmt.Errorf("ada_index: 缓存目录异常，拒绝清理 %s", ws.storeDir)
	}
	ws.maintMu.Lock()
	defer ws.maintMu.Unlock()
	if err := os.RemoveAll(ws.storeDir); err != nil {
		return fmt.Errorf("ada_index: 清缓存目录失败 %s: %w", ws.storeDir, err)
	}
	if err := os.MkdirAll(ws.storeDir, 0o755); err != nil {
		return fmt.Errorf("ada_index: 重建缓存目录失败 %s: %w", ws.storeDir, err)
	}
	writeMeta(ws.storeDir, ws.root)
	ws.mu.Lock()
	defer ws.mu.Unlock()
	ws.base = newLayer()
	ws.delta = map[string]*deltaEntry{}
	ws.failed = map[string]scannedFile{}
	ws.skipped = map[string]scannedFile{}
	ws.snap = nil
	ws.version++
	ws.generation++
	ws.modelID = ""
	ws.buildPending = len(items)
	ws.watchPending = 0 // 重扫结果取代轮询待处理集
	ws.lastChange = time.Now()
	// 向量缓存一并清掉：重建即全量重编码，不复用旧缓存派生向量。
	ws.vecMu.Lock()
	ws.vecCache = map[string][]float32{}
	ws.vecMu.Unlock()
	if err := appendJournal(ws.storeDir, journalRecord{
		Generation: ws.generation, Entries: []*deltaEntry{},
	}); err != nil {
		// 与其他日志失败同口径：内存索引不受影响，只记日志；
		// 代价是此刻被 Kill 后 generation 可能回退到清缓存前。
		ws.engine.logf("%s 写重建 generation 日志失败: %v", ws.root, err)
	}
	return nil
}

// ---- 验鲜与停止 ----

// verifyHits 对 top 命中文件做 stat 复核，返回已变化/已删除的路径。
func (ws *workspace) verifyHits(snap *snapshot, hits []Hit) []string {
	seen := map[string]bool{}
	var stale []string
	for _, hit := range hits {
		if seen[hit.Path] {
			continue
		}
		seen[hit.Path] = true
		st, ok := snap.files[hit.Path]
		if !ok {
			continue
		}
		abs := filepath.Join(ws.root, filepath.FromSlash(hit.Path))
		info, err := os.Stat(abs)
		if err != nil || info.Size() != st.Size || info.ModTime().UnixNano() != st.ModTime {
			stale = append(stale, hit.Path)
		}
	}
	return stale
}

// stop 停止后台 goroutine；compact=true 时最后压实一次落盘。
func (ws *workspace) stopWorkspace(compact bool) {
	ws.stopOnce.Do(func() { close(ws.stop) })
	ws.wg.Wait()
	if compact {
		ws.compact()
	}
}

// stopWatcherOnly 只停轮询（测试验鲜路径用）。
func (ws *workspace) stopWatcherOnly() {
	ws.watchOnce.Do(func() { close(ws.stopWatch) })
}
