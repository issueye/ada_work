package app

// 旧记忆文件的导入:解绑工作区之前,记忆散在 <家目录>/bots/<id>/data/memory.json
// 与 <家目录>/teams/<id>/memory.json。统一记忆服务第一次启用时把它们一次性导入,
// 原文件保持不动(人工可核对),之后不再读写。
//
// 这不是兼容读:服务只认自己的 memory.json;导入只在文件不存在时发生一次。

import (
	"encoding/json"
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
		out = append(out, &memory.Record{
			ID:         "mem-legacy-" + memory.Hash(scope + text)[:12],
			Scope:      memory.Scope(scope),
			Text:       text,
			Tags:       memory.Tags(old.Tags),
			Importance: clampImportance(old.Importance),
			Source:     strings.TrimSpace(old.Source),
			Hash:       memory.Hash(text),
			CreatedAt:  created.UTC(),
			UpdatedAt:  updated.UTC(),
		})
	}
	return out
}

func clampImportance(v int) int {
	if v <= 0 || v > 5 {
		return 3
	}
	return v
}
