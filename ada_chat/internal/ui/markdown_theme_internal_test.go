package ui

import (
	"testing"

	"ada_chat/internal/lobe/markdown"

	"ada_chat/internal/design"
)

// TestMarkdownInlineCodeChip 守住行内代码 chip 口径(深色设计稿):
// 中性抬升底(深色 #26282E)+可读强调字,不再取 PrimaryBg 彩色
// 淡底;皮肤下同样不取皮肤强调淡底,正文走 tk.Text 不压次要色。
func TestMarkdownInlineCodeChip(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tk := design.Config().Tokens(dark)
		th := markdownThemeFor(tk, markdown.MarkdownProps{Variant: markdown.Chat})
		bg, fg := design.CodeChipSurface(tk)
		if th.CodeBackground != bg || th.Code != fg {
			t.Fatalf("dark=%v 行内代码 chip = %v/%v, want %v/%v",
				dark, th.CodeBackground, th.Code, bg, fg)
		}
		if th.CodeBackground == tk.PrimaryBg {
			t.Fatalf("dark=%v 行内代码不应取 PrimaryBg 强调淡底", dark)
		}
		if th.Text != tk.Text || th.Text == tk.TextSecondary {
			t.Fatalf("dark=%v markdown 正文应走 tk.Text, got %v", dark, th.Text)
		}
		if th.CodeBlockBackground != tk.BgContainerSecondary || th.CodeBlockRadius > 6 {
			t.Fatalf("dark=%v 代码块应中性面板底+圆角≤6: %v/%v",
				dark, th.CodeBlockBackground, th.CodeBlockRadius)
		}
	}
	// 皮肤(Samaritan 深色):chip 底是皮肤中性抬升面,不是红色强调淡底;
	// 正文是皮肤 ink,不被次要色压暗。
	tk := design.ConfigForSkin(design.DefaultAccent, "samaritan").Tokens(true)
	th := markdownThemeFor(tk, markdown.MarkdownProps{Variant: markdown.Chat})
	if th.CodeBackground == tk.PrimaryBg || th.Text != tk.Text {
		t.Fatalf("皮肤下 chip/正文口径不符: bg=%v primaryBg=%v text=%v tkText=%v",
			th.CodeBackground, tk.PrimaryBg, th.Text, tk.Text)
	}
}
