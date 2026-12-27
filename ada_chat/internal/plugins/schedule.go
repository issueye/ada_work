package plugins

// 定时任务的宿主服务:把 App 的清单读写、启停、立即运行暴露给 UI 插件。
//
// 边界:
//   - 插件只拿「当前会话所属机器人」的任务;botID 由宿主按快照解析,不从参数来。
//     否则插件可以写到任意机器人的工作区,而界面上显示的却是当前会话。
//   - 到点触发仍归宿主调度循环(StartScheduleLoop),插件只做管理面板;
//     关掉窗口就不再触发,这条语义不因为换成插件而改变。
//   - 清单文件 .ada/schedules.json 的格式由 App 与 agent 的 schedule-helper 共享,
//     这里不重新定义结构,直接复用 app.ScheduleTask(字段名就是契约)。

import (
	"fmt"
	"strings"
	"time"

	"ada_chat/internal/app"

	"github.com/issueye/ada_go_v2/platform/sched/cron"
)

// ScheduleInfo 是一次任务清单快照;Error 用于把「没有会话」这类情况显示在面板上,
// 而不是让插件画一个空列表还以为是没建过任务。
type ScheduleInfo struct {
	Workspace string             `json:"workspace"`
	Path      string             `json:"path"`
	HasBot    bool               `json:"hasBot"`
	Error     string             `json:"error,omitempty"`
	Tasks     []ScheduleTaskInfo `json:"tasks"`
}

// ScheduleTaskInfo 是一条任务的展示数据。
//
// 它比 app.ScheduleTask 多算了两件事(宿主做,插件不重复算):
//   - NextAt:下一次触发时间(空表示已停用或 cron 非法);
//   - CronBad:cron 是否非法。两者都要用 cron 解析,不能让每个插件各写一份。
type ScheduleTaskInfo struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Cron       string `json:"cron"`
	Prompt     string `json:"prompt"`
	Enabled    bool   `json:"enabled"`
	CronBad    bool   `json:"cronBad,omitempty"`
	NextAt     string `json:"nextAt,omitempty"`
	LastRunAt  string `json:"lastRunAt,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"`
	LastError  string `json:"lastError,omitempty"`
}

// currentBot 返回当前会话所属机器人;没有会话时为 nil。
//
// 它读快照而不是 h.app:插件的调用发生在 JS goroutine 上,直接读 App 会和 UI 线程竞争。
func (h *Host) currentBot() *BotInfo {
	s := h.snapshot()
	for i := range s.Sessions {
		if s.Sessions[i].ID != s.ActiveID {
			continue
		}
		for j := range s.Bots {
			if s.Bots[j].ID == s.Sessions[i].BotID {
				return &s.Bots[j]
			}
		}
	}
	return nil
}

// scheduleInfo 读当前机器人的任务清单。
func (h *Host) scheduleInfo() ScheduleInfo {
	bot := h.currentBot()
	if bot == nil {
		return ScheduleInfo{Error: "先选择一个会话,才能看到它所属机器人的定时任务"}
	}
	info := ScheduleInfo{Workspace: bot.Workspace, HasBot: true}
	var tasks []app.ScheduleTask
	h.onUI(func() { tasks = h.app.Schedules(bot.ID) })
	h.onUI(func() { info.Path = h.app.SchedulePath(bot.ID) })
	info.Tasks = scheduleTaskInfos(tasks)
	return info
}

// scheduleTaskInfos 把 App 的任务转成插件可见形状,顺带算下次触发与 cron 合法性。
func scheduleTaskInfos(tasks []app.ScheduleTask) []ScheduleTaskInfo {
	now := time.Now()
	out := make([]ScheduleTaskInfo, 0, len(tasks))
	for _, t := range tasks {
		info := ScheduleTaskInfo{
			ID: t.ID, Title: t.Title, Cron: t.Cron, Prompt: t.Prompt, Enabled: t.Enabled,
			LastStatus: t.LastStatus, LastError: t.LastError,
		}
		if t.Title == "" {
			info.Title = app.Clip(t.Prompt, 40)
		}
		if _, err := cron.Parse(t.Cron); err != nil {
			info.CronBad = true
		} else if t.Enabled {
			if next, ok, err := cron.NextAfter(t.Cron, now); err == nil && ok {
				info.NextAt = next.Format("01-02 15:04")
			}
		}
		if !t.LastRunAt.IsZero() {
			info.LastRunAt = t.LastRunAt.Format("01-02 15:04")
		}
		out = append(out, info)
	}
	return out
}

// scheduleBotID 要求有当前会话;没有就返回明错,而不是猜一个默认机器人。
func (h *Host) scheduleBotID(op string) (int, error) {
	bot := h.currentBot()
	if bot == nil {
		return 0, fmt.Errorf("%s: 先选择一个会话", op)
	}
	return bot.ID, nil
}

// addSchedule 新建一条任务。校验(标题长度、cron 合法性、上限)全在 App 里,
// 这里不重复:重复一份校验就会有一条永远没人跑。
func (h *Host) addSchedule(title, cronExpr, prompt string) (ScheduleInfo, error) {
	botID, err := h.scheduleBotID("新建任务")
	if err != nil {
		return ScheduleInfo{}, err
	}
	if strings.TrimSpace(prompt) == "" {
		return ScheduleInfo{}, fmt.Errorf("内容不能为空")
	}
	var addErr error
	if !h.onUI(func() { _, addErr = h.app.AddSchedule(botID, title, cronExpr, prompt) }) {
		return ScheduleInfo{}, fmt.Errorf("宿主忙，任务未新建")
	}
	if addErr != nil {
		return ScheduleInfo{}, addErr
	}
	return h.scheduleInfo(), nil
}

// deleteSchedule 删除一条任务。
func (h *Host) deleteSchedule(id string) (ScheduleInfo, error) {
	botID, err := h.scheduleBotID("删除任务")
	if err != nil {
		return ScheduleInfo{}, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ScheduleInfo{}, fmt.Errorf("缺少任务 id")
	}
	var delErr error
	if !h.onUI(func() { delErr = h.app.DeleteSchedule(botID, id) }) {
		return ScheduleInfo{}, fmt.Errorf("宿主忙，任务未删除")
	}
	if delErr != nil {
		return ScheduleInfo{}, delErr
	}
	return h.scheduleInfo(), nil
}

// toggleSchedule 启停一条任务,返回新的状态。
func (h *Host) toggleSchedule(id string) (ScheduleToggleResult, error) {
	botID, err := h.scheduleBotID("启停任务")
	if err != nil {
		return ScheduleToggleResult{}, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ScheduleToggleResult{}, fmt.Errorf("缺少任务 id")
	}
	var (
		enabled bool
		togErr  error
	)
	if !h.onUI(func() { enabled, togErr = h.app.ToggleSchedule(botID, id) }) {
		return ScheduleToggleResult{}, fmt.Errorf("宿主忙，任务状态未切换")
	}
	if togErr != nil {
		return ScheduleToggleResult{}, togErr
	}
	return ScheduleToggleResult{ID: id, Enabled: enabled}, nil
}

// ScheduleToggleResult 是启停后的新状态;插件据此直接改本地行,不必整表重读。
type ScheduleToggleResult struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// runSchedule 立刻跑一轮(不等 cron)。
func (h *Host) runSchedule(id string) (ScheduleInfo, error) {
	botID, err := h.scheduleBotID("立即运行")
	if err != nil {
		return ScheduleInfo{}, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ScheduleInfo{}, fmt.Errorf("缺少任务 id")
	}
	var runErr error
	if !h.onUI(func() { runErr = h.app.RunScheduleNow(botID, id) }) {
		return ScheduleInfo{}, fmt.Errorf("宿主忙，任务未运行")
	}
	if runErr != nil {
		return ScheduleInfo{}, runErr
	}
	return h.scheduleInfo(), nil
}

// exposeSchedule 注册 host.schedule.* 服务。
func (h *Host) exposeSchedule() {
	_ = h.adat.ExposeHost("host", "schedule.get", func() ScheduleInfo { return h.scheduleInfo() })
	_ = h.adat.ExposeHost("host", "schedule.add", func(in ScheduleAddInput) (ScheduleInfo, error) {
		return h.addSchedule(in.Title, in.Cron, in.Prompt)
	})
	_ = h.adat.ExposeHost("host", "schedule.delete", func(id string) (ScheduleInfo, error) {
		return h.deleteSchedule(id)
	})
	_ = h.adat.ExposeHost("host", "schedule.toggle", func(id string) (ScheduleToggleResult, error) {
		return h.toggleSchedule(id)
	})
	_ = h.adat.ExposeHost("host", "schedule.run", func(id string) (ScheduleInfo, error) {
		return h.runSchedule(id)
	})
}

// ScheduleAddInput 是 host.schedule.add 的参数。
type ScheduleAddInput struct {
	Title  string `json:"title"`
	Cron   string `json:"cron"`
	Prompt string `json:"prompt"`
}
