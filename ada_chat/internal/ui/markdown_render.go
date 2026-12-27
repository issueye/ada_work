package ui

// markdown_render.go 是聊天 Markdown 的本地渲染入口。
//
// 为什么不直接调用 lobe-mygo/pkg/markdown.Markdown:
// 上游把 mmd.Options(含 Theme 指针)缓存进 ui.Local 的私有 view;在真实会话
// (注入上下文 + 回答完成,视图从 messageBody 切到 finalText)里曾出现缓存
// set=true 但 Theme 仍为 nil,随后在 o.Theme.FontSize 处 panic。这里保留同样的
// Lobe 字体标尺、代码块和 Onevra 色彩映射,但每帧构造独立的 mmd.Options 交给
// MyGo 官方 markdown.View/Stream,不再跨帧解引用可能为空的 Theme 指针。

import (
	"strings"
	"time"
	"unicode/utf8"

	"ada_chat/internal/design"
	"ada_chat/internal/lobe/markdown"
	ltheme "ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	mmd "github.com/egoist/mygo/ui/markdown"
)

type markdownScale struct {
	fontSize, headerMultiple, marginMultiple, lineHeight float32
}

func markdownScaleOf(p markdown.MarkdownProps) markdownScale {
	s := markdownScale{16, 1, 2, 1.8}
	if p.Variant == markdown.Chat {
		s = markdownScale{14, 0.25, 1, 1.6}
	}
	set := func(v *float32, o float32) {
		if o > 0 {
			*v = o
		}
	}
	set(&s.fontSize, p.FontSize)
	set(&s.headerMultiple, p.HeaderMultiple)
	set(&s.marginMultiple, p.MarginMultiple)
	set(&s.lineHeight, p.LineHeight)
	return s
}

// markdownThemeFor 复刻 lobe-mygo 的 Chat/Default 字阶,颜色全部取宿主当前
// Onevra/Lobe 映射令牌;因此 Markdown 的正文、引用、表格、链接与代码块也跟随
// 暖白/暖炭主题和所选强调色。
func markdownThemeFor(tk *ltheme.Tokens, p markdown.MarkdownProps) *mmd.Theme {
	s := markdownScaleOf(p)
	// 行内代码 chip 走中性抬升底+可读强调字(深色 #26282E+浅靛蓝),
	// 不取 PrimaryBg:强调色淡底在皮肤/浅色强调下是刺眼的彩色浅块。
	// 上游主题无 chip 边框/圆角字段(圆角固定约 3px),靠底色与
	// 内边距成 chip,发丝边框待上游字段。
	chipBg, chipFg := design.CodeChipSurface(tk)
	th := &mmd.Theme{
		FontSize:          s.fontSize,
		CodeFont:          "monospace",
		LineHeight:        s.lineHeight,
		Text:              tk.Text,
		Muted:             tk.TextSecondary,
		Link:              tk.InfoText,
		Strong:            tk.TextHeading,
		StrongWeight:      600,
		Code:              chipFg,
		CodeBackground:    chipBg,
		CodeSize:          0.875,
		InlineCodePadding: 0.32,
		// 代码块同样中性面板底+发丝边框,圆角上限 6,不走上游
		// 正文色 alpha 浅洗底。
		CodeBlockBackground: tk.BgContainerSecondary,
		CodeBlockBorder:     tk.Border,
		CodeBlockRadius:     6,
		BlockSpacing:        s.marginMultiple * 0.5,
		ItemSpacing:         s.marginMultiple * 0.33,
		QuoteBar:            tk.Border,
		QuoteText:           tk.TextSecondary,
		QuoteBarWidth:       4,
		Alerts:              [5]mui.Color{tk.InfoText, tk.Success, tk.Purple, tk.Warning, tk.Error},
		Rule:                tk.Border,
		TableBorder:         tk.BorderSecondary,
		TableHeader:         tk.PrimaryFillQuaternary,
		TableCellPadding:    [2]float32{1, 0.75},
		Checkbox:            tk.PrimaryText,
	}
	grow := [6]float32{1.5, 1, 0.5, 0.25, 0, 0}
	for i := range th.Headings {
		size := 1 + grow[i]*s.headerMultiple
		room := max(s.headerMultiple*s.marginMultiple*0.4*size, 1)
		th.Headings[i] = mmd.HeadingStyle{Size: size, Weight: 700, Color: tk.Text, Top: room, Bottom: room}
	}
	return th
}

func markdownReveal(p markdown.MarkdownProps) mmd.Reveal {
	r := mmd.Reveal{Unit: mmd.ByCharacter, CatchUp: 120 * time.Millisecond, Fade: 300 * time.Millisecond}
	switch p.Smoothing {
	case markdown.Realtime:
		r.CatchUp = 40 * time.Millisecond
	case markdown.Silky:
		r.CatchUp = 170 * time.Millisecond
	}
	if p.Granularity == markdown.ByWord {
		r.Unit = mmd.ByWord
	}
	return r
}

func markdownSingleLine(src string) bool {
	src = strings.TrimRight(src, "\n")
	return !strings.Contains(src, "\n") && utf8.RuneCountInString(src) <= 32
}

// renderMarkdown 以 Lobe 的排版比例和代码块渲染器绘制一段普通 Markdown。
// Options 每帧新建并转义到堆上,由 MyGo markdown 的内部状态持有;不读取任何
// 跨帧可变的 Theme 指针,从结构上消除了上游空指针崩溃。
func renderMarkdown(c *mui.Context, src string, p markdown.MarkdownProps) mui.Element {
	tk := ltheme.TokensOf(c)
	if tk == nil {
		tk = ltheme.Light()
	}
	size := markdownScaleOf(p).fontSize * 0.85
	full := p.FullFeaturedCodeBlock
	reveal := markdownReveal(p)
	opts := &mmd.Options{
		Theme:     markdownThemeFor(tk, p),
		Reveal:    &reveal,
		LoadImage: p.LoadImage,
	}
	if p.OnLink != nil {
		onLink := p.OnLink
		opts.OnLink = func(url string) bool { onLink(url); return true }
	}
	// 代码块走 beta 默认渲染(自带复制按钮);单行片段口径保留在
	// code.Snippet 供工具卡等直接调用点。
	_ = full
	_ = size
	var md mui.Element
	mui.Column(c).AlignSelf(mui.Stretch).Children(func() {
		key := "md"
		if p.Animated {
			key = "md-stream"
		}
		md = mui.Custom(c, key, func() {
			if p.Animated {
				mmd.Stream(src, true, opts)
			} else {
				mmd.View(src, opts)
			}
		})
	})
	return md
}
