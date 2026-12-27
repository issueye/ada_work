// Package form 是 lobe-mygo form 的替代:草稿值/脏检查/字段错误
// 的最小表单状态(设置页草稿语义:Values 编辑、ResetTo 重置基线、
// IsDirty 与基线比较、SetError 字段错误展示)。
package form

import (
	"reflect"
	"time"

	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"
)

type Variant int

const (
	Outlined Variant = iota
	Filled
	Borderless
)

type Layout int

const (
	Horizontal Layout = iota
	Vertical
)

type ValidateOn int

const (
	ValidateOnChange ValidateOn = iota
	ValidateOnBlur
	ValidateOnSubmit
)

// Form 持有草稿值与基线。
type Form[T any] struct {
	Values   T
	baseline T
	errors   map[string]string
}

func New[T any](initial T) *Form[T] {
	return &Form[T]{Values: initial, baseline: initial, errors: map[string]string{}}
}

// ResetTo 把草稿与基线一起重置为 v(打开设置/保存成功后)。
func (f *Form[T]) ResetTo(v T) {
	f.Values = v
	f.baseline = v
	f.errors = map[string]string{}
}

// IsDirty 报告草稿是否偏离基线。
func (f *Form[T]) IsDirty() bool {
	return !reflect.DeepEqual(f.Values, f.baseline)
}

// SetError 设置字段错误(空串清除)。
func (f *Form[T]) SetError(name, msg string) {
	if f.errors == nil {
		f.errors = map[string]string{}
	}
	if msg == "" {
		delete(f.errors, name)
		return
	}
	f.errors[name] = msg
}

// Error 返回字段错误。
func (f *Form[T]) Error(name string) string { return f.errors[name] }

// Host 是 Field/View 接受的表单句柄。
type Host interface{ formHost() *host }

type host struct {
	errors map[string]string
}

func (f *Form[T]) formHost() *host {
	if f.errors == nil {
		f.errors = map[string]string{}
	}
	return &host{errors: f.errors}
}

type Props[T any] struct {
	Variant Variant
	Layout  Layout
	Gap     float32
}

type FieldProps struct {
	Name             string
	Label, Desc, Tag string
	Value            any
	Required         bool
	RequiredText     string
	Validate         func() string
	ValidateAsync    func(ctx interface{ Done() <-chan struct{} }, value any) string
	ValidateDebounce time.Duration
	ValidateOn       ValidateOn
	Deps             []string
	Layout           Layout
	MinWidth         float32
}

// View 画表单容器(纵向排列字段)。
func View[T any](c *mui.Context, f *Form[T], p Props[T], content func()) mui.Element {
	e := mui.Column(c).Gap(p.Gap)
	e.Children(content)
	return e
}

// Field 画一个字段:标签/说明 + 控件 + 错误行。
func Field(c *mui.Context, f Host, p FieldProps, control func()) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Column(c).Gap(6).PaddingY(8)
	e.Children(func() {
		if p.Label != "" {
			mui.Text(c, p.Label).FontSize(13).FontWeight(600).TextColor(tk.Text)
		}
		if p.Desc != "" {
			mui.Text(c, p.Desc).FontSize(12).TextColor(tk.TextSecondary)
		}
		if control != nil {
			control()
		}
		err := ""
		if f != nil && p.Name != "" {
			err = f.formHost().errors[p.Name]
		}
		if err == "" && p.Validate != nil {
			err = p.Validate()
		}
		if err != "" {
			mui.Text(c, err).FontSize(12).TextColor(tk.ErrorText)
		}
	})
	return e
}
