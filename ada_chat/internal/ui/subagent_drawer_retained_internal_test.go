package ui

// 批 E 第四轮子代理抽屉真保留式守卫:打开只建一次、等值帧
// 零重跑;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestSubagentDrawerRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": "sess-child-1",
		"agent":          "explore",
		"description":    "查 foo",
		"status":         "ok",
		"startedAt":      "2026-11-30T08:00:00Z",
		"endedAt":        "2026-11-30T08:00:05Z",
		"transcript": []any{
			map[string]any{"kind": "user", "text": "找 foo 的定义"},
			map[string]any{"kind": "assistant", "text": "我先查一下。"},
			map[string]any{"kind": "tool", "name": "read_file",
				"args": `{"path":"a.go"}`, "status": "ok", "text": "package main"},
			map[string]any{"kind": "assistant", "text": "子代理结论:foo 在 a.go。"},
		},
	}})
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			Updated: time.Now(),
			Messages: []*app.Message{{
				ID: 2, Role: app.RoleAssistant,
				Tools: []*app.ToolCall{{
					ID: "call-sub-1", Name: "subagent", State: app.ToolDone,
					Details: string(details),
				}},
			}},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	d, ok := parseSubagentDetails(string(details))
	if !ok {
		t.Fatal("details 解析失败")
	}
	u.openSubagent(1, 2, "call-sub-1", d)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.subagentRetained
	if br == nil {
		t.Fatal("子代理抽屉桥未创建")
	}
	for _, want := range []string{"‹ 返回子代理", "查 foo",
		"explore · 子会话 sess-child-1", "结论", "已完成", "5 秒",
		"全量过程", "4 步", "找 foo 的定义",
		"read_file", "子代理结论:foo 在 a.go。", "发送"} {
		if !tt.HasText(want) {
			t.Fatalf("抽屉应显示 %q: %v", want, tt.Texts())
		}
	}
	built, skips := br.Builds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built {
		t.Fatalf("等值帧不应重建: builds=%d→%d", built, br.Builds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	shotInternal(t, tt, "subagent-drawer-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "subagent-drawer-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "subagent-drawer-retained-dark.png")
}

// TestSubagentDrawerLongConclusionScrolls 守子对话展示结论
// 置顶框:默认只露首句,点展开完整结论后全文进同一滚动区
// 可滚,过程在结论之后;头部与 footer 固定不动。旧形态长
// 结论 NoShrink 撑满面板、过程被挤没,不得回退。
func TestSubagentDrawerLongConclusionScrolls(t *testing.T) {
	isolateStatePath(t)
	conclusion := "结论首行标记。\n\n" +
		strings.Repeat("这是结论正文段落,用于把抽屉内容撑到远超面板高度。\n\n", 40) +
		"结论末行标记。"
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId":  "sess-child-long",
		"agent":           "explore",
		"description":     "查长结论",
		"status":          "ok",
		"stageConclusion": conclusion,
		"startedAt":       "2026-11-30T08:00:00Z",
		"endedAt":         "2026-11-30T08:00:05Z",
		"transcript": []any{
			map[string]any{"kind": "user", "text": "找 foo 的定义"},
			map[string]any{"kind": "assistant", "text": "过程末行标记。"},
		},
	}})
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			Updated: time.Now(),
			Messages: []*app.Message{{
				ID: 2, Role: app.RoleAssistant,
				Tools: []*app.ToolCall{{
					ID: "call-sub-long", Name: "subagent", State: app.ToolDone,
					Details: string(details),
				}},
			}},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	d, ok := parseSubagentDetails(string(details))
	if !ok {
		t.Fatal("details 解析失败")
	}
	u.openSubagent(1, 2, "call-sub-long", d)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 默认折叠:首句置顶可见,完整结论末行不在树里。
	first, ok := tt.Find("结论首行标记。")
	if !ok || first.Y < 0 || first.Y >= 860 {
		t.Fatalf("结论首句应置顶可见: ok=%v y=%.1f", ok, first.Y)
	}
	if _, ok := tt.Find("结论末行标记。"); ok {
		t.Fatal("未展开时完整结论不应渲染")
	}
	title, ok := tt.Find("查长结论")
	if !ok {
		t.Fatalf("抽屉标题应存在: %v", tt.Texts())
	}
	footer, ok := tt.Access("子会话续聊")
	if !ok || footer.Bounds.Y < 0 || footer.Bounds.Y >= 860 {
		t.Fatalf("footer 应固定在窗内: ok=%v bounds=%+v", ok, footer.Bounds)
	}

	// 展开完整结论:全文进滚动区,末行在窗外待滚。
	if err := tt.Click("展开完整结论"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	last, ok := tt.Find("结论末行标记。")
	if !ok || last.Y < 860 {
		t.Fatalf("展开后长结论末行应在窗外待滚: ok=%v y=%.1f", ok, last.Y)
	}

	// 向下滚:结论整体上移,头部与 footer 不动。
	first, _ = tt.Find("结论首行标记。")
	tt.Scroll(980, 400, 0, 600)
	tt.Frame()
	firstAfter, ok := tt.Find("结论首行标记。")
	if !ok || firstAfter.Y >= first.Y {
		t.Fatalf("长结论应随滚动区上移: y %.1f → %.1f", first.Y, firstAfter.Y)
	}
	if titleAfter, _ := tt.Find("查长结论"); titleAfter.Y != title.Y {
		t.Fatalf("头部应固定: y %.1f → %.1f", title.Y, titleAfter.Y)
	}
	if footerAfter, _ := tt.Access("子会话续聊"); footerAfter.Bounds.Y != footer.Bounds.Y {
		t.Fatalf("footer 应固定: y %.1f → %.1f", footer.Bounds.Y, footerAfter.Bounds.Y)
	}

	// 滚到底:过程区在结论之后、footer 之上可见,不被挤没。
	tt.Scroll(980, 400, 0, 100000)
	tt.Frame()
	proc, ok := tt.Find("过程末行标记。")
	if !ok || proc.Y < 0 || proc.Y >= footer.Bounds.Y {
		t.Fatalf("滚到底过程应可见于 footer 之上: ok=%v y=%.1f footerY=%.1f",
			ok, proc.Y, footer.Bounds.Y)
	}
	if lastAfter, _ := tt.Find("结论末行标记。"); lastAfter.Y >= proc.Y {
		t.Fatalf("结论末行应在过程之前: 结论 y=%.1f 过程 y=%.1f", lastAfter.Y, proc.Y)
	}
	shotInternal(t, tt, "subagent-drawer-long-conclusion-scroll.png")
}

// TestSubagentProcessMappingAndCells 守子对话展示纯折算:
// transcript kind→注入/正文/思考/工具映射、四格与用量
// 2×2、费用口径、产出计数、抽屉宽折算。
func TestSubagentProcessMappingAndCells(t *testing.T) {
	entries := []subagentTranscript{
		{Kind: "user", Text: "任务第一行\n任务第二行细节"},
		{Kind: "thinking", Text: "先想清楚再动手"},
		{Kind: "assistant", Text: "正文一段。"},
		{Kind: "tool", Name: "write_file", Status: "ok",
			Args: `{"path":"a.go","content":"package a"}`, Text: "已写入"},
		{Kind: "tool", Name: "edit_file", Status: "ok",
			Args: `{"path":"a.go","old":"x","new":"y"}`, Text: "已编辑"},
		{Kind: "tool", Name: "apply_patch", Status: "error",
			Args: `{"patch":"*** Add File: b.go\n+x"}`},
		{Kind: "info", Text: "（较早内容已压缩）"},
	}
	events := subagentProcessEvents(entries, nil)
	wantKinds := []int{procKindInject, procKindThink, procKindText,
		procKindTool, procKindTool, procKindTool, procKindInject}
	if len(events) != len(wantKinds) {
		t.Fatalf("事件数=%d want %d", len(events), len(wantKinds))
	}
	for i, want := range wantKinds {
		if events[i].Kind != want || events[i].Idx != i {
			t.Fatalf("事件 %d kind=%d idx=%d want kind=%d",
				i, events[i].Kind, events[i].Idx, want)
		}
	}
	if events[0].Text != "任务第一行" ||
		!strings.Contains(events[0].Detail, "任务第二行细节") {
		t.Fatalf("注入应压一行且全文可展开: %+v", events[0])
	}
	if events[1].Runes != 7 || events[1].Summary == "" {
		t.Fatalf("思考应带摘要与字数: %+v", events[1])
	}
	if events[3].Param != "a.go" ||
		!strings.Contains(events[3].Detail, "已写入") {
		t.Fatalf("工具应带主参数与结果明细: %+v", events[3])
	}
	if events[5].State != int(app.ToolFailed) {
		t.Fatalf("失败工具状态应为 ToolFailed: %+v", events[5])
	}

	v := SubagentView{
		Status: SubagentDone, Model: "m-fast",
		Elapsed: 14 * time.Second, ToolCalls: 3,
		Usage: SubagentUsage{InputTokens: 126900,
			OutputTokens: 1700, CacheRead: 119286},
	}
	meta := subagentMetaCells(v, entries)
	if meta[0].Value != "已完成" || !meta[0].HasDot ||
		meta[0].Dot != rowToneSuccess {
		t.Fatalf("状态格: %+v", meta[0])
	}
	if meta[1].Value != "14 秒" {
		t.Fatalf("用时格无思考数据不报占比: %+v", meta[1])
	}
	if meta[2].Value != "3 · 失败 1" {
		t.Fatalf("工具格: %+v", meta[2])
	}
	// write+edit 同一 a.go 去重为 1,失败的 apply_patch 不计。
	if meta[3].Value != "1 个文件" {
		t.Fatalf("产出格: %+v", meta[3])
	}
	usage := subagentUsageCells(v)
	if usage[0].Value != "m-fast" || usage[1].Value != "126.9k" ||
		usage[2].Value != "1.7k" || usage[3].Value != "94%" {
		t.Fatalf("用量 2×2: %+v", usage)
	}
	noPrice := func(string, int, int, int) (float64, bool) {
		return 0, false
	}
	if got := subagentUsageFeeNote(v, noPrice); got != "未配模型单价，不估费用" {
		t.Fatalf("未配单价费用行: %q", got)
	}
	priced := func(string, int, int, int) (float64, bool) {
		return 0.12345, true
	}
	if got := subagentUsageFeeNote(v, priced); !strings.Contains(got, "费用约 $0.1235") {
		t.Fatalf("配单价费用行: %q", got)
	}
	if got := subagentUsageFeeNote(SubagentView{}, priced); got != "暂无用量记录，不估费用" {
		t.Fatalf("无用量费用行: %q", got)
	}
	if w := subagentDrawerWidth(1440); w != 560 {
		t.Fatalf("宽窗抽屉宽=%v want 560", w)
	}
	if w := subagentDrawerWidth(700); w != 676 {
		t.Fatalf("窄窗抽屉宽=%v want 676(近全宽)", w)
	}
}

// TestSubagentDrawerProcessFilter 守全量过程筛选 chips 与
// 行展开:筛工具只剩工具行,筛思考无记录明示,注入/工具
// 行可展开明细,切回全部恢复。
func TestSubagentDrawerProcessFilter(t *testing.T) {
	isolateStatePath(t)
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": "sess-filter",
		"agent":          "explore",
		"description":    "筛选守卫",
		"status":         "ok",
		"startedAt":      "2026-11-30T08:00:00Z",
		"endedAt":        "2026-11-30T08:00:05Z",
		"transcript": []any{
			map[string]any{"kind": "user", "text": "任务首行\n注入细节标记"},
			map[string]any{"kind": "assistant", "text": "正文标记。"},
			map[string]any{"kind": "tool", "name": "read_file",
				"args": `{"path":"a.go"}`, "status": "ok", "text": "工具结果标记"},
		},
	}})
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			Updated: time.Now(),
			Messages: []*app.Message{{
				ID: 2, Role: app.RoleAssistant,
				Tools: []*app.ToolCall{{
					ID: "call-filter", Name: "subagent", State: app.ToolDone,
					Details: string(details),
				}},
			}},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	d, _ := parseSubagentDetails(string(details))
	u.openSubagent(1, 2, "call-filter", d)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "全量过程\n3 步") ||
		strings.Contains(texts, "注入细节标记") ||
		strings.Contains(texts, "工具结果标记") {
		t.Fatalf("默认全部且明细折叠: %q", texts)
	}
	// 注入行展开全文。
	if err := tt.Click("子会话展开注入 1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "注入细节标记") {
		t.Fatalf("注入展开应露全文: %v", tt.Texts())
	}
	// 筛工具:只剩工具行,正文/注入隐藏,步数不变。
	if err := tt.Click("子会话过程筛选·工具"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "read_file") ||
		!strings.Contains(texts, "全量过程\n3 步") ||
		strings.Contains(texts, "\n正文\n正文标记。") ||
		strings.Contains(texts, "任务首行") {
		t.Fatalf("筛工具后: %q", texts)
	}
	// 工具行展开参数与结果。
	if err := tt.Click("read_file"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "工具结果标记") {
		t.Fatalf("工具展开应露结果: %v", tt.Texts())
	}
	// 筛思考:无思考记录明示,不留空段。
	if err := tt.Click("子会话过程筛选·思考"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"),
		"本子会话没有思考记录。") {
		t.Fatalf("筛思考无记录应明示: %v", tt.Texts())
	}
	// 切回全部恢复。
	if err := tt.Click("子会话过程筛选·全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "正文标记。") ||
		!strings.Contains(texts, "任务首行") {
		t.Fatalf("切回全部应恢复: %q", texts)
	}
	shotInternal(t, tt, "subagent-drawer-process-filter.png")
}
