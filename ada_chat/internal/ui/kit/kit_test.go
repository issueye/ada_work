package kit

import (
	"image/color"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/icons/lucide"
	onevra "github.com/oneo-me/onevra/source/theme"
)

func rgba(c mui.Color) color.RGBA { return color.RGBA{c.R, c.G, c.B, c.A} }

func TestButtonUsesOnevraPrimaryAndReportsClick(t *testing.T) {
	clicked := false
	tt := mui.NewTester(func(c *mui.Context) {
		c.SetTheme(onevra.LightPalette())
		mui.Column(c).Fill().Center().Children(func() {
			if Button(c, "保存", action.ButtonProps{Variant: action.Primary}).Clicked() {
				clicked = true
			}
		})
	}, 360, 200)
	tt.Frame()
	info, ok := tt.AccessByRole(mui.RoleButton, "保存")
	if !ok {
		t.Fatalf("Onevra 按钮没有可访问名称: %v", tt.Texts())
	}
	img := tt.Image()
	px := img.RGBAAt(int(info.Bounds.X+6), int(info.Bounds.Y+info.Bounds.H/2))
	if px != rgba(onevra.LightPalette().Accent) {
		t.Errorf("主按钮填充 = %v, want Onevra accent %v", px, rgba(onevra.LightPalette().Accent))
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !clicked {
		t.Fatal("点击 Onevra 主按钮后 Clicked() 没有报告")
	}
}

func TestBadgeUsesOnevraControl(t *testing.T) {
	tt := mui.NewTester(func(c *mui.Context) {
		c.SetTheme(onevra.LightPalette())
		mui.Column(c).Padding(16).Gap(12).Children(func() {
			Tag(c, "已完成", display.TagProps{Color: display.TagSuccess})
			Tag(c, "待处理", display.TagProps{})
		})
	}, 360, 220)
	tt.Frame()
	if !tt.HasText("已完成") || !tt.HasText("待处理") {
		t.Fatalf("徽章文字丢失: %v", tt.Texts())
	}
}

// TestCompactActionIconKeepsDesktopHitArea 守住宿主适配：Onevra Compact 原生
// 20×20，宿主图标动作统一扩为 32×32 的透明命中区，避免消息操作栏等紧邻按钮
// 低于 WCAG 2.5.8 的 24px 基线并降低误触。
func TestCompactActionIconKeepsDesktopHitArea(t *testing.T) {
	tt := mui.NewTester(func(c *mui.Context) {
		c.SetTheme(onevra.LightPalette())
		mui.Column(c).Padding(16).Children(func() {
			ActionIcon(c, lucide.Copy(), action.ActionIconProps{Size: lobetheme.Small, Title: "复制回复"})
		})
	}, 200, 120)
	tt.Frame()
	info, ok := tt.AccessByRole(mui.RoleButton, "复制回复")
	if !ok {
		t.Fatalf("图标按钮没有可访问名称: %v", tt.Texts())
	}
	if info.Bounds.W != 32 || info.Bounds.H != 32 {
		t.Fatalf("紧凑图标动作命中区 = %.0f×%.0f, want 32×32", info.Bounds.W, info.Bounds.H)
	}
}

// TestDestructiveConfirmLabels 守住危险确认按钮的显式文案名单：删除/清空
// 等不可逆或放弃性动作使用危险实心键，普通确认操作不会被误染红。
func TestDestructiveConfirmLabels(t *testing.T) {
	for _, label := range []string{"删除", "确认移除", "移出", "清空", "放弃更改"} {
		if !destructiveConfirmLabel(label) {
			t.Errorf("%q 应识别为危险确认", label)
		}
	}
	for _, label := range []string{"保存", "保存模型", "创建", "重命名", "允许一次", "拒绝", "取消"} {
		if destructiveConfirmLabel(label) {
			t.Errorf("%q 不应识别为危险确认", label)
		}
	}
}

func TestModalConfirmCancelAndClose(t *testing.T) {
	t.Run("取消由 Onevra Dialog 关闭", func(t *testing.T) {
		open, confirmed := true, false
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(onevra.LightPalette())
			if Modal(c, &open, feedback.ModalProps{Title: "重命名对话", OkText: "重命名"}, func() {
				mui.Text(c, "取一个在列表里好认的名字。")
			}) {
				confirmed = true
			}
		}, 620, 480)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.AccessByRole(mui.RoleDialog, "重命名对话"); !ok || !tt.HasText("取一个在列表里好认的名字。") {
			t.Fatalf("Onevra Dialog 未显示标题/正文: %v", tt.Texts())
		}
		if _, ok := tt.AccessByRole(mui.RoleButton, "关闭"); !ok {
			t.Fatal("标题栏缺少 Onevra 图标关闭按钮")
		}
		if err := tt.Click("取消"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if open || confirmed {
			t.Fatalf("取消后 open=%v confirmed=%v", open, confirmed)
		}
	})

	t.Run("确认返回 true 并保留调用方关闭权", func(t *testing.T) {
		open, confirmed := true, false
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(onevra.DarkPalette())
			if Modal(c, &open, feedback.ModalProps{Title: "删除模型", OkText: "删除", CancelText: "保留"}, func() {
				mui.Text(c, "确定删除该模型?")
			}) {
				confirmed = true
				// 真实调用方会在成功处理完成后自行关闭;校验失败时可保持打开。
			}
		}, 620, 480)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if err := tt.Click("删除"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !confirmed || !open {
			t.Fatalf("确认帧 confirmed=%v open=%v; want true/true", confirmed, open)
		}
	})
}
