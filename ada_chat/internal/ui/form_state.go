package ui

// prefsForm 是设置草稿状态:Values 编辑、ResetTo 重置基线、
// IsDirty 与基线比较、SetError 字段错误展示(批 E 收尾从
// internal/lobe/form 迁入,lobe 整删;表单控件走 rkit)。
import "reflect"

type prefsForm[T any] struct {
	Values   T
	baseline T
	errors   map[string]string
}

func newPrefsForm[T any](initial T) *prefsForm[T] {
	return &prefsForm[T]{Values: initial, baseline: initial, errors: map[string]string{}}
}

// ResetTo 把草稿与基线一起重置为 v(打开设置/保存成功后)。
func (f *prefsForm[T]) ResetTo(v T) {
	f.Values = v
	f.baseline = v
	f.errors = map[string]string{}
}

// IsDirty 报告草稿是否偏离基线。
func (f *prefsForm[T]) IsDirty() bool {
	return !reflect.DeepEqual(f.Values, f.baseline)
}

// SetError 设置字段错误(空串清除)。
func (f *prefsForm[T]) SetError(name, msg string) {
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
func (f *prefsForm[T]) Error(name string) string { return f.errors[name] }
