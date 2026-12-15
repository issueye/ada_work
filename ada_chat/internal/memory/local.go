package memory

// LocalStore 是内置实现:一份 JSON 快照 + 进程内倒排索引。
//
// 为什么不是「每机器人一个文件」:统一记忆的前提是单写者与单份事实;条数在万级
// 以内时,整份快照原子写 + 内存索引已经够用,也不需要引入第三方依赖。
// 超过十万条再换 SQLite/向量实现(只需实现 Store 接口)。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Version 是快照文件的 schema 版本。
const Version = 1

type localDoc struct {
	Version int       `json:"version"`
	Records []*Record `json:"records"`
}

// LocalStore 是文件型 Store。零值不可用,必须经 NewLocal 构造。
type LocalStore struct {
	mu      sync.Mutex
	path    string
	records []*Record
	byID    map[string]int
	index   map[string][]int
	loaded  bool
	lastAt  time.Time

	// migrate 在首次加载且文件不存在时执行,用来导入旧数据(可为 nil)。
	migrate func() []*Record
}

// NewLocal 构造一个本地 Store;migrate 只在文件不存在时调用一次。
func NewLocal(path string, migrate func() []*Record) *LocalStore {
	return &LocalStore{path: path, byID: map[string]int{}, index: map[string][]int{}, migrate: migrate}
}

// Path 返回快照文件位置(测试与诊断用)。
func (m *LocalStore) Path() string { return m.path }

// Search 实现 Store。
func (m *LocalStore) Search(query string, scopes []string, limit int) ([]Record, error) {
	m.load()
	m.mu.Lock()
	defer m.mu.Unlock()
	allowed := scopeSet(scopes)
	tokens := Tokens(query)
	var matched []int
	if len(tokens) == 0 {
		for i, r := range m.records {
			if allowed[string(r.Scope)] {
				matched = append(matched, i)
			}
		}
	} else {
		seen := map[int]bool{}
		for _, tok := range tokens {
			for _, i := range m.index[tok] {
				if !allowed[string(m.records[i].Scope)] || seen[i] {
					continue
				}
				seen[i] = true
				matched = append(matched, i)
			}
		}
	}
	if limit <= 0 {
		limit = 8
	}
	sort.Slice(matched, func(i, j int) bool {
		a, b := m.records[matched[i]], m.records[matched[j]]
		if a.Importance != b.Importance {
			return a.Importance > b.Importance
		}
		return a.UpdatedAt.After(b.UpdatedAt)
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]Record, 0, len(matched))
	for _, i := range matched {
		out = append(out, cloneRecord(*m.records[i]))
	}
	return out, nil
}

// Write 实现 Store。
func (m *LocalStore) Write(scope Scope, text string, tags []string, importance int, source string, meta ...map[string]string) (Record, bool, error) {
	if !ValidScope(string(scope)) {
		return Record{}, false, fmt.Errorf("记忆作用域非法: %s", scope)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Record{}, false, fmt.Errorf("记忆正文不能为空")
	}
	if len([]rune(text)) > 8192 {
		return Record{}, false, fmt.Errorf("记忆正文超过 8192 字")
	}
	if importance <= 0 || importance > 5 {
		importance = 3
	}
	m.load()
	m.mu.Lock()
	defer m.mu.Unlock()

	hash := Hash(text)
	now := time.Now().UTC()
	for _, r := range m.records {
		if r.Scope == scope && r.Hash == hash {
			next := append([]*Record{}, m.records...)
			cp := cloneRecord(*r)
			cp.UpdatedAt = now
			cp.Importance = importance
			cp.Tags = Tags(tags)
			cp.Meta = mergeRecordMeta(cp.Meta, meta...)
			next[m.byID[r.ID]] = &cp
			if err := m.commitLocked(next); err != nil {
				return Record{}, false, err
			}
			return cloneRecord(cp), true, nil
		}
	}
	rec := &Record{
		ID: fmt.Sprintf("mem-%d-%d", now.UnixNano(), len(m.records)+1), Scope: scope,
		Text: text, Tags: Tags(tags), Importance: importance, Source: strings.TrimSpace(source),
		Meta: mergeRecordMeta(nil, meta...), Hash: hash, CreatedAt: now, UpdatedAt: now,
	}
	next := append(append([]*Record{}, m.records...), rec)
	if err := m.commitLocked(next); err != nil {
		return Record{}, false, err
	}
	return cloneRecord(*rec), false, nil
}

// Read 实现 Store。
func (m *LocalStore) Read(id string) (Record, bool, error) {
	m.load()
	m.mu.Lock()
	defer m.mu.Unlock()
	i, ok := m.byID[id]
	if !ok {
		return Record{}, false, nil
	}
	return cloneRecord(*m.records[i]), true, nil
}

// Update 实现 Store。
func (m *LocalStore) Update(id, text string, tags []string, importance int) (Record, error) {
	m.load()
	m.mu.Lock()
	defer m.mu.Unlock()
	i, ok := m.byID[id]
	if !ok {
		return Record{}, fmt.Errorf("记忆不存在: %s", id)
	}
	next := append([]*Record{}, m.records...)
	cp := cloneRecord(*next[i])
	if strings.TrimSpace(text) != "" {
		cp.Text = strings.TrimSpace(text)
		cp.Hash = Hash(cp.Text)
	}
	if tags != nil {
		cp.Tags = Tags(tags)
	}
	if importance > 0 && importance <= 5 {
		cp.Importance = importance
	}
	cp.UpdatedAt = time.Now().UTC()
	next[i] = &cp
	if err := m.commitLocked(next); err != nil {
		return Record{}, err
	}
	return cp, nil
}

// Forget 实现 Store。
func (m *LocalStore) Forget(id string) (bool, error) {
	m.load()
	m.mu.Lock()
	defer m.mu.Unlock()
	i, ok := m.byID[id]
	if !ok {
		return false, nil
	}
	next := make([]*Record, 0, len(m.records)-1)
	next = append(next, m.records[:i]...)
	next = append(next, m.records[i+1:]...)
	if err := m.commitLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

// List 实现 Store。
func (m *LocalStore) List(scope string, limit, offset int) ([]Record, int, error) {
	m.load()
	m.mu.Lock()
	defer m.mu.Unlock()
	var picked []*Record
	for _, r := range m.records {
		if scope == "" || string(r.Scope) == scope {
			picked = append(picked, r)
		}
	}
	sort.Slice(picked, func(i, j int) bool {
		if picked[i].UpdatedAt.Equal(picked[j].UpdatedAt) {
			// 同一时钟刻度的多条记录按 id（生成顺序）倒序，列表顺序才稳定且最新在前。
			return picked[i].ID > picked[j].ID
		}
		return picked[i].UpdatedAt.After(picked[j].UpdatedAt)
	})
	total := len(picked)
	if offset < 0 {
		offset = 0
	}
	if offset >= len(picked) {
		return nil, total, nil
	}
	picked = picked[offset:]
	if limit > 0 && len(picked) > limit {
		picked = picked[:limit]
	}
	out := make([]Record, 0, len(picked))
	for _, r := range picked {
		out = append(out, cloneRecord(*r))
	}
	return out, total, nil
}

// Stats 实现 Store。
func (m *LocalStore) Stats() (Stats, error) {
	m.load()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := Stats{Total: len(m.records), ByScope: map[string]int{}, LastWriteAt: m.lastAt}
	for _, r := range m.records {
		out.ByScope[string(r.Scope)]++
	}
	if info, err := os.Stat(m.path); err == nil {
		out.Bytes = info.Size()
	}
	return out, nil
}

// load 首次调用时读取快照并建索引;文件不存在时先执行迁移再落盘。
func (m *LocalStore) load() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return
	}
	m.loaded = true
	raw, err := os.ReadFile(m.path)
	doc := localDoc{Version: Version}
	if err == nil {
		if jerr := json.Unmarshal(raw, &doc); jerr != nil {
			// 坏文件不吞掉:改名隔离后从空库开始,旧内容留在旁边可人工恢复。
			_ = os.Rename(m.path, m.path+".broken")
			doc = localDoc{Version: Version}
		}
	}
	for _, r := range doc.Records {
		if r == nil || strings.TrimSpace(r.Text) == "" || r.ID == "" || r.Hash == "" {
			continue
		}
		m.records = append(m.records, r)
	}
	if err != nil && m.migrate != nil {
		m.records = append(m.records, m.migrate()...)
		_ = m.saveLocked()
	}
	m.rebuildLocked()
}

// rebuildLocked 重建 id 表与倒排索引。
func (m *LocalStore) rebuildLocked() {
	m.byID = map[string]int{}
	m.index = map[string][]int{}
	for i, r := range m.records {
		m.byID[r.ID] = i
		for _, tok := range Tokens(r.Text + " " + strings.Join(r.Tags, " ")) {
			m.index[tok] = append(m.index[tok], i)
		}
	}
}

// commitLocked 先落盘再替换内存状态:失败时内存保持旧值,调用方拿到错误。
func (m *LocalStore) commitLocked(next []*Record) error {
	old := m.records
	m.records = next
	if err := m.saveLocked(); err != nil {
		m.records = old
		return err
	}
	m.rebuildLocked()
	return nil
}

func (m *LocalStore) saveLocked() error {
	doc := localDoc{Version: Version, Records: m.records}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return fmt.Errorf("创建记忆目录失败: %w", err)
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("写入记忆文件失败: %w", err)
	}
	if err := os.Rename(tmp, m.path); err != nil {
		return fmt.Errorf("保存记忆文件失败: %w", err)
	}
	m.lastAt = time.Now().UTC()
	return nil
}

// scopeSet 把作用域切片转成集合。
func scopeSet(scopes []string) map[string]bool {
	out := make(map[string]bool, len(scopes))
	for _, s := range scopes {
		out[strings.TrimSpace(s)] = true
	}
	return out
}

// cloneRecord 复制标签与元数据，避免调用方拿到 Store 内部的共享 map。
func cloneRecord(r Record) Record {
	r.Tags = append([]string(nil), r.Tags...)
	if r.Meta != nil {
		meta := make(map[string]string, len(r.Meta))
		for k, v := range r.Meta {
			meta[k] = v
		}
		r.Meta = meta
	}
	return r
}

// mergeRecordMeta 合并写入方附带的元数据；空值不覆盖旧值，nil 时保留原 map。
func mergeRecordMeta(base map[string]string, updates ...map[string]string) map[string]string {
	var out map[string]string
	if base != nil {
		out = make(map[string]string, len(base))
		for k, v := range base {
			out[k] = v
		}
	}
	for _, u := range updates {
		for k, v := range u {
			if k == "" || v == "" {
				continue
			}
			if out == nil {
				out = map[string]string{}
			}
			out[k] = v
		}
	}
	return out
}
