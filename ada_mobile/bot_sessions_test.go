package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TestMobileBotSessionDirectoryPrefetchAndContinue 守住机器人下的会话目录：
// 打开抽屉时其它机器人用临时连接拉目录；点某个机器人下的会话会切连接；
// 连接刷新完成后自动打开目标会话（继续对话），首页/抽屉会把当前会话标「正在对话」。
func TestMobileBotSessionDirectoryPrefetchAndContinue(t *testing.T) {
	const officeAddr = "192.168.1.10:17890"
	const labAddr = "192.168.1.20:17890"
	bots := []botProfile{
		{ID: "default", Name: "办公室电脑", Mode: "lan", Addr: officeAddr, Group: "研发项目组"},
		{ID: "bot-2", Name: "测试机", Mode: "lan", Addr: labAddr, Group: "研发项目组"},
	}
	officeSessions := []control.SessionInfo{{ID: "s-office", Title: "办公室会话", UpdatedAt: time.Now()}}
	labSessions := []control.SessionInfo{{ID: "s-lab", Title: "实验室会话", UpdatedAt: time.Now()}}
	officeActive := newFakeTransport(officeSessions...)
	labProbe := newFakeTransport(labSessions...)
	labActive := newFakeTransport(labSessions...)
	dialed := map[string]int{}

	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	a.bots.Set(bots)
	a.activeBot.Set("default")
	a.applyProfile(bots[0])
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		dialed[cfg.Addr]++
		var fake *fakeTransport
		switch cfg.Addr {
		case officeAddr:
			if dialed[officeAddr] == 1 {
				fake = officeActive
			} else {
				fake = newFakeTransport(officeSessions...)
			}
		case labAddr:
			if dialed[labAddr] == 1 {
				fake = labProbe // 抽屉预取用的临时连接
			} else {
				fake = labActive // 从目录点会话后切过去的正式连接
			}
		default:
			return nil, control.HelloReply{}, fmt.Errorf("未知地址 %s", cfg.Addr)
		}
		fake.mu.Lock()
		fake.onUpdate = onUpdate
		fake.mu.Unlock()
		return fake, testHello(), nil
	}

	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("连接办公室电脑失败: %v", err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "办公室会话")

	// 抽屉里每个机器人下展示各自会话目录；未连接的测试机通过临时连接预取。
	if err := tt.Click("机器人与项目组"); err != nil {
		t.Fatalf("打开机器人与项目组失败: %v", err)
	}
	waitTextUI(t, tt, "办公室会话")
	waitTextUI(t, tt, "测试机")
	waitUntil(t, tt, "测试机会话目录加载", func() bool {
		e := a.botSessionEntryFor("bot-2")
		return e.Loaded || e.Err != ""
	})
	waitTextUI(t, tt, "实验室会话")
	settleUI(tt)
	if dialed[labAddr] != 1 {
		t.Fatalf("打开抽屉应临时拨号测试机一次，实际 %d", dialed[labAddr])
	}
	shotUI(t, tt, "mobile-drawer-sessions.png")

	// 点测试机下的会话：切机器人、连接、刷新目录后自动打开该会话继续对话。
	if err := tt.Click("打开 测试机 的会话 实验室会话"); err != nil {
		t.Fatalf("从目录打开测试机会话失败: %v", err)
	}
	waitUntil(t, tt, "切到测试机并打开会话", func() bool {
		return a.activeBot.Peek() == "bot-2" && a.screen.Peek() == int(screenChat) &&
			a.activeSession.Peek() == "s-lab" && dialed[labAddr] == 2
	})
	if !tt.HasText("实验室会话") {
		t.Fatalf("目标会话的标题应展示在聊天页: %v", tt.Texts())
	}

	// 回到首页：会话目录仍属于测试机，当前会话标记「正在对话」，可再次点开。
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("返回首页失败: %v", err)
	}
	waitTextUI(t, tt, "会话目录")
	waitTextUI(t, tt, "正在对话")
	if err := tt.Click("打开会话 实验室会话"); err != nil {
		t.Fatalf("从首页继续当前会话失败: %v", err)
	}
	waitUntil(t, tt, "回到正在对话的会话", func() bool {
		return a.screen.Peek() == int(screenChat) && a.activeSession.Peek() == "s-lab"
	})
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "会话目录")

	// 再次打开抽屉：已加载的目录不会重复预取，办公室电脑的缓存目录也还在。
	if err := tt.Click("机器人与项目组"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "办公室会话")
	waitTextUI(t, tt, "实验室会话")
	if dialed[labAddr] != 2 || dialed[officeAddr] != 1 {
		t.Fatalf("已加载目录不应重复临时拨号: office=%d lab=%d", dialed[officeAddr], dialed[labAddr])
	}
}
