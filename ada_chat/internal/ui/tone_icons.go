package ui

// 用户头像与插件图标统一成细线图标,无色块底衬(去 AI 味)。

import (
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

var pluginGlyphs = map[string]*ui.SVG{
	"todo-panel":       lucide.ListTodo(),
	"bus-panel":        lucide.Network(),
	"review-panel":     lucide.ClipboardCheck(),
	"review-row":       lucide.Sparkles(),
	"schedule-helper":  lucide.CalendarClock(),
	"ask-helper":       lucide.MessageCircleQuestion(),
	"a2ui-helper":      lucide.LayoutDashboard(),
	"mcp-client":       lucide.Plug(),
	"session-stats":    lucide.ChartColumn(),
	"pty-console":      lucide.Terminal(),
	"computer-use":     lucide.Monitor(),
	"process-manager":  lucide.CPU(),
	"index-panel":      lucide.FolderSearch(),
	"reasoning-budget": lucide.Eye(),
	"robot-dispatch":   lucide.Split(),
	"robot-tool-face":  lucide.Layers(),
	"completion-audit": lucide.ListChecks(),
	"tool-discipline":  lucide.ScrollText(),
	"turn-budget":      lucide.Gauge(),
	"validation-guide": lucide.FlaskConical(),
	"tool-exposure":    lucide.ListFilter(),
	"rpc-link":         lucide.Smartphone(),
	"pet-buddy":        lucide.Cat(),
}

// pluginGlyph 返回插件的展示图标;大小写/前缀差异统一归一。
func pluginGlyph(id, name string) *ui.SVG {
	key := strings.ToLower(strings.TrimSpace(id))
	if g, ok := pluginGlyphs[key]; ok {
		return g
	}
	// 少数宿主只给了显示名;按名字回退一次,再不行用拼图。
	for k, g := range pluginGlyphs {
		if k == strings.ToLower(strings.TrimSpace(name)) {
			return g
		}
	}
	return lucide.Puzzle()
}

// rowPluginGlyph 返回列表行图标:有登记图标的插件(含机器人侧
// 三插件,此前登记了却无行使用)用登记图标,其余回退来源图标。
func rowPluginGlyph(r pluginRow) *ui.SVG {
	if g, ok := pluginGlyphs[strings.ToLower(strings.TrimSpace(r.ID))]; ok {
		return g
	}
	return sourceIcon(r.Source)
}

// tonedIconRetained/botAvatarRetained 是细线图标头像的 retained
// 形态(无色块底衬)。
func tonedIconRetained(tk *ui.Signal[*theme.Tokens], icon *ui.SVG, size float32) {
	ui.Row().Style(s.Width(size), s.Height(size), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Icon(icon).Style(s.Width(size*0.72), s.Height(size*0.72), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	})
}

func botAvatarRetained(tk *ui.Signal[*theme.Tokens], icon, color string, size float32) {
	ui.Row().Style(s.Width(size), s.Height(size), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Icon(botGlyphSVG(icon)).Style(
			s.Width(size*0.72), s.Height(size*0.72), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if t == nil {
					t = theme.Light()
				}
				return s.TextColor(botAccentColor(t, color))
			}))
	})
}
