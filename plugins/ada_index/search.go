package adaindex

import (
	"context"
	"math"
	"sort"
	"strings"
)

// 检索：BM25（倒排）+ Model2Vec 静态向量（全量点积），hybrid 用
// RRF（k=60）融合两路排名。查询基于 generation 快照：快照是
// base+delta 合并后的不可变视图，按版本缓存复用。

const (
	rrfK          = 60.0
	bm25K1        = 1.2
	bm25B         = 0.75
	maxLimit      = 100
	defaultLimit  = 20
	maxSnippet    = 700 // snippet 字符上限，配合 limit 封顶守 8MiB 单帧
	candidateMult = 10
	candidateMin  = 100
	candidateMax  = 500
)

type posting struct {
	idx int
	tf  int
}

// snapshot 是某一代际的合并视图：块列表、倒排、文件状态。
type snapshot struct {
	chunks     []*chunk
	postings   map[string][]posting
	avgDocLen  float64
	files      map[string]fileState
	generation uint64
}

// buildSnapshot 合并 base+delta（delta 优先，墓碑剔除）。
// 调用方持有工作区读锁或已捕获 base/delta 引用。
func buildSnapshot(base *layer, delta map[string]*deltaEntry, generation uint64) *snapshot {
	snap := &snapshot{
		postings:   map[string][]posting{},
		files:      map[string]fileState{},
		generation: generation,
	}
	for p, st := range base.Files {
		if _, overridden := delta[p]; !overridden {
			snap.files[p] = st
		}
	}
	for p, e := range delta {
		if !e.Deleted {
			snap.files[p] = e.State
		}
	}
	// 路径排序保证块序确定（同分时排序稳定）。
	paths := make([]string, 0, len(snap.files))
	for p := range snap.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	totalLen := 0
	for _, p := range paths {
		var chunks []*chunk
		if e, ok := delta[p]; ok {
			chunks = e.Chunks
		} else {
			chunks = base.Chunks[p]
		}
		for _, c := range chunks {
			idx := len(snap.chunks)
			snap.chunks = append(snap.chunks, c)
			totalLen += c.DocLen
			for term, tf := range c.TF {
				snap.postings[term] = append(snap.postings[term], posting{idx: idx, tf: tf})
			}
		}
	}
	if len(snap.chunks) > 0 {
		snap.avgDocLen = float64(totalLen) / float64(len(snap.chunks))
	}
	return snap
}

type scoredChunk struct {
	idx   int
	score float64
}

// search 在快照上执行检索，返回至多 limit 条命中（未做验鲜）。
// model 为 nil 时 vector 路为空、hybrid 退化为纯 BM25 排名。
func (s *snapshot) search(ctx context.Context, query string, limit int, mode string, model *vecModel) ([]Hit, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	cand := limit * candidateMult
	if cand < candidateMin {
		cand = candidateMin
	}
	if cand > candidateMax {
		cand = candidateMax
	}
	var bm25Rank, vecRank []scoredChunk
	if mode != ModeVector {
		bm25Rank = s.bm25(query, cand)
	}
	if mode != ModeBM25 && model != nil {
		if qv := model.encode(query); qv != nil {
			r, err := s.vector(ctx, qv, cand)
			if err != nil {
				return nil, err
			}
			vecRank = r
		}
	}
	var final []scoredChunk
	switch mode {
	case ModeBM25:
		final = bm25Rank
	case ModeVector:
		final = vecRank
	default: // hybrid RRF
		fused := map[int]float64{}
		for rank, sc := range bm25Rank {
			fused[sc.idx] += 1 / (rrfK + float64(rank+1))
		}
		for rank, sc := range vecRank {
			fused[sc.idx] += 1 / (rrfK + float64(rank+1))
		}
		final = make([]scoredChunk, 0, len(fused))
		for idx, score := range fused {
			final = append(final, scoredChunk{idx: idx, score: score})
		}
		s.sortScored(final)
	}
	if len(final) > limit {
		final = final[:limit]
	}
	terms := queryTerms(query)
	hits := make([]Hit, 0, len(final))
	for _, sc := range final {
		c := s.chunks[sc.idx]
		hits = append(hits, Hit{
			Path:    c.Path,
			Line:    c.Line,
			EndLine: c.EndLine,
			Symbol:  c.Symbol,
			Snippet: makeSnippet(c.Text, terms),
			Score:   sc.score,
		})
	}
	return hits, nil
}

// bm25 计算 BM25 分并返回 top cand。
func (s *snapshot) bm25(query string, cand int) []scoredChunk {
	terms := queryTerms(query)
	if len(terms) == 0 || len(s.chunks) == 0 {
		return nil
	}
	scores := map[int]float64{}
	n := float64(len(s.chunks))
	for _, term := range terms {
		posts := s.postings[term]
		if len(posts) == 0 {
			continue
		}
		df := float64(len(posts))
		idf := math.Log(1 + (n-df+0.5)/(df+0.5))
		for _, p := range posts {
			dl := float64(s.chunks[p.idx].DocLen)
			norm := 1 - bm25B + bm25B*dl/s.avgDocLen
			tf := float64(p.tf)
			scores[p.idx] += idf * tf * (bm25K1 + 1) / (tf + bm25K1*norm)
		}
	}
	out := make([]scoredChunk, 0, len(scores))
	for idx, score := range scores {
		if score > 0 {
			out = append(out, scoredChunk{idx: idx, score: score})
		}
	}
	s.sortScored(out)
	if len(out) > cand {
		out = out[:cand]
	}
	return out
}

// vector 全量点积返回 top cand（余弦为正才入选）。
func (s *snapshot) vector(ctx context.Context, qv []float32, cand int) ([]scoredChunk, error) {
	var out []scoredChunk
	for i, c := range s.chunks {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if len(c.Vec) == 0 {
			continue
		}
		if sim := dotVec(qv, c.Vec); sim > 0 {
			out = append(out, scoredChunk{idx: i, score: sim})
		}
	}
	s.sortScored(out)
	if len(out) > cand {
		out = out[:cand]
	}
	return out, nil
}

// sortScored 按分降序、同分按路径/行号升序，保证结果确定。
func (s *snapshot) sortScored(list []scoredChunk) {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.score != b.score {
			return a.score > b.score
		}
		ca, cb := s.chunks[a.idx], s.chunks[b.idx]
		if ca.Path != cb.Path {
			return ca.Path < cb.Path
		}
		return ca.Line < cb.Line
	})
}

// queryTerms 查询分词去重（保持首次出现顺序）。
func queryTerms(query string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tokenizeCode(query) {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// makeSnippet 截取片段：优先包含查询词的行及其上下文，否则取块首。
// 总长封顶 maxSnippet 字符。
func makeSnippet(text string, terms []string) string {
	lines := strings.Split(text, "\n")
	best := -1
	if len(terms) > 0 {
		lowerTerms := terms // tokenizeCode 已小写
		for i, line := range lines {
			lower := strings.ToLower(line)
			for _, t := range lowerTerms {
				if strings.Contains(lower, t) {
					best = i
					break
				}
			}
			if best >= 0 {
				break
			}
		}
	}
	start, end := 0, len(lines)
	if best >= 0 {
		start = best - 2
		if start < 0 {
			start = 0
		}
		end = best + 4
		if end > len(lines) {
			end = len(lines)
		}
	}
	snippet := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
	runes := []rune(snippet)
	if len(runes) > maxSnippet {
		snippet = string(runes[:maxSnippet]) + "…"
	}
	return snippet
}
