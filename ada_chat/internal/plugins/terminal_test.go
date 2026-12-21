package plugins

import (
	"strings"
	"testing"
	"time"
)

// TestTerminalManagerOpenWriteClose 守住桌面 PTY 的真实输入输出与重开会话：
// 新会话的 cwd 是给定工作区，同目录 open 复用；写入命令后能读到输出；
// close 后再 open 会拿到新的会话 ID。
func TestTerminalManagerOpenWriteClose(t *testing.T) {
	dir := t.TempDir()
	events := make(chan TerminalEvent, 512)
	m := newTerminalManager(func(ev TerminalEvent) { events <- ev })
	defer m.close()

	st, err := m.open(dir)
	if err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	if !st.Running || !sameTerminalDir(st.Cwd, dir) || st.PID == 0 {
		t.Fatalf("新终端状态不符: %+v", st)
	}
	again, err := m.open(dir)
	if err != nil || again.ID != st.ID || again.PID != st.PID {
		t.Fatalf("同目录重复 open 应复用会话: %+v err=%v", again, err)
	}
	if err := m.write("echo __ADA_PTY_OK__\r"); err != nil {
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
	if err := m.resize(120, 30); err != nil {
		t.Fatalf("调整 PTY 尺寸失败: %v", err)
	}
	m.close()
	next, err := m.open(dir)
	if err != nil {
		t.Fatalf("关闭后重新打开终端失败: %v", err)
	}
	if next.ID == st.ID || next.Running != true {
		t.Fatalf("close 后重新 open 应创建新会话: %+v (old %+v)", next, st)
	}
	other := t.TempDir()
	switched, err := m.open(other)
	if err != nil {
		t.Fatalf("切换到另一个工作区失败: %v", err)
	}
	if switched.ID == next.ID || !sameTerminalDir(switched.Cwd, other) || !switched.Running {
		t.Fatalf("工作区变化应在新目录重启 PTY: %+v (old %+v)", switched, next)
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

// TestTerminalManagerReadIsIncremental 守住 agent 工具的 read：只返回上次读取后
// 的新输出，等待时由输出/退出信号唤醒，不重复喂模型同一段内容。
func TestTerminalManagerReadIsIncremental(t *testing.T) {
	m := newTerminalManager(nil)
	defer m.close()
	if _, err := m.open(t.TempDir()); err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	// 清掉启动提示，再用 unread buffer 验证增量读取。
	_, _ = m.read(time.Second)
	if err := m.write("echo __ADA_PTY_READ__\r"); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	deadline := time.Now().Add(12 * time.Second)
	for !strings.Contains(out.String(), "__ADA_PTY_READ__") && time.Now().Before(deadline) {
		st, err := m.read(time.Second)
		if err != nil {
			t.Fatalf("读取终端失败: %v", err)
		}
		out.WriteString(st.Output)
	}
	if !strings.Contains(out.String(), "__ADA_PTY_READ__") {
		t.Fatalf("pty read 未取到命令输出: %q", out.String())
	}
	next, err := m.read(0)
	if err != nil {
		t.Fatalf("无新输出时读取失败: %v", err)
	}
	if strings.Contains(next.Output, "__ADA_PTY_READ__") {
		t.Fatalf("已读取的输出不应再次返回: %q", next.Output)
	}
}
