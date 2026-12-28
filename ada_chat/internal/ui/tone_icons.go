package ui

// 用户头像与插件图标统一成细线图标,无色块底衬(去 AI 味)。

import (
	"strings"

	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"

	"github.com/Cyenoch/mygoicons/lucide"
)

// tonedIcon 画细线图标,无色块底衬(去 AI 味)。
func tonedIcon(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, size float32) {
	mui.Row(c).Size(size, size).Shrink(0).Center().Children(func() {
		mui.Icon(c, icon).FontSize(size * 0.72).TextColor(tk.TextSecondary)
	})
}

var pluginGlyphs = map[string]*mui.SVG{
	"todo-panel":       lucide.ListTodo(),
	"bus-panel":        lucide.Network(),
	"review-panel":     lucide.ClipboardCheck(),
	"review-row":       lucide.Sparkles(),
	"schedule-helper":  lucide.CalendarClock(),
	"ask-helper":       lucide.MessageCircleQuestion(),
	"mcp-client":       lucide.Plug(),
	"session-stats":    lucide.ChartColumn(),
	"pty-console":      lucide.Terminal(),
	"computer-use":     lucide.Monitor(),
	"process-manager":  lucide.CPU(),
	"index-panel":      lucide.FolderSearch(),
	"reasoning-budget": lucide.Eye(),
	"rpc-link":         lucide.Smartphone(),
	"pet-buddy":        lucide.Cat(),
}

// pluginGlyph 返回插件的展示图标;大小写/前缀差异统一归一。
func pluginGlyph(id, name string) *mui.SVG {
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
