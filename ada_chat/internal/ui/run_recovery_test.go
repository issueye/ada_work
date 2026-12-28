package ui

// 批 B/D 界面：统一继续行（ContinuePlan 选层一个主按钮+副文案、
// 不可恢复降级明示）与后台执行弹窗运行记录段读同一份 Run 日志。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

type recoveryEngine struct{ sent []string }

func (e *recoveryEngine) Start(*app.Bot) error { return nil }
func (e *recoveryEngine) Stop(int) error       { return nil }
func (e *recoveryEngine) Send(_ *app.Bot, _ int, text string, _ int) error {
	e.sent = append(e.sent, text)
	return nil
}
func (e *recoveryEngine) Cancel(int, int) error { return nil }
func (e *recoveryEngine) Close() error          { return nil }
func (e *recoveryEngine) Approve(int, string, bool, string) error {
	return nil
}

func TestRunRecoveryBannerAndPopup(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2", State: app.BotRunning}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "修好登录", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo: &app.Todo{Title: "修登录", Steps: []app.TodoStep{
				{Content: "定位问题", Status: "completed"},
				{Content: "写修复并验证", Status: "in_progress"},
			}},
			Messages: []*app.Message{
				{ID: 102, Role: app.RoleUser, Text: "修好登录并写文件", At: now},
				{ID: 103, Role: app.RoleAssistant, At: now.Add(-time.Minute),
					ExecMode: app.ExecModeRobot, Failed: true,
					Ack:    "收到。目标：修好登录并写文件。后台推进，做完逐项汇报。",
					Report: &app.ExecReport{Conclusion: "这轮没能做完，先把已收集到的汇报给你。", Unfinished: []string{"写修复并验证"}},
					Recovery: &app.RunRecovery{
						State: "recoverable", LastStep: "工具 write_file done",
						PlanDone: 1, PlanTotal: 2, ToolsDone: 2, WritesDone: 1,
					},
					Tools: []*app.ToolCall{
						{ID: "t1", Name: "write_file", Args: `{"path":"login.go"}`, State: app.ToolDone},
					},
				},
			},
		}},
	}
	eng := &recoveryEngine{}
	a.Engine = eng
	// 种一份 Run 事件日志：弹窗运行记录与恢复提示同源于它。
	logPath := a.RunLogPath(1)
	if logPath == "" {
		t.Fatal("RunLogPath 不应为空")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	logBody := strings.Join([]string{
		`{"seq":1,"ts":"2026-12-26T09:00:00Z","type":"run/start","sessionId":1,"botId":1,"runId":103,"goal":"修好登录并写文件","userText":"修好登录并写文件"}`,
		`{"seq":2,"ts":"2026-12-26T09:01:00Z","type":"step/checkpoint","sessionId":1,"botId":1,"runId":103,"label":"计划 1/2，当前：写修复并验证","planDone":1,"planTotal":2}`,
		`{"seq":3,"ts":"2026-12-26T09:02:00Z","type":"tool/done","sessionId":1,"botId":1,"runId":103,"toolId":"t1","tool":"write_file","key":"w-0123456789abcdef","sideEffect":true,"status":"done","files":["login.go"]}`,
		`{"seq":4,"ts":"2026-12-26T09:02:30Z","type":"decision","sessionId":1,"botId":1,"runId":103,"label":"审批通过：shell go test ./..."}`,
		`{"seq":5,"ts":"2026-12-26T09:03:00Z","type":"run/interrupted","sessionId":1,"botId":1,"runId":103,"status":"interrupted","reason":"进程中断"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(logBody), 0o600); err != nil {
		t.Fatal(err)
	}

	u := New(a)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"run-recovery-wide.png", 1280, 860}, {"run-recovery-narrow.png", 700, 860}} {
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{
			"本轮中断，已停在最近恢复点", "计划 1/2", "1 笔写入已完成，恢复时跳过不重复",
			"一键恢复", "不恢复",
		} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 恢复提示应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		// 统一继续只有一个主按钮：断点层胜出时汇报未完成不另设入口。
		if strings.Contains(texts, "继续未完成") {
			t.Fatalf("%s 断点恢复时不应并排继续未完成入口,实际: %q", tc.name, texts)
		}
		uiShot(t, tt, tc.name)
	}

	// 下钻运行记录与恢复提示同一事件源。
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	openDetailViaInspector(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 设计稿运行记录一行摘要,明细/文件/决定进展开。
	for _, want := range []string{
		"运行记录", "已中断，可恢复 · 恢复点 1 · 已完成写入 1 笔",
		"一键恢复",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("下钻运行记录应显示 %q,实际: %q", want, texts)
		}
	}
	// 下钻单栏运行记录先展开折叠段,再展开明细。
	tt.Scroll(1100, 450, 0, 800)
	tt.Frame()
	if err := tt.Click("展开运行记录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Scroll(1100, 450, 0, 400)
	tt.Frame()
	if err := tt.Click("运行记录展开 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"已完成写入恢复时跳过不重复", "login.go", "决定：审批通过",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("下钻运行记录展开应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "w-0123456789abcdef") || strings.Contains(texts, "幂等键") {
		t.Fatalf("下钻运行记录不应露幂等键原文: %q", texts)
	}
	uiShot(t, tt, "bg-run-recovery.png")
	if err := tt.Click("‹ 返回运行"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 收起浮卡为胶囊后点一键恢复(浮卡覆盖对话右侧):
	// 发出带幂等键的续跑轮次，提示摘掉。
	if err := tt.Click("— 收起"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("一键恢复"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "w-0123456789abcdef") ||
		!strings.Contains(eng.sent[0], "不要重复执行") {
		t.Fatalf("一键恢复应发出带幂等键的续跑: %v", eng.sent)
	}
	if a.Sessions[0].Messages[1].Recovery != nil {
		t.Fatal("恢复后提示应摘掉")
	}

	// 不可恢复降级明示（批 D）：断点不可恢复不压住继续入口，
	// 主按钮降级为继续未完成，副文案明示原因与不跳过写入。
	m := a.Sessions[0].Messages[1]
	m.Recovery = &app.RunRecovery{State: "unrecoverable",
		Reason: "工作目录不存在（/gone），恢复后也无法继续；会话与记录保留，修复目录后重启即可恢复。"}
	// 续跑轮次还在流式中会让 Busy 为真；收尾它再看提示。
	last := a.Sessions[0].Messages[len(a.Sessions[0].Messages)-1]
	last.Streaming = false
	tt = hostui.NewTester(u.Root(), 900, 860)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"断点不可恢复", "工作目录不存在", "降级为新开一轮",
		"不按断点跳过已完成写入", "继续未完成", "知道了",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("不可恢复降级提示应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "一键恢复") {
		t.Fatalf("不可恢复时不应给一键恢复按钮,实际: %q", texts)
	}
	uiShot(t, tt, "run-unrecoverable.png")
	// 点降级继续：发出继续未完成文本，提示摘掉。
	if err := tt.Click("继续未完成"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if len(eng.sent) != 2 || !strings.Contains(eng.sent[1], "继续上一轮未完成") ||
		!strings.Contains(eng.sent[1], "写修复并验证") {
		t.Fatalf("降级继续应发出继续未完成文本: %v", eng.sent)
	}
	if m.Recovery != nil {
		t.Fatal("降级执行后应摘掉不可恢复提示")
	}
}
