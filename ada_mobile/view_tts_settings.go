package main

import (
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_mobile/internal/tts"
)

// ttsSettingsSection 在「我的」页展示聚合朗读服务配置：服务地址、中继令牌、
// 服务端引擎与音色。移动端只保留 A哒聚合服务，各厂商密钥由中继统一托管；
// 令牌留空时自动沿用中继连接令牌。文本修改在点「保存朗读设置」或下次点「朗读」时生效。

func (a *app) ttsSettingsSection() {
	settingsSection("朗读服务", "由 A哒中继服务统一提供，令牌与中继连接一致。", func() {
		cur := func() *tts.ProviderInfo {
			p := tts.ProviderByID(a.ttsProvider.Get())
			if p == nil {
				p = tts.ProviderByID(tts.DefaultTTSProvider)
			}
			return p
		}
		// 引擎选择：2 行左右排开的 44 高 Radio 胶囊。
		ui.Row().Style(s.Gap(6), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			for _, p := range tts.Providers() {
				p := p
				selected := func() bool { return a.ttsProvider.Get() == p.ID }
				ui.Row().Style(s.MinHeight(44), s.Padding(0, 12), s.Gap(4), s.Align(s.Center), s.Justify(s.Center),
					s.Radius(22), s.Cursor(s.CursorPointer),
					s.Pressed(s.Background(s.Palette.SurfacePressed))).
					Style(s.Dynamic(func() s.Attr {
						t := kit.CurrentTokens()()
						if selected() {
							return s.Of(s.Background(t.SurfaceRaised), s.TextColor(t.Accent),
								s.BorderColor(t.Accent))
						}
						return s.Of(s.Background(t.Surface), s.TextColor(t.TextMuted), s.BorderColor(t.Border))
					})).
					Role(ui.RoleRadio).Label("朗读引擎 " + p.ShortName).Checked(selected).
					OnClick(func() { a.setTTSProvider(p.ID) }).Children(func() {
					ui.Text(p.ShortName).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true))
				})
			}
		})
		ui.Text(func() string { return cur().Hint }).
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45), s.Width(s.Fill))

		ui.Text("音色").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Gap(6), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			for _, v := range cur().Voices {
				v := v
				selected := func() bool { return a.ttsVoice.Get() == v.Value }
				ui.Row().Style(s.MinHeight(44), s.Padding(0, 11), s.Align(s.Center), s.Justify(s.Center),
					s.Radius(20), s.Cursor(s.CursorPointer),
					s.Pressed(s.Background(s.Palette.SurfacePressed))).
					Style(s.Dynamic(func() s.Attr {
						t := kit.CurrentTokens()()
						if selected() {
							return s.Of(s.Background(infoSoftBg), s.TextColor(s.Palette.Accent),
								s.BorderWidth(1), s.BorderColor(infoSoftBorder))
						}
						return s.Of(s.Background(s.Transparent), s.TextColor(t.TextMuted), s.BorderWidth(1), s.BorderColor(t.Border))
					})).
					Role(ui.RoleRadio).Label("朗读音色 " + v.Label).Checked(selected).
					OnClick(func() { a.selectTTSVoice(v.Value) }).Children(func() {
					ui.Text(v.Label).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.SingleLine(true))
				})
			}
		})

		// 凭据输入：按引擎显示对应必填项。
		ui.Show(func() bool { return cur().NeedsSecret }, func() {
			ui.Text("SecretId").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			kit.TextInput(a.ttsSecretID, kit.InputOptions{
				Label: "腾讯云 SecretId", Placeholder: "AKID…", Style: []s.Attr{s.Width(s.Fill)},
			})
			ui.Text("SecretKey").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			kit.PasswordInput(a.ttsSecretKey, kit.PasswordOptions{
				InputOptions: kit.InputOptions{
					Label: "腾讯云 SecretKey", Placeholder: "输入腾讯云 SecretKey", Style: []s.Attr{s.Width(s.Fill)},
				},
				RevealLabel: "显示腾讯云 SecretKey", Reveal: kit.Override{Style: passwordRevealStyle},
			})
			ui.Text("地域（默认 ap-guangzhou 广州，一般不用改）").
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			kit.TextInput(a.ttsRegion, kit.InputOptions{
				Label: "腾讯云地域", Placeholder: "ap-guangzhou", Style: []s.Attr{s.Width(s.Fill)},
			})
		})
		isAda := cur().ID == tts.ProviderAda
		ui.Show(func() bool { return cur().NeedsKey && !cur().NeedsSecret }, func() {
			keyTitle, keyLabel, keyPlaceholder := "API Key", "朗读 API Key", "输入对应平台的 API Key"
			if isAda {
				keyTitle, keyLabel, keyPlaceholder = "中继访问令牌", "中继令牌（与连接中继相同）", "输入 A哒中继的访问令牌"
			}
			ui.Text(keyTitle).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			kit.PasswordInput(a.ttsKey, kit.PasswordOptions{
				InputOptions: kit.InputOptions{
					Label:       keyLabel,
					Placeholder: keyPlaceholder,
					Style:       []s.Attr{s.Width(s.Fill)},
				},
				RevealLabel: "显示凭据", Reveal: kit.Override{Style: passwordRevealStyle},
			})
		})
		ui.Show(func() bool { return cur().CanEditMdl }, func() {
			mdlTitle, mdlPlaceholder := "模型（可选，留空用默认）", cur().DefaultMdl
			if isAda {
				mdlTitle, mdlPlaceholder = "服务端引擎（可选，留空用服务端默认）", "edge / deepseek / stepfun / tencent"
			}
			ui.Text(mdlTitle).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			kit.TextInput(a.ttsModelName, kit.InputOptions{
				Label: "朗读模型", Placeholder: mdlPlaceholder, Style: []s.Attr{s.Width(s.Fill)},
			})
		})
		ui.Show(func() bool { return cur().CanEditURL }, func() {
			urlTitle, urlPlaceholder := "接口地址 Base URL", "https://api.siliconflow.cn/v1"
			if isAda {
				urlTitle, urlPlaceholder = "A哒聚合服务地址", "http://43.142.64.87:36100"
			}
			ui.Text(urlTitle).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			kit.TextInput(a.ttsBaseURL, kit.InputOptions{
				Label: "朗读接口地址", Placeholder: urlPlaceholder, Style: []s.Attr{s.Width(s.Fill)},
			})
		})
		ui.Show(func() bool { return cur().CanEditVox }, func() {
			ui.Text("音色 ID（点上方音色自动填入，也可直接手输修改）").
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			// 自定义输入写回 voice 信号：选中推荐音色时此处显示当前值，改后优先作为 voice 用。
			kit.TextInput(a.ttsVoice, kit.InputOptions{
				Label: "自定义音色", Placeholder: "例如 zh-CN-XiaoxiaoNeural 或接口 voice 名", Style: []s.Attr{s.Width(s.Fill)},
			})
		})

		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			kit.Button("保存朗读设置", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style: primaryStyle(s.MinHeight(46), s.Padding(0, 18)),
			}}).OnClick(a.saveTTSSettings)
			ui.Text(func() string { return "当前：" + cur().Name }).
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
		})
	})
}
