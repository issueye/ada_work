package ui

import (
	"runtime"
	"strconv"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

func small(title string) action.ActionIconProps {
	return action.ActionIconProps{Size: theme.Small, Title: title}
}

// titleBar 在系统窗口按钮下方画出窗口自己的标题栏。
//
// Windows 用过 Frameless 窗口：它不保留 Windows 10 那条聚焦时可见的白色
// 非客户区边框，也因此没有系统标题栏按钮，三枚按钮由这里自己画。
// macOS/Linux 仍用 TitleBarHidden，系统按钮保留。
func (u *UI) titleBar(c *mui.Context) {
	tk := theme.TokensOf(c)
	bar := c.TitleBar()
	height := float32(TitleBarHeight)
	if bar.Height > 0 {
		height = bar.Height
	}
	inset := float32(10)
	if bar.Left > 0 {
		inset = bar.Left + 8
	}
	right := float32(10)
	custom := runtime.GOOS == "windows"
	if custom {
		right = 0
	} else if bar.Right > 0 {
		right = bar.Right + 8
	}

	root := mui.Row(c).Height(height).Shrink(0).AlignItems(mui.Center).
		Padding(0, right, 0, inset)
	root.Children(func() {
		drag := mui.Row(c).Grow(1).FillHeight().AlignItems(mui.Center).DragWindow()
		drag.Children(func() {
			// 常规设置独占整版时，标题栏只保留「返回对话」作为唯一出口：
			// 它统一应用全部草稿并返回；不再露出会空切 sidebarOpen 的侧栏开关，
			// 也收起重复的设置齿轮。退出设置后恢复普通标题栏。
			if u.settingsPageOpen {
				if u.standaloneSettings {
					// 独立窗口没有全局保存：立即生效项已写盘，显式编辑项在各自
					// 设置项内「保存/取消」。标题栏只负责关闭窗口，关窗丢弃尚未
					// 点保存的单项草稿；不再出现「保存并关闭 / 放弃更改」。
					if kit.BackButton(c, "关闭设置").Clicked() {
						u.finishSettingsExit()
					}
				} else {
					dirty := u.settingsDirty()
					label := "返回对话"
					if dirty {
						label = "保存并返回"
					}
					if kit.BackButton(c, label).Clicked() {
						if dirty {
							u.savePrefs(c)
						} else {
							// 没有改动时只是离开，不写盘也不弹「设置已保存」。
							u.finishSettingsExit()
						}
					}
					if dirty {
						discard := kit.Button(c, "放弃更改", action.ButtonProps{Size: theme.Small, Variant: action.Text})
						discard.TextColor(tk.Error)
						if discard.Clicked() {
							u.settingsLeaveConfirm = true
							c.Invalidate()
						}
					}
				}
			} else {
				icon := lucide.PanelLeftClose()
				title := "收起侧栏"
				if !u.sidebarOpen {
					icon, title = lucide.PanelLeftOpen(), "展开侧栏"
				}
				if kit.ActionIcon(c, icon, small(title)).Clicked() {
					u.sidebarOpen = !u.sidebarOpen
				}
			}

			// 标题栏不再放头像:窗口左上角只保留「名字 + 本地」,减少一枚
			// 与窗口图标重复的装饰图标,也让标题与侧栏的层级关系更简单。
			mui.Row(c).Margin(0, 0, 0, space10).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Text(c, "A哒").FontSize(14).FontWeight(600).TextColor(tk.Text).SingleLine()
				kit.Tag(c, "本地", display.TagProps{Variant: display.TagBorderless, Color: display.TagGray, Size: theme.Small})
			})

			mui.Spacer(c)

			if !u.settingsPageOpen {
				if kit.ActionIcon(c, lucide.SlidersHorizontal(), small("设置 (Ctrl+,)")).Clicked() {
					u.requestOpenSettings()
				}
			}
		})
		if custom {
			u.windowControls(c, height)
		}
	})
}

// windowControls draws the minimize, maximize/restore and close buttons of a
// frameless Windows title bar. Their colors come from the current theme, so
// they stay visible in both light and dark mode.
func (u *UI) windowControls(c *mui.Context, height float32) {
	tk := theme.TokensOf(c)
	control := func(label string, icon *mui.SVG, close bool, fn func()) {
		// Onevra Shell 的 Windows 标题栏按钮:圆角工具条面,悬停时浮起;
		// 关闭仍是红色,但只染按钮本身,不再铺满整条高度。
		b := mui.ButtonBase(c).Width(36).Height(28).Radius(tk.BorderRadius).
			Margin(0, 2, 0, 2).
			Label(label).FocusRing(false).Cursor(mui.CursorPointer)
		hovered, pressed := b.Hovered(), b.Pressed()
		if hovered || pressed {
			if close {
				b.Background(mui.Hex("#C42B1C"))
			} else {
				b.Background(tk.PrimaryFillQuaternary)
			}
		}
		if pressed && !close {
			b.Background(tk.PrimaryBg)
		}
		fg := tk.Text
		if hovered {
			fg = tk.Text
			if close {
				fg = mui.Hex("#FFFFFF")
			}
		}
		b.Children(func() {
			mui.Icon(c, icon).FontSize(12).TextColor(fg)
		})
		if b.Clicked() {
			fn()
		}
	}
	controls := mui.Row(c).Height(height).Padding(0, 8, 0, 2).AlignItems(mui.Center)
	controls.Children(func() {
		if u.win != nil {
			control("最小化", lucide.Minus(), false, func() { u.win.Minimize() })
			if u.win.IsMaximized() {
				control("还原", lucide.Copy(), false, func() { u.win.Unmaximize() })
			} else {
				control("最大化", lucide.Square(), false, func() { u.win.Maximize() })
			}
			control("关闭", lucide.X(), true, func() { u.win.Close() })
			return
		}
		control("最小化", lucide.Minus(), false, func() {})
		control("最大化", lucide.Square(), false, func() {})
		control("关闭", lucide.X(), true, func() {})
	})
}

// openSettings 打开常规设置:先把已保存的偏好放回表单,并关掉其它弹窗/菜单。
func (u *UI) openSettings() {
	u.settingsTab = 0
	u.settingsQuery = ""
	u.settingsEditing = ""
	u.settingsEditErr = ""
	u.resetSettingsDraftValues()
	u.captureSettingsBaseline()
	u.showKey = false
	u.userMenu = false
	u.providerPageOpen = false
	// 主区一次只显示一页:从其它整页进入时先收掉它们，应用并退出后回到对话。
	u.memoryPage = false
	u.pluginListPage = false
	u.teamOverviewPage = false
	if u.Plugins != nil {
		u.Plugins.ClosePage()
	}
	u.settingsPageOpen = true
}

// resetSettingsDraftValues 把已保存的偏好重新装进所有设置草稿（form 与
// form 外的辅助状态），不改变当前分类或搜索词，也不写盘。
func (u *UI) resetSettingsDraftValues() {
	// 旧偏好里可能还没有 accent；先归一化再作为表单基线，避免刚打开就被误判
	// 为「有未保存修改」。保存时使用同一个归一化结果。
	saved := u.App.Prefs
	saved.Accent = design.NormalizeAccent(saved.Accent)
	saved.Skin = design.NormalizeSkin(saved.Skin)
	u.settings.ResetTo(saved)
	u.idleDraft = ""
	if m := u.App.Prefs.TurnIdleMinutes; m > 0 {
		u.idleDraft = strconv.Itoa(m)
	}
	u.resetEnvPathDraft()
	u.skillAuditOnDraft = !u.App.Prefs.SkillAuditOff
	u.skillAuditPolishOnDraft = !u.App.Prefs.SkillAuditPolishOff
	u.skillAuditHoursDraft = "168"
	if h := u.App.Prefs.SkillAuditIntervalHours; h > 0 {
		u.skillAuditHoursDraft = strconv.Itoa(h)
	}
	u.teamWatchOnDraft = !u.App.Prefs.TeamWatchOff
	u.teamWatchIdleDraft = optionalMinutesDraft(u.App.Prefs.TeamWatchIdleMinutes)
	u.teamWatchLongDraft = optionalMinutesDraft(u.App.Prefs.TeamWatchLongMinutes)
	u.teamWatchCooldownDraft = optionalMinutesDraft(u.App.Prefs.TeamWatchCooldownMinutes)
	u.teamWatchMaxDraft = optionalMinutesDraft(u.App.Prefs.TeamWatchMaxPerHour)
}

// optionalMinutesDraft 把持久化偏好转成输入草稿:0 表示跟随默认，界面留空。
func optionalMinutesDraft(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}
