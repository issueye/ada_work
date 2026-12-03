package ui

// 子代理会话的只读查看弹窗:数据来自父工具卡片的 details(agent/subagent-local
// 回放的 transcript)。工具还在运行时也能打开,每帧从 App 读最新快照,
// 因此弹窗会随着子代理的步骤、发言和工具调用实时刷新;它不接 composer,
// 也没有发送入口。

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"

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
		ChildSessionID string               `json:"childSessionId"`
		Agent          string               `json:"agent"`
		Description    string               `json:"description"`
		Model          string               `json:"model"`
		Status         string               `json:"status"`
		Steps          int                  `json:"steps"`
		ToolCalls      int                  `json:"toolCalls"`
		StartedAt      time.Time            `json:"startedAt"`
		EndedAt        time.Time            `json:"endedAt"`
		Transcript     []subagentTranscript `json:"transcript"`
	} `json:"subagent"`
}

// parseSubagentDetails 解析 subagent 工具结果的 details;不是该工具时返回 false。
func parseSubagentDetails(raw string) (subagentDetails, bool) {
	var d subagentDetails
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &d) != nil {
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
	u.subagentList = mui.ListState{}
	u.subagentCalls = map[string]*app.ToolCall{}
	u.subagentUp = true
	u.userMenu = false
}

// subagentNow 返回这一刻的最新快照;工具卡片已被替换/删除时回退到打开时的副本。
func (u *UI) subagentNow() subagentDetails {
	if u.subagentTurn != 0 && u.subagentToolID != "" {
		for _, s := range u.App.Sessions {
			if u.subagentSessionID != 0 && s.ID != u.subagentSessionID {
				continue
			}
			for _, m := range s.Messages {
				if m.ID != u.subagentTurn {
					continue
				}
				for _, c := range m.Tools {
					if c.ID != u.subagentToolID {
						continue
					}
					if d, ok := parseSubagentDetails(c.Details); ok {
						return d
					}
				}
			}
		}
	}
	return u.subagentView
}

func subagentRunning(d subagentDetails) bool {
	return strings.EqualFold(d.Subagent.Status, "running")
}

func subagentStatusText(d subagentDetails) string {
	switch strings.ToLower(d.Subagent.Status) {
	case "running":
		return "运行中 · 实时更新"
	case "", "ok":
		return "已完成"
	case "timeout":
		return "已超时"
	case "denied":
		return "已拒绝"
	case "error":
		return "失败"
	default:
		return d.Subagent.Status
	}
}

// subagentElapsed 返回「用时」;运行中按当前时间算,结束后按结束时间算。
func subagentElapsed(d subagentDetails) string {
	if d.Subagent.StartedAt.IsZero() {
		return ""
	}
	end := d.Subagent.EndedAt
	if subagentRunning(d) || end.IsZero() || end.Before(d.Subagent.StartedAt) {
		end = time.Now()
	}
	dur := end.Sub(d.Subagent.StartedAt)
	if dur < time.Second {
		return "用时 <1s"
	}
	if dur < time.Minute {
		return "用时 " + strconv.Itoa(int(dur/time.Second)) + "s"
	}
	return "用时 " + strconv.Itoa(int(dur/time.Minute)) + "m" + strconv.Itoa(int(dur/time.Second)%60) + "s"
}

// subagentMessages 把子会话 transcript 还原成和主对话相同的消息结构:
// 任务是一条用户消息,之后的发言/工具调用/压缩提示合成一条助手消息,
// 由同一套 messageRow 渲染。工具卡片在只读模式下不显示嵌套查看入口。
func subagentMessages(d subagentDetails, calls map[string]*app.ToolCall) []*app.Message {
	if calls == nil {
		calls = map[string]*app.ToolCall{}
	}
	started := d.Subagent.StartedAt
	if started.IsZero() {
		started = time.Now()
	}
	var msgs []*app.Message
	var assistant *app.Message
	ensureAssistant := func() *app.Message {
		if assistant == nil {
			assistant = &app.Message{ID: len(msgs) + 1, Role: app.RoleAssistant, At: started}
			msgs = append(msgs, assistant)
		}
		return assistant
	}
	for i, e := range d.Subagent.Transcript {
		switch e.Kind {
		case "user":
			assistant = nil
			msgs = append(msgs, &app.Message{ID: len(msgs) + 1, Role: app.RoleUser, Text: e.Text, At: started})
		case "assistant":
			a := ensureAssistant()
			if e.Text != "" {
				a.Parts = append(a.Parts, app.Part{Kind: app.PartText, Text: e.Text})
			}
		case "tool":
			a := ensureAssistant()
			id := "child-" + strconv.Itoa(i) + "-" + e.Name
			call := calls[id]
			// 运行期窗口会向前滑动(最早的过程记录被丢掉),同一槽位可能换成
			// 另一次调用;参数变了就重建卡片,免得把上一条的展开状态带过来。
			if call == nil || call.Name != e.Name || call.Args != e.Args {
				call = &app.ToolCall{ID: id}
				calls[id] = call
			}
			call.Name, call.Args, call.Result = e.Name, e.Args, e.Text
			call.State = subagentToolState(e.Status)
			if call.State == app.ToolDone && call.Result == "" {
				call.Result = "(无输出)"
			}
			a.Tools = append(a.Tools, call)
			a.Parts = append(a.Parts, app.Part{Kind: app.PartTool, ToolID: id})
		case "info":
			if e.Text != "" {
				a := ensureAssistant()
				a.Parts = append(a.Parts, app.Part{Kind: app.PartText, Text: e.Text})
			}
		}
	}
	if assistant != nil {
		last := d.Subagent.Transcript[len(d.Subagent.Transcript)-1]
		switch last.Kind {
		case "assistant":
			assistant.Streaming = last.Status == "streaming"
		case "tool":
			assistant.Streaming = last.Status == "running"
		}
	}
	return msgs
}
