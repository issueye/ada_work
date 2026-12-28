package ui

// markdown/mermaid 真保留式入口(批 E 第二轮):与 mui 版 markdownView
// 共用切分(splitMermaid)、主题映射(markdownThemeFor)与排版缓存
// (layoutMermaid),只换挂载形态——retained 子树里直接建 mygo
// markdown.View/limumygo.View,不再经 mui 描述+Custom。mui 版随
// 对话区迁移整删,本文件是终点形态。
//
// 主题:Options.Theme 在构建时按令牌定格,令牌信号变化(换肤/明暗)
// 经 DynamicOn 按令牌指针重建本段;等值帧令牌指针不变,零重跑。
// 正文变化由调用方行项目/DynamicOn 键驱动(静态文档口径);流式
// 正文走 markdownStreamRetained,源是信号不重建。

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/firede/limu/limumygo"
	limustyle "github.com/firede/limu/style"

	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/ui/rkit"
)

// markdownRetained 画一段静态 Markdown(含 mermaid 围栏切分)。
func markdownRetained(tk *ui.Signal[*theme.Tokens], src string, p markdown.MarkdownProps) {
	segs := splitMermaid(src)
	if len(segs) == 1 && segs[0].mermaid != "" {
		mermaidRetained(tk, segs[0].mermaid)
		return
	}
	if len(segs) == 1 {
		markdownSegmentRetained(tk, src, p)
		return
	}
	ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
		for _, seg := range segs {
			if seg.mermaid != "" {
				mermaidRetained(tk, seg.mermaid)
			} else if strings.TrimSpace(seg.text) != "" {
				markdownSegmentRetained(tk, seg.text, p)
			}
		}
	})
}

func markdownSegmentRetained(tk *ui.Signal[*theme.Tokens], src string, p markdown.MarkdownProps) {
	ui.DynamicOn(func() string {
		return fmt.Sprintf("%p", tk.Get())
	}, func(string) {
		tokens := tk.Peek()
		if tokens == nil {
			tokens = theme.Light()
		}
		reveal := markdownReveal(p)
		opts := &mmd.Options{
			Theme:     markdownThemeFor(tokens, p),
			Reveal:    &reveal,
			LoadImage: p.LoadImage,
		}
		if p.OnLink != nil {
			onLink := p.OnLink
			opts.OnLink = func(url string) bool { onLink(url); return true }
		}
		mmd.View(src, opts)
	})
}

// markdownStreamRetained 是流式正文:源与完成态都是信号,mygo
// markdown.Stream 内部增量揭示,不重建元素。mermaid 围栏在流式
// 期间不切分(同 mui 版口径,收尾后由静态入口切图)。
func markdownStreamRetained(tk *ui.Signal[*theme.Tokens], src *ui.Signal[string], done *ui.Signal[bool], p markdown.MarkdownProps) {
	ui.DynamicOn(func() string {
		return fmt.Sprintf("%p", tk.Get())
	}, func(string) {
		tokens := tk.Peek()
		if tokens == nil {
			tokens = theme.Light()
		}
		reveal := markdownReveal(p)
		opts := &mmd.Options{
			Theme:     markdownThemeFor(tokens, p),
			Reveal:    &reveal,
			LoadImage: p.LoadImage,
		}
		if p.OnLink != nil {
			onLink := p.OnLink
			opts.OnLink = func(url string) bool { onLink(url); return true }
		}
		mmd.Stream(src, done, opts)
	})
}

// mermaidRetained 排版并绘制一张图;宽度跟随容器 Size 信号按
// 40px 档位重排(排版有缓存),解析失败回退代码块+错误提示。
func mermaidRetained(tk *ui.Signal[*theme.Tokens], src string) {
	box := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0))
	size := box.Size()
	box.Children(func() {
		ui.DynamicOn(func() string {
			w := int(size.Get().Width)
			dark := false
			if tokens := tk.Get(); tokens != nil {
				dark = tokens.Dark
			}
			return fmt.Sprintf("%d|%v", w/40, dark)
		}, func(string) {
			width := float64(size.Peek().Width)
			if width < 120 {
				width = 640
			}
			sc, err := layoutMermaid(src, width-8)
			if err != nil {
				markdownSegmentRetained(tk, "```mermaid\n"+src+"\n```",
					markdown.MarkdownProps{Variant: markdown.Chat})
				ui.Text("图表无法解析: "+err.Error()).Style(
					s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
				return
			}
			th := limustyle.Kohu()
			if tokens := tk.Peek(); tokens != nil && tokens.Dark {
				th = limustyle.KohuDark()
			}
			limumygo.View(sc, &limumygo.Options{
				Look:  limustyle.Look{Theme: th},
				Fonts: limumygo.DefaultFonts,
			})
		})
	})
}
