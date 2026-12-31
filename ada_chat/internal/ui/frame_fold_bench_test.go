package ui

// 卡顿修复批1 基准:合成重历史场景——当前会话 300 条消息、
// 另 20 个会话各 100 条,每条助手消息带一张已完成 subagent
// 卡(details 含 30 条 transcript)。真帧基准经 hostui Tester
// 跑完整宿主帧(侧栏徽标/头部/浮卡/会话面板/composer 折算
// 全在内);composer 基准量打字时桥快照折算一份的成本
// (批1 前打字=整帧+此折算,批1 后打字只剩此折算)。

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func heavyHistoryApp(b *testing.B) *app.App {
	b.Helper()
	b.Cleanup(app.SetStatePath(filepath.Join(b.TempDir(), "state.json")))
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	transcript := func(seed int) string {
		var sb strings.Builder
		for i := 0; i < 30; i++ {
			if i > 0 {
				sb.WriteByte(',')
			}
			if i%2 == 0 {
				fmt.Fprintf(&sb, `{"kind":"tool","name":"search_code","args":"{\"query\":\"符号%d-%d\"}","status":"done"}`, seed, i)
			} else {
				fmt.Fprintf(&sb, `{"kind":"assistant","text":"第 %d 步进展:已核对相关模块的调用链与状态投影,结论与预期一致,继续推进下一项。"}`, i)
			}
		}
		return sb.String()
	}
	details := func(seed int) string {
		return fmt.Sprintf(`{"subagent":{"childSessionId":"child-%d","agent":"execute",`+
			`"description":"子任务 %d:核对模块并修复","taskId":"task-%d","status":"ok",`+
			`"model":"m1","steps":15,"toolCalls":42,`+
			`"usage":{"inputTokens":120000,"outputTokens":8000,"cacheRead":90000},`+
			`"startedAt":%q,"endedAt":%q,`+
			`"planSteps":[{"content":"定位","status":"completed"},`+
			`{"content":"修复","status":"completed"},{"content":"验证","status":"completed"}],`+
			`"transcript":[%s]}}`,
			seed, seed, seed,
			now.Add(-time.Hour).Format(time.RFC3339),
			now.Add(-30*time.Minute).Format(time.RFC3339),
			transcript(seed))
	}
	session := func(id, msgs, seedBase int) *app.Session {
		sess := &app.Session{
			ID: id, BotID: 1, Title: fmt.Sprintf("会话 %d", id),
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot,
			Updated: now,
		}
		if id != 1 {
			sess.Kind = "side"
		}
		for i := 0; i < msgs; i++ {
			mid := seedBase + i + 1
			if i%2 == 0 {
				sess.Messages = append(sess.Messages, &app.Message{
					ID: mid, Role: app.RoleUser, At: now.Add(-time.Hour),
					Text: "请继续推进这一项,完成后汇报结论与验证结果。",
				})
				continue
			}
			sess.Messages = append(sess.Messages, &app.Message{
				ID: mid, Role: app.RoleAssistant, At: now.Add(-time.Hour),
				Text: "已完成本轮处理,结论与验证结果如下,细节见子任务记录。",
				Tools: []*app.ToolCall{{
					ID: fmt.Sprintf("call-%d", mid), Name: "subagent",
					State:   app.ToolDone,
					Args:    fmt.Sprintf(`{"agent":"execute","description":"子任务 %d"}`, mid),
					Details: details(mid),
					Result:  "[ok]\n子任务结论:已核对并修复,测试通过。",
				}},
			})
		}
		return sess
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: b.TempDir(), Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 1,
		Draft:    "继续补充一下细节",
	}
	a.Sessions = append(a.Sessions, session(1, 300, 0))
	for i := 0; i < 20; i++ {
		a.Sessions = append(a.Sessions, session(100+i, 100, 10000*(i+1)))
	}
	return a
}

// BenchmarkFrameFoldHeavyHistory 量一帧宿主折算+布局绘制。
func BenchmarkFrameFoldHeavyHistory(b *testing.B) {
	u := New(heavyHistoryApp(b))
	tt := hostui.NewTester(u.Root(), 1280, 900)
	defer tt.Close()
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

// BenchmarkComposerSnapshotHeavyHistory 量 composer 桥快照
// 折算一份的成本(打字路径)。
func BenchmarkComposerSnapshotHeavyHistory(b *testing.B) {
	u := New(heavyHistoryApp(b))
	_ = u.composerSnapshotOf()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = u.composerSnapshotOf()
	}
}
