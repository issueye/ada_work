// bus_events.go 是宿主事件的主题、正文与 attrs 的唯一落点。
//
// 发布点散在 App 的既有收尾处（SetBotState / turn-end / 任务状态等），但正文与
// 字段名集中在这里，避免每个调用点各拼一份、字段名漂移。
package app

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/bus"
)

// publishBusEvent 以宿主身份发布一条事件。它只匹配已存在的订阅；
// 没有 broker 时直接跳过（没有订阅者，也没有需要记录的事实）。
func (a *App) publishBusEvent(topic, text string, attrs map[string]string) {
	if a.Bus == nil {
		return
	}
	if text == "" || topic == "" {
		return
	}
	res, err := a.Bus.Publish(bus.Identity{Kind: bus.KindHost, Name: "宿主"}, bus.PublishRequest{
		Topic: topic, Text: text, Attrs: attrs,
	})
	if err != nil {
		// 宿主事件是内部产生的；失败只记日志，不能反过来打断状态收尾。
		log.Printf("[bus] 宿主事件发布失败 %s: %v", topic, err)
		return
	}
	a.deliverBus(res, 0)
}

// botStateCode 是事件 attrs 里稳定的状态码；展示文案用 botStateName（bot_ops.go）。
func botStateCode(state BotState) string {
	switch state {
	case BotStarting:
		return "starting"
	case BotRunning:
		return "running"
	case BotError:
		return "error"
	case BotStopped:
		return "stopped"
	default:
		return "unknown"
	}
}

func (a *App) publishBotState(bot *Bot, state BotState, pid int, errText string) {
	if bot == nil {
		return
	}
	text := "机器人 " + bot.Name + " " + botStateName(state)
	if strings.TrimSpace(errText) != "" {
		text += "：" + Clip(errText, 200)
	}
	attrs := map[string]string{
		"botId": strconv.Itoa(bot.ID),
		"state": botStateCode(state),
		"pid":   strconv.Itoa(pid),
	}
	if errText != "" {
		attrs["err"] = Clip(errText, 200)
	}
	a.publishBusEvent("sys/bot/"+strconv.Itoa(bot.ID)+"/state", text, attrs)
}

func (a *App) publishBotRetry(bot *Bot, retries int, nextAt time.Time, lastExit string) {
	if bot == nil {
		return
	}
	text := fmt.Sprintf("机器人 %s 连续失败 %d 次", bot.Name, retries)
	if !nextAt.IsZero() {
		text += "，下次重启 " + nextAt.Format("15:04:05")
	}
	if strings.TrimSpace(lastExit) != "" {
		text += "：" + Clip(lastExit, 160)
	}
	a.publishBusEvent("sys/bot/"+strconv.Itoa(bot.ID)+"/retry", text, map[string]string{
		"botId":    strconv.Itoa(bot.ID),
		"retries":  strconv.Itoa(retries),
		"nextAt":   nextAt.Format(time.RFC3339),
		"lastExit": Clip(lastExit, 200),
	})
}

func (a *App) publishTurnStart(botID, sessionID, turnID int) {
	if botID <= 0 {
		return
	}
	name := "机器人"
	if bot := a.BotByID(botID); bot != nil {
		name = bot.Name
	}
	a.publishBusEvent("sys/bot/"+strconv.Itoa(botID)+"/turn-start", "机器人 "+name+" 开始一轮", map[string]string{
		"botId":     strconv.Itoa(botID),
		"sessionId": strconv.Itoa(sessionID),
		"turnId":    strconv.Itoa(turnID),
	})
}

// publishTurnEnd 在会话状态已经收尾、等待者尚未唤醒时调用；调用方保证同一轮
// 只发一次（BotTurnDone/BotTurnFailed/stopTurn 都有 streaming 幂等守卫）。
func (a *App) publishTurnEnd(botID, sessionID, turnID int, status, text string, elapsed time.Duration) {
	if botID <= 0 {
		return
	}
	name := "机器人"
	if bot := a.BotByID(botID); bot != nil {
		name = bot.Name
	}
	summary := Clip(strings.TrimSpace(text), 2000)
	if summary == "" {
		summary = "这一轮已经结束。"
	}
	a.publishBusEvent("sys/bot/"+strconv.Itoa(botID)+"/turn-end", "机器人 "+name+" 完成一轮："+summary, map[string]string{
		"botId":     strconv.Itoa(botID),
		"sessionId": strconv.Itoa(sessionID),
		"turnId":    strconv.Itoa(turnID),
		"status":    status,
		"elapsedMs": strconv.FormatInt(elapsed.Milliseconds(), 10),
	})
	// 总线事件面向订阅者/agent；onChatResult 是宠物专用的实时推送入口，
	// 带完整（4000 字符上限）文本与会话标题，直接由插件宿主转发。
	a.notifyChatResult(botID, sessionID, turnID, status, text, elapsed)
}

func (a *App) publishScheduleFire(botID, sessionID int, scheduleID, cron, title string) {
	if botID <= 0 {
		return
	}
	name := "机器人"
	if bot := a.BotByID(botID); bot != nil {
		name = bot.Name
	}
	a.publishBusEvent("sys/bot/"+strconv.Itoa(botID)+"/schedule", "机器人 "+name+" 的定时任务「"+Clip(title, 60)+"」已触发", map[string]string{
		"botId":      strconv.Itoa(botID),
		"sessionId":  strconv.Itoa(sessionID),
		"scheduleId": scheduleID,
		"cron":       cron,
	})
}

func (a *App) publishTeamTask(teamID, taskID, botID int, status, title string) {
	if teamID <= 0 {
		return
	}
	name := "成员"
	if botID > 0 {
		if bot := a.BotByID(botID); bot != nil {
			name = bot.Name
		}
	}
	a.publishBusEvent("sys/team/"+strconv.Itoa(teamID)+"/task", fmt.Sprintf("任务 #%d 「%s」%s（%s）", taskID, Clip(title, 60), teamTaskText(status), name), map[string]string{
		"teamId": strconv.Itoa(teamID),
		"taskId": strconv.Itoa(taskID),
		"botId":  strconv.Itoa(botID),
		"status": status,
		"title":  Clip(title, 200),
	})
}

// publishTeamMemory 在团队记忆新增/删除后发布事件；它不广播正文，只广播动作，
// 成员要看内容仍走 team_memory_list / 团队文件。
func (a *App) publishTeamMemory(teamID, botID int, action, recordID string) {
	if teamID <= 0 {
		return
	}
	name := "用户"
	if botID > 0 {
		if bot := a.BotByID(botID); bot != nil {
			name = bot.Name
		}
	}
	a.publishBusEvent("sys/team/"+strconv.Itoa(teamID)+"/memory", "团队记忆 "+action+"（#"+recordID+"，"+name+"）", map[string]string{
		"teamId":   strconv.Itoa(teamID),
		"botId":    strconv.Itoa(botID),
		"action":   action,
		"recordId": recordID,
	})
}

func teamTaskText(status string) string {
	switch status {
	case TeamTaskQueued:
		return "已排队"
	case TeamTaskRunning:
		return "开始执行"
	case TeamTaskDone:
		return "已完成"
	case TeamTaskFailed:
		return "失败"
	case TeamTaskCanceled:
		return "已取消"
	case TeamTaskTimeout:
		return "已超时"
	default:
		return status
	}
}
