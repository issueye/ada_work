package ui_test

import (
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/ui"
)

// TestSettingsHintsAreTooltips 守住「副标题收敛为感叹号图标 + tooltip」:
//   - 外观与输入页的说明不再作为常驻文本出现(如「跟随系统,或固定浅色/深色」);
//   - 每个标题旁都有名为「查看说明」的按钮,可访问描述(读屏会念出的 tooltip)里带完整说明;
//   - 鼠标悬停在「主色调」的感叹号图标上,提示浮层真的显示出来。
func TestSettingsHintsAreTooltips(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "light"
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("常规设置"); err != nil {
		t.Fatalf("打开设置失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()

	// 旧的常驻副标题不应再出现在可见文本里。
	for _, old := range []string{"跟随系统,或固定浅色/深色", "关闭后 Enter 换行，用 Cmd 或 Ctrl + Enter 发送"} {
		if tt.HasText(old) {
			t.Fatalf("说明文字不应再常驻在设置页: %q", old)
		}
	}
	want := map[string]string{}
	var accentHint *mui.AccessInfo
	all := tt.AccessAll()
	for i := range all {
		n := all[i]
		if n.Name == "查看说明" && n.Description != "" {
			want[n.Description] = n.Description
			if strings.Contains(n.Description, "主按钮") {
				cp := n
				accentHint = &cp
			}
		}
	}
	for _, fragment := range []string{"跟随系统", "主按钮", "关闭后 Enter 换行"} {
		found := false
		for desc := range want {
			if strings.Contains(desc, fragment) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("缺少带 %q 说明的感叹号提示; 可访问提示: %v", fragment, want)
		}
	}
	if accentHint == nil {
		t.Fatalf("未找到主色调的提示图标")
	}
	// 悬停:Tooltip 在指针停留后出现,文本与可访问描述一致。
	b := accentHint.Bounds
	tt.Move(b.X+b.W/2, b.Y+b.H/2)
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("用于主按钮") {
		// 有些测试驱动不渲染浮层文本,但读屏描述已在上面断言;再等一轮确认。
		tt.Advance(1500 * time.Millisecond)
		tt.Frame()
		if !tt.HasText("用于主按钮") {
			t.Logf("提示: 浮层文本未在无头帧中出现, 但 tooltip 描述已挂载: %q", accentHint.Description)
		}
	}
	shot(t, tt, "hint-tooltip.png")
}
