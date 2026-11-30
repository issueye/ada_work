package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
)

// openMCPManager 打开 MCP 管理弹窗。弹窗本身(内容、标题、关闭)由
// 内置插件 chat-mcp 画在 dialog.layer 上;宿主只提供用户区这一行入口。
func (u *UI) openMCPManager(c *mui.Context) {
	u.userMenu = false
	if u.Plugins == nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "MCP 管理不可用", Description: "插件宿主没有启动。", Type: feedback.ToastError,
		})
		return
	}
	if err := u.Plugins.OpenMCP(); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "MCP 管理未装载", Description: err.Error(), Type: feedback.ToastError,
		})
	}
}
