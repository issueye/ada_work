package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// scheduleVersion 是 .ada/schedules.json 的版本;字段语义变化时升版本。
// 它是与 ada_go 的 schedule-helper 共享的格式,改动要两边一起改。
const scheduleVersion = 1

// scheduleTTL 是任务清单的缓存时长:面板每帧都读它,不能每帧扫文件。
const scheduleTTL = 2 * time.Second

// ScheduleTask 是一条定时任务;字段名与 ada_go 的 schedule-helper 完全一致。
//
// BotID/SessionID/Last* 由桌面端填写;agent 创建时留空,只读展示。
// CreatedAt 在 agent 端是字符串(RFC3339),这里用 time.Time 解析同一个格式。
type ScheduleTask struct {
	ID         string    `json:"id"`
	Title      string    `json:"title,omitempty"`
	Cron       string    `json:"cron"`
	Prompt     string    `json:"prompt"`
	Enabled    bool      `json:"enabled"`
	BotID      int       `json:"botId,omitempty"`
	SessionID  int       `json:"sessionId,omitempty"`
	CreatedAt  time.Time `json:"createdAt,omitzero"`
	LastRunAt  time.Time `json:"lastRunAt,omitzero"`
	LastStatus string    `json:"lastStatus,omitempty"`
	LastError  string    `json:"lastError,omitempty"`
}

// scheduleDoc 是清单文件的根。
type scheduleDoc struct {
	Version int             `json:"version"`
	Tasks   []*ScheduleTask `json:"tasks"`
}

// schedEntry 是一份按工作区缓存的清单。
type schedEntry struct {
	at   time.Time
	list []ScheduleTask
}

// SchedulePath 返回某个工作区的定时任务清单路径;与 agent 的
// `/workspace/.ada/schedules.json` 是同一个文件。
func SchedulePath(workspace string) string {
	return filepath.Join(workspace, ".ada", "schedules.json")
}

// loadSchedules 读清单;文件不存在按空清单处理(不是错误)。
func loadSchedules(workspace string) (*scheduleDoc, error) {
	if strings.TrimSpace(workspace) == "" {
		return nil, fmt.Errorf("工作区为空")
	}
	data, err := os.ReadFile(SchedulePath(workspace))
	if err != nil {
		if os.IsNotExist(err) {
			return &scheduleDoc{Version: scheduleVersion}, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return &scheduleDoc{Version: scheduleVersion}, nil
	}
	var doc scheduleDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s 不是合法 JSON: %w", SchedulePath(workspace), err)
	}
	if doc.Version == 0 {
		doc.Version = scheduleVersion
	}
	if doc.Version != scheduleVersion {
		return nil, fmt.Errorf("%s 版本 %d 不认识(当前 %d)", SchedulePath(workspace), doc.Version, scheduleVersion)
	}
	return &doc, nil
}

// saveSchedules 原子写清单(临时文件 + rename);目录不存在时补 .ada。
func saveSchedules(workspace string, doc *scheduleDoc) error {
	if strings.TrimSpace(workspace) == "" {
		return fmt.Errorf("工作区为空")
	}
	doc.Version = scheduleVersion
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	path := SchedulePath(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Schedules 返回某个机器人工作区的定时任务;结果按工作区缓存 2 秒。
func (a *App) Schedules(botID int) []ScheduleTask {
	bot := a.BotByID(botID)
	if bot == nil || strings.TrimSpace(bot.Workspace) == "" {
		return nil
	}
	return a.schedulesFor(bot.Workspace)
}

func (a *App) schedulesFor(workspace string) []ScheduleTask {
	now := a.now()
	a.schedMu.Lock()
	if e, ok := a.schedCache[workspace]; ok && now.Sub(e.at) < scheduleTTL {
		list := make([]ScheduleTask, len(e.list))
		copy(list, e.list)
		a.schedMu.Unlock()
		return list
	}
	a.schedMu.Unlock()

	doc, err := loadSchedules(workspace)
	list := make([]ScheduleTask, 0, 8)
	if err == nil {
		for _, t := range doc.Tasks {
			if t != nil {
				list = append(list, *t)
			}
		}
	}
	a.schedMu.Lock()
	if a.schedCache == nil {
		a.schedCache = map[string]schedEntry{}
	}
	a.schedCache[workspace] = schedEntry{at: now, list: make([]ScheduleTask, len(list))}
	copy(a.schedCache[workspace].list, list)
	a.schedMu.Unlock()
	return list
}

// invalidateSchedules 丢掉某个工作区的缓存;清单改动后调用。
func (a *App) invalidateSchedules(workspace string) {
	a.schedMu.Lock()
	delete(a.schedCache, workspace)
	a.schedMu.Unlock()
}

// InvalidateSchedules 让面板在下一帧重新读清单(手动刷新或外部改文件后)。
func (a *App) InvalidateSchedules(botID int) {
	if bot := a.BotByID(botID); bot != nil {
		a.invalidateSchedules(bot.Workspace)
	}
}

// AddSchedule 校验并追加一条定时任务;title 为空时从 prompt 截取。
func (a *App) AddSchedule(botID int, title, cronExpr, prompt string) (*ScheduleTask, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	cronExpr = strings.TrimSpace(cronExpr)
	if _, err := ParseCron(cronExpr); err != nil {
		return nil, err
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, fmt.Errorf("内容不能为空")
	}
	if len([]rune(prompt)) > 4000 {
		return nil, fmt.Errorf("内容太长(上限 4000 字符)")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = Clip(prompt, 40)
	}
	if len([]rune(title)) > 120 {
		title = Clip(title, 120)
	}

	doc, err := loadSchedules(bot.Workspace)
	if err != nil {
		return nil, err
	}
	if len(doc.Tasks) >= 200 {
		return nil, fmt.Errorf("任务数已达上限 200")
	}
	t := &ScheduleTask{
		ID:        a.newScheduleID(doc),
		Title:     title,
		Cron:      cronExpr,
		Prompt:    prompt,
		Enabled:   true,
		BotID:     bot.ID,
		CreatedAt: a.now(),
	}
	doc.Tasks = append(doc.Tasks, t)
	if err := saveSchedules(bot.Workspace, doc); err != nil {
		return nil, err
	}
	a.invalidateSchedules(bot.Workspace)
	out := *t
	return &out, nil
}

// newScheduleID 生成不重复的任务 id;桌面端与 agent 用同一前缀。
func (a *App) newScheduleID(doc *scheduleDoc) string {
	for i := 0; ; i++ {
		id := fmt.Sprintf("sch-%08x", a.now().UnixNano()+int64(i))
		dup := false
		for _, t := range doc.Tasks {
			if t != nil && t.ID == id {
				dup = true
				break
			}
		}
		if !dup {
			return id
		}
	}
}

// DeleteSchedule 删除一条任务;不存在时报错。
func (a *App) DeleteSchedule(botID int, id string) error {
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	doc, err := loadSchedules(bot.Workspace)
	if err != nil {
		return err
	}
	kept := doc.Tasks[:0]
	found := false
	for _, t := range doc.Tasks {
		if t != nil && t.ID == id {
			found = true
			continue
		}
		kept = append(kept, t)
	}
	if !found {
		return fmt.Errorf("没有这条任务: %s", id)
	}
	doc.Tasks = kept
	if err := saveSchedules(bot.Workspace, doc); err != nil {
		return err
	}
	a.invalidateSchedules(bot.Workspace)
	return nil
}

// ToggleSchedule 切换启用状态并返回新状态。
func (a *App) ToggleSchedule(botID int, id string) (bool, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return false, fmt.Errorf("机器人不存在")
	}
	doc, err := loadSchedules(bot.Workspace)
	if err != nil {
		return false, err
	}
	var found *ScheduleTask
	for _, t := range doc.Tasks {
		if t != nil && t.ID == id {
			found = t
			break
		}
	}
	if found == nil {
		return false, fmt.Errorf("没有这条任务: %s", id)
	}
	found.Enabled = !found.Enabled
	if err := saveSchedules(bot.Workspace, doc); err != nil {
		return false, err
	}
	a.invalidateSchedules(bot.Workspace)
	return found.Enabled, nil
}

// RunScheduleNow 立即跑一次任务(不看 cron),与到点触发的路径完全一致。
func (a *App) RunScheduleNow(botID int, id string) error {
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	doc, err := loadSchedules(bot.Workspace)
	if err != nil {
		return err
	}
	var found *ScheduleTask
	for _, t := range doc.Tasks {
		if t != nil && t.ID == id {
			found = t
			break
		}
	}
	if found == nil {
		return fmt.Errorf("没有这条任务: %s", id)
	}
	now := a.now()
	err = a.fireSchedule(bot, found, now)
	found.LastRunAt = now
	if err != nil {
		found.LastStatus, found.LastError = "error", err.Error()
	} else {
		found.LastStatus, found.LastError = "ok", ""
	}
	if serr := saveSchedules(bot.Workspace, doc); serr != nil {
		return serr
	}
	a.invalidateSchedules(bot.Workspace)
	return err
}

// StartScheduleLoop 启动定时任务循环:每 every 检查一次所有机器人的工作区。
// 返回停止函数;关闭它(或进程退出)后不再触发,已经跑着的一轮不受影响。
func (a *App) StartScheduleLoop(every time.Duration) func() {
	if every <= 0 {
		every = 20 * time.Second
	}
	stop := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				// 所有状态改动都在 UI 线程做:到点触发会写会话、启动进程、落盘,不能和用户操作并发。
				a.apply(func() {
					// 等待唤醒的超时也在这里收尾:同一个循环,不需要第二个定时器。
					a.sweepWaiters(now)
					a.sweepTeamTaskTimeouts(now)
					a.runDueSchedules(now)
				})
			}
		}
	}()
	return func() {
		once.Do(func() { close(stop) })
	}
}

// runDueSchedules 在所有机器人工作区里找「已到点」的任务并触发。
//
// 补跑策略:只补一次。停机/关窗口期间错过的触发点,在下次检查时补跑最近的一轮,
// 然后把 lastRunAt 推到 now,不会把错过的每一轮都补出来。
func (a *App) runDueSchedules(now time.Time) {
	seen := map[string]bool{}
	for _, bot := range a.Bots {
		if bot == nil || strings.TrimSpace(bot.Workspace) == "" {
			continue
		}
		key := filepath.Clean(bot.Workspace)
		if seen[key] {
			continue
		}
		seen[key] = true

		doc, err := loadSchedules(bot.Workspace)
		if err != nil {
			continue
		}
		dirty := false
		for _, t := range doc.Tasks {
			if t == nil || !t.Enabled {
				continue
			}
			parsed, perr := ParseCron(t.Cron)
			if perr != nil {
				if t.LastStatus != "error" {
					t.LastStatus, t.LastError = "error", "cron 非法: "+perr.Error()
					dirty = true
				}
				continue
			}
			after := t.LastRunAt
			if after.IsZero() {
				after = t.CreatedAt
			}
			if after.IsZero() {
				// 没有时间戳(旧文件/手写清单):从现在开始算,不在启动时立刻补一刀。
				after = now
			}
			next, ok := parsed.Next(after)
			if !ok {
				if t.LastStatus != "error" {
					t.LastStatus, t.LastError = "error", "cron 在 5 年内没有下一次触发"
					dirty = true
				}
				continue
			}
			if next.After(now) {
				continue
			}
			// 任务可能绑定了同一工作区里的另一个机器人;它还在就用它。
			target := bot
			if t.BotID != 0 {
				if b := a.BotByID(t.BotID); b != nil && filepath.Clean(b.Workspace) == key {
					target = b
				}
			}
			err := a.fireSchedule(target, t, now)
			t.LastRunAt = now
			if err != nil {
				t.LastStatus, t.LastError = "error", err.Error()
			} else {
				t.LastStatus, t.LastError = "ok", ""
			}
			dirty = true
		}
		if dirty {
			if err := saveSchedules(bot.Workspace, doc); err == nil {
				a.invalidateSchedules(bot.Workspace)
			}
		}
	}
}

// fireSchedule 把任务的 prompt 发进机器人的「定时·标题」会话;没有会话就新建一条。
//
// 它只在 UI 线程执行(调度循环已经经 apply 回到 UI 线程);触发的回合与手动发送
// 完全同一条路径,所以结果会正常出现在聊天里。
func (a *App) fireSchedule(bot *Bot, task *ScheduleTask, now time.Time) error {
	if a.Engine == nil {
		return fmt.Errorf("机器人进程还没有接上")
	}
	title := Clip(task.Title, 40)
	if title == "" {
		title = Clip(task.Prompt, 40)
	}
	s := a.SessionByID(task.SessionID)
	if s == nil || s.BotID != bot.ID || s.Archived {
		s = &Session{
			ID: a.id(), Title: "定时·" + title, BotID: bot.ID, Updated: now,
			Preview: "定时任务 " + task.Cron,
		}
		a.Sessions = append([]*Session{s}, a.Sessions...)
		task.SessionID = s.ID
	}
	a.StartBot(bot.ID)
	if s.Running() {
		s.enqueue(task.Prompt, 0)
		a.persist()
	} else {
		a.sendText(s, task.Prompt, nil)
	}
	// sendText 在空会话里会用 prompt 当标题;定时会话统一用「定时·标题」。
	s.Title = "定时·" + title
	if a.ActiveID != s.ID {
		s.Unread++
	}
	s.Updated = now
	a.persist()
	return nil
}
