package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ada_chat/internal/memory"
)

// 团队记忆是统一记忆服务（memory.Store）里的 team:<id> 作用域。
//
// 旧版把它单独写在 <teamHome>/memory.json；现在只在启动时把旧文件一次性导入
// memory.Store（见 memory_migrate.go），运行期的读写全部走 a.Memory()。
// 下面的 TeamMemoryRecord 是对外（RPC/UI/TS）的兼容视图，不是另一份存储。

const (
	MaxTeamMemoryRecords = 500
	MaxTeamMemoryRunes   = 2000
	MaxTeamMemoryTags    = 8
	MaxTeamMemoryTagRune = 24
	teamMemoryVersion    = 1

	teamMemorySource      = "team_memory"
	teamMemoryMetaBotID   = "botId"
	teamMemoryMetaBotName = "botName"
	teamMemoryMetaKey     = "key"
	teamMemoryMetaTaskID  = "taskId"
)

// TeamMemoryRecord 是一条团队共享记忆。它由统一记忆服务持久化，agent 通过
// team_memory_* 读写。
type TeamMemoryRecord struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Tags      []string  `json:"tags,omitempty"`
	Pinned    bool      `json:"pinned,omitempty"`
	Key       string    `json:"key,omitempty"`
	BotID     int       `json:"botId"`
	BotName   string    `json:"botName,omitempty"`
	TaskID    int       `json:"taskId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// teamMemoryDoc 是旧团队记忆文件与项目组导出包里的历史形状；运行期不再写它。
type teamMemoryDoc struct {
	Version  int                 `json:"version"`
	NextID   int                 `json:"nextId"`
	Revision int                 `json:"revision"`
	Records  []*TeamMemoryRecord `json:"records,omitempty"`
}

// TeamMemoryInfo 是给 RPC/UI 的只读视图。Revision 是兼容旧前端的字段；
// 统一记忆没有单独 revision，这里与 Count 相同。
type TeamMemoryInfo struct {
	Revision int                 `json:"revision"`
	Count    int                 `json:"count"`
	Records  []*TeamMemoryRecord `json:"records"`
}

// teamMemoryRecordFrom 把统一记忆记录映射回团队工具/code 使用的形状。
// bot/key/task 元数据存于 memory.Record.Meta；Pinned 映射为 importance 5。
func teamMemoryRecordFrom(rec memory.Record) *TeamMemoryRecord {
	botID, _ := strconv.Atoi(rec.Meta[teamMemoryMetaBotID])
	taskID, _ := strconv.Atoi(rec.Meta[teamMemoryMetaTaskID])
	return &TeamMemoryRecord{
		ID: rec.ID, Text: rec.Text, Tags: append([]string(nil), rec.Tags...),
		Pinned: rec.Importance >= 5, Key: rec.Meta[teamMemoryMetaKey],
		BotID: botID, BotName: rec.Meta[teamMemoryMetaBotName], TaskID: taskID,
		CreatedAt: rec.CreatedAt, UpdatedAt: rec.UpdatedAt,
	}
}

// teamMemoryBotID 是删除权限用的作者 id；旧导入记录没有元数据时为 0。
func teamMemoryBotID(rec memory.Record) int {
	id, _ := strconv.Atoi(rec.Meta[teamMemoryMetaBotID])
	return id
}

// teamMemoryRecords 从统一记忆里取某个项目组的 team:<id> 作用域（最新在前，
// 固定/重要度 5 的记录优先）。返回值已经是副本，调用方可自由排序/过滤。
func (a *App) teamMemoryRecords(teamID int) (records []*TeamMemoryRecord, total int, err error) {
	if a.TeamByID(teamID) == nil {
		return nil, 0, fmt.Errorf("项目组不存在")
	}
	raw, total, err := a.Memory().List(string(memory.TeamScope(teamID)), 0, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("读取团队记忆失败: %w", err)
	}
	records = make([]*TeamMemoryRecord, 0, len(raw))
	for _, rec := range raw {
		records = append(records, teamMemoryRecordFrom(rec))
	}
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Pinned != records[j].Pinned {
			return records[i].Pinned
		}
		if !records[i].UpdatedAt.Equal(records[j].UpdatedAt) {
			return records[i].UpdatedAt.After(records[j].UpdatedAt)
		}
		return records[i].ID > records[j].ID
	})
	return records, total, nil
}

// ensureTeamDirs 创建组家目录的数据目录;失败说明家目录不可写，项目组没法正常用。
func (a *App) ensureTeamDirs(t *Team) error {
	if t == nil || a.TeamHome(t.ID) == "" {
		return fmt.Errorf("项目组家目录不可用")
	}
	if err := os.MkdirAll(a.TeamHome(t.ID), 0o755); err != nil {
		return fmt.Errorf("创建项目组家目录失败: %w", err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// renderTeamMemoryMD 生成旧版/导出包里的人可读摘要；运行期不再写 team home。
func renderTeamMemoryMD(doc *teamMemoryDoc) string {
	var sb strings.Builder
	sb.WriteString("# 团队共享记忆\n\n")
	sb.WriteString("> 由 ada_chat 生成，请勿手改；记录通过 team_memory_* 工具维护。\n\n")
	if doc == nil || len(doc.Records) == 0 {
		sb.WriteString("(暂无记录)\n")
		return sb.String()
	}
	list := append([]*TeamMemoryRecord(nil), doc.Records...)
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Pinned != list[j].Pinned {
			return list[i].Pinned
		}
		return list[i].UpdatedAt.After(list[j].UpdatedAt)
	})
	pinned := 0
	for _, r := range list {
		if r.Pinned {
			pinned++
		}
	}
	if pinned > 0 {
		sb.WriteString("## 固定\n\n")
		for _, r := range list {
			if r.Pinned {
				sb.WriteString("- " + strings.ReplaceAll(r.Text, "\n", "\n  ") + "\n")
			}
		}
		sb.WriteString("\n")
	}
	sb.WriteString("## 最近\n\n")
	n := 0
	for _, r := range list {
		if r.Pinned {
			continue
		}
		sb.WriteString("- " + strings.ReplaceAll(r.Text, "\n", "\n  ") + "\n")
		n++
		if n >= 40 {
			break
		}
	}
	return sb.String()
}

// TeamMemoryList 返回团队记忆；query 非空时做大小写不敏感的子串搜索。
// 数据来自统一记忆服务的 team:<teamID> 作用域，而不是单独的团队文件。
func (a *App) TeamMemoryList(teamID int, query string, limit int) (TeamMemoryInfo, error) {
	records, total, err := a.teamMemoryRecords(teamID)
	if err != nil {
		return TeamMemoryInfo{}, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]*TeamMemoryRecord, 0, min(limit, len(records)))
	for _, r := range records {
		if q != "" && !strings.Contains(strings.ToLower(r.Text), q) &&
			!strings.Contains(strings.ToLower(strings.Join(r.Tags, " ")), q) {
			continue
		}
		out = append(out, r)
		if len(out) >= limit {
			break
		}
	}
	return TeamMemoryInfo{Revision: total, Count: total, Records: out}, nil
}

// TeamMemoryAdd 写一条团队记忆到统一记忆的 team 作用域。key 非空时幂等：
// 同 key 返回已有记录（key 保存在 memory.Record.Meta 中）。
func (a *App) TeamMemoryAdd(teamID, botID int, text string, tags []string, pinned bool, key string) (*TeamMemoryRecord, error) {
	t := a.TeamByID(teamID)
	if t == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	b := a.BotByID(botID)
	if b == nil || !t.HasMember(botID) {
		return nil, fmt.Errorf("只有项目组成员能写团队记忆")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("记忆内容不能为空")
	}
	if utf8.RuneCountInString(text) > MaxTeamMemoryRunes {
		return nil, fmt.Errorf("记忆不能超过 %d 字符", MaxTeamMemoryRunes)
	}
	key = strings.TrimSpace(key)
	cleanTags := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > MaxTeamMemoryTagRune {
			tag = string([]rune(tag)[:MaxTeamMemoryTagRune])
		}
		cleanTags = append(cleanTags, tag)
		if len(cleanTags) >= MaxTeamMemoryTags {
			break
		}
	}
	records, total, err := a.teamMemoryRecords(teamID)
	if err != nil {
		return nil, err
	}
	if key != "" {
		for _, rec := range records {
			if rec.Key == key {
				return rec, nil
			}
		}
	}
	if total >= MaxTeamMemoryRecords {
		return nil, fmt.Errorf("团队记忆已满（%d 条），请先删除旧记录", MaxTeamMemoryRecords)
	}
	importance := 3
	if pinned {
		importance = 5
	}
	meta := map[string]string{
		teamMemoryMetaBotID:   strconv.Itoa(botID),
		teamMemoryMetaBotName: b.Name,
	}
	if key != "" {
		meta[teamMemoryMetaKey] = key
	}
	rec, _, err := a.Memory().Write(memory.TeamScope(teamID), text, cleanTags, importance, teamMemorySource, meta)
	if err != nil {
		return nil, fmt.Errorf("写入团队记忆失败: %w", err)
	}
	a.publishTeamMemory(teamID, botID, "新增", rec.ID)
	return teamMemoryRecordFrom(rec), nil
}

// TeamMemoryForget 删除一条记忆；作者本人或 leader 可以删。
func (a *App) TeamMemoryForget(teamID, botID int, recordID string) error {
	t := a.TeamByID(teamID)
	if t == nil {
		return fmt.Errorf("项目组不存在")
	}
	if a.BotByID(botID) == nil || !t.HasMember(botID) {
		return fmt.Errorf("只有项目组成员能删除团队记忆")
	}
	recordID = strings.TrimSpace(recordID)
	if recordID == "" {
		return fmt.Errorf("记忆 id 不能为空")
	}
	rec, ok, err := a.Memory().Read(recordID)
	if err != nil {
		return err
	}
	if !ok || rec.Scope != memory.TeamScope(teamID) {
		return fmt.Errorf("记忆不存在")
	}
	if author := teamMemoryBotID(rec); author != botID && t.LeaderID != botID {
		return fmt.Errorf("只有作者或 leader 能删除这条记忆")
	}
	if _, err := a.Memory().Forget(recordID); err != nil {
		return err
	}
	a.publishTeamMemory(teamID, botID, "删除", recordID)
	return nil
}

// TeamMemoryForgetByUser 是 UI 管理入口：用户可以在团队页删除任意一条共享记忆。
func (a *App) TeamMemoryForgetByUser(teamID int, recordID string) error {
	if a.TeamByID(teamID) == nil {
		return fmt.Errorf("项目组不存在")
	}
	recordID = strings.TrimSpace(recordID)
	if recordID == "" {
		return fmt.Errorf("记忆 id 不能为空")
	}
	rec, ok, err := a.Memory().Read(recordID)
	if err != nil {
		return err
	}
	if !ok || rec.Scope != memory.TeamScope(teamID) {
		return fmt.Errorf("记忆不存在")
	}
	if _, err := a.Memory().Forget(recordID); err != nil {
		return err
	}
	a.publishTeamMemory(teamID, 0, "删除", recordID)
	return nil
}

// TeamMemoryDigest 返回给前置说明的截断摘要：固定优先 + 最近，最多 6 条/4 KiB。
func (a *App) TeamMemoryDigest(teamID int) string {
	records, _, err := a.teamMemoryRecords(teamID)
	if err != nil || len(records) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## 团队共享记忆（摘要）\n")
	lines := 0
	for _, r := range records {
		if lines >= 6 {
			break
		}
		text := strings.ReplaceAll(strings.TrimSpace(r.Text), "\n", " ")
		if utf8.RuneCountInString(text) > 240 {
			text = string([]rune(text)[:240]) + "…"
		}
		sb.WriteString("- ")
		if r.Pinned {
			sb.WriteString("[固定] ")
		}
		sb.WriteString(text + "\n")
		lines++
	}
	out := sb.String()
	if len([]rune(out)) > 4096 {
		out = string([]rune(out)[:4096])
	}
	return out
}

// forgetTeamMemoryScope 在删除项目组时清掉它的统一记忆 team 作用域；否则
// 被删组的历史会留在「记忆」整页里且没有入口清理。
func (a *App) forgetTeamMemoryScope(teamID int) {
	scope := string(memory.TeamScope(teamID))
	records, _, err := a.Memory().List(scope, 0, 0)
	if err != nil {
		log.Printf("清理项目组记忆失败(team=%d): %v", teamID, err)
		return
	}
	for _, rec := range records {
		if _, err := a.Memory().Forget(rec.ID); err != nil {
			log.Printf("清理项目组记忆失败(team=%d,id=%s): %v", teamID, rec.ID, err)
		}
	}
}
