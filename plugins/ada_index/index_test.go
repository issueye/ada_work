package adaindex

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return abs
}

func newTestEngine(t *testing.T, cfg Config) *Engine {
	t.Helper()
	if cfg.DataDir == "" {
		cfg.DataDir = t.TempDir()
	}
	e, err := NewEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}

// waitIdle 等构建与轮询都处理完（pending=0 且不在构建）。
func waitIdle(t *testing.T, e *Engine, root string) RootStatus {
	t.Helper()
	normalized, err := normalizeRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		ws := e.spaces[normalized]
		e.mu.Unlock()
		if ws != nil {
			ws.mu.RLock()
			building, pending := ws.building, ws.pendingLocked()
			ws.mu.RUnlock()
			if !building && pending == 0 {
				return ws.status()
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待索引空闲超时 root=%s status=%+v", root, e.Status(StatusParams{Root: root}))
	return RootStatus{}
}

func openAndWait(t *testing.T, e *Engine, root string) RootStatus {
	t.Helper()
	if _, err := e.Open(context.Background(), OpenParams{Root: root}); err != nil {
		t.Fatal(err)
	}
	return waitIdle(t, e, root)
}

func search(t *testing.T, e *Engine, root, query, mode string) SearchResult {
	t.Helper()
	result, err := e.Search(context.Background(), SearchParams{Root: root, Query: query, Mode: mode, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func hitPaths(result SearchResult) []string {
	paths := make([]string, len(result.Hits))
	for i, h := range result.Hits {
		paths[i] = h.Path
	}
	return paths
}

func hasHit(result SearchResult, path string) bool {
	for _, h := range result.Hits {
		if h.Path == path {
			return true
		}
	}
	return false
}

// fakeModel 造一个小词表模型：lookup/fetch 与 search/memory 向量接近，
// banana 一类在正交方向，用于验证向量融合能召回词面不重叠的文档。
func fakeModel() *vecModel {
	vocab := map[string]int32{
		"[UNK]": 0, "search": 1, "memory": 2, "records": 3,
		"lookup": 4, "fetch": 5, "banana": 6, "fruit": 7, "yellow": 8,
	}
	emb := []float32{
		0, 0, 0, 1, // UNK
		1, 0, 0, 0, // search
		0.9, 0.1, 0, 0, // memory
		0.8, 0.2, 0, 0, // records
		1, 0.05, 0, 0, // lookup
		0.85, 0.15, 0, 0, // fetch
		0, 0, 1, 0, // banana
		0, 0.1, 0.9, 0, // fruit
		0, 0, 0.8, 0.2, // yellow
	}
	return &vecModel{vocab: vocab, emb: emb, dim: 4, unk: 0, id: "fake1"}
}

func engineWithFakeModel(t *testing.T) *Engine {
	t.Helper()
	e := newTestEngine(t, Config{})
	e.model, e.modelState, e.modelID = fakeModel(), ModelReady, "fake1"
	return e
}

func TestTokenizeCode(t *testing.T) {
	got := tokenizeCode("parseHTTPResponse snake_case_id SearchMemory2xx 统一记忆检索")
	want := map[string]bool{
		"parsehttpresponse": true, "parse": true, "http": true, "response": true,
		"snakecaseid": true, "snake": true, "case": true, "id": true,
		"search": true, "memory": true, "2": true, "xx": true,
		"统": true, "统一": true, "记忆": true, "检索": true,
	}
	for _, tok := range got {
		delete(want, tok)
	}
	if len(want) > 0 {
		t.Fatalf("分词缺失 %v，实际 %v", want, got)
	}
}

func TestBM25HitAndSymbol(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "search.go", "package x\n\n// 统一记忆语义检索入口\nfunc SearchMemoryRecords(query string) string {\n\treturn parseHTTPResponse(query)\n}\n")
	writeFile(t, root, "cook.go", "package x\n\nfunc CookBanana() string { return \"banana\" }\n")
	e := newTestEngine(t, Config{})
	st := openAndWait(t, e, root)
	if st.Files != 2 || st.Coverage != 1 || st.Pending != 0 {
		t.Fatalf("状态异常 %+v", st)
	}
	result := search(t, e, root, "memory records", ModeBM25)
	if len(result.Hits) == 0 || result.Hits[0].Path != "search.go" {
		t.Fatalf("BM25 未命中 search.go: %+v", result.Hits)
	}
	if result.Hits[0].Symbol != "SearchMemoryRecords" || result.Hits[0].Line != 3 {
		t.Fatalf("符号/行号异常 %+v", result.Hits[0])
	}
	if !hasHit(search(t, e, root, "http response", ModeBM25), "search.go") {
		t.Fatal("camelCase 拆分未命中")
	}
	if !hasHit(search(t, e, root, "记忆检索", ModeBM25), "search.go") {
		t.Fatal("中文二元组未命中")
	}
	if !hasHit(search(t, e, root, "searchmemoryrecords", ModeBM25), "search.go") {
		t.Fatal("整标识符未命中")
	}
	if result.Model != ModelMissing {
		t.Fatalf("无模型应明示 missing，实际 %s", result.Model)
	}
}

func TestVectorFusion(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "search memory records search memory records\n")
	writeFile(t, root, "b.txt", "banana fruit yellow banana fruit\n")
	e := engineWithFakeModel(t)
	openAndWait(t, e, root)
	// 查询词 lookup/fetch 不出现在 a.txt：BM25 无命中，向量应召回。
	if result := search(t, e, root, "lookup fetch", ModeBM25); len(result.Hits) != 0 {
		t.Fatalf("BM25 不应命中: %+v", result.Hits)
	}
	vec := search(t, e, root, "lookup fetch", ModeVector)
	if len(vec.Hits) == 0 || vec.Hits[0].Path != "a.txt" {
		t.Fatalf("向量未召回 a.txt: %+v", vec.Hits)
	}
	hybrid := search(t, e, root, "lookup fetch", ModeHybrid)
	if len(hybrid.Hits) == 0 || hybrid.Hits[0].Path != "a.txt" {
		t.Fatalf("hybrid 未召回 a.txt: %+v", hybrid.Hits)
	}
	if hybrid.Model != ModelReady {
		t.Fatalf("model 应为 ready，实际 %s", hybrid.Model)
	}
}

func TestTouchImmediate(t *testing.T) {
	root := t.TempDir()
	abs := writeFile(t, root, "a.txt", "alpha beta\n")
	e := newTestEngine(t, Config{})
	st := openAndWait(t, e, root)
	writeFile(t, root, "a.txt", "alpha uniquetouchterm\n")
	result, err := e.Touch(context.Background(), TouchParams{Root: root, Paths: []string{abs}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Updated != 1 || result.Generation <= st.Generation {
		t.Fatalf("touch 结果异常 %+v（原 generation %d）", result, st.Generation)
	}
	if !hasHit(search(t, e, root, "uniquetouchterm", ModeBM25), "a.txt") {
		t.Fatal("touch 后立即可搜失败")
	}
	// hash 未变再 touch：不计数、不升 generation。
	again, err := e.Touch(context.Background(), TouchParams{Root: root, Paths: []string{abs}})
	if err != nil {
		t.Fatal(err)
	}
	if again.Updated != 0 || again.Generation != result.Generation {
		t.Fatalf("重复 touch 应无变更: %+v", again)
	}
}

func TestExternalChangePoll(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "alpha beta\n")
	e := newTestEngine(t, Config{})
	openAndWait(t, e, root)
	start := time.Now()
	writeFile(t, root, "a.txt", "alpha externalterm\n")
	deadline := start.Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if hasHit(search(t, e, root, "externalterm", ModeBM25), "a.txt") {
			t.Logf("外部改文件 %v 后可搜", time.Since(start).Round(time.Millisecond))
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("外部改文件轮询 5s 内未可搜")
}

func TestDeleteTombstone(t *testing.T) {
	root := t.TempDir()
	abs := writeFile(t, root, "a.txt", "deleteterm alpha\n")
	writeFile(t, root, "b.txt", "beta gamma\n")
	e := newTestEngine(t, Config{})
	openAndWait(t, e, root)
	// touch 删除：落墓碑。
	if err := os.Remove(abs); err != nil {
		t.Fatal(err)
	}
	result, err := e.Touch(context.Background(), TouchParams{Root: root, Paths: []string{abs}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Updated != 1 {
		t.Fatalf("删除 touch updated 应为 1: %+v", result)
	}
	if hasHit(search(t, e, root, "deleteterm", ModeBM25), "a.txt") {
		t.Fatal("墓碑后仍命中已删除文件")
	}
	// 外部删除：轮询发现，文件数下降（不靠验鲜）。
	if err := os.Remove(filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := e.Status(StatusParams{Root: root}); len(st.Roots) == 1 && st.Roots[0].Files == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("外部删除轮询未落墓碑: %+v", e.Status(StatusParams{Root: root}))
}

func TestWarmRestartAfterKill(t *testing.T) {
	root := t.TempDir()
	dataDir := t.TempDir()
	writeFile(t, root, "a.txt", "alpha beta\n")
	writeFile(t, root, "b.txt", "gamma delta\n")
	e1, err := NewEngine(Config{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	openAndWait(t, e1, root)
	abs := writeFile(t, root, "a.txt", "alpha warmterm\n")
	if _, err := e1.Touch(context.Background(), TouchParams{Root: root, Paths: []string{abs}}); err != nil {
		t.Fatal(err)
	}
	before := waitIdle(t, e1, root)
	e1.abandon() // 模拟 Kill：不压实，只靠 delta 日志恢复

	// 停机期间改一个文件，温启动应只补这一个差。
	writeFile(t, root, "b.txt", "gamma downterm\n")
	e2 := newTestEngine(t, Config{DataDir: dataDir})
	opened, err := e2.Open(context.Background(), OpenParams{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if opened.Pending != 1 {
		t.Fatalf("温启动应只补 1 个文件，pending=%d opened=%+v", opened.Pending, opened)
	}
	after := waitIdle(t, e2, root)
	if after.Files != before.Files || after.Chunks != before.Chunks {
		t.Fatalf("温启动文件/块数不一致 before=%+v after=%+v", before, after)
	}
	if after.Generation < before.Generation {
		t.Fatalf("generation 应延续 before=%d after=%d", before.Generation, after.Generation)
	}
	if !hasHit(search(t, e2, root, "warmterm", ModeBM25), "a.txt") {
		t.Fatal("日志恢复的 touch 内容丢失")
	}
	if !hasHit(search(t, e2, root, "downterm", ModeBM25), "b.txt") {
		t.Fatal("停机期间变更未补差")
	}
}

func TestModelMissingAndCorruptDegrade(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "alpha beta\n")
	// 模型目录不存在 → missing，BM25 正常，vector 空。
	e := newTestEngine(t, Config{ModelDir: filepath.Join(t.TempDir(), "nope")})
	st := openAndWait(t, e, root)
	if st.Model != ModelMissing {
		t.Fatalf("model 应 missing: %+v", st)
	}
	if !hasHit(search(t, e, root, "alpha", ModeHybrid), "a.txt") {
		t.Fatal("missing 降级 hybrid 应走 BM25 命中")
	}
	if result := search(t, e, root, "alpha", ModeVector); len(result.Hits) != 0 || result.Model != ModelMissing {
		t.Fatalf("missing 时 vector 应空并明示: %+v", result)
	}
	// 模型文件损坏 → error，仍降级不崩。
	badDir := t.TempDir()
	writeFile(t, badDir, "tokenizer.json", "{broken")
	writeFile(t, badDir, "model.safetensors", "garbage")
	e2 := newTestEngine(t, Config{ModelDir: badDir})
	st2 := openAndWait(t, e2, root)
	if st2.Model != ModelError {
		t.Fatalf("model 应 error: %+v", st2)
	}
	if !hasHit(search(t, e2, root, "alpha", ModeHybrid), "a.txt") {
		t.Fatal("error 降级 hybrid 应走 BM25 命中")
	}
	if status := e2.Status(StatusParams{}); status.ModelError == "" {
		t.Fatal("status 应明示 modelError")
	}
}

func TestMultiRootRefCount(t *testing.T) {
	rootA, rootB := t.TempDir(), t.TempDir()
	writeFile(t, rootA, "a.txt", "alpha\n")
	writeFile(t, rootB, "b.txt", "beta\n")
	e := newTestEngine(t, Config{})
	openAndWait(t, e, rootA)
	if _, err := e.Open(context.Background(), OpenParams{Root: rootA}); err != nil {
		t.Fatal(err)
	}
	openAndWait(t, e, rootB)
	if got := len(e.Status(StatusParams{}).Roots); got != 2 {
		t.Fatalf("应有 2 个工作区，实际 %d", got)
	}
	closed, err := e.CloseRoot(CloseParams{Root: rootA})
	if err != nil {
		t.Fatal(err)
	}
	if closed.Closed || closed.Refs != 1 {
		t.Fatalf("第一次 close 不应真关: %+v", closed)
	}
	if got := len(e.Status(StatusParams{Root: rootA}).Roots); got != 1 {
		t.Fatal("引用未归零工作区应仍在")
	}
	closed, err = e.CloseRoot(CloseParams{Root: rootA})
	if err != nil {
		t.Fatal(err)
	}
	if !closed.Closed || closed.Refs != 0 {
		t.Fatalf("第二次 close 应真关: %+v", closed)
	}
	if got := len(e.Status(StatusParams{Root: rootA}).Roots); got != 0 {
		t.Fatal("归零后工作区应移除")
	}
	if got := len(e.Status(StatusParams{Root: rootB}).Roots); got != 1 {
		t.Fatal("rootB 不应受影响")
	}
	closed, err = e.CloseRoot(CloseParams{Root: rootA})
	if err != nil {
		t.Fatal(err)
	}
	if closed.Closed || closed.Refs != 0 {
		t.Fatalf("未打开 root close 应 {false,0}: %+v", closed)
	}
}

func TestExclusionsAndGitignore(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".gitignore", "ignored_dir/\n*.gen.go\n!important.gen.go\n")
	writeFile(t, root, "keep.go", "package x // keepterm\n")
	writeFile(t, root, "ignored_dir/x.go", "package x // ignoredterm\n")
	writeFile(t, root, "a.gen.go", "package x // genterm\n")
	writeFile(t, root, "important.gen.go", "package x // importantterm\n")
	writeFile(t, root, "node_modules/pkg/index.js", "// nodeterm\n")
	writeFile(t, root, "vendor/v.go", "package v // vendorterm\n")
	writeFile(t, root, "blob.txt", "binaryterm\x00more")
	writeFile(t, root, "big.txt", strings.Repeat("x", (1<<20)+16)+" bigterm")
	e := newTestEngine(t, Config{})
	openAndWait(t, e, root)
	for term, want := range map[string]bool{
		"keepterm": true, "importantterm": true,
		"ignoredterm": false, "genterm": false, "nodeterm": false,
		"vendorterm": false, "binaryterm": false, "bigterm": false,
	} {
		got := len(search(t, e, root, term, ModeBM25).Hits) > 0
		if got != want {
			t.Errorf("term %s 命中=%v 期望 %v", term, got, want)
		}
	}
}

func TestRenameReusesVector(t *testing.T) {
	root := t.TempDir()
	oldAbs := writeFile(t, root, "old.txt", "search memory records\n")
	e := engineWithFakeModel(t)
	openAndWait(t, e, root)
	normalized, _ := normalizeRoot(root)
	e.mu.Lock()
	ws := e.spaces[normalized]
	e.mu.Unlock()
	ws.vecMu.Lock()
	hitsBefore := ws.vecCacheHits
	ws.vecMu.Unlock()
	newAbs := filepath.Join(root, "new.txt")
	if err := os.Rename(oldAbs, newAbs); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Touch(context.Background(), TouchParams{Root: root, Paths: []string{oldAbs, newAbs}}); err != nil {
		t.Fatal(err)
	}
	if !hasHit(search(t, e, root, "search memory", ModeHybrid), "new.txt") {
		t.Fatal("改名后新路径未命中")
	}
	ws.vecMu.Lock()
	hitsAfter := ws.vecCacheHits
	ws.vecMu.Unlock()
	if hitsAfter <= hitsBefore {
		t.Fatalf("改名应复用向量缓存 hits %d -> %d", hitsBefore, hitsAfter)
	}
}

func TestSearchFreshness(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "oldterm alpha\n")
	e := newTestEngine(t, Config{})
	openAndWait(t, e, root)
	// 停轮询，证明验鲜路径本身能发现变更（不当场重编码就会返回旧命中）。
	normalized, _ := normalizeRoot(root)
	e.mu.Lock()
	ws := e.spaces[normalized]
	e.mu.Unlock()
	ws.stopWatcherOnly()
	time.Sleep(600 * time.Millisecond)
	writeFile(t, root, "a.txt", "newterm alpha longer content\n")
	if hasHit(search(t, e, root, "oldterm", ModeBM25), "a.txt") {
		t.Fatal("验鲜失败：仍返回已删除的旧内容命中")
	}
	if !hasHit(search(t, e, root, "newterm", ModeBM25), "a.txt") {
		t.Fatal("验鲜重编码后新内容不可搜")
	}
}

func TestModelLoadFromFiles(t *testing.T) {
	dir := t.TempDir()
	vocab := map[string]int32{"[UNK]": 0, "hello": 1, "world": 2}
	tokJSON, _ := json.Marshal(map[string]any{"model": map[string]any{"vocab": vocab}})
	writeFile(t, dir, "tokenizer.json", string(tokJSON))
	// embeddings [3][2] F16：UNK=[0,0] hello=[1,0] world=[0,0.5]
	f16 := func(v float32) uint16 {
		switch v {
		case 1:
			return 0x3c00
		case 0.5:
			return 0x3800
		default:
			return 0
		}
	}
	vals := []float32{0, 0, 1, 0, 0, 0.5}
	data := make([]byte, len(vals)*2)
	for i, v := range vals {
		binary.LittleEndian.PutUint16(data[i*2:], f16(v))
	}
	header, _ := json.Marshal(map[string]any{
		"embeddings": map[string]any{"dtype": "F16", "shape": []int{3, 2}, "data_offsets": []int{0, len(data)}},
	})
	var buf []byte
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(header)))
	buf = append(buf, lenBuf[:]...)
	buf = append(buf, header...)
	buf = append(buf, data...)
	if err := os.WriteFile(filepath.Join(dir, "model.safetensors"), buf, 0o644); err != nil {
		t.Fatal(err)
	}
	model, err := loadVecModel(dir)
	if err != nil {
		t.Fatal(err)
	}
	if model.dim != 2 || model.id == "" {
		t.Fatalf("模型形状/指纹异常 dim=%d id=%q", model.dim, model.id)
	}
	vec := model.encode("hello")
	if len(vec) != 2 || vec[0] < 0.99 {
		t.Fatalf("encode hello 异常 %v", vec)
	}
	if vec := model.encode("zzzqqq"); vec != nil {
		t.Fatalf("全 UNK 应返回 nil，实际 %v", vec)
	}
}
