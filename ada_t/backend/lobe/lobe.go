// Package lobeui 提供 lobe 视觉的独立渲染后端(ada_t backend.Backend)。
//
// 与 backend/mygoui 相同地把 widget 树渲染为 mygo 原生控件,默认应用
// lobe 原生主题(明/暗跟随系统外观)。mygo v1.0.0-beta.16 起控件本身
// 就是 beta 原生组件(Button/TextInput/Tabs/Dialog 等),旧版
// widget→lobe-mygo/onevra 组件映射层已无存在必要,本包退化为
// mygoui.Backend 的主题预设薄封装,包路径与 Option 名保留兼容调用方。
//
//	b := lobeui.New()
//	app, _ := adat.NewApp(pkg, adat.AppOptions{Backend: b})
//
// 需要扁平令牌传给插件时,用 ada_t/lobe.Theme.ApplyFlat(app, dark)。
package lobeui

import (
	"github.com/issueye/ada_t/backend"
	"github.com/issueye/ada_t/backend/mygoui"
	adalobe "github.com/issueye/ada_t/lobe"
	"github.com/issueye/ada_t/widget"
)

// Backend 是应用 lobe 视觉的 mygo 原生渲染后端。实现 backend.Backend。
type Backend struct {
	inner          *mygoui.Backend
	theme          *adalobe.Theme
	themeOn        bool
	lobeComponents bool // 兼容旧 Option:组件已是 beta 原生控件,此开关无实际作用
}

// Option 配置 Backend。
type Option func(*Backend)

// WithTheme 指定 lobe 主题(默认 ada_t/lobe.Default())。
func WithTheme(t *adalobe.Theme) Option {
	return func(b *Backend) { b.theme = t }
}

// WithoutTheme 关闭 lobe 原生主题(保留 mygo 默认主题)。
func WithoutTheme() Option {
	return func(b *Backend) { b.themeOn = false }
}

// WithoutLobeComponents 兼容旧调用:beta.16 起 widget 直接映射 mygo
// 原生控件,没有独立的组件映射层可关,此 Option 不再改变行为。
func WithoutLobeComponents() Option {
	return func(b *Backend) { b.lobeComponents = false }
}

// New 创建 lobe 视觉后端。
func New(opts ...Option) *Backend {
	b := &Backend{
		inner:          mygoui.New(),
		themeOn:        true,
		lobeComponents: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	if b.themeOn {
		b.inner.SetLobeTheme(b.theme)
	} else {
		b.inner.DisableLobeTheme()
	}
	return b
}

// SetDispatch 注入事件回传(backend.Dispatcher)。
func (b *Backend) SetDispatch(fn backend.DispatchFunc) { b.inner.SetDispatch(fn) }

// SetToastSource 注入 toast 来源(backend.ToastSource)。
func (b *Backend) SetToastSource(fn func(winID string) []string) {
	b.inner.SetToastSource(fn)
}

// Apply 提交窗口最新树;tree 为 nil 表示窗口已移除(契约 backend.Backend)。
func (b *Backend) Apply(winID string, tree *widget.Node) { b.inner.Apply(winID, tree) }

// Run 启动 mygo 应用并阻塞(占主线程);windows 是启动窗口列表(契约 backend.Backend)。
func (b *Backend) Run(wins []backend.WindowSpec) error { return b.inner.Run(wins) }

// Stop 请求退出 mygo 主循环(契约 backend.Backend)。
func (b *Backend) Stop() error { return b.inner.Stop() }

// 编译期确认契约。
var (
	_ backend.Backend     = (*Backend)(nil)
	_ backend.Dispatcher  = (*Backend)(nil)
	_ backend.ToastSource = (*Backend)(nil)
)
