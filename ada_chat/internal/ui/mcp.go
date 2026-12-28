package ui

import (
	"ada_chat/internal/hostui"
)

// openMCPManager 是宿主侧打开 MCP 管理整页的便捷入口:它让内置 mcp-client
// 占用 page.main,页面内容由插件的 McpCard 绘制,页面外壳与返回栏由宿主提供。
func (u *UI) openMCPManager(c *hostui.Context) {
	u.userMenu = false
	if u.Plugins == nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "MCP 管理不可用", Description: "插件宿主没有启动。", Type: hostui.ToastError,
		})
		return
	}
	if err := u.Plugins.OpenMCP(); err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "MCP 管理未装载", Description: err.Error(), Type: hostui.ToastError,
		})
	}
}
