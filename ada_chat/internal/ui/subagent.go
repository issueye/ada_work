package ui

// 子代理任务弹窗数据:来自父工具卡片的 details(agent/
// subagent-local 回放的 transcript)与统一投影 SubagentView。
// 工具还在运行时也能打开,每帧从 App 读最新快照;已结束可
// 在弹窗底部续聊,运行中发消息是 steer。

import (
	"encoding/json"
	"strings"
	"time"

	"ada_chat/internal/app"
)

type subagentTranscript struct {
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	Text   string `json:"text,omitempty"`
	Args   string `json:"args,omitempty"`
	Status string `json:"status,omitempty"`
}

type subagentDetails struct {
	Subagent struct {
		ChildSessionID string   `json:"childSessionId"`
		Agent          string   `json:"agent"`
		Description    string   `json:"description"`
		BriefRefs      []string `json:"briefRefs"`
		TaskID         string   `json:"taskId"`
		Model          string   `json:"model"`
		Status         string   `json:"status"`
		// StageConclusion/Limited 是到限收尾的结构化阶段结论
		// (批4 口径,helper 原样透传);Usage 是子代理用量。
		StageConclusion string `json:"stageConclusion"`
		Limited         bool   `json:"limited"`
		// Async/Final/Handle 是批3 异步派发标记与 steer 句柄。
		Async     bool   `json:"async"`
		Final     bool   `json:"final"`
		Handle    string `json:"handle"`
		Steps     int    `json:"steps"`
		ToolCalls int    `json:"toolCalls"`
		Usage     struct {
			InputTokens  int `json:"inputTokens"`
			OutputTokens int `json:"outputTokens"`
			CacheRead    int `json:"cacheRead"`
		} `json:"usage"`
		StartedAt  time.Time            `json:"startedAt"`
		EndedAt    time.Time            `json:"endedAt"`
		Transcript []subagentTranscript `json:"transcript"`
		// PlanSteps 是子会话最新计划投影(宿主
		// 从子会话 plan 事件折算);Error 是失败原因原文。
		PlanSteps []SubagentPlanStep `json:"planSteps"`
		Error     string             `json:"error"`
	} `json:"subagent"`
}

// decodeSubagentDetails 解析 details 原文;第二个返回值只
// 表示「有 subagent 对象」,不判有没有可回放内容(排队中
// 的运行期快照也算有)。展示投影走 subagentViewOf。
func decodeSubagentDetails(raw string) (subagentDetails, bool) {
	var d subagentDetails
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &d) != nil {
		return d, false
	}
	return d, true
}

// parseSubagentDetails 解析 subagent 工具结果的 details;
// 没有子会话/记录(排队中或不是该工具)时返回 false。
func parseSubagentDetails(raw string) (subagentDetails, bool) {
	d, ok := decodeSubagentDetails(raw)
	if !ok {
		return d, false
	}
	return d, d.Subagent.ChildSessionID != "" || len(d.Subagent.Transcript) > 0
}

// openTaskModalByView 按投影坐标打开任务弹窗(看板/面板/
// 收件箱共用,任务三段式入口统一)。
func (u *UI) openTaskModalByView(v SubagentView) {
	u.openTaskModal(v.SessionID, v.TurnID, v.CallID)
}

// subagentCardByChild 按子会话 id 回查最新一张子代理卡
// (details 或派发参数带 childSessionId):队列信封坐标的
// 卡片找不到时兜底,同子会话续派多卡取最近派发。
func (u *UI) subagentCardByChild(childID string) (*app.Session, *app.Message, *app.ToolCall) {
	childID = strings.TrimSpace(childID)
	if childID == "" {
		return nil, nil, nil
	}
	var fs *app.Session
	var fm *app.Message
	var fc *app.ToolCall
	for _, s := range u.App.Sessions {
		if s == nil {
			continue
		}
		for _, m := range s.Messages {
			if m == nil {
				continue
			}
			for _, c := range m.Tools {
				if c == nil || !strings.EqualFold(c.Name, "subagent") {
					continue
				}
				d, _ := decodeSubagentDetails(c.Details)
				var args subagentArgs
				_ = json.Unmarshal([]byte(c.Args), &args)
				if d.Subagent.ChildSessionID == childID ||
					args.ChildSessionID == childID {
					fs, fm, fc = s, m, c
				}
			}
		}
	}
	return fs, fm, fc
}

// subagentCardAt 按坐标回查子代理工具卡;找不到返回 nil。
func (u *UI) subagentCardAt(sessionID, turn int, toolID string) (*app.Session, *app.Message, *app.ToolCall) {
	for _, s := range u.App.Sessions {
		if sessionID != 0 && s.ID != sessionID {
			continue
		}
		for _, m := range s.Messages {
			if m == nil || m.ID != turn {
				continue
			}
			for _, c := range m.Tools {
				if c != nil && c.ID == toolID {
					return s, m, c
				}
			}
		}
	}
	return nil, nil, nil
}
