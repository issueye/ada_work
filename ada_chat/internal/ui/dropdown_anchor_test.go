package ui_test

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestBotThinkingDropdownAnchored 守住新建机器人弹窗里思考等级
// 下拉贴合字段(真机截图 image-1556ee39:面板漂移到窗口右上角):
// 选项左缘与触发器对齐、顶边贴触发器下方,宽/窄两档都成立。
// 截图经 ADA_CHAT_SHOT_DIR 落盘供人工核对。
func TestBotThinkingDropdownAnchored(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"wide", 1180, 820}, {"narrow", 620, 760}} {
		t.Run(size.name, func(t *testing.T) {
			a := baseApp(t)
			a.Workspace = t.TempDir()
			a.Prefs.ThinkingTags = []string{"low", "medium", "high", "max"}
			a.Prefs.Providers = []app.Provider{{
				ID: "p", Name: "供应商", Kind: "openai", Model: "model-a",
				Models: []app.ModelSpec{{ID: "model-a", Thinking: "max"}},
			}}
			a.Prefs.ActiveProvider = "p"
			a.Prefs.Model = "model-a"
			u := ui.New(a)
			tt := hostui.NewTester(u.Root(), size.w, size.h)
			tt.Frame()
			if err := tt.Click("新建机器人"); err != nil {
				t.Fatalf("打开对话框失败: %v", err)
			}
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			trig, ok := tt.Find("跟随模型")
			if !ok {
				t.Fatalf("找不到思考等级触发器,texts=%v", tt.Texts())
			}
			if err := tt.Click("跟随模型"); err != nil {
				t.Fatalf("打开思考等级下拉失败: %v", err)
			}
			tt.Advance(150 * time.Millisecond)
			tt.Frame()
			tt.Frame()
			low, ok := tt.Find("low")
			if !ok {
				t.Fatalf("下拉缺少 low,texts=%v", tt.Texts())
			}
			max, ok := tt.Find("max")
			if !ok {
				t.Fatalf("下拉缺少 max,texts=%v", tt.Texts())
			}
			t.Logf("%s 触发器文本=%+v low=%+v max=%+v", size.name, trig, low, max)
			// 选项文字左缘应在触发器文字左缘附近(面板同宽左对齐),
			// 不得漂到窗口右上角。
			if low.X < trig.X-24 || low.X > trig.X+24 {
				t.Fatalf("low 左缘 %v 与触发器左缘 %v 脱离", low.X, trig.X)
			}
			// 下方贴合,或下方空间不足时翻上且面板底边贴触发器上方。
			below := low.Y >= trig.Y && low.Y <= trig.Y+120
			above := max.Y+max.H <= trig.Y+8 && max.Y+max.H >= trig.Y-40
			if !below && !above {
				t.Fatalf("面板未贴触发器:low 顶边 %v max 底边 %v 触发器 %v", low.Y, max.Y+max.H, trig.Y)
			}
			if max.Y+max.H > float32(size.h) {
				t.Fatalf("面板底边 %v 超出窗口高 %d", max.Y+max.H, size.h)
			}
			shot(t, tt, "dropdown-anchor-"+size.name+".png")
		})
	}
}
