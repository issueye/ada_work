package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/sched/cron"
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

// SchedulePath 返回某个机器人的定时任务清单:家目录里那份,与工作区无关。
func (a *App) SchedulePath(botID int) string {
	return a.BotSchedulesFile(botID)
}

// loadSchedules 读清单;文件不存在按空清单处理(不是错误)。
func loadSchedules(path string) (*scheduleDoc, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("清单路径为空")
	}
	data, err := os.ReadFile(path)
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
		return nil, fmt.Errorf("%s 不是合法 JSON: %w", path, err)
	}
	if doc.Version == 0 {
		doc.Version = scheduleVersion
	}
	if doc.Version != scheduleVersion {
		return nil, fmt.Errorf("%s 版本 %d 不认识(当前 %d)", path, doc.Version, scheduleVersion)
	}
	return &doc, nil
}

// saveSchedules 原子写清单(临时文件 + rename);目录不存在时按需创建。
func saveSchedules(path string, doc *scheduleDoc) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("清单路径为空")
	}
	doc.Version = scheduleVersion
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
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

// Schedules 返回某个机器人的定时任务;结果按清单路径缓存 2 秒。
func (a *App) Schedules(botID int) []ScheduleTask {
	if a.BotByID(botID) == nil {
		return nil
	}
	return a.schedulesFor(a.SchedulePath(botID))
}

func (a *App) schedulesFor(path string) []ScheduleTask {
	now := a.now()
	a.schedMu.Lock()
	if e, ok := a.schedCache[path]; ok && now.Sub(e.at) < scheduleTTL {
		list := make([]ScheduleTask, len(e.list))
		copy(list, e.list)
		a.schedMu.Unlock()
		return list
	}
	a.schedMu.Unlock()

	doc, err := loadSchedules(path)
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
	a.schedCache[path] = schedEntry{at: now, list: make([]ScheduleTask, len(list))}
	copy(a.schedCache[path].list, list)
	a.schedMu.Unlock()
	return list
}

// invalidateSchedules 丢掉某个机器人清单的缓存;清单改动后调用。
func (a *App) invalidateSchedules(botID int) {
	a.schedMu.Lock()
	delete(a.schedCache, a.SchedulePath(botID))
	a.schedMu.Unlock()
}

// AddSchedule 校验并追加一条定时任务;title 为空时从 prompt 截取。
func (a *App) AddSchedule(botID int, title, cronExpr, prompt string) (*ScheduleTask, error) {
	return a.AddScheduleEnabled(botID, title, cronExpr, prompt, nil)
}

// AddScheduleEnabled 同 AddSchedule,enabled 非空时按指定值启用(默认 true)。
func (a *App) AddScheduleEnabled(botID int, title, cronExpr, prompt string, enabled *bool) (*ScheduleTask, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	cronExpr = strings.TrimSpace(cronExpr)
	if _, err := cron.Parse(cronExpr); err != nil {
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

	doc, err := loadSchedules(a.SchedulePath(bot.ID))
	if err != nil {
		return nil, err
	}
	if len(doc.Tasks) >= 200 {
		return nil, fmt.Errorf("任务数已达上限 200")
	}
	isEnabled := true
	if enabled != nil {
		isEnabled = *enabled
	}
	t := &ScheduleTask{
		ID:        a.newScheduleID(doc),
		Title:     title,
		Cron:      cronExpr,
		Prompt:    prompt,
		Enabled:   isEnabled,
		BotID:     bot.ID,
		CreatedAt: a.now(),
	}
	doc.Tasks = append(doc.Tasks, t)
	if err := saveSchedules(a.SchedulePath(bot.ID), doc); err != nil {
		return nil, err
	}
	a.invalidateSchedules(bot.ID)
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
	doc, err := loadSchedules(a.SchedulePath(bot.ID))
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
	if err := saveSchedules(a.SchedulePath(bot.ID), doc); err != nil {
		return err
	}
	a.invalidateSchedules(bot.ID)
	return nil
}

// ToggleSchedule 切换启用状态并返回新状态。
func (a *App) ToggleSchedule(botID int, id string) (bool, error) {
	return a.SetScheduleEnabled(botID, id, nil)
}

// SetScheduleEnabled 设置启用状态:enabled 为 nil 时取反(与旧 Toggle 一致)。
func (a *App) SetScheduleEnabled(botID int, id string, enabled *bool) (bool, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return false, fmt.Errorf("机器人不存在")
	}
	doc, err := loadSchedules(a.SchedulePath(bot.ID))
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
	if enabled != nil {
		found.Enabled = *enabled
	} else {
		found.Enabled = !found.Enabled
	}
	if err := saveSchedules(a.SchedulePath(bot.ID), doc); err != nil {
		return false, err
	}
	a.invalidateSchedules(bot.ID)
	return found.Enabled, nil
}

// RunScheduleNow 立即跑一次任务(不看 cron),与到点触发的路径完全一致。
func (a *App) RunScheduleNow(botID int, id string) error {
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	doc, err := loadSchedules(a.SchedulePath(bot.ID))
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
	if serr := saveSchedules(a.SchedulePath(bot.ID), doc); serr != nil {
		return serr
	}
	a.invalidateSchedules(bot.ID)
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
					a.sweepBus(now)
					a.runDueSchedules(now)
				})
			}
		}
	}()
	return func() {
		once.Do(func() { close(stop) })
	}
}

// runDueSchedules 逐个机器人检查它家目录里的定时任务清单。
//
// 清单是机器人家目录里的私有文件(home/bots/<id>/data/schedules.json),
// 不是工作区共享文件:同工作区多个机器人各自有清单,绝不能按工作区去重,
// 否则排在后面的机器人清单根本不会被读到。
//
// 补跑策略:只补一次。停机/关窗口期间错过的触发点,在下次检查时补跑最近的一轮,
// 然后把 lastRunAt 推到 now,不会把错过的每一轮都补出来。
func (a *App) runDueSchedules(now time.Time) {
	for _, bot := range a.Bots {
		if bot == nil {
			continue
		}
		doc, err := loadSchedules(a.SchedulePath(bot.ID))
		if err != nil {
			continue
		}
		dirty := false
		for _, t := range doc.Tasks {
			if t == nil || !t.Enabled {
				continue
			}
			// 清单属于哪个机器人,任务就由哪个机器人跑;旧文件里残留的
			// 其它 botId 不跨机器人改派(已删机器人也不会静默顶包给同目录别人)。
			if t.BotID != bot.ID {
				t.BotID = bot.ID
				dirty = true
			}
			parsed, perr := cron.Parse(t.Cron)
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
			err := a.fireSchedule(bot, t, now)
			t.LastRunAt = now
			if err != nil {
				t.LastStatus, t.LastError = "error", err.Error()
			} else {
				t.LastStatus, t.LastError = "ok", ""
			}
			dirty = true
		}
		if dirty {
			if err := saveSchedules(a.SchedulePath(bot.ID), doc); err == nil {
				a.invalidateSchedules(bot.ID)
			}
		}
	}
}

// fireSchedule 把任务的 prompt 发进机器人的「定时·标题」会话;没有会话就新建一条。
//
// 它只在 UI 线程执行(调度循环已经经 apply 回到 UI 线程);触发的回合与手动发送
// 完全同一条路径,所以结果会正常出现在聊天里。
func (a *App) fireSchedule(bot *Bot, task *ScheduleTask, now time.Time) error {
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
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
		a.assignNewSessionKind(s)
		a.Sessions = append([]*Session{s}, a.Sessions...)
		task.SessionID = s.ID
	}
	// 入信箱（批 5）：忙/已有排队在前 Queued 信封等
	// drain，闲消费者 claim 开新一轮 ack；定时是新一轮
	// 输入不注入当前轮。启动/发送失败由 sendText 一路返回,如实记 lastStatus。
	_, _, sendErr := a.deliverSessionMessageResult(s, sessionMessage{
		kind: MailboxSystemNotice, legacy: "schedule",
		text: task.Prompt, source: "定时任务", queueOnly: true,
	})
	if sendErr != nil {
		return sendErr
	}
	// sendText 在空会话里会用 prompt 当标题;定时会话统一用「定时·标题」。
	s.Title = "定时·" + title
	if a.ActiveID != s.ID {
		s.Unread++
	}
	s.Updated = now
	a.persist()
	a.publishScheduleFire(bot.ID, s.ID, task.ID, task.Cron, title)
	return nil
}
