package ui

// 卡顿修复批 4:全局 tick 合并——六个实时面同帧声明只
// 排一拍(批 4 前各排一条 1 秒链,错峰约 3 全帧/秒),
// 到期才续下一拍,无声明不续链。

import (
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestLiveTickMergesAllSurfaces(t *testing.T) {
	u := New(&app.App{})
	declare := true
	tt := hostui.NewTester(hostui.Root{Frame: func(c *hostui.Context) {
		if !declare {
			return
		}
		// 状态条/任务页/任务弹窗/轮次详情/会话弹窗/审批。
		for i := 0; i < 6; i++ {
			u.wantLiveTick(c)
		}
	}}, 800, 600)
	defer tt.Close()
	tt.Frame()
	if u.liveTickSchedules != 1 {
		t.Fatalf("六面同帧声明应只排一拍,实际 %d", u.liveTickSchedules)
	}
	// 未到期帧不重排。
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if u.liveTickSchedules != 1 {
		t.Fatalf("未到期不应重排,实际 %d", u.liveTickSchedules)
	}
	// 到期续下一拍,仍只一拍。
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if u.liveTickSchedules != 2 {
		t.Fatalf("到期应续一拍,实际 %d", u.liveTickSchedules)
	}
	// 无实时面声明:链自然停。
	declare = false
	tt.Advance(3 * time.Second)
	tt.Frame()
	tt.Advance(3 * time.Second)
	tt.Frame()
	if u.liveTickSchedules != 2 {
		t.Fatalf("无声明不应续链,实际 %d", u.liveTickSchedules)
	}
	// 恢复声明:立即排新一拍(不被旧截止挡住)。
	declare = true
	tt.Frame()
	if u.liveTickSchedules != 3 {
		t.Fatalf("恢复声明应排新拍,实际 %d", u.liveTickSchedules)
	}
}
