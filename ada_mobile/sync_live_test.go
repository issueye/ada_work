package main

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func userMsgUpdate(sid, text string) control.Update {
	return control.Update{SessionID: sid, Kind: session.TypeUserMessage, Data: uJSON(map[string]any{
		"role": "user", "content": []map[string]any{{"kind": "text", "text": text}},
	})}
}

func assistantMsgUpdate(sid, text string) control.Update {
	return control.Update{SessionID: sid, Kind: session.TypeAssistantMessage, Data: uJSON(map[string]any{
		"message": map[string]any{"role": "assistant", "content": []map[string]any{{"kind": "text", "text": text}}},
	})}
}

// TestMobileReopenSessionRefreshesPCUpdates 复现「PC 正在会话，移动端进入界面只展示最新内容」：
// 会话已在手机端缓存过（第一次打开过），随后 PC 上继续聊了新内容；再次进入必须拉最新历史。
func TestMobileReopenSessionRefreshesPCUpdates(t *testing.T) {
	sid := control.JoinClientSessionID(1, "s")
	fake := newFakeTransport(control.SessionInfo{ID: sid, Title: "PC 会话", UpdatedAt: time.Now(), BotID: 1})
	fake.loads[sid] = control.LoadReply{
		Session: control.SessionInfo{ID: sid, Title: "PC 会话"},
		Updates: []control.Update{userMsgUpdate(sid, "第一轮问题"), assistantMsgUpdate(sid, "第一轮回答")},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "PC 会话")
	if err := tt.Click("打开会话 PC 会话"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "第一轮回答")

	// 返回首页；PC 端继续聊了一轮（不在手机端缓存里）。随后再次进入该会话。
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.loads[sid] = control.LoadReply{
		Session: control.SessionInfo{ID: sid, Title: "PC 会话"},
		Updates: []control.Update{
			userMsgUpdate(sid, "第一轮问题"), assistantMsgUpdate(sid, "第一轮回答"),
			userMsgUpdate(sid, "PC 上追加的第二问"), assistantMsgUpdate(sid, "PC 上的第二答"),
		},
	}
	fake.mu.Unlock()

	if err := tt.Click("打开会话 PC 会话"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "PC 上的第二答")
	waitTextUI(t, tt, "PC 上追加的第二问")
}

// TestMobileLoadBuffersLiveAndTurnEndBackfillsStreamedPrefix 验证两点：
// 1) 历史加载期间到达的实时增量不会被 applyHistory 覆盖丢失；
// 2) PC 轮次结束前只收到后半段实时增量时，turn/end 自动重拉历史把前半段补齐。
func TestMobileLoadBuffersLiveAndTurnEndBackfillsStreamedPrefix(t *testing.T) {
	sid := control.JoinClientSessionID(1, "s")
	fake := newFakeTransport(control.SessionInfo{ID: sid, Title: "PC 流式中", UpdatedAt: time.Now(), BotID: 1})
	// 第一次 LoadSession（进入界面时）只回放到之前的工具与上一轮回答，当前步正文尚未落盘；
	// 后续 LoadSession（turn/end 触发）返回完整的当前步 assistant/message。
	var loads atomic.Int32
	gate := make(chan struct{})
	fake.loadFn = func(ctx context.Context, id string) (control.LoadReply, error) {
		n := loads.Add(1)
		if n == 1 {
			<-gate // 模拟拉取期间网络有延迟
			rep := control.LoadReply{Session: control.SessionInfo{ID: id, Title: "PC 流式中"}}
			// 快照里带上第 1 轮完整内容，让空快照保护不影响断言。
			rep.Updates = []control.Update{
				{SessionID: sid, Kind: session.TypeTurnStart, Data: uJSON(map[string]any{"id": "t1"})},
				userMsgUpdate(sid, "请分析这个项目"),
			}
			return rep, nil
		}
		return control.LoadReply{Session: control.SessionInfo{ID: id, Title: "PC 流式中"}, Updates: []control.Update{
			{SessionID: sid, Kind: session.TypeTurnStart, Data: uJSON(map[string]any{"id": "t1"})},
			userMsgUpdate(sid, "请分析这个项目"),
			assistantMsgUpdate(sid, "前半段结论和后半段建议都完整。"),
			{SessionID: sid, Kind: session.TypeTurnEnd, Data: uJSON(map[string]any{"id": "t1"})},
		}}, nil
	}

	a := newTestApp(t, fake)
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "PC 流式中")
	if err := tt.Click("打开会话 PC 流式中"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "首次加载已开始", func() bool { return loads.Load() >= 1 })

	// 加载尚未返回时，实时流式增量到达：应进入 pendingLive 而不是直接写到旧消息上。
	fake.deltaOn(sid, "加载窗口内的增量。")
	close(gate)
	// 首次快照 + 暂存回放后，应能看到「加载窗口内的增量。」。
	waitTextUI(t, tt, "加载窗口内的增量。")

	// 再模拟进入时当前步已经流出「前半段」（不在快照里），手机只收到后半段实时增量：
	// 构造一个非空快照但没有当前步正文（applyHistory 会把上一轮 done），然后发 turn/end 触发补拉。
	a.currentChat.Peek().applyHistory([]control.Update{
		{SessionID: sid, Kind: session.TypeTurnStart, Data: uJSON(map[string]any{"id": "t1"})},
		userMsgUpdate(sid, "请分析这个项目"),
	})
	fake.deltaOn(sid, "后半段建议都完整。")
	// 完整历史里应包含整段，触发 turn/end 后自动重拉补齐前半段。
	fake.pushUpdate(control.Update{SessionID: sid, Kind: session.TypeTurnEnd, Data: uJSON(map[string]any{"id": "t1", "state": "done"})})
	waitTextUI(t, tt, "前半段结论和后半段建议都完整。")
	waitUntil(t, tt, "轮次结束后恢复空闲", func() bool {
		st := a.chats[sid]
		return !st.streaming.Peek() && !st.loading.Peek()
	})
}

// TestMobileDesktopNewSessionAppearsWithoutManualRefresh 复现「桌面端发起的
// 新会话移动端不自动刷新」:session/created 通知直接入目录;错过通知时,
// 未知会话的实时更新也会触发目录自动刷新,而不是被丢弃。
func TestMobileDesktopNewSessionAppearsWithoutManualRefresh(t *testing.T) {
	sid := control.JoinClientSessionID(1, "101")
	fake := newFakeTransport(control.SessionInfo{ID: sid, Title: "旧会话", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "旧会话")

	// 桌面新建会话:网关推 session/created,目录应自动出现,不点刷新。
	newID := control.JoinClientSessionID(1, "102")
	fake.pushUpdate(control.Update{
		SessionID: newID, Kind: control.UpdateSessionCreated,
		Data: uJSON(control.SessionInfo{ID: newID, Title: "明天天气", UpdatedAt: time.Now(), BotID: 1}),
	})
	waitTextUI(t, tt, "明天天气")

	// 错过 created 通知的会话:未知会话更新到达时自动刷新目录补上。
	lateID := control.JoinClientSessionID(1, "103")
	fake.mu.Lock()
	fake.sessions = append(fake.sessions, control.SessionInfo{ID: lateID, Title: "桌面补聊", UpdatedAt: time.Now(), BotID: 1})
	fake.mu.Unlock()
	fake.pushUpdate(userMsgUpdate(lateID, "温度走向"))
	waitTextUI(t, tt, "桌面补聊")
}
