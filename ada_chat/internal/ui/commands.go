package ui

// commands.go 是输入区「+」指令面板:附件图标旁的加号点开单层浮层,
// 列出可扩展注册的指令。首个指令「摘要(压缩当前会话)」在当前会话
// 里压缩较早历史(见 app/commands.go),不新开旁聊;面板只负责选择
// 与触发,执行状态与结果在当前会话的摘要卡上看,可撤销/查看原文。

import (
	"fmt"

	"ada_chat/internal/lobe/feedback"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"
)

// composerCommand 是一条可注册指令。内置指令往 composerCommands
// 里加一项即可;插件指令经 command 槽位声明(见 plugins.Host.
// CommandEntries),面板统一画、统一键盘/鼠标/窄窗行为。
type composerCommand struct {
	ID    string
	Label string
	Desc  string
	Icon  *mui.SVG
	Run   func(c *mui.Context)
}

// runSummaryCommand 触发当前会话摘要压缩并 toast 明示结果：指令
// 面板与上下文提示行「摘要压缩」直达共用一份，不各写一份口径。
func (u *UI) runSummaryCommand(c *mui.Context) {
	s := u.App.Current()
	if s == nil {
		feedback.ShowToast(c, feedback.ToastProps{Title: "当前没有会话", Type: feedback.ToastInfo})
		return
	}
	m, err := u.App.RunCompactCommand(s.ID)
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "无法压缩", Description: err.Error(), Type: feedback.ToastError,
		})
		return
	}
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "摘要生成中",
		Description: fmt.Sprintf("将把较早 %d 条替换为摘要，保留最近 %d 条；成功前原文不动。",
			m.Compact.OriginalCount, m.Compact.KeptCount),
		Type: feedback.ToastInfo,
	})
}

func (u *UI) composerCommands() []composerCommand {
	cmds := []composerCommand{
		{
			ID: "summary", Label: "摘要（压缩当前会话）", Desc: "把较早历史压缩成摘要，保留最近消息与 plan",
			Icon: lucide.ScrollText(),
			Run:  func(c *mui.Context) { u.runSummaryCommand(c) },
		},
	}
	// 插件指令追加在内置指令之后：顺序由宿主定（内置在前、插件按
	// order/id），插件不能改序；说明行带来源插件，用户能分辨是谁
	// 的指令。执行状态明示：回调失败报错误 toast，成功报已触发，
	// 后续结果由插件自己的界面/收件箱反馈，不静默。
	if u.Plugins != nil {
		for _, entry := range u.Plugins.CommandEntries() {
			entry := entry
			desc := entry.Desc
			if desc != "" {
				desc += " · "
			}
			desc += "插件 " + entry.PluginID
			cmds = append(cmds, composerCommand{
				ID:    "plugin:" + entry.PluginID + "/" + entry.Component,
				Label: entry.Label, Desc: desc,
				Icon: lucide.Puzzle(),
				Run: func(c *mui.Context) {
					if err := u.Plugins.ActivateCommand(entry); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{
							Title:       "指令「" + entry.Label + "」触发失败",
							Description: err.Error(), Type: feedback.ToastError,
						})
						return
					}
					feedback.ShowToast(c, feedback.ToastProps{
						Title:       "已触发指令「" + entry.Label + "」",
						Description: "已交给插件 " + entry.PluginID + "，执行结果看插件界面或收件箱。",
						Type:        feedback.ToastInfo,
					})
				},
			})
		}
	}
	return cmds
}
