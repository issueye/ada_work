package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxTeamMemoryRecords = 500
	MaxTeamMemoryRunes   = 2000
	MaxTeamMemoryTags    = 8
	MaxTeamMemoryTagRune = 24
	teamMemoryVersion    = 1
)

// TeamMemoryRecord 是一条团队共享记忆。它由宿主串行维护，agent 通过 team_memory_* 读写。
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

type teamMemoryDoc struct {
	Version  int                 `json:"version"`
	NextID   int                 `json:"nextId"`
	Revision int                 `json:"revision"`
	Records  []*TeamMemoryRecord `json:"records,omitempty"`
}

// TeamMemoryInfo 是给 ACP/UI 的只读视图。
type TeamMemoryInfo struct {
	Revision int                 `json:"revision"`
	Count    int                 `json:"count"`
	Records  []*TeamMemoryRecord `json:"records"`
}

func teamMemoryDir(t *Team) string {
	return filepath.Join(t.Workspace, ".ada", "team")
}

func teamMemoryPath(t *Team) string {
	return filepath.Join(teamMemoryDir(t), "memory.json")
}

func teamMemoryMDPath(t *Team) string {
	return filepath.Join(teamMemoryDir(t), "MEMORY.md")
}

// personalMemoryPath 是每个机器人自己的记忆文件；shared 模式通过 ADA_ACP_MEMORY_FILE 指过来。
func teamPersonalMemoryPath(t *Team, botID int) string {
	return filepath.Join(teamMemoryDir(t), "memory", fmt.Sprintf("private-%d.json", botID))
}

// ensureTeamDirs 创建团队元数据目录；失败说明工作区不可写，项目组没法正常用。
func ensureTeamDirs(t *Team) error {
	if t == nil || strings.TrimSpace(t.Workspace) == "" {
		return fmt.Errorf("项目组工作区为空")
	}
	if err := os.MkdirAll(filepath.Join(teamMemoryDir(t), "memory"), 0o755); err != nil {
		return fmt.Errorf("创建项目组目录失败: %w", err)
	}
	return nil
}

func (a *App) loadTeamMemory(t *Team) (teamMemoryDoc, error) {
	doc := teamMemoryDoc{Version: teamMemoryVersion}
	if t == nil {
		return doc, fmt.Errorf("项目组不存在")
	}
	raw, err := os.ReadFile(teamMemoryPath(t))
	if err != nil {
		if os.IsNotExist(err) {
			return doc, nil
		}
		return doc, fmt.Errorf("读取团队记忆失败: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return doc, nil
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return teamMemoryDoc{Version: teamMemoryVersion}, fmt.Errorf("团队记忆文件损坏: %w", err)
	}
	if doc.Version != teamMemoryVersion {
		return teamMemoryDoc{Version: teamMemoryVersion}, fmt.Errorf("团队记忆版本不支持: %d", doc.Version)
	}
	// 清理坏记录，避免一条脏数据让整库不可用。
	records := make([]*TeamMemoryRecord, 0, len(doc.Records))
	for _, r := range doc.Records {
		if r == nil || strings.TrimSpace(r.Text) == "" || r.ID == "" {
			continue
		}
		if len([]rune(r.Text)) > MaxTeamMemoryRunes {
			r.Text = string([]rune(r.Text)[:MaxTeamMemoryRunes])
		}
		records = append(records, r)
	}
	doc.Records = records
	if len(doc.Records) > MaxTeamMemoryRecords {
		doc.Records = doc.Records[:MaxTeamMemoryRecords]
	}
	return doc, nil
}

func (a *App) saveTeamMemory(t *Team, doc *teamMemoryDoc) error {
	if t == nil {
		return fmt.Errorf("项目组不存在")
	}
	if err := ensureTeamDirs(t); err != nil {
		return err
	}
	doc.Version = teamMemoryVersion
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("编码团队记忆失败: %w", err)
	}
	if err := writeFileAtomic(teamMemoryPath(t), append(body, '\n')); err != nil {
		return fmt.Errorf("写入团队记忆失败: %w", err)
	}
	if err := writeFileAtomic(teamMemoryMDPath(t), []byte(renderTeamMemoryMD(doc))); err != nil {
		return fmt.Errorf("写入团队记忆视图失败: %w", err)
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
func (a *App) TeamMemoryList(teamID int, query string, limit int) (TeamMemoryInfo, error) {
	t := a.TeamByID(teamID)
	if t == nil {
		return TeamMemoryInfo{}, fmt.Errorf("项目组不存在")
	}
	doc, err := a.loadTeamMemory(t)
	if err != nil {
		return TeamMemoryInfo{}, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]*TeamMemoryRecord, 0, limit)
	for i := len(doc.Records) - 1; i >= 0 && len(out) < limit; i-- {
		r := doc.Records[i]
		if q != "" && !strings.Contains(strings.ToLower(r.Text), q) &&
			!strings.Contains(strings.ToLower(strings.Join(r.Tags, " ")), q) {
			continue
		}
		copy := *r
		out = append(out, &copy)
	}
	return TeamMemoryInfo{Revision: doc.Revision, Count: len(doc.Records), Records: out}, nil
}

// TeamMemoryAdd 写一条团队记忆。key 非空时幂等：同 key 返回已有记录。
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
	doc, err := a.loadTeamMemory(t)
	if err != nil {
		return nil, err
	}
	if key != "" {
		for _, r := range doc.Records {
			if r.Key == key {
				copy := *r
				return &copy, nil
			}
		}
	}
	if len(doc.Records) >= MaxTeamMemoryRecords {
		return nil, fmt.Errorf("团队记忆已满（%d 条），请先删除旧记录", MaxTeamMemoryRecords)
	}
	doc.NextID++
	now := a.now()
	rec := &TeamMemoryRecord{
		ID: fmt.Sprintf("m-%d", doc.NextID), Text: text, Tags: cleanTags, Pinned: pinned,
		Key: key, BotID: botID, BotName: b.Name, CreatedAt: now, UpdatedAt: now,
	}
	doc.Records = append(doc.Records, rec)
	doc.Revision++
	if err := a.saveTeamMemory(t, &doc); err != nil {
		return nil, err
	}
	copy := *rec
	return &copy, nil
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
	doc, err := a.loadTeamMemory(t)
	if err != nil {
		return err
	}
	for i, r := range doc.Records {
		if r.ID != recordID {
			continue
		}
		if r.BotID != botID && t.LeaderID != botID {
			return fmt.Errorf("只有作者或 leader 能删除这条记忆")
		}
		doc.Records = append(doc.Records[:i], doc.Records[i+1:]...)
		doc.Revision++
		return a.saveTeamMemory(t, &doc)
	}
	return fmt.Errorf("记忆不存在")
}

// TeamMemoryForgetByUser 是 UI 管理入口：用户可以在团队页删除任意一条共享记忆。
func (a *App) TeamMemoryForgetByUser(teamID int, recordID string) error {
	t := a.TeamByID(teamID)
	if t == nil {
		return fmt.Errorf("项目组不存在")
	}
	recordID = strings.TrimSpace(recordID)
	if recordID == "" {
		return fmt.Errorf("记忆 id 不能为空")
	}
	doc, err := a.loadTeamMemory(t)
	if err != nil {
		return err
	}
	for i, r := range doc.Records {
		if r.ID != recordID {
			continue
		}
		doc.Records = append(doc.Records[:i], doc.Records[i+1:]...)
		doc.Revision++
		return a.saveTeamMemory(t, &doc)
	}
	return fmt.Errorf("记忆不存在")
}

// TeamMemoryDigest 返回给前置说明的截断摘要：固定优先 + 最近，最多 6 条/4 KiB。
func (a *App) TeamMemoryDigest(teamID int) string {
	t := a.TeamByID(teamID)
	if t == nil {
		return ""
	}
	doc, err := a.loadTeamMemory(t)
	if err != nil || len(doc.Records) == 0 {
		return ""
	}
	list := append([]*TeamMemoryRecord(nil), doc.Records...)
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Pinned != list[j].Pinned {
			return list[i].Pinned
		}
		return list[i].UpdatedAt.After(list[j].UpdatedAt)
	})
	var sb strings.Builder
	sb.WriteString("## 团队共享记忆（摘要）\n")
	lines := 0
	for _, r := range list {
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
