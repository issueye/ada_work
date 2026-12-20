package ui_test

import (
	"image/color"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	sk "ada_chat/internal/skins"
	"ada_chat/internal/ui"
)

// TestBowelSkinsLookAppliedToWholeWorkspace 用真实 Onevra 工作区渲染几个
// 代表性的 Bowel 皮肤：终端绿的荧光屏（固定暗色、等宽、直角）、樱（浅色、
// 大圆角）、蓝图（浅色方角）、黑曜（暗色）。断言整窗背景来自皮肤 palette、
// 正文/会话仍正常，并输出人工核对截图。
func TestBowelSkinsLookAppliedToWholeWorkspace(t *testing.T) {
	for _, tc := range []struct {
		id    string
		dark  bool
		theme string
	}{
		{"phosphor", true, "light"}, // 固定暗色：即使偏好浅色也呈暗色
		{"sakura", false, "light"},
		{"blueprint", false, "light"},
		{"obsidian", true, "dark"},
		{"paper", true, "dark"}, // 双色包跟随 Theme 走暗色调色板
	} {
		t.Run(tc.id, func(t *testing.T) {
			a := onevraWorkspaceApp(t)
			a.Prefs.Skin = tc.id
			a.Prefs.Theme = tc.theme
			u := ui.New(a)
			tt := mui.NewTester(u.Root, 1180, 820)
			tt.Frame()
			tt.Advance(350 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("整理设置页视觉") || !tt.HasText("已经按 Onevra 的风格整理完成：") {
				t.Fatalf("皮肤 %s 下工作区内容应完整渲染: %v", tc.id, tt.Texts())
			}
			tk := design.ConfigForSkin("terracotta", tc.id).Tokens(tc.dark)
			wantSurface := color.RGBA{tk.BgLayout.R, tk.BgLayout.G, tk.BgLayout.B, 255}
			if got := tt.Image().RGBAAt(120, 330); got != wantSurface {
				t.Fatalf("%s 侧栏底 = %v, want palette %v", tc.id, got, wantSurface)
			}
			wantCard := color.RGBA{tk.BgContainer.R, tk.BgContainer.G, tk.BgContainer.B, 255}
			if got := tt.Image().RGBAAt(600, 170); got != wantCard {
				t.Fatalf("%s 主卡片底 = %v, want palette card %v", tc.id, got, wantCard)
			}
			p, _ := sk.Lookup(tc.id)
			if design.SkinOf(tk) != tc.id {
				t.Fatalf("applied token skin=%q want %q", design.SkinOf(tk), tc.id)
			}
			if p.FixedMode() != "" && design.SkinFixedMode(tc.id) != p.FixedMode() {
				t.Fatalf("%s fixed appearance mismatch", tc.id)
			}
			shot(t, tt, "skin-"+tc.id+"-workspace.png")
		})
	}
}
