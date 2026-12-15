package app

// 旧记忆文件的导入:解绑工作区之前,记忆散在 <家目录>/bots/<id>/data/memory.json
// 与 <家目录>/teams/<id>/memory.json。统一记忆服务第一次启用时把它们一次性导入,
// 原文件保持不动(人工可核对),之后不再读写。
//
// 这不是兼容读:服务只认自己的 memory.json;导入只在文件不存在时发生一次。

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/memory"
)

// legacyMemoryDoc 是旧 memory-helper / 团队记忆的文件形状。
type legacyMemoryDoc struct {
	Records []legacyMemoryRecord `json:"records"`
}

type legacyMemoryRecord struct {
	ID         string    `json:"id"`
	Text       string    `json:"text"`
	Tags       []string  `json:"tags"`
	Importance int       `json:"importance"`
	Pinned     bool      `json:"pinned,omitempty"`
	Key        string    `json:"key,omitempty"`
	BotID      int       `json:"botId,omitempty"`
	BotName    string    `json:"botName,omitempty"`
	TaskID     int       `json:"taskId,omitempty"`
	Scope      string    `json:"scope"`
	Source     string    `json:"source"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// readLegacyMemory 扫描旧位置并转换成新记录;失败静默跳过,不阻塞服务启动。
func (a *App) readLegacyMemory() []*memory.Record {
	root := a.HomeRoot()
	if root == "" {
		return nil
	}
	var out []*memory.Record
	botsDir := filepath.Join(root, "bots")
	entries, err := os.ReadDir(botsDir)
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			id, cerr := strconv.Atoi(e.Name())
			if cerr != nil || id <= 0 {
				continue
			}
			out = append(out, readLegacyMemory(filepath.Join(botsDir, e.Name(), "data", "memory.json"), string(memory.BotScope(id)))...)
		}
	}
	teamsDir := filepath.Join(root, "teams")
	entries, err = os.ReadDir(teamsDir)
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			id, cerr := strconv.Atoi(e.Name())
			if cerr != nil || id <= 0 {
				continue
			}
			out = append(out, readLegacyMemory(filepath.Join(teamsDir, e.Name(), "memory.json"), string(memory.TeamScope(id)))...)
		}
	}
	return out
}

// readLegacyMemory 读一个旧文件并按给定作用域转换成新记录。
func readLegacyMemory(path, scope string) []*memory.Record {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var doc legacyMemoryDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	out := make([]*memory.Record, 0, len(doc.Records))
	for _, old := range doc.Records {
		text := strings.TrimSpace(old.Text)
		if text == "" {
			continue
		}
		created, updated := old.CreatedAt, old.UpdatedAt
		if created.IsZero() {
			created = updated
		}
		if created.IsZero() {
			created = time.Now().UTC()
		}
		if updated.IsZero() {
			updated = created
		}
		importance := clampImportance(old.Importance)
		if old.Pinned {
			importance = 5
		}
		meta := map[string]string{}
		if old.BotID > 0 {
			meta[teamMemoryMetaBotID] = strconv.Itoa(old.BotID)
		}
		if old.BotName != "" {
			meta[teamMemoryMetaBotName] = old.BotName
		}
		if old.Key != "" {
			meta[teamMemoryMetaKey] = old.Key
		}
		if old.TaskID > 0 {
			meta[teamMemoryMetaTaskID] = strconv.Itoa(old.TaskID)
		}
		if len(meta) == 0 {
			meta = nil
		}
		out = append(out, &memory.Record{
			ID:         "mem-legacy-" + memory.Hash(scope + text)[:12],
			Scope:      memory.Scope(scope),
			Text:       text,
			Tags:       memory.Tags(old.Tags),
			Importance: importance,
			Source:     strings.TrimSpace(old.Source),
			Meta:       meta,
			Hash:       memory.Hash(text),
			CreatedAt:  created.UTC(),
			UpdatedAt:  updated.UTC(),
		})
	}
	return out
}

// teamMemoryMigrationMarker 是「旧团队记忆文件已导入统一记忆」的一次性标记。
// 旧 memory.json 保留为人工备份，但运行期只读写 memory.Store。
const teamMemoryMigrationMarker = "team-memory-import-v1.done"

// importLegacyTeamMemories 把已有项目组的旧 team memory 文件补进统一记忆。
//
// 早先的 readLegacyMemory 只在统一快照尚不存在时由 LocalStore 调一次；用户已经
// 有 memory.json（例如用过 memory-helper）时，团队旧文件不会被导入。这里用
// 独立标记再做一次，使已有数据升级后仍能在统一记忆页/team_memory_* 看见。
func (a *App) importLegacyTeamMemories(store memory.Store) {
	home := a.HomeRoot()
	if home == "" || len(a.Teams) == 0 {
		return
	}
	marker := filepath.Join(home, teamMemoryMigrationMarker)
	if _, err := os.Stat(marker); err == nil {
		return
	}
	for _, t := range a.Teams {
		if t == nil {
			continue
		}
		path := a.TeamMemoryFile(t.ID)
		if path == "" {
			continue
		}
		records := readLegacyMemory(path, string(memory.TeamScope(t.ID)))
		existing, _, lerr := store.List(string(memory.TeamScope(t.ID)), 0, 0)
		if lerr != nil {
			log.Printf("读取统一记忆失败(team=%d): %v", t.ID, lerr)
			return
		}
		byHash := make(map[string]memory.Record, len(existing))
		for _, rec := range existing {
			byHash[rec.Hash] = rec
		}
		for _, rec := range records {
			if cur, ok := byHash[rec.Hash]; ok && recordHasMeta(cur.Meta, rec.Meta) {
				// 已经是导入过的同一份（新 Store 首次加载会先走 LocalStore 的
				// 迁移回调）；不要重复 Write，否则旧时间戳会被刷成今天。
				continue
			}
			// 同文本已存在时 Store.Write 是幂等补充：只合并元数据并刷新时间，
			// 不会多出一条，因此即使首次导入被中断后重试也安全。
			if _, _, err := store.Write(rec.Scope, rec.Text, rec.Tags, rec.Importance, rec.Source, rec.Meta); err != nil {
				log.Printf("导入旧团队记忆失败(team=%d): %v", t.ID, err)
				return
			}
		}
	}
	// 写入空标记即可；具体迁移结果都在 memory.Store 里。
	if err := os.WriteFile(marker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		log.Printf("写团队记忆迁移标记失败: %v", err)
	}
}

func recordHasMeta(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func clampImportance(v int) int {
	if v <= 0 || v > 5 {
		return 3
	}
	return v
}
