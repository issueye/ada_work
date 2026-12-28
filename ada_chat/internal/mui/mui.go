// Package mui 是 ada_chat 的 retained UI 层:mygo v1.0.0-beta.16 原生
// retained API 之上的对账渲染器(宿主 immediate 描述层;插件槽经 Custom 直挂 ada_tsx retained 子树,不经本层对账)。
//
// 页面仍以「每帧描述一棵树」的方式写(Root(c) 里 Column/Row/Text +
// 链式属性 + Clicked()/Hovered() 查询),本包把每帧的描述与上一帧对账:
// 身份相同的节点复用 beta 元素,只更新变化的样式/文本/子节点,焦点、
// 光标、滚动位置不丢;点击/悬停/按键等事件由 beta 回调记录,下一帧
// 描述时以 Clicked() 等查询回报。放弃 lobe-mygo/onevra 后,组件替代件
// (internal/lobe、internal/onevra)都建在本包之上。
package mui

import (
	"fmt"
	"time"

	// mygo 1.0 的 DecodeBitmap 只认 PNG/JPEG/GIF，BMP/WebP 返回错误；
	// 应用导入 x/image 解码器注册后真解码（官方迁移指南口径），
	// 白名单里的 bmp/webp 不再是「发得出、画不出」的静默占位。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// 基础类型直接别名 beta 原生类型,页面与替代件共用同一套值。
type (
	Color       = style.Color
	SVG         = ui.SVG
	Bitmap      = ui.Bitmap
	ImageSource = ui.ImageSource
	Rect        = ui.Rect
	Point       = ui.Point
	Key         = ui.Key
	Modifiers   = ui.Modifiers
	Theme       = ui.Theme
	Preferences = ui.Preferences
	Animation   = ui.Animation
	Role        = ui.AccessRole
	Content     = ui.Content
)

var (
	Hex         = style.Hex
	RGB         = style.RGB
	RGBA        = style.RGBA
	Transparent = style.Transparent

	MustParseSVG       = ui.MustParseSVG
	DecodeImage        = ui.DecodeImage
	DecodeBitmapScaled = ui.DecodeBitmapScaled
)

// Align 是布局对齐值(别名 style.Alignment)。
type Align = style.Alignment

const (
	Start        = style.Start
	Center       = style.Center
	End          = style.End
	Stretch      = style.Stretch
	SpaceBetween = style.SpaceBetween
	SpaceAround  = style.SpaceAround
	Baseline     = style.Baseline
)

// Cursor 是指针形状(别名 style.CursorShape)。
type Cursor = style.CursorShape

const (
	CursorDefault    = style.CursorDefault
	CursorPointer    = style.CursorPointer
	CursorText       = style.CursorText
	CursorNotAllowed = style.CursorNotAllowed
	CursorZoomIn     = style.CursorZoomIn
	CursorZoomOut    = style.CursorZoomOut
	CursorGrab       = style.CursorGrab
	CursorGrabbing   = style.CursorGrabbing
	CursorMove       = style.CursorMove
	CursorWait       = style.CursorWait
	CursorCrosshair  = style.CursorCrosshair
	CursorHelp       = style.CursorHelp
)

// 无障碍角色(beta AccessRole 常量)。
const (
	RoleNone          = ui.RoleNone
	RoleButton        = ui.RoleButton
	RoleCheckBox      = ui.RoleCheckBox
	RoleRadio         = ui.RoleRadio
	RoleSwitch        = ui.RoleSwitch
	RoleText          = ui.RoleText
	RoleTextField     = ui.RoleTextField
	RoleDialog        = ui.RoleDialog
	RoleMenu          = ui.RoleMenu
	RoleMenuItem      = ui.RoleMenuItem
	RoleMenuItemRadio = ui.RoleMenuItemRadio
	RoleTab           = ui.RoleTab
	RoleTabList       = ui.RoleTabList
	RoleList          = ui.RoleList
	RoleListItem      = ui.RoleListItem
	RoleImage         = ui.RoleImage
	RoleLink          = ui.RoleLink
	RoleHeading       = ui.RoleHeading
	RolePopup         = ui.RolePopup
	RoleSlider        = ui.RoleSlider
	RoleProgressBar   = ui.RoleProgress
	RoleSeparator     = ui.RoleSeparator
	RoleGroup         = ui.RoleGroup
	RoleStatus        = ui.RoleStatus
	RoleAlert         = ui.RoleAlert
	RoleTreeItem      = ui.RoleTreeItem
	RoleOption        = ui.RoleOption
	RoleComboBox      = ui.RoleComboBox
	RoleSearchBox     = ui.RoleSearch
)

// 按键与修饰键(beta 常量)。
const (
	KeyEscape    = ui.KeyEscape
	KeyEnter     = ui.KeyEnter
	KeyTab       = ui.KeyTab
	KeySpace     = ui.KeySpace
	KeyBackspace = ui.KeyBackspace
	KeyDelete    = ui.KeyDelete
	KeyUp        = ui.KeyUp
	KeyDown      = ui.KeyDown
	KeyLeft      = ui.KeyLeft
	KeyRight     = ui.KeyRight
	KeyHome      = ui.KeyHome
	KeyEnd       = ui.KeyEnd
	KeyPageUp    = ui.KeyPageUp
	KeyPageDown  = ui.KeyPageDown
	KeyA         = ui.KeyA
	KeyC         = ui.KeyC
	KeyF         = ui.KeyF
	KeyK         = ui.KeyK
	KeyN         = ui.KeyN
	KeyS         = ui.KeyS
	KeyV         = ui.KeyV
	KeyX         = ui.KeyX
	KeyZ         = ui.KeyZ
	KeyComma     = ui.KeyComma

	ModShift   = ui.Shift
	ModControl = ui.Ctrl
	ModAlt     = ui.Alt
	ModMeta    = ui.Super
)

// Cmd 是平台命令修饰键(macOS ⌘ / 其他 Ctrl)。
var Cmd = ui.Cmd

// Smooth 是跟随末尾的平滑滚动动画(beta 零值 Animation 即 Smooth 弹簧)。
var Smooth = ui.Animation{}

// Anchor 是浮层锚点。
type Anchor = style.Anchor

const (
	AnchorTopLeft     = style.AnchorTopLeft
	AnchorTop         = style.AnchorTop
	AnchorTopRight    = style.AnchorTopRight
	AnchorLeft        = style.AnchorLeft
	AnchorCenter      = style.AnchorCenter
	AnchorRight       = style.AnchorRight
	AnchorBottomLeft  = style.AnchorBottomLeft
	AnchorBottom      = style.AnchorBottom
	AnchorBottomRight = style.AnchorBottomRight
)

// TextKey 是文本输入的按键事件(Enter/Escape 等)。
type TextKey = ui.TextKey

// ElementTransition 是元素过渡规格(替代件保留调用口径)。
type ElementTransition struct {
	Duration     time.Duration
	ExitDuration time.Duration
	Ease         Easing
	ExitEase     Easing
	Colors       bool
}

// Easing 是动画缓动曲线(beta 原生)。
type Easing = ui.Easing

// Services 是窗口服务句柄:后台 goroutine 经它请求重绘/读剪贴板。
type Services struct{ c *Context }

func (s Services) Invalidate() {
	if s.c != nil {
		s.c.Invalidate()
	}
}

func (s Services) ReadClipboardData(types ...transfer.Format) transfer.Data {
	if s.c == nil || s.c.beta == nil {
		return transfer.Data{}
	}
	return s.c.beta.Clipboard().Data(types...)
}

// Context 是一帧描述的上下文:页面经它建元素、查快捷键、读主题与尺寸。
// 它同时是对账渲染器的状态持有者(事件队列、节点身份、版本号)。
type Context struct {
	beta    *ui.Context
	view    func(c *Context)
	version *ui.Signal[int]

	stack   []*vnode
	root    *vnode
	nextKey any
	keySet  bool

	// 事件回报:beta 回调写入,下一帧描述时查询,帧末清空。
	clicked       map[string]int
	rightClicked  map[string]bool
	doubleClicked map[string]bool
	changed       map[string]bool
	submitted     map[string]bool
	dismissed     map[string]bool
	keys          []keyEvent
	shortcuts     map[shortcutKey]bool

	// 持续状态:悬停/按下/聚焦,beta 回调维护。
	hovered map[string]bool
	// clickable:页面查过 Clicked/Hovered 的节点吃点击
	// (图片缩略图 Box 无 role/onClick,靠 Clicked 查询表明可点)。
	clickable map[string]bool
	pressed   map[string]bool
	focused   map[string]bool
	// hoverQueried/pressQueried:页面查过 Hovered()/Pressed() 的
	// 节点(批 C)。没查过的节点悬停/按下不 bump 全帧重跑——
	// 它的外观不依赖悬停态,扫过一列容器不该每行重跑描述。
	// 节点回收时一并清,新挂载节点在描述帧里先被查询登记,
	// 之后 beta 才投递悬停,不会漏掉首次悬停样式。
	hoverQueried map[string]bool
	pressQueried map[string]bool

	// 节点状态(对账复用):key -> retained 状态。
	states map[string]*nodeState
	// 本帧出现的 key,帧末回收未出现的 state。
	seen map[string]bool

	// 输入框信号与外部 *string 的同步影子。
	inputs map[string]*inputState
	// 开关用户切换的待定值:下一帧描述构造开关时回填绑定变量
	// (页面常用局部副本 agent:=mode; Switch(&agent); if agent!=mode)。
	pendingBool map[string]bool
	// 输入用户编辑的待定文本:同理回填(设置搜索 state 局部副本)。
	pendingText map[string]string
	// inputFocused:输入框聚焦时快捷键由 OnTextKey 收集,根 OnKey
	// 再收集会让同一次按键回报两帧。
	inputFocused bool
	// pendingFocus:Focus() 请求的目标节点 key。目标本帧才挂载时
	// retained 元素还不存在,请求先记下,finish 建元素时兑现;
	// 只靠 vnode 的 autoFocus 标记会被事件重跑帧的新 props 覆盖,
	// Effect 刷到时标记已没了(侧栏收起后 Ctrl+K 展开不聚焦)。
	pendingFocus      string
	pendingFocusFrame int
	// focusReq 记录每个节点最近一帧的 Focus/AutoFocus 请求帧号,
	// 做上升沿守卫:页面每帧重调 Focus 是同一请求的延续,只给一次
	// 焦点,不抢用户后来点走/Tab 走的焦点(指南:el.Focus 只给一次,
	// 视图里用 AutoFocus 的首次出现语义)。中间隔过至少一帧没调,
	// 再调才是新请求(Ctrl+K 这类一次性意图)。
	focusReq map[string]int
	// rootEl:根容器元素。聚焦元素被卸载(关抽屉/菜单项消失)后
	// beta 不会自动把焦点还给谁,按键就无处可去;runFrame 回收
	// 时把焦点还给根,全局快捷键才继续可达。
	rootEl ui.Element
	// spinnerActive:本帧描述里有 Spinner(loading 持续请求帧)。
	spinnerActive bool

	// 浮层(Overlay/Modal/Popover/Toast)收集:帧末挂到根的 overlay 子树。
	overlays []*vnode
	// popSeq 是本帧同锚点浮层的出现序,给 popover 节点分配身份。
	popSeq map[string]int
	toasts []toastItem

	// stats 是帧成本计数(批 C 量化对账/悬停减负用,同包测试读)。
	stats frameStats

	themeDark   bool
	themeSet    bool
	sizeW       float32
	sizeH       float32
	titleBarH   float32
	vibrancy    bool
	now         time.Time
	inFrame     bool
	frameCount  int
	pendingMenu func(m *Menu)
	locals      map[string]any
}

// frameStats 记对账与事件触发的累计次数:propsSet 是真正下发到
// retained 绑定的节点数(样式/标签/Effect 重跑),propsSkip 是等值
// 跳过的节点数,hoverBump/pressBump 是悬停/按下引发的全帧重跑数。
type frameStats struct {
	nodes     int
	propsSet  int
	propsSkip int
	hoverBump int
	pressBump int
}

type keyEvent struct {
	mods Modifiers
	key  Key
}

type shortcutKey struct {
	mods Modifiers
	key  Key
}

// Beta 返回底层 beta Context(主题令牌 TokensOf 等需要)。
func (c *Context) Beta() *ui.Context { return c.beta }

// View 把页面描述函数做成窗口 Content(retained:元素建一次,描述
// 函数在版本号变化时重跑并对账)。
func View(view func(c *Context)) *Content {
	c := newContext(view)
	return ui.View(func() { c.mount() })
}

func newContext(view func(c *Context)) *Context {
	return &Context{
		view:          view,
		version:       ui.NewSignal(0),
		clicked:       map[string]int{},
		rightClicked:  map[string]bool{},
		doubleClicked: map[string]bool{},
		changed:       map[string]bool{},
		submitted:     map[string]bool{},
		dismissed:     map[string]bool{},
		shortcuts:     map[shortcutKey]bool{},
		hovered:       map[string]bool{},
		clickable:     map[string]bool{},
		pressed:       map[string]bool{},
		focused:       map[string]bool{},
		hoverQueried:  map[string]bool{},
		pressQueried:  map[string]bool{},
		states:        map[string]*nodeState{},
		seen:          map[string]bool{},
		inputs:        map[string]*inputState{},
		pendingBool:   map[string]bool{},
		pendingText:   map[string]string{},
		focusReq:      map[string]int{},
		now:           time.Now(),
	}
}

// mount 在 beta 视图构建期调用:建根容器 + 版本 effect。
func (c *Context) mount() {
	c.beta = ui.Current()
	// 右键菜单与菜单按钮一律窗口内自绘(PopoverMenus):按主题
	// 外观绘制,锚点/翻转/键盘导航由 mygo 负责,不用操作系统
	// 样式;文本输入的编辑菜单同走自绘。菜单栏/托盘/Dock 菜单
	// 不受此设置影响,仍由系统显示(托盘面板是自绘 Flyout)。
	c.beta.SetMenuPresentation(ui.PopoverMenus)
	root := c.stateFor("root", "column")
	// 根可聚焦并自动聚焦:无输入框聚焦时全局快捷键(↑↓/Esc/Ctrl+K)
	// 也能到达;输入框聚焦时未消费的键冒泡到根。
	c.rootEl = ui.Column().Focusable().AutoFocus().
		Style(style.Width(style.Fill), style.Height(style.Fill)).
		OnKey(func(ev ui.KeyEvent) bool {
			if !c.inputFocused {
				c.shortcuts[shortcutKey{ev.Mods, ev.Key}] = true
				c.bumpPosted()
			}
			return false
		}).
		Children(func() {
			c.renderKids(root)
		})
	// 全局按键:窗口级快捷键与 Escape 等经根元素 OnKey 收集。
	ui.Effect(func() {
		c.version.Get()
		c.runFrame()
	})
}

// Invalidate 请求下一帧(任意 goroutine 可调:经 beta Post 回主线程)。
func (c *Context) Invalidate() {
	if c == nil {
		return
	}
	if c.beta != nil {
		c.beta.Post(func() { c.version.Update(func(v int) int { return v + 1 }) })
		return
	}
	c.version.Update(func(v int) int { return v + 1 })
}

// bump 在主线程事件回调里请求重跑描述。
func (c *Context) bump() {
	c.version.Update(func(v int) int { return v + 1 })
}

// bumpPosted 把重跑描述推迟到当前事件分发结束:按键处理中途
// 同步重建树会打断 beta 的文本编辑/焦点。
func (c *Context) bumpPosted() {
	if c.beta != nil {
		c.beta.Post(func() { c.bump() })
		return
	}
	c.bump()
}

// focusEdge 报告 key 的这次 Focus/AutoFocus 请求是不是上升沿:
// 上一帧(或本帧)已经请求过的是每帧重调的延续,不再给焦点;
// 隔过至少一帧没请求后再调,才是新的聚焦意图。
func (c *Context) focusEdge(key string) bool {
	if c.focusReq == nil {
		c.focusReq = map[string]int{}
	}
	last, ok := c.focusReq[key]
	c.focusReq[key] = c.frameCount
	return !ok || last < c.frameCount-1
}

// Key 给下一个建的元素指定稳定身份(列表行、皮肤单选等)。
func (c *Context) Key(key any) *Context {
	c.nextKey, c.keySet = key, true
	return c
}

// Now 返回本帧时间。
func (c *Context) Now() time.Time {
	if c.beta != nil {
		return c.beta.Now()
	}
	return c.now
}

// Size 返回窗口内容尺寸。
func (c *Context) Size() (float32, float32) {
	if c.beta != nil {
		s := c.beta.Size().Get()
		return s.Width, s.Height
	}
	return c.sizeW, c.sizeH
}

// Theme 返回当前 beta 主题(Accent/Dark 等)。
func (c *Context) Theme() *Theme {
	if c.beta != nil {
		return c.beta.Theme()
	}
	return &Theme{Dark: c.themeDark}
}

// SetTheme 设置窗口主题(固定明/暗)。
func (c *Context) SetTheme(t *Theme) {
	if c.beta != nil && t != nil {
		c.beta.SetTheme(t)
	}
	if t != nil {
		c.themeDark, c.themeSet = t.Dark, true
	}
}

// SetThemes 设置明/暗双主题跟随系统。
func (c *Context) SetThemes(light, dark *Theme) {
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

func (c *Context) TitleBar() TitleBarInfo {
	if c.beta != nil {
		b := c.beta.TitleBar().Get()
		return TitleBarInfo{Height: b.Height, Left: b.Left, Right: b.Right}
	}
	return TitleBarInfo{Height: c.titleBarH}
}

// Span 是富文本片段。
type Span struct {
	Text       string
	Color      Color
	Weight     int
	Background Color
	Radius     float32
}

// WriteClipboard 写系统剪贴板。
func (c *Context) WriteClipboard(text string) {
	if c.beta != nil {
		c.beta.WriteClipboard(text)
	}
}

// Services 返回窗口服务句柄。
func (c *Context) Services() Services { return Services{c: c} }

// Shortcut 报告本帧是否按了 mods+key(窗口级),并消费这次按键:
// 同一帧内只有第一个查询者拿到 true。一次 Esc 只应关一层——
// 不消费时供应商页清词与退出、设置页打开放弃确认与弹窗自己
// 的 Esc 关闭会在同一帧连环触发,一按到底。
func (c *Context) Shortcut(mods Modifiers, key Key) bool {
	k := shortcutKey{mods, key}
	if !c.shortcuts[k] {
		return false
	}
	delete(c.shortcuts, k)
	return true
}

// OnShortcut 注册窗口级快捷键回调(帧内调用,下一帧按键时触发)。
func (c *Context) OnShortcut(mods Modifiers, key Key, fn func()) {
	if c.Shortcut(mods, key) && fn != nil {
		fn()
	}
}

// After 安排 d 后的一帧(动画/延迟关闭用)。
func (c *Context) After(d time.Duration) {
	if c.beta != nil {
		c.beta.After(d, func() { c.bump() })
		return
	}
	time.AfterFunc(d, func() { c.Invalidate() })
}

// Root 返回根元素句柄(浮层锚点等)。
func (c *Context) Root() Element {
	return Element{c: c, n: &vnode{key: "root", kind: "column"}}
}

// Valid 报告上下文是否在帧内。
func (c *Context) Valid() bool { return c != nil }

func keyString(k any) string { return fmt.Sprintf("%#v", k) }
