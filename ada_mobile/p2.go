package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/egoist/mygo"
)

// 本文件是移动端 UI 评审 P2 的核心逻辑：图片预览缩放/保存、房间号打码、
// 44 触控的搜索清空叉、地址输入键盘、首次引导与隐藏入口提示。
// 视图接线在各 view_*.go。原则与 P0/P1 一致：弹窗深度 ≤1、触控 ≥44、
// 图标一律 SVG（lucide）。

// ---- 工具图片：位图 + 原始字节（保存用） ----

// toolImage 是工具结果里的一张图片：bmp 供展示，data/mime 是服务端给的
// 原始字节，预览里「保存图片」按原格式落盘，不做转码丢画质。
type toolImage struct {
	bmp  *ui.Bitmap
	data []byte
	mime string // image/png 等；未知时按 data 嗅探
}

// imageExt 按 mime 给保存文件扩展名；未知格式退回 .img 仍可保存原字节。
func imageExt(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	default:
		return ".img"
	}
}

// saveImageCopy 把已写好的临时文件交给系统保存选择器（手机上是系统文件
// 选择器，桌面是另存为对话框）。变量形式便于测试注入替身，避免无窗口时
// 真的弹系统对话框。
var saveImageCopy = func(path, name string) (string, error) {
	return mygo.Dialog.SaveCopy(path, name)
}

const (
	previewMinScale = 1.0
	previewMaxScale = 4.0
)

// clampPreviewScale 把缩放倍数钳在 [1, 4]：小于 1 没有意义（已是适屏），
// 大于 4 只剩像素块。
func clampPreviewScale(v float32) float32 {
	if v < previewMinScale {
		return previewMinScale
	}
	if v > previewMaxScale {
		return previewMaxScale
	}
	return v
}

// zoomPreview 按倍率缩放预览（按钮与双指捏合共用）；回到 1 倍时同时
// 把拖动偏移归零，避免图片停在偏心位置。
func (a *app) zoomPreview(factor float32) {
	next := clampPreviewScale(a.previewScale.Peek() * factor)
	a.previewScale.Set(next)
	if next <= previewMinScale {
		a.previewOffset.Set(ui.Point{})
	}
}

// resetPreviewZoom 回到适屏大小并居中。
func (a *app) resetPreviewZoom() {
	a.previewScale.Set(previewMinScale)
	a.previewOffset.Set(ui.Point{})
}

// savePreviewImage 把当前预览图按原始字节保存：先写临时文件，再交系统
// 保存选择器让用户选位置。没有原始字节或平台不支持时明示，不做假成功。
func (a *app) savePreviewImage() {
	img := a.preview.Peek()
	if img == nil || len(img.data) == 0 {
		a.toast("此图片没有可保存的原始数据")
		return
	}
	if a.previewSaving.Peek() {
		return
	}
	a.previewSaving.Set(true)
	data := append([]byte(nil), img.data...)
	ext := imageExt(img.mime)
	go func() {
		name := "ada-image-" + time.Now().Format("20060102-150405") + ext
		tmp := filepath.Join(os.TempDir(), name)
		err := os.WriteFile(tmp, data, 0o600)
		var saved string
		if err == nil {
			saved, err = saveImageCopy(tmp, name)
			_ = os.Remove(tmp)
		}
		a.postRun(func() {
			a.previewSaving.Set(false)
			switch {
			case errors.Is(err, errors.ErrUnsupported):
				a.toast("当前平台不支持保存图片")
			case err != nil:
				a.toast("保存图片失败")
			case saved == "":
				// 用户在系统选择器里取消，不打扰。
			default:
				a.toast("已保存图片")
			}
		})
	}()
}

// ---- 房间号打码 ----

// maskedRoom 是房间号的展示文案：默认打码（房间号是配对凭据的一部分，
// 不该常驻在状态条/抽屉里被旁人看到），点按眼睛后才显示原文。
func maskedRoom(room string, revealed bool) string {
	room = strings.TrimSpace(room)
	if room == "" {
		return ""
	}
	if revealed {
		return room
	}
	return "••••"
}

// roomRevealedFor 表示某客户端的房间号当前是否已点按显示。
func (a *app) roomRevealedFor(botID string) bool {
	return a.roomRevealed.Get()[botID]
}

// toggleRoomRevealed 切换某客户端房间号的打码/显示（只影响展示，不落盘，
// 重启后恢复默认打码）。
func (a *app) toggleRoomRevealed(botID string) {
	cur := a.roomRevealed.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	if next[botID] {
		delete(next, botID)
	} else {
		next[botID] = true
	}
	a.roomRevealed.Set(next)
}

// roomEyeButton 是房间号旁的 44×44 显示/隐藏按钮（SVG 眼睛图标）。
func (a *app) roomEyeButton(botID string) {
	revealed := func() bool { return a.roomRevealedFor(botID) }
	ui.Box().Style(s.Size(44, 44), s.Radius(12), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Role(ui.RoleButton).Label(func() string {
		if revealed() {
			return "隐藏房间号"
		}
		return "显示房间号"
	}).OnClick(func() { a.toggleRoomRevealed(botID) }).Children(func() {
		ui.Icon(func() *ui.SVG {
			if revealed() {
				return lucide.EyeOff()
			}
			return lucide.Eye()
		}).Style(s.Size(17), s.TextColor(s.Palette.TextMuted))
	})
}

// ---- 搜索框（清空叉 44×44） ----

// searchField 是带清空叉的搜索输入。UIArc 的 SearchInput 清空叉只有
// 24+HitSlop(4)≈32 DIP 且没有放大入口，故自绘外壳：搜索图标 + 输入 +
// 44×44 清空按钮，触控达标且不叠弹窗。
func searchField(query *ui.Signal[string], label, placeholder, clearLabel string) {
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 2, 0, 12), s.Gap(6),
		s.Align(s.Center), s.Radius(12), s.BorderWidth(1),
		s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Icon(lucide.Search()).Style(s.Size(15), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		ed := ui.TextInputBase(query)
		ed.Label(label)
		ed.Placeholder(placeholder)
		ed.Keyboard(ui.KeyboardSearch)
		ed.BaseStyle(s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(0, 2),
			s.BorderWidth(0), s.FontSize(14), s.Cursor(s.CursorText)))
		ed.Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(s.Transparent), s.TextColor(s.Palette.Text),
				s.PlaceholderColor(s.Palette.TextMuted))
		}))
		ui.Show(func() bool { return query.Get() != "" }, func() {
			ui.Box().Style(s.Size(44, 44), s.Radius(10), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label(clearLabel).
				OnClick(func() { query.Set("") }).Children(func() {
				ui.Icon(lucide.X()).Style(s.Size(15), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

// ---- 地址输入键盘 ----

// urlKeyboard 给地址类输入（服务器/中继地址）套 URL 键盘并关纠错与自动
// 大写：地址里的点、冒号、连字符不该被输入法改写。
func urlKeyboard(in *ui.TextInputElement) *ui.TextInputElement {
	return in.Keyboard(ui.KeyboardURL).Autocorrect(false).Capitalize(ui.CapitalizeNone)
}

// plainKeyboard 给标识类输入（房间号）关纠错与自动大写，保留默认键盘
// 以便输入中文房间名。
func plainKeyboard(in *ui.TextInputElement) *ui.TextInputElement {
	return in.Autocorrect(false).Capitalize(ui.CapitalizeNone)
}

// ---- 首次引导与隐藏入口提示 ----

// dismissGuide 收起首次引导并落盘，之后不再出现。
func (a *app) dismissGuide() {
	a.guideSeen.Set(true)
	a.saveConfig()
}

// dismissHint 收起隐藏入口首次提示并落盘。
func (a *app) dismissHint() {
	a.hintSeen.Set(true)
	a.saveConfig()
}

// guideCard 是首次打开时的一步式引导：只讲一步（电脑端开 RPC 连接 →
// 填地址令牌），一个主按钮直达填写处，不做多步向导、不叠弹窗。
func (a *app) guideCard() {
	ui.Show(func() bool {
		return !a.guideSeen.Get() && a.status.Get() != statusConnected
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(8), s.Radius(14),
			s.Background(infoSoftBg), s.BorderWidth(1), s.BorderColor(infoSoftBorder)).Children(func() {
			ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Icon(lucide.Lightbulb()).Style(s.Size(16), s.TextColor(s.Palette.Accent), s.Shrink(0))
				ui.Text("第一次使用，只需一步").Style(s.FontSize(13.5), s.FontWeight(s.Bold))
			})
			ui.Text("在电脑端打开「RPC 连接」插件开启连接，再把地址与令牌填到这里，即可看到机器人与会话。").
				Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.5))
			ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				guideButton("去填写连接", true, func() {
					a.dismissGuide()
					a.screen.Set(int(screenMe))
				})
				guideButton("知道了", false, a.dismissGuide)
			})
		})
	})
}

// hintBar 是隐藏入口的首次提示：长按会话菜单与左上角客户端抽屉都不是
// 一眼可见的入口，连上后在首页提示一次，点「知道了」后不再出现。
func (a *app) hintBar() {
	ui.Show(func() bool {
		return !a.hintSeen.Get() && a.status.Get() == statusConnected && len(a.sessions.Get()) > 0
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(6, 6, 6, 12), s.Gap(7), s.Align(s.Center),
			s.Radius(12), s.Background(infoSoftBg), s.BorderWidth(1), s.BorderColor(infoSoftBorder)).Children(func() {
			ui.Icon(lucide.Hand()).Style(s.Size(15), s.TextColor(s.Palette.Accent), s.Shrink(0))
			ui.Text("小提示：长按会话有更多操作，左上角菜单可切换客户端。").
				Style(s.FontSize(12), s.LineHeight(1.4), s.Grow(1), s.MinWidth(0))
			ui.Box().Style(s.MinWidth(44), s.MinHeight(44), s.Padding(0, 8), s.Radius(10), s.Shrink(0),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label("知道了，不再提示").OnClick(a.dismissHint).Children(func() {
				ui.Text("知道了").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
			})
		})
	})
}

// guideButton 是引导卡里的 44 高按钮（主/次两档）。
func guideButton(label string, primary bool, onClick func()) {
	box := ui.Box().Style(s.Grow(1), s.MinHeight(44), s.Padding(0, 12), s.Radius(12),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
		Role(ui.RoleButton).Label(label).OnClick(onClick)
	if primary {
		box.Style(primaryStyle()...)
	} else {
		box.Style(s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed)))
	}
	box.Children(func() {
		style := s.Of(s.FontSize(13), s.FontWeight(s.Semibold))
		if primary {
			style = s.Of(style, s.TextColor(s.Palette.AccentText))
		} else {
			style = s.Of(style, s.TextColor(s.Palette.Text))
		}
		ui.Text(label).Style(style)
	})
}

// previewZoomLabel 是预览缩放百分比文案。
func previewZoomLabel(scale float32) string {
	return fmt.Sprintf("%d%%", int(scale*100+0.5))
}
