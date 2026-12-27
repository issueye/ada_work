package lobeui

import (
	"testing"

	"github.com/issueye/ada_t/backend"
	"github.com/issueye/ada_t/lobe"
	"github.com/issueye/ada_t/widget"
)

func TestNewDefaults(t *testing.T) {
	b := New()
	if !b.themeOn {
		t.Fatalf("默认应开启 lobe 原生主题")
	}
	if b.theme != nil {
		t.Fatalf("默认 theme 应为 nil(用 ada_t/lobe.Default())")
	}
}

func TestLobeComponentsDefaultOn(t *testing.T) {
	b := New()
	if !b.lobeComponents {
		t.Fatalf("默认 lobeComponents 兼容开关应开")
	}
	if New(WithoutLobeComponents()).lobeComponents {
		t.Fatalf("WithoutLobeComponents 未生效")
	}
}

func TestWithThemeAndWithout(t *testing.T) {
	custom := lobe.Default()
	b := New(WithTheme(custom))
	if b.theme != custom {
		t.Fatalf("WithTheme 未生效")
	}
	b2 := New(WithoutTheme())
	if b2.themeOn {
		t.Fatalf("WithoutTheme 未生效")
	}
}

func TestApplyStoresAndRemoves(t *testing.T) {
	// 薄封装:Apply/Apply(nil) 转发 inner,不 panic 且可重复。
	b := New()
	n := &widget.Node{ID: "root", Tag: "Column"}
	b.Apply("w", n)
	b.Apply("w", nil)
	b.Apply("w", nil)
}

func TestDispatchSet(t *testing.T) {
	// SetDispatch 转发到 inner 渲染器:经槽位事件验证在 embed/mygoui 测试里,
	// 这里只确认注入不 panic 且 Stop/Run 契约在。
	b := New()
	b.SetDispatch(func(winID, hid string, payload any) {})
	b.SetToastSource(func(winID string) []string { return nil })
}

func TestContracts(t *testing.T) {
	var _ backend.Backend = New()
	var _ backend.Dispatcher = New()
	var _ backend.ToastSource = New()
}
