package engine

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestManagerOpenWriteClose 守住桌面 PTY 的真实输入输出与会话生命周期：
// 每次 open 创建独立会话，同目录也可以并行；写入/读取只作用于指定 id。
func TestManagerOpenWriteClose(t *testing.T) {
	dir := t.TempDir()
	events := make(chan TerminalEvent, 512)
	m := NewManager(func(ev TerminalEvent) { events <- ev })
	defer m.CloseAll()

	st, err := m.Open(dir)
	if err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	if !st.Running || !sameTerminalDir(st.Cwd, dir) || st.PID == 0 {
		t.Fatalf("新终端状态不符: %+v", st)
	}
	again, err := m.Open(dir)
	if err != nil || again.ID == st.ID || again.PID == st.PID {
		t.Fatalf("再次 open 应创建另一个独立会话: %+v err=%v (old %+v)", again, err, st)
	}
	if got := m.List(); len(got) != 2 || got[0].ID != st.ID || got[1].ID != again.ID {
		t.Fatalf("会话表应同时包含两个终端: %+v", got)
	}
	if err := m.Write(st.ID, "echo __ADA_PTY_OK__\r"); err != nil {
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
	if err := m.Resize(st.ID, 120, 30); err != nil {
		t.Fatalf("调整 PTY 尺寸失败: %v", err)
	}
	// 只关第一个；同目录的第二个必须继续运行，不会连带被回收。
	if err := m.Close(st.ID); err != nil {
		t.Fatalf("关闭第一个会话失败: %v", err)
	}
	if len(m.List()) != 1 || m.List()[0].ID != again.ID || !m.List()[0].Running {
		t.Fatalf("关闭第一个会话不应影响第二个: %+v", m.List())
	}
	next, err := m.Open(dir)
	if err != nil {
		t.Fatalf("关闭后重新打开终端失败: %v", err)
	}
	if next.ID == st.ID || next.ID == again.ID || !next.Running {
		t.Fatalf("关闭后重新 open 应创建新的会话: %+v", next)
	}
	if err := m.Close(again.ID); err != nil {
		t.Fatalf("关闭第二个会话失败: %v", err)
	}
	if err := m.Close(next.ID); err != nil {
		t.Fatalf("关闭新会话失败: %v", err)
	}
	if len(m.List()) != 0 {
		t.Fatalf("全部显式关闭后会话表应为空: %+v", m.List())
	}
}

// TestManagerKeepsSessionsSeparate 守住不同 cwd 的多个 PTY 互不串路：
// 各自的未读输出、写输入与退出状态都按 id 隔离，关闭一个不结束另一个。
func TestManagerKeepsSessionsSeparate(t *testing.T) {
	dir1, dir2 := t.TempDir(), t.TempDir()
	m := NewManager(nil)
	defer m.CloseAll()
	st1, err := m.Open(dir1)
	if err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	st2, err := m.Open(dir2)
	if err != nil {
		t.Fatalf("第二个工作区启动失败: %v", err)
	}
	if !sameTerminalDir(st1.Cwd, dir1) || !sameTerminalDir(st2.Cwd, dir2) || st1.ID == st2.ID {
		t.Fatalf("两个会话的 cwd/id 应各自独立: %+v %+v", st1, st2)
	}
	if err := m.Write(st1.ID, "echo __ADA_ONE__\r"); err != nil {
		t.Fatal(err)
	}
	if err := m.Write(st2.ID, "echo __ADA_TWO__\r"); err != nil {
		t.Fatal(err)
	}
	var one, two strings.Builder
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && (!strings.Contains(one.String(), "__ADA_ONE__") ||
		!strings.Contains(two.String(), "__ADA_TWO__")) {
		a, aerr := m.Read(context.Background(), st1.ID, time.Second)
		if aerr != nil {
			t.Fatalf("读第一个会话失败: %v", aerr)
		}
		b, berr := m.Read(context.Background(), st2.ID, time.Second)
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
	if err := m.Close(st1.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.List(); len(got) != 1 || got[0].ID != st2.ID || !got[0].Running {
		t.Fatalf("关闭一个会话不应结束另一个: %+v", got)
	}
	snap, err := m.Snapshot(st2.ID)
	if err != nil || !strings.Contains(snap.Transcript, "__ADA_TWO__") {
		t.Fatalf("snapshot 应能回放第二个会话的输出: %+v err=%v", snap, err)
	}
	if _, err := m.Snapshot(st1.ID); err == nil {
		t.Fatal("已关闭会话的 snapshot 应报错")
	}
}

// TestManagerReadIsIncremental 守住 agent 工具的 read：只返回指定会话
// 上次读取后的新输出，等待时由输出/退出信号唤醒，不重复喂模型同一段内容。
func TestManagerReadIsIncremental(t *testing.T) {
	m := NewManager(nil)
	defer m.CloseAll()
	st, err := m.Open(t.TempDir())
	if err != nil {
		t.Skipf("当前环境无法启动 PTY: %v", err)
	}
	// 清掉启动提示，再用 unread buffer 验证增量读取。
	_, _ = m.Read(context.Background(), st.ID, time.Second)
	if err := m.Write(st.ID, "echo __ADA_PTY_READ__\r"); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	deadline := time.Now().Add(12 * time.Second)
	for !strings.Contains(out.String(), "__ADA_PTY_READ__") && time.Now().Before(deadline) {
		got, err := m.Read(context.Background(), st.ID, time.Second)
		if err != nil {
			t.Fatalf("读取终端失败: %v", err)
		}
		out.WriteString(got.Output)
	}
	if !strings.Contains(out.String(), "__ADA_PTY_READ__") {
		t.Fatalf("pty read 未取到命令输出: %q", out.String())
	}
	next, err := m.Read(context.Background(), st.ID, 0)
	if err != nil {
		t.Fatalf("无新输出时读取失败: %v", err)
	}
	if strings.Contains(next.Output, "__ADA_PTY_READ__") {
		t.Fatalf("已读取的输出不应再次返回: %q", next.Output)
	}
	// clearTranscript 只清窗口回放，不影响 agent 的未读游标与已读语义。
	snap, err := m.Snapshot(st.ID)
	if err != nil || !strings.Contains(snap.Transcript, "__ADA_PTY_READ__") {
		t.Fatalf("snapshot 应保留会话回放: %+v err=%v", snap, err)
	}
	if err := m.ClearTranscript(st.ID); err != nil {
		t.Fatal(err)
	}
	if snap, _ := m.Snapshot(st.ID); snap.Transcript != "" {
		t.Fatalf("clearTranscript 后回放应为空: %+v", snap)
	}
}

// TestSplitUTF8Tail 守住 4KiB 分片边界上的多字节字符不被替换成 U+FFFD：
// 不完整尾巴必须留到下一片拼接，完整/非法字节则原样交付不卡住流。
func TestSplitUTF8Tail(t *testing.T) {
	full := []byte("输出中文🙂ok")
	for cut := 1; cut < len(full); cut++ {
		head, tail := splitUTF8Tail(full[:cut])
		joined := append(append([]byte{}, head...), tail...)
		if string(joined) != string(full[:cut]) {
			t.Fatalf("cut=%d 切分后拼不回原字节: %q", cut, joined)
		}
		// head 必须是合法 UTF-8（能安全进 JSON），tail 至多 3 字节。
		if !utf8.Valid(head) {
			t.Fatalf("cut=%d head 不是合法 UTF-8: %q", cut, head)
		}
		if len(tail) > 3 {
			t.Fatalf("cut=%d tail 过长: %q", cut, tail)
		}
	}
	if head, tail := splitUTF8Tail([]byte("plain ascii")); tail != nil || string(head) != "plain ascii" {
		t.Fatalf("纯 ASCII 不应切分: %q %q", head, tail)
	}
	// 真正的非法字节（非 UTF-8 输出）不能被无限扣留。
	if head, _ := splitUTF8Tail([]byte{0xff, 0xfe, 'a'}); len(head) == 0 {
		t.Fatal("非法字节应原样交付")
	}
}
