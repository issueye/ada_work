// Package motion 是 lobe-mygo motion 的替代:过渡规格占位
// (beta 元素过渡由样式 Enter/Exit 承担,这里保留调用口径)。
package motion

import (
	"time"

	"ada_chat/internal/mui"
)

type Side int

const (
	Left Side = iota
	Right
	Top
	Bottom
)

// EaseOut 是缓出曲线占位。
var EaseOut mui.Easing = func(t float32) float32 { return 1 - (1-t)*(1-t) }

func Drawer(from Side) mui.ElementTransition {
	return mui.ElementTransition{Duration: 240 * time.Millisecond, ExitDuration: 200 * time.Millisecond, Ease: EaseOut, ExitEase: EaseOut}
}
func Popup() mui.ElementTransition            { return mui.ElementTransition{} }
func Modal() mui.ElementTransition            { return mui.ElementTransition{} }
func Backdrop() mui.ElementTransition         { return mui.ElementTransition{} }
func Toast(from Side) mui.ElementTransition   { return mui.ElementTransition{} }
func Collapse() mui.ElementTransition         { return mui.ElementTransition{} }
