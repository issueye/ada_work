package ui

import (
	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

// 桌面宠物独立窗口的尺寸：收起态是一枚大猫头像 + 对话气泡，展开后是精简的
// 机器人选择与对话面板。桌面入口在面板切换时调用 SetBounds 在两者间切换，
// 窗口底边保持在桌面工作区右下角附近。
const (
	PetWindowCollapsedWidth  = 352
	PetWindowCollapsedHeight = 156
	PetWindowExpandedWidth   = 660
	PetWindowExpandedHeight  = 480
)

// NewDesktopPetWindow 创建只画 window.pet 槽位组件的独立视图：透明背景、
// 无边框、始终置顶、不占任务栏；由桌面入口在应用启动后显示，可拖动。
func NewDesktopPetWindow(a *app.App) *UI {
	u := New(a)
	u.standalonePet = true
	return u
}

// DesktopPetWindowOptions 是桌面宠物透明窗口的原生参数。
func DesktopPetWindowOptions(v *UI) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:           "小宠",
		Width:           PetWindowCollapsedWidth,
		Height:          PetWindowCollapsedHeight,
		Hidden:          true,
		Frameless:       true,
		Transparent:     true,
		AlwaysOnTop:     true,
		SkipTaskbar:     true,
		DisableResize:   true,
		DisableMinimize: true,
		DisableMaximize: true,
		DisableShadow:   true,
		Content:         mui.View(v.Root),
	}
}

// petWindowRoot 是桌面宠物窗口的完整根视图：只渲染宠物插件在 window.pet
// 槽位里的组件，不画主窗口的侧栏、对话与标题栏；背景保持透明以便看到桌面。
func (u *UI) petWindowRoot(c *mui.Context, tk *theme.Tokens) {
	c.Root().Background(mui.Transparent)
	if u.Plugins != nil {
		u.Plugins.Publish(u.App)
		u.Plugins.SyncTheme(tk)
	}
	mui.Column(c).Fill().Center().Children(func() {
		if u.Plugins == nil {
			mui.Text(c, "插件宿主未就绪").FontSize(13).TextColor(tk.TextSecondary).Padding(16)
			return
		}
		if !u.Plugins.DrawOwned(c, plugins.SlotWindowPet, plugins.PetPluginID) {
			mui.Text(c, "桌面宠物组件未装载").FontSize(13).TextColor(tk.TextSecondary).Padding(16)
		}
	})
}
