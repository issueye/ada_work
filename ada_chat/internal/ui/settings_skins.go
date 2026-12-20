package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	sk "ada_chat/internal/skins"
	"ada_chat/internal/ui/kit"
)

// previewAppearanceDark 按草稿里的明暗选择预判预览模式；「跟随系统」才使用
// 本帧 SetTheme 前记录的系统明暗。不能拿当前生效的 tk.Dark：若正在看固定
// 暗色皮肤，默认 Onevra 或双色包切回后本来应按用户的 Theme 选择显示浅色。
func previewAppearanceDark(themeChoice string, systemDark bool) bool {
	switch themeChoice {
	case "light":
		return false
	case "dark":
		return true
	default:
		return systemDark
	}
}

// skinTilePreview 返回一张皮肤卡的 paper/card/ink/accent 预览色。默认
// Onevra 的主色点是草稿里用户选择的 Accent，而不是当前 Bowel 皮肤自带的
// 原始强调色；否则切回 Onevra 后实际颜色会与卡片预览不一致。
func skinTilePreview(info design.SkinInfo, accent, themeChoice string, systemDark bool) (paper, card, ink, accentHex string) {
	dark := previewAppearanceDark(themeChoice, systemDark)
	paper, card, ink, accentHex = design.SkinPreviewHex(info.ID, dark)
	if info.ID == sk.DefaultID {
		accentHex = design.AccentHex(design.NormalizeAccent(accent), dark)
	}
	return
}

// skinPicker 是「外观与输入 → 界面皮肤」：把 Bowel 的皮肤库缩成可扫读的
// 预览卡片。每张卡用该包真实的 paper/card/ink/accent 画迷你配色，选中项用
// 主色描边与勾选（RadioBase 暴露 selected 语义给读屏）。独立窗点选即立即
// 写盘应用；旧内嵌页仍先改表单草稿，保存并返回后生效。默认 Onevra 卡
// 沿用草稿所选主色调色值。
func (u *UI) skinPicker(c *mui.Context, tk *theme.Tokens, f *form.Form[app.Prefs]) {
	catalog := design.SkinCatalog()
	current := design.NormalizeSkin(f.Values.Skin)
	mui.Column(c).FillWidth().Gap(spaceMD).Children(func() {
		mui.Row(c).FillWidth().Wrap().Gap(spaceMD).Children(func() {
			for _, info := range catalog {
				info := info
				selected := current == info.ID
				paper, card, ink, accent := skinTilePreview(info, f.Values.Accent, f.Values.Theme, u.systemDark)
				edge := design.ControlBorder(tk)
				b := mui.RadioBase(c.Key("skin-"+info.ID), &f.Values.Skin, info.ID).
					Width(118).Column().Padding(0).Clip().Radius(tk.BorderRadius).
					Border(1, edge).Background(tk.BgContainer).Cursor(mui.CursorPointer)
				b.Label(info.Name)
				if selected {
					b.Border(2, tk.PrimaryText)
				} else if b.Hovered() {
					b.Border(1, tk.PrimaryText).Background(tk.PrimaryFillQuaternary)
				}
				b.Children(func() {
					// 顶部色纸：真实的包背景、卡片小样、墨色竖线与原始强调色。
					mui.Row(c).FillWidth().Height(42).AlignItems(mui.Center).Justify(mui.Center).
						Gap(spaceMD).Background(mui.Hex(paper)).Children(func() {
						mui.Box(c).Size(12, 12).Radius(6).Background(mui.Hex(accent))
						mui.Box(c).Size(26, 17).Radius(3*info.Round).Background(mui.Hex(card)).
							Border(1, mui.Hex(ink).Alpha(0.22))
						mui.Box(c).Size(3, 17).Radius(1.5).Background(mui.Hex(ink))
					})
					mui.Row(c).FillWidth().PaddingX(spaceLG).PaddingY(spaceMD).Gap(spaceSM).
						AlignItems(mui.Center).Children(func() {
						mui.Text(c, info.Name).FontSize(fontCaption).FontWeight(500).TextColor(tk.Text).
							SingleLine().Grow(1).Basis(0).MinWidth(0)
						if selected {
							mui.Icon(c, lucide.Check()).FontSize(13).TextColor(tk.PrimaryText).Shrink(0)
						} else if info.Mode == "dark" {
							mui.Text(c, "暗").FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
						} else if info.Mode == "light" {
							mui.Text(c, "浅").FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
						}
					})
				})
				tip := info.Name
				if info.Note != "" {
					tip += " · " + info.Note
				}
				kit.Tooltip(c, b, tip, overlay.TooltipProps{})
			}
		})
		if info, ok := design.SkinInfoOf(current); ok {
			desc := info.Note
			if info.Mode == "dark" {
				desc += " · 固定暗色外观"
			} else if info.Mode == "light" {
				desc += " · 固定浅色外观"
			}
			if info.ID != sk.DefaultID {
				desc += " · 强调色由皮肤决定"
			}
			mui.Row(c).FillWidth().Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary).
					Grow(1).Basis(0).MinWidth(0)
				// 一键还原为 A哒原生 Onevra：独立窗立即写盘生效；旧内嵌页
				// 只改外观草稿。两种形态都保留 Enter 发送等非外观偏好。
				if kit.Button(c, "恢复默认外观", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
					f.Values.Skin = sk.DefaultID
					f.Values.Accent = design.DefaultAccent
					f.Values.Theme = ""
					c.Invalidate()
				}
			})
		}
	})
}
