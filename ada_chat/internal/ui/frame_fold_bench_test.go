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

// reportHistoryApp 是批2 汇报行场景:150 个已完成机器人轮次
// (300 条消息),每轮汇报结论+长完整回复(含清单/关键段),
// 行折算要对全文做多趟归一化扫描。
func reportHistoryApp(b *testing.B) *app.App {
	b.Helper()
	b.Cleanup(app.SetStatePath(filepath.Join(b.TempDir(), "state.json")))
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	para := "已核对相关模块的调用链与状态投影,结论与预期一致;" +
		"帧内折算只应处理变化行,历史轮次结论永不变,不应每帧重算全文归一化。"
	full := "结论:本轮已完成修复并通过验证,细节如下。\n\n" +
		strings.Repeat(para+"\n\n", 12) +
		"下一步建议:\n\n- 先在真机复测窗口表现\n- 再核对窄窗布局\n- 最后确认推送范围\n\n" +
		strings.Repeat(para+"\n\n", 12)
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now,
	}
	for i := 0; i < 150; i++ {
		sess.Messages = append(sess.Messages,
			&app.Message{
				ID: 2*i + 1, Role: app.RoleUser, At: now.Add(-time.Hour),
				Text: "请继续推进这一项,完成后汇报结论与验证结果。",
			},
			&app.Message{
				ID: 2*i + 2, Role: app.RoleAssistant, At: now.Add(-time.Hour),
				ExecMode: app.ExecModeRobot, Text: full,
				Report: &app.ExecReport{
					Conclusion: "本轮已完成修复并通过验证,细节如下。",
					Todos:      []string{"真机复测窗口表现", "确认推送范围"},
					Risks:      []string{"窄窗布局未在真机核对"},
					Unfinished: []string{"真机复测窗口表现"},
				},
			})
	}
	return &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: b.TempDir(), Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
}

// BenchmarkFrameFoldReportHistory 量汇报长文历史一帧成本。
func BenchmarkFrameFoldReportHistory(b *testing.B) {
	u := New(reportHistoryApp(b))
	tt := hostui.NewTester(u.Root(), 1280, 900)
	defer tt.Close()
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

// userSentHistoryApp 是批2 发送记录场景:300 条消息 +
// 300 条 UserSent 记录锚在各消息后(每行扫全部记录是二次项)。
func userSentHistoryApp(b *testing.B) *app.App {
	b.Helper()
	a := heavyHistoryApp(b)
	sess := a.Sessions[0]
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	for i := 0; i < 300; i++ {
		sess.UserSent = append(sess.UserSent, app.UserSentRecord{
			ID: i + 1, Text: "补充一条说明,按这个口径继续。",
			At: now.Add(-time.Hour), AnchorTurnID: i + 1,
			Route: "已插话当前轮",
		})
	}
	return a
}

// BenchmarkFrameFoldUserSentHistory 量发送记录密集历史一帧成本。
func BenchmarkFrameFoldUserSentHistory(b *testing.B) {
	u := New(userSentHistoryApp(b))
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
