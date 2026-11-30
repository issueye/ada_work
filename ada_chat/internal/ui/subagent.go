package ui

// 子代理会话的只读查看弹窗:数据来自父工具卡片的 details(agent/subagent-local
// 回放的 transcript),不接 composer,也不能发消息。

import (
	"encoding/json"
	"strconv"
	"strings"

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

func (u *UI) openSubagent(d subagentDetails) {
	u.subagentView = d
	u.subagentUp = true
	u.userMenu = false
}

// subagentDialog 只渲染子会话回放:没有输入框、没有发送按钮。
func (u *UI) subagentDialog(c *mui.Context) {
	if !u.subagentUp {
		return
	}
	tk := theme.TokensOf(c)
	d := u.subagentView
	title := "子会话"
	if d.Subagent.Agent != "" {
		title = "子会话 · " + d.Subagent.Agent
	}
	feedback.Modal(c, &u.subagentUp, feedback.ModalProps{
		Title: title, Width: 760, NoFooter: true,
	}, func() {
		mui.Column(c).Gap(10).Children(func() {
			meta := metaLine(d)
			if meta != "" {
				mui.Text(c, meta).FontSize(12).TextColor(tk.TextTertiary)
			}
			if d.Subagent.Description != "" {
				mui.Text(c, d.Subagent.Description).FontSize(12).TextColor(tk.TextTertiary)
			}
			mui.Box(c).Height(1).Background(tk.BorderSecondary)
			if len(d.Subagent.Transcript) == 0 {
				mui.Text(c, "没有可回放的内容。").FontSize(12).TextColor(tk.TextTertiary)
				return
			}
			for _, e := range d.Subagent.Transcript {
				u.transcriptEntry(c, tk, e)
			}
		})
	})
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
	mui.Column(c).Gap(4).Children(func() {
		mui.Text(c, label).FontSize(11).FontWeight(600).TextColor(tk.TextTertiary)
		switch e.Kind {
		case "assistant", "tool":
			if e.Args != "" {
				code.Highlighter(c, e.Args, code.HighlighterProps{
					Language: "json", Variant: code.Borderless, HideLanguage: true,
					Wrap: true, FontSize: 12,
				})
			}
			if e.Status != "" {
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
