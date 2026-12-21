package plugins

import (
	"strings"
	"testing"
	"time"
)

// TestTerminalManagerOpenWriteClose 守住桌面 PTY 的真实输入输出与会话生命周期：
// 每次 open 创建独立会话，同目录也可以并行；写入/读取只作用于指定 id。
func TestTerminalManagerOpenWriteClose(t *testing.T) {
	dir := t.TempDir()
	events := make(chan TerminalEvent, 512)
	m := newTerminalManager(func(ev TerminalEvent) { events <- ev })
	defer m.closeAll()

	st, err := m.open(dir)
	if err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	if !st.Running || !sameTerminalDir(st.Cwd, dir) || st.PID == 0 {
		t.Fatalf("新终端状态不符: %+v", st)
	}
	again, err := m.open(dir)
	if err != nil || again.ID == st.ID || again.PID == st.PID {
		t.Fatalf("再次 open 应创建另一个独立会话: %+v err=%v (old %+v)", again, err, st)
	}
	if got := m.list(); len(got) != 2 || got[0].ID != st.ID || got[1].ID != again.ID {
		t.Fatalf("会话表应同时包含两个终端: %+v", got)
	}
	if err := m.write(st.ID, "echo __ADA_PTY_OK__\r"); err != nil {
		t.Fatalf("写入终端失败: %v", err)
	}
	var got strings.Builder
	deadline := time.NewTimer(12 * time.Second)
	defer deadline.Stop()
	for !strings.Contains(got.String(), "__ADA_PTY_OK__") {
		select {
		case ev := <-events:
			if ev.ID == st.ID && ev.Kind == "output" {
				got.WriteString(ev.Text)
			}
		case <-deadline.C:
			t.Fatalf("等待终端回显超时，已收到: %q", got.String())
		}
	}
	if err := m.resize(st.ID, 120, 30); err != nil {
		t.Fatalf("调整 PTY 尺寸失败: %v", err)
	}
	// 只关第一个；同目录的第二个必须继续运行，不会连带被回收。
	if err := m.close(st.ID); err != nil {
		t.Fatalf("关闭第一个会话失败: %v", err)
	}
	if len(m.list()) != 1 || m.list()[0].ID != again.ID || !m.list()[0].Running {
		t.Fatalf("关闭第一个会话不应影响第二个: %+v", m.list())
	}
	next, err := m.open(dir)
	if err != nil {
		t.Fatalf("关闭后重新打开终端失败: %v", err)
	}
	if next.ID == st.ID || next.ID == again.ID || !next.Running {
		t.Fatalf("关闭后重新 open 应创建新的会话: %+v", next)
	}
	if err := m.close(again.ID); err != nil {
		t.Fatalf("关闭第二个会话失败: %v", err)
	}
	if err := m.close(next.ID); err != nil {
		t.Fatalf("关闭新会话失败: %v", err)
	}
	if len(m.list()) != 0 {
		t.Fatalf("全部显式关闭后会话表应为空: %+v", m.list())
	}
}

// TestTerminalManagerKeepsSessionsSeparate 守住不同 cwd 的多个 PTY 互不串路：
// 各自的未读输出、写输入与退出状态都按 id 隔离，关闭一个不结束另一个。
func TestTerminalManagerKeepsSessionsSeparate(t *testing.T) {
	dir1, dir2 := t.TempDir(), t.TempDir()
	m := newTerminalManager(nil)
	defer m.closeAll()
	st1, err := m.open(dir1)
	if err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	st2, err := m.open(dir2)
	if err != nil {
		t.Fatalf("第二个工作区启动失败: %v", err)
	}
	if !sameTerminalDir(st1.Cwd, dir1) || !sameTerminalDir(st2.Cwd, dir2) || st1.ID == st2.ID {
		t.Fatalf("两个会话的 cwd/id 应各自独立: %+v %+v", st1, st2)
	}
	if err := m.write(st1.ID, "echo __ADA_ONE__\r"); err != nil {
		t.Fatal(err)
	}
	if err := m.write(st2.ID, "echo __ADA_TWO__\r"); err != nil {
		t.Fatal(err)
	}
	var one, two strings.Builder
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && (!strings.Contains(one.String(), "__ADA_ONE__") ||
		!strings.Contains(two.String(), "__ADA_TWO__")) {
		a, aerr := m.read(st1.ID, time.Second)
		if aerr != nil {
			t.Fatalf("读第一个会话失败: %v", aerr)
		}
		b, berr := m.read(st2.ID, time.Second)
		if berr != nil {
			t.Fatalf("读第二个会话失败: %v", berr)
		}
		one.WriteString(a.Output)
		two.WriteString(b.Output)
	}
	if !strings.Contains(one.String(), "__ADA_ONE__") || strings.Contains(one.String(), "__ADA_TWO__") ||
		!strings.Contains(two.String(), "__ADA_TWO__") || strings.Contains(two.String(), "__ADA_ONE__") {
		t.Fatalf("两个会话的输出串路了: one=%q two=%q", one.String(), two.String())
	}
	if err := m.close(st1.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.list(); len(got) != 1 || got[0].ID != st2.ID || !got[0].Running {
		t.Fatalf("关闭一个会话不应结束另一个: %+v", got)
	}
	snap, err := m.snapshot(st2.ID)
	if err != nil || !strings.Contains(snap.Transcript, "__ADA_TWO__") {
		t.Fatalf("snapshot 应能回放第二个会话的输出: %+v err=%v", snap, err)
	}
	if _, err := m.snapshot(st1.ID); err == nil {
		t.Fatal("已关闭会话的 snapshot 应报错")
	}
}

// TestTerminalWorkspaceUsesActiveSession 守住控制台默认工作区取当前会话绑定的
// 机器人有效 cwd，而不是当前窗口里任意一个机器人的目录。
func TestTerminalWorkspaceUsesActiveSession(t *testing.T) {
	h := &Host{}
	h.snap.Store(&Snapshot{
		ActiveID: 2,
		Bots: []BotInfo{
			{ID: 1, Workspace: "C:/one", Resolved: "C:/one"},
			{ID: 2, Workspace: "C:/two", Resolved: "C:/two-resolved"},
		},
		Sessions: []SessionInfo{{ID: 1, BotID: 1}, {ID: 2, BotID: 2}},
	})
	if got := h.terminalWorkspace(); got != "C:/two-resolved" {
		t.Fatalf("默认工作区应取当前会话机器人的 Resolved, 得到 %q", got)
	}

	h.snap.Store(&Snapshot{ActiveID: 3, Sessions: []SessionInfo{{ID: 1, BotID: 1}}})
	if got := h.terminalWorkspace(); got != "" {
		t.Fatalf("没有绑定机器人的活动会话不应有默认工作区，得到 %q", got)
	}
}

// TestTerminalManagerReadIsIncremental 守住 agent 工具的 read：只返回指定会话
// 上次读取后的新输出，等待时由输出/退出信号唤醒，不重复喂模型同一段内容。
func TestTerminalManagerReadIsIncremental(t *testing.T) {
	m := newTerminalManager(nil)
	defer m.closeAll()
	st, err := m.open(t.TempDir())
	if err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	// 清掉启动提示，再用 unread buffer 验证增量读取。
	_, _ = m.read(st.ID, time.Second)
	if err := m.write(st.ID, "echo __ADA_PTY_READ__\r"); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	deadline := time.Now().Add(12 * time.Second)
	for !strings.Contains(out.String(), "__ADA_PTY_READ__") && time.Now().Before(deadline) {
		got, err := m.read(st.ID, time.Second)
		if err != nil {
			t.Fatalf("读取终端失败: %v", err)
		}
		out.WriteString(got.Output)
	}
	if !strings.Contains(out.String(), "__ADA_PTY_READ__") {
		t.Fatalf("pty read 未取到命令输出: %q", out.String())
	}
	next, err := m.read(st.ID, 0)
	if err != nil {
		t.Fatalf("无新输出时读取失败: %v", err)
	}
	if strings.Contains(next.Output, "__ADA_PTY_READ__") {
		t.Fatalf("已读取的输出不应再次返回: %q", next.Output)
	}
	// clearTranscript 只清窗口回放，不影响 agent 的未读游标与已读语义。
	snap, err := m.snapshot(st.ID)
	if err != nil || !strings.Contains(snap.Transcript, "__ADA_PTY_READ__") {
		t.Fatalf("snapshot 应保留会话回放: %+v err=%v", snap, err)
	}
	if err := m.clearTranscript(st.ID); err != nil {
		t.Fatal(err)
	}
	if snap, _ := m.snapshot(st.ID); snap.Transcript != "" {
		t.Fatalf("clearTranscript 后回放应为空: %+v", snap)
	}
}
