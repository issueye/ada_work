package ui

// commands.go 是输入区「+」指令面板:附件图标旁的加号点开单层浮层,
// 列出可扩展注册的指令。首个指令「摘要(压缩当前会话)」在当前会话
// 里压缩较早历史(见 app/commands.go),不新开旁聊;面板只负责选择
// 与触发,执行状态与结果在当前会话的摘要卡上看,可撤销/查看原文。

import (
	"fmt"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
	"github.com/Cyenoch/mygoicons/lucide"
)

// composerCommand 是一条可注册指令。内置指令往 composerCommands
// 里加一项即可;插件指令经 command 槽位声明(见 plugins.Host.
// CommandEntries),面板统一画、统一键盘/鼠标/窄窗行为。
type composerCommand struct {
	ID    string
	Label string
	Desc  string
	Icon  *ui.SVG
	Run   func(c *hostui.Context)
}

// runSummaryCommand 触发当前会话摘要压缩并 toast 明示结果：指令
// 面板与上下文提示行「摘要压缩」直达共用一份，不各写一份口径。
func (u *UI) runSummaryCommand(c *hostui.Context) {
	s := u.App.Current()
	if s == nil {
		hostui.ShowToast(c, hostui.ToastProps{Title: "当前没有会话", Type: hostui.ToastInfo})
		return
	}
	m, err := u.App.RunCompactCommand(s.ID)
	if err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "无法压缩", Description: err.Error(), Type: hostui.ToastError,
		})
		return
	}
	hostui.ShowToast(c, hostui.ToastProps{
		Title: "摘要生成中",
		Description: fmt.Sprintf("将把较早 %d 条替换为摘要，保留最近 %d 条；成功前原文不动。",
			m.Compact.OriginalCount, m.Compact.KeptCount),
		Type: hostui.ToastInfo,
	})
}

func (u *UI) composerCommands() []composerCommand {
	cmds := []composerCommand{
		{
			ID: "summary", Label: "摘要（压缩当前会话）", Desc: "把较早历史压缩成摘要，保留最近消息与 plan",
			Icon: lucide.ScrollText(),
			Run:  func(c *hostui.Context) { u.runSummaryCommand(c) },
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
				Run: func(c *hostui.Context) {
					if err := u.Plugins.ActivateCommand(entry); err != nil {
						hostui.ShowToast(c, hostui.ToastProps{
							Title:       "指令「" + entry.Label + "」触发失败",
							Description: err.Error(), Type: hostui.ToastError,
						})
						return
					}
					hostui.ShowToast(c, hostui.ToastProps{
						Title:       "已触发指令「" + entry.Label + "」",
						Description: "已交给插件 " + entry.PluginID + "，执行结果看插件界面或收件箱。",
						Type:        hostui.ToastInfo,
					})
				},
			})
		}
	}
	// 插件直达入口(批4):有整页/窗口/抽屉/弹窗落点的插件在
	// 指令面板也能打开,不止插件抽屉一条路;落点与抽屉磁贴
	// 共用 enterPlugin,占用/不可用时 toast 明示。
	for _, p := range u.trayPlugins() {
		if !u.pluginEnterable(p) {
			continue
		}
		p := p
		name := pluginDisplayName(p.ID, p.Name)
		cmds = append(cmds, composerCommand{
			ID:    "plugin-open:" + p.ID,
			Label: "打开" + name,
			Desc:  u.pluginForm(p) + " · 插件 " + p.ID,
			Icon:  lucide.Puzzle(),
			Run:   func(c *hostui.Context) { u.enterPlugin(c, p) },
		})
	}
	return cmds
}
