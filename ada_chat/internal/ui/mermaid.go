package ui

// Mermaid 图表:把 ```mermaid 围栏块交给 limu 排版,再由 limumygo 原生绘制。
//
// 为什么在 ada_chat 里切分、而不是扩展 lobe-mygo 的 markdown:
// lobe-mygo 没有暴露 code block 渲染钩子(它在内部固定成 Highlighter)。
// 聊天里的 mermaid 块是顶层块,按围栏切分再分别渲染足够用,也不必维护一个
// 上游 markdown 包的 fork。
//
// 解析失败的图表回退成代码块 + 一行错误提示,不影响同一段正文的其余部分。

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"

	mui "github.com/egoist/mygo/ui"
	"github.com/firede/limu"
	"github.com/firede/limu/layout"
	"github.com/firede/limu/limumygo"
	"github.com/firede/limu/scene"
	"github.com/firede/limu/style"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	ltheme "github.com/lobehub/lobe-mygo/pkg/theme"
)

// markdownSegment 是切分后的一段:要么是普通 markdown,要么是一张 mermaid 图。
type markdownSegment struct {
	text    string
	mermaid string
}

// splitMermaid 把 src 按「已闭合的 ```mermaid 围栏」切分。
//
// 未闭合的围栏不切分(流式输出中途仍然按代码块显示),避免把半张图交给 limu。
// 围栏允许最多 3 个前导空格,与 CommonMark 一致。
func splitMermaid(src string) []markdownSegment {
	lines := strings.SplitAfter(src, "\n")
	var out []markdownSegment
	var text strings.Builder
	var block strings.Builder
	inMermaid, closed := false, false

	flushText := func() {
		if s := text.String(); strings.TrimSpace(s) != "" {
			out = append(out, markdownSegment{text: s})
		}
		text.Reset()
	}
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if indent := len(line) - len(trimmed); indent <= 3 && strings.HasPrefix(trimmed, "```") {
			info := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			if !inMermaid {
				if strings.EqualFold(info, "mermaid") {
					flushText()
					inMermaid = true
					closed = false
					block.Reset()
					continue
				}
			} else if info == "" {
				inMermaid, closed = false, true
				if s := block.String(); strings.TrimSpace(s) != "" {
					out = append(out, markdownSegment{mermaid: strings.TrimRight(s, "\n")})
				}
				block.Reset()
				continue
			}
		}
		if inMermaid {
			block.WriteString(line)
		} else {
			text.WriteString(line)
		}
	}
	if inMermaid && !closed {
		// 没有闭合:已闭合的图保留,未闭合的尾巴仍按代码块显示。
		out = append(out, markdownSegment{text: "```mermaid\n" + block.String()})
		return out
	}
	flushText()
	if len(out) == 0 {
		return []markdownSegment{{text: src}}
	}
	return out
}

// markdownView 是聊天正文的统一入口:没有 mermaid 时行为与原来完全一致;
// 流式动画期间不切分(raw 文本交给 markdown,图会在收尾后出现),避免把
// 正在流入的段落拆成多块导致重播动画。
func markdownView(c *mui.Context, src string, p markdown.MarkdownProps) {
	segs := splitMermaid(src)
	if p.Animated || len(segs) == 1 {
		if len(segs) == 1 && segs[0].mermaid != "" && !p.Animated {
			mermaidDiagram(c, segs[0].mermaid)
			return
		}
		markdown.Markdown(c, src, p)
		return
	}
	mui.Column(c).AlignSelf(mui.Stretch).Gap(8).Children(func() {
		for _, seg := range segs {
			if seg.mermaid != "" {
				mermaidDiagram(c, seg.mermaid)
				continue
			}
			if strings.TrimSpace(seg.text) != "" {
				markdown.Markdown(c, seg.text, p)
			}
		}
	})
}

// mermaidDiagram 排版并绘制一张图;失败时回退成 mermaid 代码块。
func mermaidDiagram(c *mui.Context, src string) {
	sc, err := layoutMermaid(src)
	if err != nil {
		mui.Column(c).AlignSelf(mui.Stretch).Gap(4).Children(func() {
			code.Highlighter(c, src, code.HighlighterProps{Language: "mermaid"})
			mui.Text(c, "图表无法解析: "+err.Error()).FontSize(11).TextColor(ltheme.TokensOf(c).Error)
		})
		return
	}
	theme := style.Kohu()
	if c.Theme().Dark {
		theme = style.KohuDark()
	}
	// 横向滚动兜底:图比正文列宽时仍能看全,不强行缩放(缩放会让描边糊)。
	mui.ScrollHorizontal(c).AlignSelf(mui.Stretch).Children(func() {
		w := limumygo.View(c, sc, &limumygo.Options{
			Look:  style.Look{Theme: theme},
			Fonts: limumygo.DefaultFonts,
		})
		w.Element().AlignSelf(mui.Start)
	})
}

type mermaidCacheEntry struct {
	sc  *scene.Scene
	err error
}

var mermaidCache struct {
	sync.Mutex
	m map[[32]byte]mermaidCacheEntry
}

// layoutMermaid 缓存排版结果:聊天每帧都会重建视图,limu.Layout 不能每帧跑。
// key 只含源码(排版与配色无关),失败也缓存,避免坏图每帧重试。
func layoutMermaid(src string) (*scene.Scene, error) {
	key := sha256.Sum256([]byte(src))
	mermaidCache.Lock()
	defer mermaidCache.Unlock()
	if mermaidCache.m == nil {
		mermaidCache.m = map[[32]byte]mermaidCacheEntry{}
	}
	if e, ok := mermaidCache.m[key]; ok {
		return e.sc, e.err
	}
	sc, err := limu.Layout(src, &layout.Options{Measurer: limumygo.DefaultFonts})
	if len(mermaidCache.m) >= 64 {
		mermaidCache.m = map[[32]byte]mermaidCacheEntry{}
	}
	mermaidCache.m[key] = mermaidCacheEntry{sc: sc, err: err}
	if err != nil {
		return nil, fmt.Errorf("mermaid: %w", err)
	}
	return sc, nil
}
