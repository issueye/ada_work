package app

// 项目组的需求/问题登记簿。
//
// 需求和问题是有状态、有优先级、会关联多个任务的结构化记录；它们不等于团队
// 共享记忆（长期约定/事实），也不等于任务本身。leader 在分析后先登记，再按
// 登记项派任务；任务通过 ItemID 回指登记项。

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	TeamItemRequirement = "requirement"
	TeamItemIssue       = "issue"

	TeamItemOpen       = "open"
	TeamItemInProgress = "in_progress"
	TeamItemDone       = "done"
	TeamItemClosed     = "closed"

	TeamItemPriorityLow    = "low"
	TeamItemPriorityNormal = "normal"
	TeamItemPriorityHigh   = "high"
	TeamItemPriorityUrgent = "urgent"

	MaxTeamItems           = 500
	MaxTeamItemTitleRunes  = 120
	MaxTeamItemDetailRunes = 8000
)

// TeamItem 是一条项目组需求或问题。
type TeamItem struct {
	ID            int       `json:"id"`
	TeamID        int       `json:"teamId"`
	Kind          string    `json:"kind"` // requirement | issue
	Title         string    `json:"title"`
	Detail        string    `json:"detail,omitempty"`
	Status        string    `json:"status"`   // open | in_progress | done | closed
	Priority      string    `json:"priority"` // low | normal | high | urgent
	CreatedBy     int       `json:"createdBy,omitempty"`
	CreatedByName string    `json:"createdByName,omitempty"`
	TaskIDs       []int     `json:"taskIds,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// TeamItemPatch 是更新登记项时给出的字段；空字符串表示该项不改。
type TeamItemPatch struct {
	Title    string
	Detail   string
	Status   string
	Priority string
}

func validTeamItemKind(kind string) bool {
	return kind == TeamItemRequirement || kind == TeamItemIssue
}

func validTeamItemStatus(status string) bool {
	switch status {
	case TeamItemOpen, TeamItemInProgress, TeamItemDone, TeamItemClosed:
		return true
	default:
		return false
	}
}

func validTeamItemPriority(priority string) bool {
	switch priority {
	case TeamItemPriorityLow, TeamItemPriorityNormal, TeamItemPriorityHigh, TeamItemPriorityUrgent:
		return true
	default:
		return false
	}
}

func cloneTeamItem(item *TeamItem) *TeamItem {
	if item == nil {
		return nil
	}
	out := *item
	out.TaskIDs = append([]int(nil), item.TaskIDs...)
	return &out
}

// TeamItemAdd 登记一条需求或问题。botID > 0 时必须是该组成员；0 表示用户。
func (a *App) TeamItemAdd(teamID, botID int, kind, title, detail, priority string) (*TeamItem, error) {
	t := a.TeamByID(teamID)
	if t == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	if !validTeamItemKind(kind) {
		return nil, fmt.Errorf("kind 只能是 requirement（需求）或 issue（问题）")
	}
	title = strings.TrimSpace(title)
	detail = strings.TrimSpace(detail)
	if title == "" {
		return nil, fmt.Errorf("登记标题不能为空")
	}
	if utf8.RuneCountInString(title) > MaxTeamItemTitleRunes {
		return nil, fmt.Errorf("登记标题不能超过 %d 字符", MaxTeamItemTitleRunes)
	}
	if detail == "" {
		return nil, fmt.Errorf("登记说明不能为空：写清背景、范围与验收标准，或复现与期望结果")
	}
	if utf8.RuneCountInString(detail) > MaxTeamItemDetailRunes {
		return nil, fmt.Errorf("登记说明不能超过 %d 字符", MaxTeamItemDetailRunes)
	}
	priority = strings.ToLower(strings.TrimSpace(priority))
	if priority == "" {
		priority = TeamItemPriorityNormal
	}
	if !validTeamItemPriority(priority) {
		return nil, fmt.Errorf("priority 只能是 low / normal / high / urgent")
	}
	count := 0
	for _, old := range a.TeamItems {
		if old != nil && old.TeamID == teamID {
			count++
		}
	}
	if count >= MaxTeamItems {
		return nil, fmt.Errorf("项目组登记项已达上限 %d", MaxTeamItems)
	}
	createdBy, createdByName := 0, "用户"
	if botID != 0 {
		bot := a.BotByID(botID)
		if bot == nil || !t.HasMember(botID) {
			return nil, fmt.Errorf("只有项目组成员能登记需求或问题")
		}
		createdBy, createdByName = bot.ID, bot.Name
	}
	now := a.now()
	it := &TeamItem{
		ID: a.id(), TeamID: teamID, Kind: kind, Title: title, Detail: detail,
		Status: TeamItemOpen, Priority: priority,
		CreatedBy: createdBy, CreatedByName: createdByName,
		CreatedAt: now, UpdatedAt: now,
	}
	a.TeamItems = append(a.TeamItems, it)
	a.persist()
	return cloneTeamItem(it), nil
}

// TeamItemByID 返回项目组里某条登记项的副本；不属于该组或不存在时返回 nil。
func (a *App) TeamItemByID(teamID, id int) *TeamItem {
	for _, it := range a.TeamItems {
		if it != nil && it.TeamID == teamID && it.ID == id {
			return cloneTeamItem(it)
		}
	}
	return nil
}

func (a *App) teamItemRef(teamID, id int) *TeamItem {
	for _, it := range a.TeamItems {
		if it != nil && it.TeamID == teamID && it.ID == id {
			return it
		}
	}
	return nil
}

// TeamItemList 返回项目组登记项（newest first），可按类型/状态/文本过滤。
func (a *App) TeamItemList(teamID int, kind, status, query string, limit int) ([]*TeamItem, error) {
	if a.TeamByID(teamID) == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	status = strings.ToLower(strings.TrimSpace(status))
	if kind != "" && !validTeamItemKind(kind) {
		return nil, fmt.Errorf("kind 只能是 requirement（需求）或 issue（问题）")
	}
	if status != "" && !validTeamItemStatus(status) {
		return nil, fmt.Errorf("status 只能是 open / in_progress / done / closed")
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]*TeamItem, 0, limit)
	for i := len(a.TeamItems) - 1; i >= 0 && len(out) < limit; i-- {
		it := a.TeamItems[i]
		if it == nil || it.TeamID != teamID {
			continue
		}
		if kind != "" && it.Kind != kind {
			continue
		}
		if status != "" && it.Status != status {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.Title), q) &&
			!strings.Contains(strings.ToLower(it.Detail), q) &&
			!strings.Contains(strings.ToLower(it.CreatedByName), q) {
			continue
		}
		out = append(out, cloneTeamItem(it))
	}
	return out, nil
}

// TeamItemUpdate 更新登记项的标题/说明/状态/优先级。actorID > 0 时须为成员；
// 0 表示用户从界面更新。
func (a *App) TeamItemUpdate(teamID, actorID, itemID int, patch TeamItemPatch) (*TeamItem, error) {
	t := a.TeamByID(teamID)
	if t == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	if actorID != 0 && (a.BotByID(actorID) == nil || !t.HasMember(actorID)) {
		return nil, fmt.Errorf("只有项目组成员能更新需求或问题")
	}
	it := a.teamItemRef(teamID, itemID)
	if it == nil {
		return nil, fmt.Errorf("登记项 #%d 不存在", itemID)
	}
	if title := strings.TrimSpace(patch.Title); title != "" {
		if utf8.RuneCountInString(title) > MaxTeamItemTitleRunes {
			return nil, fmt.Errorf("登记标题不能超过 %d 字符", MaxTeamItemTitleRunes)
		}
		it.Title = title
	}
	if detail := strings.TrimSpace(patch.Detail); detail != "" {
		if utf8.RuneCountInString(detail) > MaxTeamItemDetailRunes {
			return nil, fmt.Errorf("登记说明不能超过 %d 字符", MaxTeamItemDetailRunes)
		}
		it.Detail = detail
	}
	if status := strings.ToLower(strings.TrimSpace(patch.Status)); status != "" {
		if !validTeamItemStatus(status) {
			return nil, fmt.Errorf("status 只能是 open / in_progress / done / closed")
		}
		it.Status = status
	}
	if priority := strings.ToLower(strings.TrimSpace(patch.Priority)); priority != "" {
		if !validTeamItemPriority(priority) {
			return nil, fmt.Errorf("priority 只能是 low / normal / high / urgent")
		}
		it.Priority = priority
	}
	it.UpdatedAt = a.now()
	a.persist()
	return cloneTeamItem(it), nil
}

// TeamItemCounts 返回项目组里各类登记项的总数。
func (a *App) TeamItemCounts(teamID int) map[string]int {
	out := map[string]int{TeamItemRequirement: 0, TeamItemIssue: 0}
	for _, it := range a.TeamItems {
		if it != nil && it.TeamID == teamID {
			out[it.Kind]++
		}
	}
	return out
}

// linkTeamItemTask 把新建的任务回指到登记项；开始时把待处理项改成处理中。
func (a *App) linkTeamItemTask(it *TeamItem, taskID int) {
	if it == nil {
		return
	}
	for _, id := range it.TaskIDs {
		if id == taskID {
			return
		}
	}
	it.TaskIDs = append(it.TaskIDs, taskID)
	if it.Status == TeamItemOpen {
		it.Status = TeamItemInProgress
	}
	it.UpdatedAt = a.now()
}
