package ui

// 检查器产出页签工作台段守卫(信息架构批2):产出文件清单
// 与工作台四文件同页签合并、旧面板页头(标题/关闭)已去、
// 打开目录保留在路径行、四页签中文名+点标记、交付物默认
// Markdown 渲染(剥 HTML 注释)与原文切换、复制/打开文件、
// 底栏元信息;plan 页签契约分段行式+计划进度行式、证据
// 折叠展开。宽窗检查器停靠列、窄窗底部 sheet。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func workbenchPanelApp(t *testing.T) (*app.App, string) {
	t.Helper()
	isolateStatePath(t)
	ws := t.TempDir()
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: ws, Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "整理", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot,
					Report:   &app.ExecReport{Conclusion: "已完成。"}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	dir := a.TaskWorkbenchDir(1, 1)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"plan.md": "# 任务计划\n\n<!-- 宿主维护的快照（契约+plan），勿手改，改动会被覆盖；过程记 notes.md。 -->\n\n" +
			"目标：把工作台计划页签改成结构化行式\n\n" +
			"- 交付 D1：plan 页签契约分段行式\n" +
			"- 验收 A1：HTML 注释不渲染，证据默认折叠\n" +
			"- 边界：只改工作台相关文件，不提交不推送\n\n" +
			"## 计划进度 1/2\n\n" +
			"- [x] S1 解析 plan 快照（契约 D1） — 验收：契约四段齐全 — 证据：单测覆盖目标交付验收边界与步骤状态，长证据默认折叠不摊墙\n" +
			"- [ ] S2 接线停靠面板渲染（in_progress）（契约 A1） — 证据：面板实测待跑\n",
		"notes.md":  "# 过程笔记\n\n<!-- 临时过程记这里。 -->\n\n已定位根因，待确认口径。\n",
		"errors.md": "# 错误与绕法\n\n<!-- 种子 -->\n",
		"deliverable.md": "# 工作会话摘要\n\n<!-- 产物路径记这里。 -->\n\n本轮结论与遗留事项汇总。\n\n" +
			"<!-- turn:3 -->\n## 已完成\n\n- 梳理会话上下文\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name),
			[]byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return a, dir
}

func TestWorkbenchHasContent(t *testing.T) {
	if workbenchHasContent("# 标题\n\n<!-- 种子注释 -->\n") {
		t.Fatal("种子模板不应标有内容")
	}
	if !workbenchHasContent("# 标题\n\n正文一行\n") {
		t.Fatal("有正文应标有内容")
	}
	if workbenchHasContent("") {
		t.Fatal("空文件不应标有内容")
	}
	if workbenchHasContent("# 标题\n\n<!-- 多行\n种子注释\n-->\n") {
		t.Fatal("多行种子注释不应标有内容")
	}
}

func TestStripHTMLComments(t *testing.T) {
	cases := []struct{ in, want string }{
		{"# 标题\n\n<!-- 种子 -->\n\n正文\n", "# 标题\n\n正文\n"},
		{"正文<!-- 行内 -->续\n", "正文续\n"},
		{"<!-- 多行\n注释 -->\n正文\n", "正文\n"},
		{"正文\n<!-- 未闭合\n尾巴", "正文"},
		// 围栏与行内代码里的注释是字面内容,保留。
		{"```html\n<!-- 代码 -->\n```\n", "```html\n<!-- 代码 -->\n```\n"},
		{"用 `<!-- x -->` 标记\n", "用 `<!-- x -->` 标记\n"},
		{"<!-- turn:3 -->\n## 核对\n", "## 核对\n"},
	}
	for _, c := range cases {
		if got := stripHTMLComments(c.in); got != c.want {
			t.Fatalf("stripHTMLComments(%q)=%q, want %q",
				c.in, got, c.want)
		}
	}
}

func TestParseWorkbenchPlan(t *testing.T) {
	doc := parseWorkbenchPlan(stripHTMLComments(
		"# 任务计划\n\n<!-- 宿主快照 -->\n\n目标：做完行式\n\n" +
			"- 交付 D1：契约行式\n- 验收 A1：注释不渲染\n" +
			"- 修订 D2 取代 D1（原因：口径变）\n" +
			"- 边界：不提交\n\n## 计划进度 1/3\n\n" +
			"- [x] S1 解析（契约 D1,A1） — 验收：四段齐 — 证据：单测绿\n" +
			"- [ ] S2 接线（in_progress）\n" +
			"- [ ] S3 等拍板（blocked）（契约 A1）\n"))
	if !doc.Structured || doc.Goal != "做完行式" ||
		doc.Progress != "1/3" {
		t.Fatalf("plan 解析头不对: %+v", doc)
	}
	if len(doc.Deliverables) != 1 ||
		doc.Deliverables[0] != (wbContractRow{"D1", "契约行式"}) ||
		len(doc.Acceptance) != 1 ||
		doc.Acceptance[0].ID != "A1" ||
		len(doc.Amendments) != 1 || len(doc.Boundaries) != 1 ||
		doc.Boundaries[0] != "不提交" {
		t.Fatalf("契约段解析不对: %+v", doc)
	}
	if len(doc.Steps) != 3 {
		t.Fatalf("步骤数不对: %+v", doc.Steps)
	}
	s1, s2, s3 := doc.Steps[0], doc.Steps[1], doc.Steps[2]
	if s1.ID != "S1" || s1.Content != "解析" ||
		s1.Status != "completed" || s1.Refs != "D1·A1" ||
		s1.Acceptance != "四段齐" || s1.Evidence != "单测绿" {
		t.Fatalf("S1 解析不对: %+v", s1)
	}
	if s2.Status != "in_progress" || s2.statusText() != "进行中" ||
		s3.Status != "blocked" || s3.Refs != "A1" {
		t.Fatalf("S2/S3 解析不对: %+v %+v", s2, s3)
	}
	// 无计划与非快照兜底。
	if d := parseWorkbenchPlan(
		"# 任务计划\n\n目标：x\n\n## 计划进度 0/0\n\n（尚未 plan_set）\n"); !d.NoPlan ||
		!d.Structured {
		t.Fatalf("无计划解析不对: %+v", d)
	}
	if d := parseWorkbenchPlan("# 随手记\n\n自由文本\n"); d.Structured {
		t.Fatalf("非快照不应走行式: %+v", d)
	}
	// 页签中文名。
	for name, want := range map[string]string{
		"plan.md": "计划", "notes.md": "笔记",
		"errors.md": "错误", "deliverable.md": "交付物",
		"other.md": "other",
	} {
		if got := workbenchTabLabel(name); got != want {
			t.Fatalf("workbenchTabLabel(%q)=%q want %q",
				name, got, want)
		}
	}
}

func TestWorkbenchInInspectorOutputTab(t *testing.T) {
	a, dir := workbenchPanelApp(t)
	// 本会话产出:两轮汇报各一份,同文件重复只留一条。
	ws := a.Bots[0].Workspace
	for _, name := range []string{"交付报告.md", "数据表.csv"} {
		if err := os.WriteFile(filepath.Join(ws, name),
			[]byte("内容"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.Sessions[0].Messages[1].Report.Artifacts =
		[]string{"交付报告.md", "数据表.csv"}
	a.Sessions[0].Messages = append(a.Sessions[0].Messages,
		&app.Message{ID: 4, Role: app.RoleAssistant,
			ExecMode: app.ExecModeRobot,
			Report: &app.ExecReport{Conclusion: "更新。",
				Artifacts: []string{"交付报告.md"}}})
	u := New(a)
	u.openInspector(inspectorTabOutput)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	snap := u.chatShellRetained.snap()
	if !snap.InspectorOpen || !u.inspectorExpanded() {
		t.Fatalf("宽窗检查器应打开抽屉: open=%v expanded=%v",
			snap.InspectorOpen, u.inspectorExpanded())
	}
	// 产出清单与工作台同页签:清单聚合去重(2 个),行内
	// 批7:计数行+本轮/本会话分组,行内打开/定位/···,
	// 轮次坐标进说明行(交付报告第 2 轮、数据表第 1 轮)。
	if outs := u.inspectorRetained.snap().Outputs; len(outs) != 2 {
		t.Fatalf("产出清单应聚合去重为 2 个: %+v", outs)
	}
	for _, want := range []string{
		"本轮 1", "本会话 2 个文件", "本轮产出", "本会话产出",
		"交付报告.md", "数据表.csv",
		"第 2 轮产出", "第 1 轮产出",
		"打开", "定位", "数据表.csv 更多操作",
	} {
		if !tt.HasText(want) {
			t.Fatalf("产出页签应显示 %q: %v", want, tt.Texts())
		}
	}
	// ··· 菜单与右键同口径:打开文件 Enter/在文件夹中
	// 显示/在产出页签预览/复制路径。
	if err := tt.Click("数据表.csv 更多操作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{
		"打开文件", "Enter", "在文件夹中显示",
		"在产出页签预览", "复制路径",
	} {
		if !tt.HasText(want) {
			t.Fatalf("··· 菜单应显示 %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("数据表.csv 更多操作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if snap.WorkbenchFile != "deliverable.md" {
		t.Fatalf("默认页签应 deliverable: %q", snap.WorkbenchFile)
	}
	// notes 有内容点标记,errors 种子不标,plan 恒不标。
	marks := map[string]bool{}
	for _, f := range snap.Workbench {
		marks[f.Name] = f.HasContent
	}
	if !marks["notes.md"] || marks["errors.md"] || marks["plan.md"] {
		t.Fatalf("页签点标记口径不对: %v", marks)
	}
	for _, want := range []string{
		"任务工作台", "打开目录 ↗",
		"计划", "笔记", "错误", "交付物",
		"渲染", "原文", "复制", "打开文件", "定位",
		"工作会话摘要", "本轮结论与遗留事项汇总。",
		"deliverable.md", "只读", "更新于",
	} {
		if !tt.HasText(want) {
			t.Fatalf("产出页签工作台段应显示 %q: %v", want, tt.Texts())
		}
	}
	// 旧面板页头已去:无独立「关闭」按钮,关闭收敛到检查器。
	if tt.HasExactText("关闭") {
		t.Fatalf("工作台旧页头关闭按钮应已删除: %v", tt.Texts())
	}
	// 渲染视图剥 HTML 注释:种子注释与宿主 turn 标记不摊原文。
	joined := strings.Join(tt.Texts(), "\n")
	for _, banned := range []string{"<!--", "turn:3", "产物路径记这里"} {
		if strings.Contains(joined, banned) {
			t.Fatalf("渲染视图不应显示注释 %q: %v", banned, tt.Texts())
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"),
		"data/tasks/session-1/") {
		t.Fatalf("路径行应显示工作台目录尾段,dir=%q texts=%v",
			dir, tt.Texts())
	}
	// 默认渲染:Markdown 标题不带 #;切原文后源码可见。
	if tt.HasText("# 工作会话摘要") {
		t.Fatal("默认应 Markdown 渲染,不应显示源码 #")
	}
	shotInternal(t, tt, "inspector-output-wide.png")
	if err := tt.Click("工作台原文视图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !u.workbenchRaw || !tt.HasText("# 工作会话摘要") {
		t.Fatalf("原文切换应显示源码: raw=%v texts=%v",
			u.workbenchRaw, tt.Texts())
	}
	if err := tt.Click("工作台渲染视图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchRaw {
		t.Fatal("切回渲染应清原文态")
	}
	// 页签切换到笔记(notes.md)。
	if err := tt.Click("工作台页签 笔记（有内容）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchFile != "notes.md" ||
		!tt.HasText("已定位根因，待确认口径。") {
		t.Fatalf("页签切换失败: file=%q", u.workbenchFile)
	}
	// 窄窗抽屉右侧覆盖+遮罩,同显产出清单与工作台段。
	tt.Resize(700, 900)
	tt.Frame()
	snap = u.chatShellRetained.snap()
	if !snap.InspectorOpen || !snap.InspectorOverlay ||
		snap.InspectorDrawerW <= 0 || snap.InspectorDrawerW >= 700 {
		t.Fatalf("窄窗检查器应覆盖抽屉: %+v", snap)
	}
	if !tt.HasText("任务工作台") || !tt.HasText("产出文件") {
		t.Fatal("窄窗抽屉应同显产出清单与工作台段")
	}
	shotInternal(t, tt, "inspector-output-narrow.png")
	// 关闭收敛到检查器页签行。
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("关闭检查器应收起产出页签")
	}
}

func TestWorkbenchPreviewFile(t *testing.T) {
	a, _ := workbenchPanelApp(t)
	ws := a.Bots[0].Workspace
	preview := filepath.Join(ws, "工作会话摘要.md")
	if err := os.WriteFile(preview,
		[]byte("# 预览标题\n\n预览正文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.previewOutputFile(outputFileSnap{
		Name: "工作会话摘要.md", Path: preview, Exists: true,
	})
	if !u.inspectorOpen || u.inspectorTab != inspectorTabOutput ||
		u.workbenchPreview != preview {
		t.Fatalf("预览应开检查器产出页签覆盖态: open=%v tab=%d preview=%q",
			u.inspectorOpen, u.inspectorTab, u.workbenchPreview)
	}
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	for _, want := range []string{"预览标题", "预览正文。", "工作会话摘要.md"} {
		if !tt.HasText(want) {
			t.Fatalf("预览面板应显示 %q: %v", want, tt.Texts())
		}
	}
	// 关闭预览回四文件(批2:旧面板关闭按钮已去,预览态
	// 自带退出)。
	if err := tt.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchPreview != "" || !tt.HasText("本轮结论与遗留事项汇总。") {
		t.Fatalf("关闭预览应回工作台四文件: preview=%q texts=%v",
			u.workbenchPreview, tt.Texts())
	}
	u.previewOutputFile(outputFileSnap{
		Name: "工作会话摘要.md", Path: preview, Exists: true,
	})
	tt.Frame()
	// 选四文件页签清预览覆盖态。
	if err := tt.Click("工作台页签 计划"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.workbenchPreview != "" || u.workbenchFile != "plan.md" {
		t.Fatalf("选页签应清预览: preview=%q file=%q",
			u.workbenchPreview, u.workbenchFile)
	}
}

// TestWorkbenchPlanStructured plan 页签:契约分段行式、计划
// 进度状态点行式、长证据默认折叠点开才见、注释不渲染,
// 原文视图仍见源码注释。
func TestWorkbenchPlanStructured(t *testing.T) {
	a, _ := workbenchPanelApp(t)
	u := New(a)
	u.openInspector(inspectorTabOutput)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	if err := tt.Click("工作台页签 计划"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{
		"目标", "把工作台计划页签改成结构化行式",
		"交付", "D1", "plan 页签契约分段行式",
		"验收", "A1", "HTML 注释不渲染，证据默认折叠",
		"边界", "只改工作台相关文件，不提交不推送",
		"计划进度 1/2",
		"S1", "解析 plan 快照", "已完成",
		"S2", "接线停靠面板渲染", "进行中",
		"证据 ›", "plan.md",
	} {
		if !tt.HasText(want) {
			t.Fatalf("plan 页签应显示 %q: %v", want, tt.Texts())
		}
	}
	joined := strings.Join(tt.Texts(), "\n")
	for _, banned := range []string{
		"<!--", "宿主维护的快照", "目标：", "- 交付", "- [x]",
		"长证据默认折叠不摊墙", "契约四段齐全", "in_progress",
	} {
		if strings.Contains(joined, banned) {
			t.Fatalf("plan 渲染不应摊 %q: %v", banned, tt.Texts())
		}
	}
	shotInternal(t, tt, "workbench-plan-structured.png")
	// 证据折叠展开:点开见验收/证据/契约,再点收起。浮卡
	// 较矮,证据行在卡外时先滚入。
	if r, ok := tt.Find("展开工作台证据 S1"); ok && r.Y > 520 {
		tt.Scroll(r.X+r.W/2, 400, 0, r.Y-420)
		tt.Frame()
	}
	if err := tt.Click("展开工作台证据 S1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{
		"契约", "D1", "契约四段齐全",
		"单测覆盖目标交付验收边界与步骤状态，长证据默认折叠不摊墙",
		"收起 ‹",
	} {
		if !tt.HasText(want) {
			t.Fatalf("展开证据应显示 %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("收起工作台证据 S1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"),
		"长证据默认折叠不摊墙") {
		t.Fatal("收起后证据不应再显示")
	}
	// 原文视图看源码:注释与纯文本行都在。
	if err := tt.Click("工作台原文视图"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	joined = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "<!-- 宿主维护的快照") ||
		!strings.Contains(joined, "目标：把工作台") {
		t.Fatalf("原文视图应显示源码: %v", tt.Texts())
	}
	// 窄窗抽屉下 plan 行式不挤叠(段头与步骤仍在)。
	if err := tt.Click("工作台渲染视图"); err != nil {
		t.Fatal(err)
	}
	tt.Resize(700, 900)
	tt.Frame()
	if !tt.HasText("计划进度 1/2") ||
		!tt.HasText("解析 plan 快照") {
		t.Fatalf("窄窗 plan 行式应仍显示: %v", tt.Texts())
	}
	shotInternal(t, tt, "workbench-plan-narrow.png")
}
