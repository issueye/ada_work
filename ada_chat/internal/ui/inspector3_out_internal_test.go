package ui

// 检查器深化批7守卫(inspector3 产出页):计数行本轮/本会
// 话、本轮空态原因+下一步、本会话文件行(徽标/路径/说明·
// 大小·相对时间/打开/定位/···)、右键与 ··· 同菜单(打开
// 文件 Enter/在文件夹中显示/在产出页签预览/复制路径,键
// 盘可达)、已不存在禁用明示复制仍可用、工作台路径/打开
// 目录/四页签/渲染原文/复制打开定位、无工作台空态、320
// 窄、深色。轮次坐标单测:汇报/写入事件带轮次,旧记录无
// 坐标归本会话不明示假轮次。截图 inspector3-out-*。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// inspector3OutFixture 造设计稿同构态:第 1 轮产出 3 文件
// (MD/PPTX 存在、LOG 已不存在),第 2 轮直接答复无产出,
// 工作台四文件在。
func inspector3OutFixture(t *testing.T) *app.App {
	t.Helper()
	ws := t.TempDir()
	now := time.Now()
	write := func(rel, body string, age time.Duration) {
		p := filepath.Join(ws, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	write("luobo-ppt/SKILL.md", "# luobo-ppt\n技能包说明。\n", 16*time.Hour)
	write("deck_美化版.pptx", strings.Repeat("x", 2400), 26*time.Hour)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: ws, Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "总结昨日", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "帮我安装这个 skill",
					At: now.Add(-17 * time.Hour)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-16 * time.Hour),
					ExecMode: app.ExecModeRobot,
					Text:     "已安装 luobo-ppt,演示文稿已落盘。",
					Report: &app.ExecReport{
						Conclusion: "已安装。",
						Artifacts:  []string{"luobo-ppt/SKILL.md", "deck_美化版.pptx"},
						Changes:    []string{"qa-error.log", "main.go"},
					}},
				{ID: 3, Role: app.RoleUser, Text: "这个 skill 怎么用",
					At: now.Add(-time.Hour)},
				{ID: 4, Role: app.RoleAssistant, At: now.Add(-time.Hour),
					ExecMode: app.ExecModeRobot,
					Text:     "直接答复:在对话里点名即可。",
					Report:   &app.ExecReport{Conclusion: "直接答复。"}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	dir := a.TaskWorkbenchDir(1, 1)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"plan.md":        "# 任务计划\n\n目标:装好技能并出演示文稿\n\n- 定位空页原因,改有效页型\n- 重跑 pipeline,QA 无 ERROR 后落盘美化版\n",
		"notes.md":       "# 笔记\n\n已定位根因。\n",
		"errors.md":      "# 错误\n",
		"deliverable.md": "# 交付物\n\n产物路径记这里。\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name),
			[]byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func TestInspector3OutPage(t *testing.T) {
	isolateStatePath(t)
	a := inspector3OutFixture(t)
	u := New(a)
	u.inspectorDrawerW = 400
	u.openInspector(inspectorTabOutput)
	tt := hostui.NewTester(u.Root(), 1600, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"研究员 · 第 2 轮",
		"本轮 0", "本会话 3 个文件",
		"本轮产出", "本轮没有产出文件",
		"第 2 轮是直接答复，未写入文件。机器人交付文件后会出现在这里，可打开或定位。",
		"下一步：让机器人把结论落盘成文件。",
		"本会话产出", "MD", "PPTX", "LOG",
		"luobo-ppt/SKILL.md", "deck_美化版.pptx", "qa-error.log",
		"第 1 轮产出", "16 小时前",
		"已不存在", "文件已被移动或删除 · 仅保留记录",
		"打开 / 定位 / 预览已禁用", "复制路径仍可用",
		"qa-error.log 更多操作",
		"任务工作台", "打开目录 ↗",
		"计划", "笔记", "错误", "交付物",
		"渲染", "原文", "复制", "打开文件", "定位",
		"单击文件名或「打开」用系统默认应用打开；右键与 ··· 菜单同口径，键盘可达。",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("产出页应显示 %q: %q", want, texts)
		}
	}
	// 源码 main.go 不冒充产出。
	if strings.Contains(texts, "main.go") {
		t.Fatalf("源码不应进产出清单: %q", texts)
	}
	shotInternal(t, tt, "inspector3-out.png")

	// ··· 菜单(已不存在行):四项同口径,打开/定位/预览
	// 禁用,复制路径可用且真复制。
	if err := tt.Click("qa-error.log 更多操作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"打开文件", "Enter", "在文件夹中显示",
		"在产出页签预览", "复制路径",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("··· 菜单应显示 %q: %q", want, texts)
		}
	}
	for _, name := range []string{"打开文件", "在文件夹中显示", "在产出页签预览"} {
		info, ok := tt.Access(name)
		if !ok || !info.Disabled {
			t.Fatalf("已不存在菜单项 %q 应禁用: ok=%v %+v", name, ok, info)
		}
	}
	if info, ok := tt.Access("复制路径"); !ok ||
		info.Disabled {
		t.Fatalf("复制路径应可用: ok=%v %+v", ok, info)
	}
	shotInternal(t, tt, "inspector3-out-menu.png")
	if err := tt.Click("复制路径"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.HasSuffix(tt.Clipboard(), "qa-error.log") {
		t.Fatalf("复制路径应落剪贴板: %q", tt.Clipboard())
	}

	// 右键菜单同口径:右键存在行出同一份菜单,Esc 关闭。
	if err := tt.RightClick("deck_美化版.pptx"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"打开文件", "在文件夹中显示", "在产出页签预览", "复制路径",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("右键菜单应显示 %q: %q", want, texts)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !u.inspectorOpen {
		t.Fatal("右键菜单 Esc 不应关抽屉")
	}

	// 键盘可达:聚焦 ···,Enter 开菜单,方向键移焦点。
	if err := tt.Focus("deck_美化版.pptx 更多操作"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if texts = strings.Join(tt.Texts(), "\n"); !strings.Contains(
		texts, "在产出页签预览") {
		t.Fatalf("键盘 Enter 应打开 ··· 菜单: %q", texts)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !u.inspectorOpen {
		t.Fatal("··· 菜单 Esc 不应关抽屉")
	}

	// 预览:菜单选在产出页签预览,工作台段切到预览文件。
	if err := tt.Click("luobo-ppt/SKILL.md 更多操作"); err != nil {
		// 触发钮无障碍名认文件名,不认相对路径标题。
		if err2 := tt.Click("SKILL.md 更多操作"); err2 != nil {
			t.Fatal(err2)
		}
	}
	tt.Frame()
	if err := tt.Click("在产出页签预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "技能包说明") ||
		!strings.Contains(texts, "关闭预览") {
		t.Fatalf("预览应显示文件正文与关闭预览: %q", texts)
	}
	if err := tt.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 320 窄档:产出行只留 ···(打开/定位进菜单),计数/
	// 分组/已不存在/工作台都在,不挤叠。
	countExact := func(s string) int {
		n := 0
		for _, x := range tt.Texts() {
			if x == s {
				n++
			}
		}
		return n
	}
	wideOpen := countExact("打开")
	u.inspectorDrawerW = 320
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"本轮 0", "本会话 3 个文件", "本轮没有产出文件",
		"luobo-ppt/SKILL.md", "已不存在", "任务工作台",
		"计划", "渲染", "原文",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("320 产出页应显示 %q: %q", want, texts)
		}
	}
	if got := countExact("打开"); got >= wideOpen {
		t.Fatalf("320 产出行打开钮应收进菜单: wide=%d narrow=%d",
			wideOpen, got)
	}
	shotInternal(t, tt, "inspector3-out-320.png")

	// 深色同口径。
	a.Prefs.Theme = "dark"
	u2 := New(a)
	u2.inspectorDrawerW = 400
	u2.openInspector(inspectorTabOutput)
	tt2 := hostui.NewTester(u2.Root(), 1600, 900)
	tt2.Frame()
	tt2.Advance(300 * time.Millisecond)
	tt2.Frame()
	if texts = strings.Join(tt2.Texts(), "\n"); !strings.Contains(
		texts, "本会话 3 个文件") || !strings.Contains(texts, "已不存在") {
		t.Fatalf("深色产出页应同口径: %q", texts)
	}
	shotInternal(t, tt2, "inspector3-out-dark.png")

	// 空状态:无产出+无工作台,计数 0/0,下一步点名机器人。
	a.Prefs.Theme = ""
	a.Sessions[0].Messages = a.Sessions[0].Messages[:1]
	if err := os.RemoveAll(a.TaskWorkbenchDir(1, 1)); err != nil {
		t.Fatal(err)
	}
	u3 := New(a)
	u3.inspectorDrawerW = 400
	u3.openInspector(inspectorTabOutput)
	tt3 := hostui.NewTester(u3.Root(), 1600, 900)
	tt3.Frame()
	tt3.Advance(300 * time.Millisecond)
	tt3.Frame()
	texts = strings.Join(tt3.Texts(), "\n")
	for _, want := range []string{
		"本轮 0", "本会话 0 个文件",
		"本会话还没有产出文件",
		"下一步：让研究员把结论落盘成文件，或建立任务工作台。",
		"去对话派发",
		"任务工作台", "还没有任务工作台",
		"下一步：在对话里派发一个长任务，机器人会建立工作台记录计划与交付物。",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("空状态应显示 %q: %q", want, texts)
		}
	}
	if strings.Contains(texts, "本轮产出") {
		t.Fatalf("全空不应有本轮分组头: %q", texts)
	}
	shotInternal(t, tt3, "inspector3-out-empty.png")
}

// 轮次坐标:汇报与写入事件都带轮次(执行中/AGENT 无汇报
// 靠写入事件),不在轮次表的旧记录坐标 0 只归本会话,同
// 文件以最新轮次为准、本轮组不因后续再改而丢。
func TestOutputTurnCoordinates(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	for _, name := range []string{"a.md", "b.md", "c.md", "d.md"} {
		if err := os.WriteFile(filepath.Join(ws, name),
			[]byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	sess := &app.Session{
		ID: 1, BotID: 1, Kind: app.SessionKindMain, Updated: now,
		Messages: []*app.Message{
			// 压缩残存旧汇报:不在 detailTurns,坐标未记录。
			{ID: 1, Role: app.RoleAssistant, At: now,
				Compact: &app.CompactInfo{State: "done"},
				Report:  &app.ExecReport{Artifacts: []string{"d.md", "a.md"}}},
			{ID: 2, Role: app.RoleUser, Text: "一", At: now},
			{ID: 3, Role: app.RoleAssistant, At: now,
				Report: &app.ExecReport{Artifacts: []string{"a.md"}}},
			{ID: 4, Role: app.RoleUser, Text: "二", At: now},
			// AGENT 轮无汇报:写入事件给坐标,源码不进产出。
			{ID: 5, Role: app.RoleAssistant, At: now,
				ExecMode: app.ExecModeAgent,
				Tools: []*app.ToolCall{
					{ID: "w1", Name: "write_file", State: app.ToolDone,
						Args: `{"path":"b.md","content":"x"}`},
					{ID: "w2", Name: "write_file", State: app.ToolDone,
						Args: `{"path":"main.go","content":"x"}`},
					{ID: "w3", Name: "write_file", State: app.ToolFailed,
						Args: `{"path":"fail.md","content":"x"}`},
				}},
			{ID: 6, Role: app.RoleUser, Text: "三", At: now},
			// 执行中轮:写入已完成即进本轮,不等汇报。
			{ID: 7, Role: app.RoleAssistant, At: now, Streaming: true,
				Tools: []*app.ToolCall{
					{ID: "w4", Name: "write_file", State: app.ToolDone,
						Args: `{"path":"c.md","content":"x"}`},
					{ID: "w5", Name: "write_file", State: app.ToolDone,
						Args: `{"path":"a.md","content":"y"}`},
				}},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: ws}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
	u := New(a)
	outs := u.sessionOutputsOf(sess)
	if outs.Turn != 3 {
		t.Fatalf("选中应为最新第 3 轮: %+v", outs.Turn)
	}
	turnByName := map[string]int{}
	for _, f := range outs.All {
		turnByName[f.Name] = f.Turn
	}
	want := map[string]int{"a.md": 3, "b.md": 2, "c.md": 3, "d.md": 0}
	if len(outs.All) != len(want) {
		t.Fatalf("本会话产出应 %d 个: %+v", len(want), outs.All)
	}
	for name, turn := range want {
		if turnByName[name] != turn {
			t.Fatalf("%s 坐标应 %d,实际 %d: %+v",
				name, turn, turnByName[name], outs.All)
		}
	}
	// 本轮组 = 第 3 轮自己的 c.md+a.md。
	if len(outs.TurnFiles) != 2 {
		t.Fatalf("本轮产出应 2 个: %+v", outs.TurnFiles)
	}
	// 说明行:有坐标报轮次,无坐标明示未记录不冒充。
	for _, f := range outs.All {
		facts := outputFactsLine(f, now)
		if f.Turn > 0 && !strings.Contains(facts, "轮产出") {
			t.Fatalf("有坐标说明行应报轮次: %q", facts)
		}
		if f.Turn == 0 && !strings.HasPrefix(facts, "轮次未记录") {
			t.Fatalf("无坐标说明行应明示未记录: %q", facts)
		}
	}
	// 手动切到第 1 轮:本轮组随选中轮次,不跟随最新。
	u.bgSessionID, u.bgTurn, u.bgFollow = sess.ID, 3, false
	outs = u.sessionOutputsOf(sess)
	if outs.Turn != 1 || len(outs.TurnFiles) != 1 ||
		outs.TurnFiles[0].Name != "a.md" {
		t.Fatalf("选中第 1 轮本轮组不对: turn=%d files=%+v",
			outs.Turn, outs.TurnFiles)
	}
}

// 本轮空态原因逐态:执行中/中断/shell 未识别/改动非交付/
// 只读核查/直接答复,只认真实记录。
func TestOutputTurnEmptyText(t *testing.T) {
	cases := []struct {
		m    *app.Message
		want string
	}{
		{&app.Message{Streaming: true}, "第 2 轮执行中，尚未交付文件"},
		{&app.Message{Failed: true}, "第 2 轮已中断，未写入产出文件"},
		{&app.Message{Report: &app.ExecReport{ShellWrites: true}},
			"经 shell 写入了文件，但目标未逐个识别"},
		{&app.Message{Report: &app.ExecReport{
			Changes: []string{"main.go", "util.go"}}},
			"改动了 2 个文件，但没有交付类产出"},
		{&app.Message{Tools: []*app.ToolCall{
			{ID: "r", Name: "read_file", State: app.ToolDone}}},
			"未写入文件（只读核查或直接答复）"},
		{&app.Message{}, "是直接答复，未写入文件"},
	}
	for _, c := range cases {
		body, next := outputTurnEmptyText(c.m, 2)
		if !strings.Contains(body, c.want) ||
			!strings.HasPrefix(next, "下一步：") {
			t.Fatalf("空态原因不对: body=%q next=%q want含 %q",
				body, next, c.want)
		}
	}
}

// 相对时间与菜单口径:小时前/昨天,菜单顺序与 Enter 提示。
func TestOutputFileModLabelAndMenu(t *testing.T) {
	now := time.Date(2026, 12, 29, 11, 30, 0, 0, time.Local)
	cases := []struct {
		at   time.Time
		want string
	}{
		{now.Add(-30 * time.Second), "刚刚"},
		{now.Add(-5 * time.Minute), "5 分钟前"},
		{now.Add(-16 * time.Hour), "16 小时前"},
		{time.Date(2026, 12, 29, 1, 0, 0, 0, time.Local), "10 小时前"},
		{time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local), "昨天 09:00"},
		{time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local), "12-20 09:00"},
		{time.Date(2025, 12, 20, 9, 0, 0, 0, time.Local), "2025-12-20 09:00"},
	}
	for _, c := range cases {
		if got := fileModLabel(c.at, now); got != c.want {
			t.Fatalf("fileModLabel(%v)=%q want %q", c.at, got, c.want)
		}
	}
	items := fileMenuItems(outputFileSnap{Exists: true, Ext: "md"})
	var labels []string
	for _, it := range items {
		if it.Divider {
			labels = append(labels, "—")
			continue
		}
		labels = append(labels, it.Label)
	}
	want := "打开文件,在文件夹中显示,在产出页签预览,—,复制路径"
	if strings.Join(labels, ",") != want {
		t.Fatalf("菜单顺序不对: %v", labels)
	}
	if items[0].Hint != "Enter" {
		t.Fatalf("打开文件应带 Enter 提示: %+v", items[0])
	}
	// 中段省略保头尾。
	long := `E:\codes\ada_workspaces\bots\bots\766\skills\luobo-ppt\SKILL.md`
	got := middleTruncatePath(long, 46)
	if !strings.HasPrefix(got, `E:`) ||
		!strings.HasSuffix(got, `luobo-ppt\SKILL.md`) ||
		!strings.Contains(got, "…") {
		t.Fatalf("中段省略不对: %q", got)
	}
}
