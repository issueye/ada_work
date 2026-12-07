package app

// 一轮结束的展示字段:耗时与失败标记,过程折起后用来显示「用时 …/已中断」。

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTurnDoneMarksElapsed(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	m := &Message{ID: 5, Role: RoleAssistant, At: time.Now().Add(-2 * time.Second), Streaming: true}
	s := &Session{ID: 1, BotID: 1, Messages: []*Message{m}}
	a := &App{ActiveID: 1, Bots: []*Bot{{ID: 1, Name: "小助手"}}, Sessions: []*Session{s}}

	a.BotTurnDone(1, 5, "完成")
	if m.Elapsed < time.Second {
		t.Fatalf("结束时应记下耗时: %v", m.Elapsed)
	}
	if m.Failed {
		t.Fatal("成功的一轮不应标记失败")
	}

	m2 := &Message{ID: 6, Role: RoleAssistant, At: time.Now().Add(-time.Second), Streaming: true}
	s.Messages = append(s.Messages, m2)
	a.BotTurnFailed(1, 6, "超时")
	if !m2.Failed || m2.Elapsed < time.Second {
		t.Fatalf("失败应标记 Failed 与耗时: failed=%v elapsed=%v", m2.Failed, m2.Elapsed)
	}
}
