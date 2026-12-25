package app

// 旧记忆文件的导入:解绑工作区之前,记忆散在 <家目录>/bots/<id>/data/memory.json。
// 统一记忆服务第一次启用时把它们一次性导入,原文件保持不动,之后不再读写。
// 旧项目组的 <家目录>/teams/<id>/memory.json 不再导入(不兼容版,启动时明示路径)。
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

// legacyMemoryDoc 是旧 memory-helper的文件形状。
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
	return out
}

func clampImportance(v int) int {
	if v <= 0 || v > 5 {
		return 3
	}
	return v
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
			meta["botId"] = strconv.Itoa(old.BotID)
		}
		if old.BotName != "" {
			meta["botName"] = old.BotName
		}
		if old.Key != "" {
			meta["key"] = old.Key
		}
		if old.TaskID > 0 {
			meta["taskId"] = strconv.Itoa(old.TaskID)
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
