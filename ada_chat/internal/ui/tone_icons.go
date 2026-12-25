package ui

// 用户头像与插件图标统一成一种语言:圆角方块 + 主色 14% 淡底 + 主色线形图标,
// 与侧栏机器人头像、顶部工具图标同源。替代 lobe-mygo display.Avatar 的名字哈希
// 渐变/彩球:那种彩虹色块与宿主无彩色(或单主色)的基调割裂,而且同一插件
// 在不同主题下仍是随机渐变色。

import (
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/design"
)

// tonedIcon 画一枚主色淡底的圆角图标;尺寸与 botAvatar 的半径(size/4)一致。
func tonedIcon(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, size float32) {
	mui.Row(c).Size(size, size).Shrink(0).Radius(size / 4).Center().
		Background(design.AccentSurface(tk)).Children(func() {
		mui.Icon(c, icon).FontSize(size * 0.55).TextColor(tk.PrimaryText)
	})
}

// userAvatar 是用户自己的图标:统一的主色人像,不再用名字哈希生成的彩色球。
func userAvatar(c *mui.Context, tk *theme.Tokens, size float32) {
	tonedIcon(c, tk, lucide.UserRound(), size)
}

// pluginGlyphs 为已知内置插件配一枚语义图标;未登记的第三方插件回落到拼图。
// 键是 plugin.json 的 id;只影响展示,不参与插件契约。
var pluginGlyphs = map[string]*mui.SVG{
	"todo-panel":      lucide.ListTodo(),
	"bus-panel":       lucide.Network(),
	"review-panel":    lucide.ClipboardCheck(),
	"review-row":      lucide.Sparkles(),
	"schedule-helper": lucide.CalendarClock(),
	"ask-helper":      lucide.MessageCircleQuestion(),
	"mcp-client":      lucide.Plug(),
	"session-stats":   lucide.ChartColumn(),
	"pty-console":     lucide.Terminal(),
	"computer-use":    lucide.Monitor(),
	"process-manager": lucide.Cpu(),
	"index-panel":     lucide.FolderSearch(),
	"watch-panel":     lucide.Eye(),
	"watch-policy":    lucide.Eye(),
	"rpc-link":        lucide.Smartphone(),
	"pet-buddy":       lucide.Cat(),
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
