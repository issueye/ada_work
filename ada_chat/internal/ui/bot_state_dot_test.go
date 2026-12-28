package ui

import (
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

// TestBotStateDotAfterName 守住侧栏机器人状态点的位置:设计稿里它
// 紧跟机器人名字(左半行、垂直居中),不跑到行右端与折叠箭头挤。
func TestBotStateDotAfterName(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Prefs.Theme = "light"
	a.Bots = []*app.Bot{{ID: 1, Name: "甲机器人", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", BotID: 1}}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()

	row, ok := tt.Access("甲机器人")
	if !ok {
		t.Fatal("侧栏应显示甲机器人")
	}
	want := botStateColor(design.Theme().Config().Tokens(false), app.BotRunning)
	img := tt.Image()
	left, right := 0, 0
	var sumX, sumY int
	for y := int(row.Bounds.Y); y < int(row.Bounds.Y+row.Bounds.H); y++ {
		for x := int(row.Bounds.X); x < int(row.Bounds.X+row.Bounds.W); x++ {
			c := img.RGBAAt(x, y)
			if absInt(int(c.R)-int(want.R)) > 8 ||
				absInt(int(c.G)-int(want.G)) > 8 ||
				absInt(int(c.B)-int(want.B)) > 8 {
				continue
			}
			sumX += x
			sumY += y
			if x < int(row.Bounds.X+row.Bounds.W/2) {
				left++
			} else {
				right++
			}
		}
	}
	if left == 0 {
		t.Fatal("机器人状态点应贴在左侧头像附近")
	}
	if right != 0 {
		t.Fatalf("行右端不应再有状态点像素: left=%d right=%d", left, right)
	}
	cx, cy := sumX/left, sumY/left
	// 头像在 x≈12..32,名字其后;状态点应落在名字之后、行高中央。
	if cx <= int(row.Bounds.X+40) || cx >= int(row.Bounds.X+row.Bounds.W/2) ||
		cy < int(row.Bounds.Y+6) || cy > int(row.Bounds.Y+row.Bounds.H-6) {
		t.Fatalf("状态点应紧跟名字且垂直居中: row=%+v dot=(%d,%d)", row.Bounds, cx, cy)
	}
	uiShot(t, tt, "bot-state-dot.png")
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
