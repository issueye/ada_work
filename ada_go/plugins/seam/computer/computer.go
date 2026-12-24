// Package computer 是 `seam/computer` 的契约层:显示器、截屏的请求/结果、装饰器链与错误码。
//
// 契约来源:docs/seam-computer.md。实现属于 plugins/provider/*,策略属于 plugins/policy/*。
// 本包只放类型与注册表,不做任何判定。
//
// 「计算机」在这里指 agent 运行所在的那台机器的屏幕(后续可扩展到鼠标/键盘/窗口)。
// 图片字节只留在 Go 侧:seam 里的 []byte 不进 JSON 边界(AGENTS §5.6),
// 由工具插件决定怎样交给模型。
package computer

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"image"
	"sort"
	"sync"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// 错误码(seam-api §1.2 的词汇)。
const (
	CodeDenied  seamerr.Code = "EDENIED"
	CodeInvalid seamerr.Code = "EINVALID"
)

// 默认值与上限。
//
// DefaultMaxEdge 取 1568:主流视觉模型在长边超过约 1568 像素后会自行缩小,
// 再大的图只会增加传输体积,不会让模型看得更清楚。
const (
	DefaultMaxEdge = 1568
	MinMaxEdge     = 320
	MaxMaxEdge     = 4096

	FormatPNG  = "png"
	FormatJPEG = "jpeg"
)

// Monitor 是一块显示器。
//
// Bounds 是物理像素、虚拟桌面坐标:原点在主屏左上角,副屏可能落在负坐标区。
// Scale 是系统缩放(DPI / 96);Scale 不为 1 时,逻辑坐标 = 物理坐标 / Scale。
type Monitor struct {
	Index   int
	Primary bool
	Bounds  image.Rectangle
	Scale   float64
}

// Width 返回显示器的物理像素宽度。
func (m Monitor) Width() int { return m.Bounds.Dx() }

// Height 返回显示器的物理像素高度。
func (m Monitor) Height() int { return m.Bounds.Dy() }

// Region 是显示器内的一个矩形:相对该显示器左上角的物理像素。
type Region struct {
	X, Y, Width, Height int
}

// Rect 把区域平移到虚拟桌面坐标。
func (r Region) Rect(m Monitor) image.Rectangle {
	return image.Rect(m.Bounds.Min.X+r.X, m.Bounds.Min.Y+r.Y, m.Bounds.Min.X+r.X+r.Width, m.Bounds.Min.Y+r.Y+r.Height)
}

// MonitorActive 是 Request.Monitor 的特殊值:鼠标所在的显示器,取不到光标时退回主屏。
// 零值 0 就是索引 0,不含「省略」的意思。
const MonitorActive = -1

// Request 是一次截屏请求。
type Request struct {
	// Monitor 是显示器索引(Monitor.Index,见 Monitors),或 MonitorActive。
	Monitor int
	// Region 为 nil 时截整块显示器。
	Region *Region
	// MaxEdge 是返回图片长边的上限,原图更长时等比缩小;0 表示 DefaultMaxEdge。
	MaxEdge int
	// Format 是 png 或 jpeg;空值表示 png。
	Format string
}

// Image 是编码后的图片。
//
// Data 是完整的文件字节(png/jpeg),不是 base64;它只在 Go 侧流转,
// 需要跨边界的调用方自己决定编码方式。
type Image struct {
	MimeType string
	Data     []byte
	Width    int
	Height   int
}

// Capture 是一次截屏的结果。
type Capture struct {
	Monitor Monitor
	Image   Image
	// SourceWidth / SourceHeight 是截取区域在屏幕上的原始像素尺寸;
	// Scale 是返回图片相对原图的缩放比例(Image.Width / SourceWidth)。
	SourceWidth  int
	SourceHeight int
	Scale        float64
}

// Screen 是「看屏幕」的契约。
//
// 后续的鼠标/键盘/窗口能力以可选扩展接口追加(同 seam/agent.ImageRunner 的做法),
// 不改本接口。
type Screen interface {
	// Monitors 列出当前连接的显示器,索引即 Monitor.Index。
	Monitors(ctx context.Context) ([]Monitor, error)
	// Capture 截取一块显示器或其中的区域,返回缩小并编码后的图片。
	Capture(ctx context.Context, req Request) (Capture, error)
}

// Denied 构造安全闸拒绝(source=approval|cap)。
func Denied(source, message string) error {
	return &seamerr.Error{Code: CodeDenied, Provider: "computer", Message: fmt.Sprintf("[source=%s] %s", source, message)}
}

// Invalid 构造 EINVALID。
func Invalid(message string) error {
	return &seamerr.Error{Code: CodeInvalid, Provider: "computer", Message: message}
}

// Chain 是 seam 插件提供的服务值:provider 安装底座,策略注册装饰器。
type Chain struct {
	mu    sync.Mutex
	base  Screen
	items []decoration
	seq   uint64
}

type decoration struct {
	id       uint64
	fn       func(Screen) Screen
	priority int
}

// NewChain 创建空链。
func NewChain() *Chain { return &Chain{} }

// Install 安装底座实现。
func (c *Chain) Install(base Screen) (contract.Dispose, error) {
	if base == nil {
		return nil, Invalid("computer: 底座实现不能为 nil")
	}
	c.mu.Lock()
	if c.base != nil {
		c.mu.Unlock()
		return nil, Invalid("computer: 已安装底座实现")
	}
	c.base = base
	c.mu.Unlock()

	var once bool
	return func(context.Context) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !once && c.base == base {
			c.base = nil
			once = true
		}
		return nil
	}, nil
}

// Decorate 注册装饰器;priority 高者在外层,同级后注册者在外层。
func (c *Chain) Decorate(fn func(Screen) Screen, priority int) (contract.Dispose, error) {
	if fn == nil {
		return nil, Invalid("computer: 装饰器不能为 nil")
	}
	c.mu.Lock()
	c.seq++
	d := decoration{id: c.seq, fn: fn, priority: priority}
	c.items = append(c.items, d)
	c.mu.Unlock()

	var once bool
	return func(context.Context) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if once {
			return nil
		}
		once = true
		for i := range c.items {
			if c.items[i].id == d.id {
				c.items = append(c.items[:i], c.items[i+1:]...)
				break
			}
		}
		return nil
	}, nil
}

// Get 组装当前链;未安装底座返回 EUNIMPLEMENTED。
func (c *Chain) Get() (Screen, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.base == nil {
		return nil, seamerr.New(seamerr.ErrUnimplemented, "computer", "没有安装 computer 实现", false)
	}
	items := make([]decoration, len(c.items))
	copy(items, c.items)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].priority != items[j].priority {
			return items[i].priority < items[j].priority
		}
		return items[i].id < items[j].id
	})
	cur := c.base
	for _, d := range items {
		cur = d.fn(cur)
	}
	return cur, nil
}

// Applied 返回装饰器优先级(外层到内层,诊断用)。
func (c *Chain) Applied() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	items := make([]decoration, len(c.items))
	copy(items, c.items)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].priority != items[j].priority {
			return items[i].priority > items[j].priority
		}
		return items[i].id > items[j].id
	})
	out := make([]int, 0, len(items))
	for _, d := range items {
		out = append(out, d.priority)
	}
	return out
}

// callKey 是 ctx 中保存「发起这次调用的工具调用」的私有键。
type callKey struct{}

type callInfo struct {
	id   string
	name string
}

// WithCall 把工具调用身份放进 ctx:策略层据此把审批请求对应到具体的工具调用,
// 桌面端就能把「需要审批」面板挂到那张工具卡片上。
func WithCall(ctx context.Context, callID, toolName string) context.Context {
	if ctx == nil || callID == "" {
		return ctx
	}
	return context.WithValue(ctx, callKey{}, callInfo{id: callID, name: toolName})
}

// CallFrom 读取发起调用的工具身份;没有时返回 false。
func CallFrom(ctx context.Context) (callID, toolName string, ok bool) {
	if ctx == nil {
		return "", "", false
	}
	v, ok := ctx.Value(callKey{}).(callInfo)
	return v.id, v.name, ok && v.id != ""
}

const pluginID = "seam-computer"

// Plugin 返回 seam/computer 插件:只提供 computer 服务(Chain),不提供实现。
func Plugin() contract.Plugin {
	return contract.Func(pluginID, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("computer", NewChain(), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("computer")
}
