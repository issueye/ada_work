package hostui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// ToastType 是提示语义类型。
type ToastType int

const (
	ToastInfo ToastType = iota
	ToastSuccess
	ToastWarning
	ToastError
)

// ToastProps 是一条提示的入参(标题/说明/类型/可选动作)。
type ToastProps struct {
	ID          string
	Title       string
	Description string
	Type        ToastType
	Timeout     time.Duration
	Action      string
	OnAction    func()
}

// ToastItem 是队列里待呈现的提示(绘制层读)。
type ToastItem struct {
	ID          int
	Title       string
	Description string
	Kind        string // info/success/warning/error
	Action      string
	OnAction    func()
	expires     time.Time
}

const toastTTL = 6 * time.Second

// toastActionTTL 是带动作(撤销等)的提示存活时长:动作是
// 用户要够得着的操作,6 秒消失等于撤销入口被藏(UI v2
// 批3),延长到 30 秒;仍可手动关闭。
const toastActionTTL = 30 * time.Second

// ShowToast 把提示加入窗口队列,由宿主 Toasts 绘制层呈现。
func ShowToast(c *Context, p ToastProps) {
	if c == nil {
		return
	}
	kind := "info"
	switch p.Type {
	case ToastSuccess:
		kind = "success"
	case ToastWarning:
		kind = "warning"
	case ToastError:
		kind = "error"
	}
	ttl := p.Timeout
	if ttl <= 0 {
		ttl = toastTTL
		if p.Action != "" && p.OnAction != nil {
			ttl = toastActionTTL
		}
	}
	c.showToast(p.Title, p.Description, kind, p.Action, p.OnAction, ttl)
}

func (c *Context) showToast(title, description, kind, action string, onAction func(), ttl time.Duration) {
	c.pruneToasts()
	c.toastSeq++
	items := append(append([]ToastItem(nil), c.toasts.Peek()...), ToastItem{
		ID:    c.toastSeq,
		Title: title, Description: description, Kind: kind,
		Action: action, OnAction: onAction,
		expires: c.Now().Add(ttl),
	})
	if len(items) > 4 {
		items = items[len(items)-4:]
	}
	c.toasts.Set(items)
	c.Invalidate()
	// 到期唤醒一帧,把过期条目真移除。
	c.After(ttl)
}

func (c *Context) pruneToasts() {
	items := c.toasts.Peek()
	if len(items) == 0 {
		return
	}
	now := c.Now()
	kept := make([]ToastItem, 0, len(items))
	for _, t := range items {
		if t.expires.After(now) {
			kept = append(kept, t)
		}
	}
	if len(kept) != len(items) {
		c.toasts.Set(kept)
	}
}

// Toasts 返回当前未过期的提示队列(绘制层信号)。
func (c *Context) Toasts() []ToastItem {
	c.pruneToasts()
	return c.toasts.Peek()
}

// ToastsSignal 返回提示队列信号(retained 绘制层绑定)。
func (c *Context) ToastsSignal() *ui.Signal[[]ToastItem] {
	return c.toasts
}

// DismissToast 关闭第 i 条提示。
func (c *Context) DismissToast(i int) {
	items := c.toasts.Peek()
	if i < 0 || i >= len(items) {
		return
	}
	kept := append(append([]ToastItem(nil), items[:i]...), items[i+1:]...)
	c.toasts.Set(kept)
}
