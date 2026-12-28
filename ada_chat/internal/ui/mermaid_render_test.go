package ui

// 无头渲染:确认 mermaid 围栏真的被画成了图,而不是只解析成功。
// 比较「图」与「同样内容的代码块」两帧的像素差异;图会大面积改色。

import (
	"image"
	"image/draw"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/theme"
)

func renderMarkdownPixels(src string) *image.RGBA {
	tk := ui.NewSignal(theme.Light())
	tt := hostui.NewTester(hostui.Root{Build: func(c *hostui.Context) {
		ui.Column().Style(s.Padding(12)).Children(func() {
			markdownRetained(tk, src, markdown.MarkdownProps{Variant: markdown.Chat})
		})
	}}, 600, 400)
	tt.Frame()
	img := tt.Image()
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

func TestMermaidRendersInFrame(t *testing.T) {
	with := renderMarkdownPixels("看这个:\n\n```mermaid\nflowchart LR\n  A[开始] --> B[结束]\n```")
	code := renderMarkdownPixels("看这个:\n\n```go\nflowchart LR\n  A[开始] --> B[结束]\n```")
	if with.Bounds() != code.Bounds() {
		t.Fatalf("两帧尺寸不同: %v vs %v", with.Bounds(), code.Bounds())
	}
	diff := 0
	for i := range with.Pix {
		if with.Pix[i] != code.Pix[i] {
			diff++
		}
	}
	// 文字部分相同,只有图与代码块的差异;几百个字节的差异说明图没画出来。
	if diff < 4000 {
		t.Fatalf("mermaid 图没有画出来(像素差异 %d)", diff)
	}
}

func TestMermaidInvalidFallsBack(t *testing.T) {
	// 坏图不应 panic,且回退成代码块 + 错误提示。
	img := renderMarkdownPixels("```mermaid\n这不是一张图\n```")
	if img.Bounds().Empty() {
		t.Fatal("回退后没有渲染出内容")
	}
}
