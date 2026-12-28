package ui

// markdownProps 是聊天 Markdown 的排版描述(批 E 收尾从
// internal/lobe/markdown 迁入,lobe 整删;渲染走 markdownRetained
// 的 mygo ui/markdown View/Stream)。
import "github.com/egoist/mygo/ui"

type markdownVariant int

const (
	markdownDefault markdownVariant = iota
	markdownChat
)

type markdownSmoothing int

const (
	markdownSmooth markdownSmoothing = iota
	markdownRealtime
	markdownSilky
)

type markdownGranularity int

const (
	markdownByCharacter markdownGranularity = iota
	markdownByWord
)

type markdownProps struct {
	Variant               markdownVariant
	FontSize              float32
	HeaderMultiple        float32
	MarginMultiple        float32
	LineHeight            float32
	FullFeaturedCodeBlock bool
	// OnLink 返回 true 表示已处理(抑制 markdown 默认打开);
	// LinkMenu 是链接右键菜单(文件引用菜单,自绘)。
	OnLink      func(url string) bool
	LinkMenu    func(m *ui.Menu, url string)
	LoadImage   func(url string) (ui.ImageSource, error)
	Animated    bool
	Smoothing   markdownSmoothing
	Granularity markdownGranularity
}
