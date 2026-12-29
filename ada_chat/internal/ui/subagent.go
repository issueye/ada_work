package ui

// 子代理会话抽屉:数据来自父工具卡片的 details(agent/
// subagent-local 回放的 transcript)与统一投影 SubagentView
// (批2:头部状态/模型/指标、结论置顶、过程时间线跟随)。
// 工具还在运行时也能打开,每帧从 App 读最新快照;已结束可
// 在抽屉底部续聊,运行中发消息是批3 steer。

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
		// PlanSteps 是子会话最新计划投影(检查器批6,宿主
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

// openSubagent 记住来源而不是拷一份快照:运行中的工具会不断更新 details。
// 抽屉从右侧进入,主对话仍保留在左侧可见。
func (u *UI) openSubagent(sessionID, turn int, toolID string, d subagentDetails) {
	u.subagentView = d
	u.subagentSessionID = sessionID
	u.subagentTurn = turn
	u.subagentToolID = toolID
	u.subagentUp = true
	u.userMenu = false
	u.subagentProcFilter = procFilterAll
	u.subagentProcOpen = nil
	u.subagentConclusionOpen = false
}

// openSubagentByView 按投影坐标打开抽屉(看板/面板/收件箱
// 共用):回查卡片拿最新 details,排队中无 details 也开。
func (u *UI) openSubagentByView(v SubagentView) {
	if _, _, call := u.subagentCardAt(v.SessionID, v.TurnID, v.CallID); call != nil {
		d, _ := decodeSubagentDetails(call.Details)
		u.openSubagent(v.SessionID, v.TurnID, v.CallID, d)
		return
	}
	u.openSubagent(v.SessionID, v.TurnID, v.CallID, subagentDetails{})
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

// subagentNow 返回这一刻的最新 details;工具卡片已被
// 替换/删除时回退到打开时的副本。排队中 details 为空也
// 返回空结构,头部靠投影(参数身份)展示。
func (u *UI) subagentNow() subagentDetails {
	if u.subagentTurn != 0 && u.subagentToolID != "" {
		if _, _, call := u.subagentCardAt(u.subagentSessionID,
			u.subagentTurn, u.subagentToolID); call != nil {
			if d, ok := decodeSubagentDetails(call.Details); ok {
				return d
			}
		}
	}
	return u.subagentView
}

// subagentViewNow 折算抽屉当前子代理的统一投影:优先按
// 坐标回查卡片(排队/运行/已结束同一口径),卡片已删时
// 用打开时的 details 副本兜底。
func (u *UI) subagentViewNow(now time.Time) SubagentView {
	if u.subagentTurn != 0 && u.subagentToolID != "" {
		if sess, msg, call := u.subagentCardAt(u.subagentSessionID,
			u.subagentTurn, u.subagentToolID); call != nil {
			sid := u.subagentSessionID
			if sess != nil {
				sid = sess.ID
			}
			v := subagentViewOf(sid, msg, call, now)
			if sess != nil {
				v.ParentRunning = sess.Running()
			}
			v.SteerNote = u.App.SubagentSteerNote(sid, v.CallID)
			return v
		}
	}
	d := u.subagentView
	call := &app.ToolCall{ID: u.subagentToolID, Name: "subagent"}
	if raw, err := json.Marshal(d); err == nil {
		call.Details = string(raw)
	}
	if strings.EqualFold(d.Subagent.Status, "running") {
		call.State = app.ToolRunning
		call.LiveSubagent = true
	}
	return subagentViewOf(u.subagentSessionID,
		&app.Message{ID: u.subagentTurn}, call, now)
}
