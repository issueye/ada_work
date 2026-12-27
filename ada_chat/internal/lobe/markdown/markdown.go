// Package markdown 是 lobe-mygo markdown 的替代:描述结构保留,
// 渲染走 beta ui/markdown(经 mui.Custom 挂载,流式 Stream)。
package markdown

import (
	"ada_chat/internal/mui"

	mmd "github.com/egoist/mygo/ui/markdown"
)

type Variant int

const (
	Default Variant = iota
	Chat
)

type Smoothing int

const (
	Smooth Smoothing = iota
	Realtime
	Silky
)

type Granularity int

const (
	ByCharacter Granularity = iota
	ByWord
)

type MarkdownProps struct {
	Variant               Variant
	FontSize              float32
	HeaderMultiple        float32
	MarginMultiple        float32
	LineHeight            float32
	FullFeaturedCodeBlock bool
	OnLink                func(url string)
	LoadImage             func(url string) (mui.ImageSource, error)
	Animated              bool
	Smoothing             Smoothing
	Granularity           Granularity
}

// View 画一段 Markdown(beta 原生渲染)。
func View(c *mui.Context, src string, p MarkdownProps) mui.Element {
	return Markdown(c, src, p)
}

// Markdown 画一段 Markdown;Animated 时走流式揭示。
func Markdown(c *mui.Context, src string, p MarkdownProps) mui.Element {
	key := "md"
	if p.Animated {
		key = "md-stream"
	}
	e := mui.Custom(c, key, func() {
		opts := &mmd.Options{}
		if p.OnLink != nil {
			onLink := p.OnLink
			opts.OnLink = func(url string) bool { onLink(url); return true }
		}
		if p.LoadImage != nil {
			opts.LoadImage = p.LoadImage
		}
		if p.Animated {
			mmd.Stream(src, true, opts)
		} else {
			mmd.View(src, opts)
		}
	})
	return e
}
