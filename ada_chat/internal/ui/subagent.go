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
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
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
func (u *UI) openSubagent(sessionID, turn int, toolID string, d subagentDetails) {
	u.subagentView = d
	u.subagentSessionID = sessionID
	u.subagentTurn = turn
	u.subagentToolID = toolID
	u.subagentList = mui.ListState{}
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

// subagentDialog 只渲染子会话回放/实时记录:没有输入框、没有发送按钮。
func (u *UI) subagentDialog(c *mui.Context) {
	if !u.subagentUp {
		return
	}
	tk := theme.TokensOf(c)
	d := u.subagentNow()
	running := subagentRunning(d)
	title := "子会话"
	if d.Subagent.Agent != "" {
		title = "子会话 · " + d.Subagent.Agent
	}
	feedback.Modal(c, &u.subagentUp, feedback.ModalProps{
		Title: title, Width: 760, NoFooter: true,
	}, func() {
		mui.Column(c).Gap(10).Children(func() {
			// 状态行:运行中给 spinner,结束时给结果状态与用时。
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				if running {
					feedback.Spin(c, feedback.SpinProps{CustomSize: 11}, nil).AlignSelf(mui.Center)
				}
				mui.Text(c, subagentStatusText(d)).FontSize(12).TextColor(tk.TextSecondary)
				if elapsed := subagentElapsed(d); elapsed != "" {
					mui.Text(c, elapsed).FontSize(11).TextColor(tk.TextTertiary)
				}
			})
			if meta := metaLine(d); meta != "" {
				mui.Text(c, meta).FontSize(12).TextColor(tk.TextTertiary)
			}
			if d.Subagent.Description != "" {
				mui.Text(c, d.Subagent.Description).FontSize(12).TextColor(tk.TextTertiary)
			}
			mui.Box(c).Height(1).Background(tk.BorderSecondary)

			if len(d.Subagent.Transcript) == 0 {
				mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
					if running {
						feedback.Spin(c, feedback.SpinProps{CustomSize: 12}, nil).AlignSelf(mui.Center)
					}
					text := "没有可回放的内容。"
					if running {
						text = "子代理已启动,正在等待第一条记录…"
					}
					mui.Text(c, text).FontSize(12).TextColor(tk.TextTertiary)
				})
			} else {
				// 弹窗内用列表承载记录:运行中自动跟随末尾,用户往上滚后不再抢滚动。
				u.subagentList.FollowEnd = true
				u.subagentList.FollowAnimation = &mui.Smooth
				mui.List(c, &u.subagentList, len(d.Subagent.Transcript), func(i int) {
					u.transcriptEntry(c, tk, d.Subagent.Transcript[i])
				}).MaxHeight(560).Gap(12)
			}
			mui.Text(c, "只读视图 · 不能在子会话里发消息;需要追加信息请在主对话重新委派。").
				FontSize(11).TextColor(tk.TextTertiary)
		})
	})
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

func metaLine(d subagentDetails) string {
	var parts []string
	if d.Subagent.Agent != "" {
		parts = append(parts, "档案 "+d.Subagent.Agent)
	}
	if d.Subagent.Model != "" {
		parts = append(parts, "模型 "+d.Subagent.Model)
	}
	if d.Subagent.Steps > 0 {
		parts = append(parts, strconv.Itoa(d.Subagent.Steps)+" 步")
	}
	if d.Subagent.ToolCalls > 0 {
		parts = append(parts, strconv.Itoa(d.Subagent.ToolCalls)+" 次工具")
	}
	if d.Subagent.ChildSessionID != "" {
		parts = append(parts, "子会话 "+d.Subagent.ChildSessionID)
	}
	return strings.Join(parts, " · ")
}

func (u *UI) transcriptEntry(c *mui.Context, tk *theme.Tokens, e subagentTranscript) {
	label := "子代理"
	switch e.Kind {
	case "user":
		label = "任务"
	case "tool":
		label = "工具"
		if e.Name != "" {
			label += " · " + e.Name
		}
	case "info":
		label = "记录"
	}
	live := e.Status == "streaming" || (e.Kind == "tool" && e.Status == "running")
	mui.Column(c).Gap(4).Children(func() {
		mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
			mui.Text(c, label).FontSize(11).FontWeight(600).TextColor(tk.TextTertiary)
			if live {
				feedback.Spin(c, feedback.SpinProps{CustomSize: 10}, nil).AlignSelf(mui.Center)
			}
		})
		switch e.Kind {
		case "assistant", "tool":
			if e.Args != "" {
				code.Highlighter(c, e.Args, code.HighlighterProps{
					Language: "json", Variant: code.Borderless, HideLanguage: true,
					Wrap: true, FontSize: 12,
				})
			}
			if e.Kind == "tool" && e.Status != "" && e.Status != "running" {
				mui.Text(c, "状态: "+e.Status).FontSize(11).TextColor(tk.TextTertiary)
			}
			if e.Text != "" {
				markdown.Markdown(c, e.Text, markdown.MarkdownProps{Variant: markdown.Chat, FontSize: 12})
			}
		case "info":
			mui.Text(c, e.Text).FontSize(11).TextColor(tk.TextTertiary)
		default:
			mui.Text(c, e.Text).FontSize(12).TextColor(tk.Text)
		}
	})
}
