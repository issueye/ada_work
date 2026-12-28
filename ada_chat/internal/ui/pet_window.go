package ui

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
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
		Content:         hostui.View(v.Root()),
	}
}

// petWindowFrame 是桌面宠物窗口帧:透明背景、发布快照、下发主题。
func (u *UI) petWindowFrame(c *hostui.Context, tk *theme.Tokens) {
	c.SetRootBackground(s.Transparent)
	if u.Plugins != nil {
		u.Plugins.Publish(u.App)
		u.Plugins.SyncTheme(tk)
	}
}

// petMount 挂宠物槽位组件(居中);未装载时明示空态。
func (u *UI) petMount() {
	tk := u.frameTkSig()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Show(func() bool { return u.ownedSlotPresent(plugins.SlotWindowPet, plugins.PetPluginID) },
			func() { u.ownedSlotMount(plugins.SlotWindowPet, plugins.PetPluginID) },
			func() {
				msg := "桌面宠物组件未装载"
				if u.Plugins == nil {
					msg = "插件宿主未就绪"
				}
				ui.Text(msg).Style(s.FontSize(13), s.Padding(16),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			})
	})
}
