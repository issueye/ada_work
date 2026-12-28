package ui

import (
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/design"
)

// TestSkinPickerSelectsAndSavesFixedAppearance 守住设置 → 外观与输入 → 界面
// 皮肤：目录同时列出默认 Onevra 与 Bowel 包，单选控件向读屏暴露选中态；
// 选择固定暗色的「荧光屏」只改草稿，保存后写盘并立即把整窗切到该皮肤的
// 暗色调色板，即使 Theme 偏好是浅色/跟随系统。
func TestSkinPickerSelectsAndSavesFixedAppearance(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.settingsTab = settingsTabInput
	u.onboardActive = false
	tt := hostui.NewTester(u.Root(), 1192, 1200)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"界面皮肤", "A哒 · 原生", "荧光屏", "蓝图", "樱", "极光"} {
		if !tt.HasText(want) {
			t.Fatalf("皮肤选择器缺少 %q: %v", want, tt.Texts())
		}
	}
	native, ok := tt.AccessByRole(ui.RoleRadio, "A哒 · 原生")
	// 格子必须真画出预览+名称:高度远大于旧 18px 空条,名称文本落在格内。
	if native.Bounds.H < 60 {
		t.Fatalf("皮肤格高度=%v,预览/名称被裁掉: %+v", native.Bounds.H, native.Bounds)
	}
	if r, ok := tt.Find("荧光屏"); !ok || r.W < 20 || r.H < 10 {
		t.Fatalf("皮肤名称文本几何异常: ok=%v rect=%+v", ok, r)
	}
	if !ok || !native.Checked {
		t.Fatalf("默认应选中原生皮肤: ok=%v checked=%v", ok, native.Checked)
	}
	shotSettings(t, tt, "settings-skin-catalog.png")
	if err := tt.Click("荧光屏"); err != nil {
		t.Fatalf("选择荧光屏失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	choose, _ := tt.AccessByRole(ui.RoleRadio, "荧光屏")
	if !choose.Checked {
		t.Fatal("点选后荧光屏应成为选中皮肤")
	}
	if a.Prefs.Skin != "" {
		t.Fatalf("保存前不应提前改写偏好: %q", a.Prefs.Skin)
	}
	shotSettings(t, tt, "settings-skin-selected.png")
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("保存皮肤失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if a.Prefs.Skin != "phosphor" {
		t.Fatalf("保存后 Prefs.Skin=%q want phosphor", a.Prefs.Skin)
	}
	if u.settingsPageOpen {
		t.Fatal("保存后应离开设置页")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || !strings.Contains(string(raw), `"skin": "phosphor"`) {
		t.Fatalf("皮肤应落盘到配置: err=%v raw=%s", err, raw)
	}
	want := design.ConfigForSkin("terracotta", "phosphor").Tokens(true).BgLayout
	if got := tt.Image().RGBAAt(4, 420); got.R != want.R || got.G != want.G || got.B != want.B {
		t.Fatalf("荧光屏固定暗色应已整窗生效: pixel=%v want=%v", got, want)
	}
	// 再次打开设置，选中态仍指向已保存的皮肤。
	u.openSettings()
	u.settingsTab = settingsTabInput
	tt.Frame()
	tt.Frame()
	again, ok := tt.AccessByRole(ui.RoleRadio, "荧光屏")
	if !ok || !again.Checked {
		t.Fatalf("重新打开设置应选中荧光屏: ok=%v checked=%v", ok, again.Checked)
	}
}
