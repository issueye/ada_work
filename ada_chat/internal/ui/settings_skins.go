package ui

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	sk "ada_chat/internal/skins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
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

// skinControl 是「外观与输入 → 界面皮肤」真保留式:把 Bowel 的
// 皮肤库缩成可扫读的预览卡片。每张卡用该包真实的
// paper/card/ink/accent 画迷你配色,选中项主色描边与勾选。
// 独立窗点选即立即写盘应用(flush);内嵌页先改草稿。默认
// Onevra 卡沿用草稿所选主色调色值。
func (br *settingsBridge) skinControl(u *UI) {
	tk := br.Tk
	catalog := design.SkinCatalog()
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(spaceMD)).Children(func() {
			for _, info := range catalog {
				info := info
				selected := func() bool {
					v := br.snap()
					return v != nil && design.NormalizeSkin(v.Skin) == info.ID
				}
				tip := info.Name
				if info.Note != "" {
					tip += " · " + info.Note
				}
				card := rkit.FocusRing(ui.ButtonBase()).Label(info.Name).Tooltip(tip).
					Role(ui.RoleRadio)
				ui.Effect(func() { card.Checked(selected()) })
				card.
					OnClick(func() {
						u.settings.Values.Skin = info.ID
						br.inv()
					}).Style(
					s.Width(118), s.Padding(0), s.Overflow(s.Clip),
					s.Direction(s.Vertical), s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						edge, width := design.ControlBorder(t), float32(1)
						if selected() {
							edge, width = t.PrimaryText, 2
						}
						return s.Of(s.Radius(t.BorderRadius),
							s.Background(t.BgContainer),
							s.BorderWidth(style.Pad(width)),
							s.BorderColor(edge), s.BorderStyle(s.Solid),
							s.Hover(s.BorderColor(t.PrimaryText),
								s.Background(t.FillTertiary)))
					}),
				).Children(func() {
					// 顶部色纸:真实的包背景、卡片小样、墨色竖线与强调色。
					ui.Row().Style(s.Width(s.Fill), s.Height(42),
						s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceMD),
						s.Dynamic(func() s.Attr {
							v := br.snap()
							paper, _, _, _ := skinTilePreview(info,
								v.Accent, v.Theme, v.SystemDark)
							return s.Background(s.Hex(paper))
						})).Children(func() {
						ui.Box().Style(s.Width(12), s.Height(12), s.Radius(6),
							s.Dynamic(func() s.Attr {
								v := br.snap()
								_, _, _, accent := skinTilePreview(info,
									v.Accent, v.Theme, v.SystemDark)
								return s.Background(s.Hex(accent))
							}))
						ui.Box().Style(s.Width(26), s.Height(17),
							s.Radius(3*info.Round),
							s.Dynamic(func() s.Attr {
								v := br.snap()
								_, card, ink, _ := skinTilePreview(info,
									v.Accent, v.Theme, v.SystemDark)
								return s.Of(s.Background(s.Hex(card)),
									s.BorderWidth(style.Pad(1)),
									s.BorderColor(s.Hex(ink).Alpha(0.22)),
									s.BorderStyle(s.Solid))
							}))
						ui.Box().Style(s.Width(3), s.Height(17), s.Radius(1.5),
							s.Dynamic(func() s.Attr {
								v := br.snap()
								_, _, ink, _ := skinTilePreview(info,
									v.Accent, v.Theme, v.SystemDark)
								return s.Background(s.Hex(ink))
							}))
					})
					ui.Row().Style(s.Width(s.Fill), s.PaddingX(spaceLG),
						s.PaddingY(spaceMD), s.Gap(spaceSM),
						s.Align(s.Center)).Children(func() {
						ui.Text(info.Name).Style(s.FontSize(fontCaption),
							s.FontWeight(s.Weight(500)), s.SingleLine(true),
							s.Grow(1), s.MinWidth(0),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.Text
							}))
						ui.DynamicOn(func() string {
							if selected() {
								return "check"
							}
							return info.Mode
						}, func(mode string) {
							switch mode {
							case "check":
								ui.Icon(lucide.Check()).Style(
									s.Width(13), s.Height(13), s.NoShrink(true),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color {
										return t.PrimaryText
									}))
							case "dark":
								ui.Text("暗").Style(s.FontSize(fontCaption),
									s.NoShrink(true),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color {
										return t.TextTertiary
									}))
							case "light":
								ui.Text("浅").Style(s.FontSize(fontCaption),
									s.NoShrink(true),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color {
										return t.TextTertiary
									}))
							}
						})
					})
				})
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(spaceMD),
			s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				v := br.snap()
				if v == nil {
					return ""
				}
				info, ok := design.SkinInfoOf(design.NormalizeSkin(v.Skin))
				if !ok {
					return ""
				}
				desc := info.Note
				if info.Mode == "dark" {
					desc += " · 固定暗色外观"
				} else if info.Mode == "light" {
					desc += " · 固定浅色外观"
				}
				if info.ID != sk.DefaultID {
					desc += " · 强调色由皮肤决定"
				}
				return desc
			}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			rkit.Button(tk, "恢复默认外观", rkit.BtnGhost, func() {
				f := u.settings
				f.Values.Skin = sk.DefaultID
				f.Values.Accent = design.DefaultAccent
				f.Values.Theme = ""
				br.inv()
			})
		})
	})
}
