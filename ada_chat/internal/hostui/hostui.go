// Package hostui 是 ada_chat 的窗口宿主帧层(批 E 收尾):mygo 原生
// retained 视图之上只保留宿主帧语义——版本号 Effect 每帧折算快照
// 推桥、窗口级快捷键收集(消费语义)、toast 队列、主题/尺寸/剪贴板
// 适配与无头 Tester。页面结构全部是 retained 子树(Build 只跑一次,
// 路由/开合靠信号),不再有每帧描述树与对账(旧 旧对账层 整删)。
package hostui

import (
	"sync/atomic"
	"time"

	// mygo 的 DecodeBitmap 只认 PNG/JPEG/GIF;导入 x/image 解码器
	// 注册后 BMP/WebP 真解码(旧 旧对账 同口径,白名单不静默占位)。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// Root 是一个窗口的宿主根:Frame 每帧跑(折算快照、处理快捷键、
// 同步开合信号),Build 只在挂载时跑一次(建 retained 布局)。
type Root struct {
	Frame func(c *Context)
	Build func(c *Context)
}

// Context 是窗口宿主上下文:帧回调与 retained 动作回调共用。
type Context struct {
	beta    *ui.Context
	root    Root
	version *ui.Signal[int]

	shortcuts map[shortcutKey]bool
	toasts    *ui.Signal[[]ToastItem]
	toastSeq  int
	// spinnerActive:本帧有 Spinner(FramePending 持续请求帧)。
	spinnerActive bool
	frameCount    int
	// framePending 标记已有一帧请求在途(批1 合并):同帧
	// 多次 Invalidate 只排一帧,帧真正跑之前先清标记,
	// 帧内再请求照常排下一帧,不丢失效。
	framePending atomic.Bool
	rootEl       ui.Element
	rootBg       *ui.Signal[s.Color]
	hasRootBg    bool

	themeDark bool
	themeSet  bool
	sizeW     float32
	sizeH     float32
	titleBarH float32
	vibrancy  bool
	now       time.Time
}

type shortcutKey struct {
	mods ui.Modifiers
	key  ui.Key
}

// View 把宿主根做成窗口 Content。
func View(r Root) *ui.Content {
	c := newContext(r)
	return ui.View(func() { c.mount() })
}

func newContext(r Root) *Context {
	return &Context{
		root:      r,
		version:   ui.NewSignal(0),
		shortcuts: map[shortcutKey]bool{},
		toasts: ui.NewSignalFunc[[]ToastItem](nil, func(a, b []ToastItem) bool {
			return len(a) == len(b)
		}),
		rootBg: ui.NewSignal(s.Transparent),
		now:    time.Now(),
	}
}

// mount 在 beta 视图构建期调用:先跑一帧折算快照推桥(同旧帧
// 先推后挂口径,retained 子树挂载时快照/令牌已就绪),再建根容器
// 跑 Build,最后挂帧 Effect。
func (c *Context) mount() {
	c.beta = ui.Current()
	c.runFrame()
	// 右键菜单与菜单按钮一律窗口内自绘(PopoverMenus),同旧 旧对账 口径。
	c.beta.SetMenuPresentation(ui.PopoverMenus)
	c.rootEl = ui.Column().Focusable().AutoFocus().
		Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Dynamic(func() s.Attr {
				if c.hasRootBg {
					return s.Background(c.rootBg.Get())
				}
				return s.Of()
			})).
		OnKey(func(ev ui.KeyEvent) bool {
			c.shortcuts[shortcutKey{ev.Mods, ev.Key}] = true
			c.bumpPosted()
			return false
		}).
		Children(func() {
			if c.root.Build != nil {
				c.root.Build(c)
			}
		})
	ui.Effect(func() {
		c.version.Get()
		c.runFrame()
	})
}

// runFrame 跑一帧宿主逻辑:快捷键消费、快照推送、toast 过期、
// 焦点回收(聚焦元素被卸载后把焦点还给根,全局快捷键才可达)。
func (c *Context) runFrame() {
	c.frameCount++
	c.spinnerActive = false
	c.now = c.Now()
	c.pruneToasts()
	if c.root.Frame != nil {
		c.root.Frame(c)
	}
	clear(c.shortcuts)
	if c.frameCount > 1 && c.rootEl.Valid() && !c.rootEl.FocusWithin() &&
		(c.beta == nil || !c.beta.FocusInOverlay()) {
		c.rootEl.Focus()
	}
}

// Invalidate 请求下一帧(任意 goroutine 可调:经 beta Post 回主线程)。
// 同帧多次调用合并为一帧(批1:208 处调用点一帧内连发不再
// 逐个跑全帧折算)。
func (c *Context) Invalidate() {
	if c == nil {
		return
	}
	c.requestFrame()
}

// requestFrame 排一帧:已有帧在途直接返回(合并);无窗口
// (beta 未挂载)时同步 bump 同旧口径。
func (c *Context) requestFrame() {
	if !c.framePending.CompareAndSwap(false, true) {
		return
	}
	if c.beta == nil {
		c.framePending.Store(false)
		c.bump()
		return
	}
	c.beta.Post(func() {
		// 先清标记再跑帧:帧内 Invalidate 能排下一帧。
		c.framePending.Store(false)
		c.bump()
	})
}

func (c *Context) bump() {
	c.version.Update(func(v int) int { return v + 1 })
}

// bumpPosted 把重跑帧推迟到当前事件分发结束:按键处理中途同步
// 改信号会打断 beta 的文本编辑/焦点。requestFrame 本就经
// Post 排帧,同口径且带合并。
func (c *Context) bumpPosted() {
	c.requestFrame()
}

// Beta 返回底层 beta Context(主题令牌 TokensOf 等需要)。
func (c *Context) Beta() *ui.Context { return c.beta }

// Now 返回当前时间(有窗口时走 beta 时钟,测试可 Advance)。
func (c *Context) Now() time.Time {
	if c.beta != nil {
		return c.beta.Now()
	}
	return c.now
}

// Size 返回窗口内容尺寸。
func (c *Context) Size() (float32, float32) {
	if c.beta != nil {
		sz := c.beta.Size().Get()
		return sz.Width, sz.Height
	}
	return c.sizeW, c.sizeH
}

// Theme 返回当前 beta 主题(Accent/Dark 等)。
func (c *Context) Theme() *ui.Theme {
	if c.beta != nil {
		return c.beta.Theme()
	}
	return &ui.Theme{Dark: c.themeDark}
}

// SetTheme 设置窗口主题(固定明/暗)。
func (c *Context) SetTheme(t *ui.Theme) {
	if c.beta != nil && t != nil {
		c.beta.SetTheme(t)
	}
	if t != nil {
		c.themeDark, c.themeSet = t.Dark, true
	}
}

// SetThemes 设置明/暗双主题跟随系统。
func (c *Context) SetThemes(light, dark *ui.Theme) {
	if c.beta != nil {
		c.beta.SetThemes(light, dark)
	}
	c.themeSet = false
}

// Vibrancy 报告窗口是否有系统材质背景。
func (c *Context) Vibrancy() bool {
	if c.beta != nil {
		return c.beta.Vibrancy().Get()
	}
	return c.vibrancy
}

// TitleBarInfo 是自绘标题栏信息(高度与系统按钮占位)。
type TitleBarInfo struct{ Height, Left, Right float32 }

// TitleBar 返回自绘标题栏信息。
func (c *Context) TitleBar() TitleBarInfo {
	if c.beta != nil {
		b := c.beta.TitleBar().Get()
		return TitleBarInfo{Height: b.Height, Left: b.Left, Right: b.Right}
	}
	return TitleBarInfo{Height: c.titleBarH}
}

// WriteClipboard 写系统剪贴板。
func (c *Context) WriteClipboard(text string) {
	if c.beta != nil {
		c.beta.WriteClipboard(text)
	}
}

// Services 是窗口服务句柄:后台 goroutine 经它请求重绘/读剪贴板。
type Services struct{ c *Context }

// Services 返回窗口服务句柄。
func (c *Context) Services() Services { return Services{c: c} }

// Invalidate 请求下一帧。
func (sv Services) Invalidate() {
	if sv.c != nil {
		sv.c.Invalidate()
	}
}

// ReadClipboardData 读剪贴板指定格式数据。
func (sv Services) ReadClipboardData(types ...transfer.Format) transfer.Data {
	if sv.c == nil || sv.c.beta == nil {
		return transfer.Data{}
	}
	return sv.c.beta.Clipboard().Data(types...)
}

// Shortcut 报告本帧是否按了 mods+key(窗口级),并消费这次按键:
// 同一帧内只有第一个查询者拿到 true。一次 Esc 只应关一层。
func (c *Context) Shortcut(mods ui.Modifiers, key ui.Key) bool {
	k := shortcutKey{mods, key}
	if !c.shortcuts[k] {
		return false
	}
	delete(c.shortcuts, k)
	return true
}

// OnShortcut 注册窗口级快捷键回调(帧内调用,本帧按键时触发)。
func (c *Context) OnShortcut(mods ui.Modifiers, key ui.Key, fn func()) {
	if c.Shortcut(mods, key) && fn != nil {
		fn()
	}
}

// After 安排 d 后的一帧(动画/延迟关闭用)。到期时经
// requestFrame 合并:与已在途帧同批只跑一帧。
func (c *Context) After(d time.Duration) {
	if c.beta != nil {
		c.beta.After(d, func() { c.requestFrame() })
		return
	}
	time.AfterFunc(d, func() { c.Invalidate() })
}

// MarkSpinnerActive 标记本帧有 retained 子树里的 Spinner:
// FramePending 据此持续请求帧。
func (c *Context) MarkSpinnerActive() { c.spinnerActive = true }

// SetRootBackground 设置根容器背景色(宠物透明窗/托盘面板用)。
func (c *Context) SetRootBackground(col s.Color) {
	c.hasRootBg = true
	if c.rootBg.Peek() != col {
		c.rootBg.Set(col)
	}
}

// Valid 报告上下文是否可用。
func (c *Context) Valid() bool { return c != nil }
