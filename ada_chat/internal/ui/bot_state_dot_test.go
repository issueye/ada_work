package ui

import (
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

// TestBotStateDotOnAvatarCorner 守住侧栏机器人状态点的位置:它应叠在头像
// 右下角,而不是跑到行的最右端(那里原来和折叠箭头挤在一起,和头像对不上)。
func TestBotStateDotOnAvatarCorner(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Prefs.Theme = "light"
	a.Bots = []*app.Bot{{ID: 1, Name: "甲机器人", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", BotID: 1}}
	u := New(a)
	tt := mui.NewTester(u.Root, 980, 760)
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
	if cx >= int(row.Bounds.X+50) || cy <= int(row.Bounds.Y+row.Bounds.H/2) {
		t.Fatalf("状态点应在头像右下角: row=%+v dot=(%d,%d)", row.Bounds, cx, cy)
	}
	teamShot(t, tt, "bot-state-dot.png")
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
