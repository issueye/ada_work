package app

// bot_watch.go 是单机器人直聊的慢路监听:watch 循环每 tick 顺带扫描
// 正在运行的普通会话(非编排任务),信号与编排 watch 共用原因码词表。
//
// 快路在 agent 进程内:agent-loop guard(错误连击/熔断)+ watch-policy
// 插件(探索/plan 停滞注入)。慢路在宿主:跨会话可见、干预阶梯
// hint→warning→暂停请用户裁决、事件落盘供机器人页回看。
// 每机器人可关(Bot.WatchOff);全局开关与编排 watch 共用 WatchConfig。

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// 单机器人监听原因码(与编排 watch 的 idle/long/tool-failures 并列)。
const (
	WatchReasonExploreOnly     = "explore-only"
	WatchReasonPlanStale       = "plan-stale"
	WatchReasonRepeatedCall    = "repeated-call"
	WatchReasonWriteUnverified = "write-unverified"
	WatchReasonContextHigh     = "context-high"
)

// 慢路阈值:快路 12 步 hint、20 步 warning;慢路 16 步介入并走
// hint→warning→paused 阶梯,赶在回合结束前拦住探索型空转。
const (
	botWatchExploreThreshold = 16
	botWatchErrorStreak      = 3
	botWatchContextPercent   = 85
	botWatchCooldown         = 2 * time.Minute
	botWatchMaxEvents        = 50
)

// BotWatchEvent 是一次单机器人监听干预记录,随会话落盘。
type BotWatchEvent struct {
	At      time.Time `json:"at"`
	Level   string    `json:"level"` // hint / warning / paused
	Reasons []string  `json:"reasons,omitempty"`
	Text    string    `json:"text"`
}

// botWatchState 是单会话的干预阶梯状态(内存,不落盘;回合结束即清)。
type botWatchState struct {
	level   int
	lastAt  time.Time
	lastKey string
}

// botWatchSignals 是从当前回合工具序列算出的信号快照。
type botWatchSignals struct {
	exploreSinceWrite int
	errorStreak       int
	errorCategory     string
	repeatedFailed    int
	writes            int
	verified          bool
	contextPercent    int
}

var botWatchErrCodeRe = regexp.MustCompile(`\bE[A-Z]{3,}\b`)

func botWatchScanSignals(s *Session) botWatchSignals {
	var sig botWatchSignals
	if s == nil || len(s.Messages) == 0 {
		return sig
	}
	if s.Usage != nil && s.Usage.ContextWindow > 0 {
		sig.contextPercent = s.Usage.ContextUsed * 100 / s.Usage.ContextWindow
	}
	last := s.Messages[len(s.Messages)-1]
	if last.Role != RoleAssistant {
		return sig
	}
	failedKeys := map[string]int{}
	streakCat := ""
	for _, tc := range last.Tools {
		if tc == nil || tc.State == ToolRunning {
			continue
		}
		failed := tc.State == ToolFailed
		if !failed && (tc.Name == "write_file" || tc.Name == "edit_file") {
			sig.writes++
			sig.verified = false
			sig.exploreSinceWrite = 0
		} else {
			sig.exploreSinceWrite++
			if !failed && tc.Name == "run_shell" && sig.writes > 0 {
				sig.verified = true
			}
		}
		if failed {
			cat := botWatchErrCodeRe.FindString(tc.Result)
			if cat == "" {
				cat = "error"
			}
			if cat == streakCat {
				sig.errorStreak++
			} else {
				streakCat = cat
				sig.errorStreak = 1
			}
			sig.errorCategory = cat
			key := tc.Name + "\x00" + tc.Args
			failedKeys[key]++
			if failedKeys[key] > sig.repeatedFailed {
				sig.repeatedFailed = failedKeys[key]
			}
		} else {
			streakCat = ""
			sig.errorStreak = 0
		}
	}
	return sig
}

// botWatchReasons 由信号判定原因码;纯函数,便于回放测试。
func botWatchReasons(s *Session, sig botWatchSignals, now time.Time, cfg WatchConfig) []string {
	var reasons []string
	if sig.errorStreak >= botWatchErrorStreak {
		reasons = append(reasons, WatchReasonToolFailures)
	}
	if sig.repeatedFailed >= 2 {
		reasons = append(reasons, WatchReasonRepeatedCall)
	}
	if sig.exploreSinceWrite >= botWatchExploreThreshold {
		reasons = append(reasons, WatchReasonExploreOnly)
		if sig.writes > 0 && !sig.verified {
			reasons = append(reasons, WatchReasonWriteUnverified)
		}
	}
	if s != nil && s.Todo != nil {
		done, total := s.Todo.Counts()
		if total > 0 && done < total && !s.Todo.Updated.IsZero() &&
			now.Sub(s.Todo.Updated) >= cfg.LongAlert {
			reasons = append(reasons, WatchReasonPlanStale)
		}
	}
	if sig.contextPercent >= botWatchContextPercent {
		reasons = append(reasons, WatchReasonContextHigh)
	}
	if s != nil && !s.Updated.IsZero() && now.Sub(s.Updated) >= cfg.IdleAlert {
		reasons = append(reasons, WatchReasonIdle)
	}
	return reasons
}

func botWatchText(bot *Bot, sig botWatchSignals, reasons []string, level string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "【监听·%s】%s", level, bot.Name)
	parts := []string{}
	for _, r := range reasons {
		switch r {
		case WatchReasonToolFailures:
			parts = append(parts, fmt.Sprintf("工具同类失败连击 %d 次(%s)", sig.errorStreak, sig.errorCategory))
		case WatchReasonRepeatedCall:
			parts = append(parts, fmt.Sprintf("相同失败调用重复 %d 次", sig.repeatedFailed))
		case WatchReasonExploreOnly:
			parts = append(parts, fmt.Sprintf("连续 %d 步只探索未写入", sig.exploreSinceWrite))
		case WatchReasonWriteUnverified:
			parts = append(parts, "写后未验证")
		case WatchReasonPlanStale:
			parts = append(parts, "plan 长时间未更新")
		case WatchReasonContextHigh:
			parts = append(parts, fmt.Sprintf("上下文已用 %d%%", sig.contextPercent))
		case WatchReasonIdle:
			parts = append(parts, "长时间无新活动")
		default:
			parts = append(parts, r)
		}
	}
	sb.WriteString(":" + strings.Join(parts, "；") + "。")
	switch level {
	case "hint":
		sb.WriteString("请换策略推进:核对参数/原文、落盘第一版或派 subagent,不要原样重试。")
	case "warning":
		sb.WriteString("再次提醒:立即换策略并回报当前进度与下一步;再无改善监听将暂停本轮请用户裁决。")
	case "paused":
		sb.WriteString("监听已暂停本轮,请用户裁决:继续(发「继续」)、改方向,或停止。")
	}
	sb.WriteString("(宿主监听自动注入,不是用户消息。)")
	return sb.String()
}

// scanBotSessions 是慢路一次扫描+干预;只在 UI 线程调用。
// 返回本次干预次数(测试断言用)。
func (a *App) scanBotSessions(now time.Time, cfg WatchConfig) int {
	if a == nil || !cfg.Enabled {
		return 0
	}
	if a.botWatchStates == nil {
		a.botWatchStates = map[int]*botWatchState{}
	}
	acted := 0
	for _, s := range a.Sessions {
		if s == nil || s.Archived || s.TaskID != 0 || s.BotID == 0 {
			continue // 编排任务会话归 leader watch,不重复监听
		}
		bot := a.BotByID(s.BotID)
		if bot == nil || bot.WatchOff {
			continue
		}
		if !s.Running() {
			delete(a.botWatchStates, s.ID) // 回合结束阶梯清零
			continue
		}
		sig := botWatchScanSignals(s)
		reasons := botWatchReasons(s, sig, now, cfg)
		if len(reasons) == 0 {
			continue
		}
		st := a.botWatchStates[s.ID]
		if st == nil {
			st = &botWatchState{}
			a.botWatchStates[s.ID] = st
		}
		// 原因集变化不重置阶梯:explore 后叠加 idle 是同一场停滞的加重,不是新问题。
		st.lastKey = strings.Join(reasons, ",")
		if !st.lastAt.IsZero() && now.Sub(st.lastAt) < botWatchCooldown {
			continue
		}
		st.level++
		st.lastAt = now
		level := "hint"
		if st.level == 2 {
			level = "warning"
		} else if st.level >= 3 {
			level = "paused"
		}
		text := botWatchText(bot, sig, reasons, level)
		s.WatchEvents = append(s.WatchEvents, BotWatchEvent{At: now, Level: level, Reasons: reasons, Text: text})
		if len(s.WatchEvents) > botWatchMaxEvents {
			s.WatchEvents = s.WatchEvents[len(s.WatchEvents)-botWatchMaxEvents:]
		}
		if level == "paused" {
			// 暂停请用户裁决:停掉本轮,事件与注入文本留在会话里可见。
			_ = a.InsertContext(s.ID, text, "监听")
			a.stopTurn(s)
			delete(a.botWatchStates, s.ID)
		} else {
			_ = a.InsertContext(s.ID, text, "监听")
		}
		acted++
	}
	if acted > 0 {
		a.persist()
	}
	return acted
}

// SetBotWatch 开关单个机器人的监听(机器人页内联开关)。
func (a *App) SetBotWatch(botID int, on bool) error {
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	bot.WatchOff = !on
	a.persist()
	return nil
}

// BotWatchEvents 返回某机器人最近的监听事件(跨其会话,新→旧,最多 limit 条)。
func (a *App) BotWatchEvents(botID, limit int) []BotWatchEvent {
	if limit <= 0 {
		limit = 10
	}
	var out []BotWatchEvent
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID {
			continue
		}
		out = append(out, s.WatchEvents...)
	}
	// 按时间倒序(事件量小,插入排序足够)。
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].At.After(out[j-1].At); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
