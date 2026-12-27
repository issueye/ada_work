// Package mygoui 把 widget 树渲染为 mygo 原生控件(GPU 绘制,无 webview)。
//
// retained 模型(mygo v1.0.0-beta.16):元素建一次,状态走 signal;
// rt 渲染桥在任意 goroutine Apply 最新树,Renderer 对账到已有元素
// (同 ID 同 tag 复用,只更新变化部分),点击/输入经 Dispatch 回传 rt。
// 输入绑定(a-model)按绑定键持有 signal,见 input.go。
package mygoui

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/backend"
	"github.com/issueye/ada_t/lobe"
	"github.com/issueye/ada_t/widget"
)

// Backend 是 mygo 原生渲染后端。
type Backend struct {
	mu          sync.Mutex
	trees       map[string]*widget.Node
	windows     map[string]*mygo.Window
	dispatch    backend.DispatchFunc
	toastSource func(winID string) []string // 定期取走待显示 toast(nil 忽略)
	lobeOn      bool                        // 窗口应用 lobe 原生主题
	lobeTheme   *lobe.Theme                 // nil 用 lobe.Default()
	renderer    *Renderer
}

// Option 配置 Backend(保持 New() 无参调用不变)。
type Option func(*Backend)

// WithLobeTheme 指定 lobe 主题(默认开启 lobe 原生主题,这里换自定义配置)。
func WithLobeTheme(t *lobe.Theme) Option {
	return func(b *Backend) { b.lobeOn = true; b.lobeTheme = t }
}

// WithoutLobeTheme 关闭 lobe 原生主题,交回 mygo 默认主题或宿主自行 SetTheme。
func WithoutLobeTheme() Option {
	return func(b *Backend) { b.lobeOn = false }
}

// New 创建 mygo 后端。
//
// 默认开启 lobe 视觉(窗口应用 Lobe UI 原生主题,明/暗跟随系统);
// 用 mygoui.WithoutLobeTheme() 关闭,或 mygoui.WithLobeTheme(...) 换自定义主题。
func New(opts ...Option) *Backend {
	b := &Backend{
		trees:    map[string]*widget.Node{},
		windows:  map[string]*mygo.Window{},
		lobeOn:   true,
		renderer: NewRenderer(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	return b
}

// SetLobeTheme 开启/更换 lobe 原生主题(Run 前调用生效)。
func (b *Backend) SetLobeTheme(t *lobe.Theme) {
	b.mu.Lock()
	b.lobeOn = true
	b.lobeTheme = t
	b.mu.Unlock()
}

// DisableLobeTheme 关闭 lobe 原生主题(Run 前调用生效)。
func (b *Backend) DisableLobeTheme() {
	b.mu.Lock()
	b.lobeOn = false
	b.mu.Unlock()
}

// SetToastSource 注入 toast 来源:窗口定期取走待显示的提示文案
// (App 会把它接到 rt 的 toast 队列上)。
func (b *Backend) SetToastSource(fn func(winID string) []string) {
	b.mu.Lock()
	b.toastSource = fn
	b.mu.Unlock()
}

// SetDispatch 注入事件回传(backend.Dispatcher)。
func (b *Backend) SetDispatch(fn backend.DispatchFunc) {
	b.mu.Lock()
	b.dispatch = fn
	b.mu.Unlock()
	b.renderer.SetDispatch(fn)
}

// Apply 提交窗口最新树(任意 goroutine);tree == nil 表示窗口已移除:
// 删除树并关闭原生窗口(契约见 backend.Backend.Apply)。
func (b *Backend) Apply(winID string, tree *widget.Node) {
	b.mu.Lock()
	if tree == nil {
		delete(b.trees, winID)
	} else {
		b.trees[winID] = tree
	}
	win := b.windows[winID]
	if tree == nil {
		delete(b.windows, winID)
	}
	b.mu.Unlock()
	b.renderer.ApplyTree(winID, tree)
	if tree == nil {
		b.renderer.Forget(winID)
		if win != nil {
			win.Close()
		}
	}
}

// Run 启动 mygo 应用并阻塞(占主线程)。
func (b *Backend) Run(wins []backend.WindowSpec) error {
	mygo.App.WhenReady(func() {
		for _, w := range wins {
			id := w.ID
			win := mygo.NewWindow(mygo.WindowOptions{
				Title:           w.Title,
				Width:           w.Width,
				Height:          w.Height,
				BackgroundColor: w.BackgroundColor,
				Content: ui.View(func() {
					b.mu.Lock()
					lobeOn, lobeTheme := b.lobeOn, b.lobeTheme
					b.mu.Unlock()
					if lobeOn {
						if lobeTheme == nil {
							lobeTheme = lobe.Default()
						}
						lobeTheme.ApplyNative(ui.Current())
					}
					b.renderer.View(id)
					b.drainToasts(id)
				}),
			})
			b.mu.Lock()
			b.windows[id] = win
			b.mu.Unlock()
		}
	})
	return mygo.App.Run()
}

// drainToasts 定期取走组件 ctx.toast 入队的提示并显示(几秒自动消失)。
// retained 没有每帧回调,用 Context.After 轮询 toast 队列。
func (b *Backend) drainToasts(winID string) {
	ctx := ui.Current()
	var tick func()
	tick = func() {
		b.mu.Lock()
		src := b.toastSource
		b.mu.Unlock()
		if src != nil {
			for _, msg := range src(winID) {
				ctx.Toast(msg)
			}
		}
		ctx.After(200*time.Millisecond, tick)
	}
	tick()
}

// Stop 请求退出 mygo 主循环。
func (b *Backend) Stop() error {
	mygo.App.Quit()
	return nil
}

// 编译期确认契约。
var (
	_ backend.Backend     = (*Backend)(nil)
	_ backend.Dispatcher  = (*Backend)(nil)
	_ backend.ToastSource = (*Backend)(nil)
)
