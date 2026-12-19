package ui

import (
	"testing"

	"github.com/lobehub/lobe-mygo/pkg/markdown"

	"ada_chat/internal/design"
)

// TestMarkdownInlineCodeUsesAccentSurface 守住行内代码底色跟随主色淡底,
// 不再回退到会压深成中性灰的 FillSecondary;明暗两种模式都要一致。
func TestMarkdownInlineCodeUsesAccentSurface(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tk := design.Config().Tokens(dark)
		th := markdownThemeFor(tk, markdown.MarkdownProps{Variant: markdown.Chat})
		if th.CodeBackground != tk.PrimaryBg {
			t.Fatalf("dark=%v 行内代码底色 = %+v, want 主色淡底 %+v", dark, th.CodeBackground, tk.PrimaryBg)
		}
		if th.CodeBackground == tk.FillSecondary {
			t.Fatalf("dark=%v 行内代码不应再取中性灰 FillSecondary", dark)
		}
	}
}
