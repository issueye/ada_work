package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
)

// openMCPManager 是宿主侧打开 MCP 管理整页的便捷入口:它让内置 mcp-client
// 占用 page.main,页面内容由插件的 McpCard 绘制,页面外壳与返回栏由宿主提供。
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
