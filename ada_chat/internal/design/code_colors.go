package design

// CodeColorsOf 返回由令牌映射的代码语法色(markdown CodeColors,
// 批 E 收尾从 internal/lobe/code 迁入,lobe 整删)。
// 设计稿 v2 收敛:只留靛蓝(强调档)/语义色(success/warning/error)/
// 灰阶三组,不再引入 Geekblue/Purple/Volcano 等多色相。
import (
	"github.com/egoist/mygo/style"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/syntax"

	lobetheme "ada_chat/internal/theme"
)

func CodeColorsOf(tk *lobetheme.Tokens) *mmd.CodeColors {
	cc := &mmd.CodeColors{Text: tk.Text}
	set := func(kind syntax.TokenKind, col style.Color) {
		cc.Tokens[kind] = mmd.TokenStyle{Color: col}
	}
	set(syntax.TokenKeyword, tk.Info)
	set(syntax.TokenType, tk.TextLabel)
	set(syntax.TokenFunction, tk.PrimaryText)
	set(syntax.TokenVariable, tk.Text)
	set(syntax.TokenProperty, tk.TextSecondary)
	set(syntax.TokenConstant, tk.Warning)
	set(syntax.TokenNumber, tk.Warning)
	set(syntax.TokenString, tk.Success)
	set(syntax.TokenEscape, tk.Success)
	set(syntax.TokenRegexp, tk.Success)
	set(syntax.TokenComment, tk.TextQuaternary)
	set(syntax.TokenOperator, tk.TextSecondary)
	set(syntax.TokenPunctuation, tk.TextSecondary)
	set(syntax.TokenTag, tk.Error)
	set(syntax.TokenAttribute, tk.PrimaryTextHover)
	set(syntax.TokenMeta, tk.TextSecondary)
	set(syntax.TokenHeading, tk.Text)
	set(syntax.TokenLink, tk.Link)
	set(syntax.TokenCode, tk.Text)
	set(syntax.TokenInserted, tk.Success)
	set(syntax.TokenDeleted, tk.Error)
	set(syntax.TokenInvalid, tk.Error)
	return cc
}
