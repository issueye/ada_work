package plugins

// 回顾状态浮窗的数据侧:当前会话的最近一次回顾结果,以及运行中的机器人是否
// 加载了 retrospect 插件。宿主只产原始数据;标题、展开与文案都在桌面插件里。

import (
	"fmt"
	"strings"
	"time"

	"ada_chat/internal/app"
)

// ReviewResultInfo 是某条助手消息上的回顾结果,加上它所属的消息与时间,
// 让浮窗能区分「最近一次」和「本轮还没有结果」。
type ReviewResultInfo struct {
	MessageID     int       `json:"messageId"`
	At            time.Time `json:"at,omitempty"`
	Action        string    `json:"action"`
	Written       int       `json:"written,omitempty"`
	SkillsWritten int       `json:"skillsWritten,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	Kinds         []string  `json:"kinds,omitempty"`
}

// ReviewStatusInfo 是回顾浮窗的只读快照。
//
// Known 与 Available 分开:尚未连上机器人时,宿主不能把「还不知道」显示成
// 「未启用」。Available 只认进程 hello 报告里的插件清单,不靠供应商名猜。
type ReviewStatusInfo struct {
	SessionID int               `json:"sessionId"`
	BotID     int               `json:"botId,omitempty"`
	BotName   string            `json:"botName,omitempty"`
	Known     bool              `json:"known"`
	Available bool              `json:"available"`
	Latest    *ReviewResultInfo `json:"latest,omitempty"`
}

// reviewStatusOf 在 UI 线程读取当前会话的回顾状态。
func reviewStatusOf(a *app.App, s *app.Session) ReviewStatusInfo {
	if a == nil || s == nil {
		return ReviewStatusInfo{}
	}
	info := ReviewStatusInfo{SessionID: s.ID}
	bot := a.BotByID(s.BotID)
	if bot == nil {
		return info
	}
	info.BotID, info.BotName = bot.ID, bot.Name
	if bot.Caps != nil {
		info.Known = true
		for _, id := range bot.Caps.Plugins {
			if id == "retrospect" {
				info.Available = true
				break
			}
		}
	}
	// 回顾在回合结束后才回来,按消息倒序找最近一条有结果的就是「最近一次」。
	// 不要求它必须是最后一条:下一轮刚发出后仍可回看上一个已完成的回顾。
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m == nil || m.Review == nil {
			continue
		}
		info.Latest = &ReviewResultInfo{
			MessageID: m.ID, At: m.At,
			Action:        m.Review.Action,
			Written:       m.Review.Written,
			SkillsWritten: m.Review.SkillsWritten,
			Reason:        m.Review.Reason,
			Kinds:         append([]string(nil), m.Review.Kinds...),
		}
		break
	}
	return info
}

// reviewStatusKey 是变化检测键。会话切换、机器人能力到达、回顾结果补发
// 都要触发一次 review 事件,否则浮窗会停在上一帧/上一会话。
func reviewStatusKey(info ReviewStatusInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%q|%t|%t", info.SessionID, info.BotID, info.BotName, info.Known, info.Available)
	if r := info.Latest; r != nil {
		fmt.Fprintf(&b, "|%d|%d|%q|%d|%d|%q|%q", r.MessageID, r.At.UnixNano(), r.Action,
			r.Written, r.SkillsWritten, r.Reason, strings.Join(r.Kinds, ","))
	}
	return b.String()
}
