package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// capsWorkspace 造一个带两个技能的工作区。
func capsWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	for _, s := range []struct{ id, name, version, desc string }{
		{"github-trending", "GitHub Trending", "1.2.0", "抓取趋势榜并生成中文报告"},
		{"weather", "天气查询", "0.9.0", "按城市查询天气"},
	} {
		dir := filepath.Join(ws, "skills", s.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		head := "---\nname: " + s.name + "\ndescription: " + s.desc + "\nversion: " + s.version + "\n---\n\n## 步骤\n" + s.desc + "。\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(head), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

// capsApp 造一个会话绑定小张、小张报告了工具与插件的工作台。
func capsApp(t *testing.T) (*app.App, *hostui.Tester) {
	return capsAppAt(t, 1180, 820)
}

// capsAppAt 用指定窗口尺寸造同样的能力工作台，供宽屏停靠/普通覆盖两种
// 响应式形态分别取几何与截图。
func capsAppAt(t *testing.T, width, height int) (*app.App, *hostui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", Workspace: capsWorkspace(t), State: app.BotRunning,
		Caps: &app.Capabilities{
			Tools:   []string{"read_file", "shell_exec", "skill_list"},
			Plugins: []string{"fs-local", "text-helper", "skill-helper", "agent-control"},
			ToolDetails: []app.CapTool{
				{
					Name: "read_file", Summary: "读取工作区文件", ReadOnly: true, TimeoutMs: 15000,
					Source: "text-helper", Tags: []string{"文件"},
					Input: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"path":  map[string]any{"type": "string", "description": "要读取的文件路径"},
							"limit": map[string]any{"type": "integer", "description": "本次最多读取的字节数"},
						},
						"required": []any{"path"},
					},
				},
				{Name: "shell_exec", Summary: "执行 shell 命令"},
			},
			PluginDetails: []app.CapPlugin{
				{
					ID: "fs-local", Version: "0.1.0", Kind: "go", Description: "用于读写工作区文件",
					Publisher: "ada", Trust: "official", Caps: []string{"fs.read", "fs.write"},
					Provide: []string{"fs"},
				},
				{
					ID: "text-helper", Version: "0.2.0", Kind: "ts", Description: "文本读写与搜索",
					Tools: []string{"read_file", "write_file"},
					Skills: []app.CapPluginSkill{
						{Name: "文本工具使用说明", Description: "读写、搜索工作区文件的用法与限制"},
					},
					Readme: "# text-helper\n\n用于读写、搜索工作区文本文件。",
				},
			},
		},
	}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), width, height)
	tt.Frame()
	return a, tt
}

// expandCaps 点开默认收起的检查器能力页签；涉及清单的
// 用例先调用它。批2 重组:分类默认技能(先断言技能清单),
// 再切工具分类保持旧用例口径。
func expandCaps(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	if err := tt.Click("检查器"); err != nil {
		t.Fatalf("点头部检查器失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("检查器页签 能力"); err != nil {
		t.Fatalf("点检查器能力页签失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("个技能") {
		t.Fatalf("能力页签默认应是技能分类: %v", tt.Texts())
	}
	if !tt.HasText("记忆块 ›") {
		t.Fatalf("能力页签应有记忆块入口: %v", tt.Texts())
	}
	clickCapsTab(t, tt, "工具")
}

// clickCapsTab 点能力抽屉里的一个标签页。按页角色+名前缀
// 找(批8 页签无障碍名带计数,如「工具（85 个工具）」),
// 避免和侧栏里的同名文字(比如「插件」「技能自检」)撞车。
func clickCapsTab(t *testing.T, tt *hostui.Tester, label string) {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Role == mygoui.RoleTab &&
			(info.Name == label || strings.HasPrefix(info.Name, label+"（")) {
			b := info.Bounds
			tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
			tt.Frame()
			return
		}
	}
	t.Fatalf("找不到能力标签页 %q\n文本: %v", label, tt.Texts())
}

// TestCapsSidebarListsAndCollapses 守住右侧能力栏:工具/插件来自 agent 报告的能力
// 清单,技能来自工作区扫描;明细直接列在栏里,标题栏右上角的开关收起整栏。
//
// 与旧的悬浮卡相比有两条新约束:
//   - 栏在对话区右侧,不盖住正文(它进布局,消息区按剩余宽度排版);
//   - 名字默认就能看到,不需要先点开类目。
func TestCapsSidebarListsAndCollapses(t *testing.T) {
	_, tt := capsApp(t)

	// 默认收起：只留头部「检查器」开关，不占对话宽度、也不显示明细。
	if _, ok := tt.Find("能力"); ok {
		t.Fatal("能力栏默认应处于收起状态")
	}
	if _, ok := tt.Find("检查器"); !ok {
		t.Fatalf("收起时头部应有检查器开关\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("技能"); ok {
		t.Fatal("头部旧技能入口应已移除")
	}
	if _, ok := tt.Find("展开能力栏"); ok {
		t.Fatal("右轨/能力开关已删,不应再有展开能力栏")
	}
	expandCaps(t, tt)
	for _, want := range []string{"能力", "工具", "技能", "插件"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("能力栏缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	// 默认是工具标签页：只列出工具，不混入其他两类。
	for _, want := range []string{"read_file", "shell_exec", "skill_list"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("工具标签缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	if tt.HasText("GitHub Trending") || tt.HasText("fs-local") {
		t.Fatalf("工具标签不应混入技能或插件: %v", tt.Texts())
	}
	clickCapsTab(t, tt, "技能")
	for _, want := range []string{"GitHub Trending", "天气查询"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("技能标签缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	if tt.HasText("read_file") {
		t.Fatal("切到技能标签后不应还显示工具")
	}
	clickCapsTab(t, tt, "插件")
	for _, want := range []string{"fs-local", "text-helper"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("插件标签缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	clickCapsTab(t, tt, "工具")
	// 关闭收敛到检查器页签行右侧(旧能力栏页头已删)。
	title, _ := tt.Find("能力")
	toggle, ok := tt.Find("关闭检查器")
	if !ok {
		t.Fatalf("检查器页签行应有关闭开关\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("收起能力栏"); ok {
		t.Fatal("旧能力栏页头关闭按钮应已删除")
	}
	if title.X < 600 {
		t.Fatalf("检查器应在对话区右侧,实际 x=%v", title.X)
	}
	if toggle.X < title.X {
		t.Fatalf("关闭应在页签行右侧(x=%v),实际 x=%v", title.X, toggle.X)
	}
	shot(t, tt, "caps-sidebar.png")

	// 收起:检查器消失,名字与页签都不见了,头部开关还在。
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatalf("点收起失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("能力"); ok {
		t.Fatal("收起后不该再显示「能力」页签")
	}
	if tt.HasText("read_file") || tt.HasText("GitHub Trending") {
		t.Fatal("收起后不该再有明细")
	}
	if _, ok := tt.Find("检查器"); !ok {
		t.Fatal("收起后头部检查器开关应在")
	}
	shot(t, tt, "caps-sidebar-collapsed.png")

	// 再点开:明细回来(检查器记住能力页签,切回工具看 read_file)。
	if err := tt.Click("检查器"); err != nil {
		t.Fatalf("点展开失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	clickCapsTab(t, tt, "工具")
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("read_file"); !ok {
		t.Fatalf("展开后应重新列出工具\n文本: %v", tt.Texts())
	}
}

// TestCapsSidebarSkillScope 守住技能的作用域写在说明最前面:
// 私有技能只在这个机器人身上生效,这一点比描述更该先看到。
func TestCapsSidebarSkillScope(t *testing.T) {
	a, tt := capsApp(t)
	expandCaps(t, tt)
	clickCapsTab(t, tt, "技能")
	dir := filepath.Join(a.BotSkillDir(1), "only-mine")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	head := "---\nname: 只给我的技能\ndescription: 仅当前机器人可用\n---\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(head), 0o644); err != nil {
		t.Fatal(err)
	}
	a.InvalidateSkills()
	tt.Frame()

	if _, ok := tt.Find("只给我的技能"); !ok {
		t.Fatalf("机器人家目录的技能应出现在能力栏\n文本: %v", tt.Texts())
	}
	if !tt.HasText("私有") {
		t.Fatalf("私有技能应标出作用域\n文本: %v", tt.Texts())
	}
}

// TestCapsTabsSwitchCategories 守住工具/技能/插件用标签页切换:一次只显示一个
// 类目，选中的标签有选中态，切回来仍能看到该类目的条目，抽屉标题不动。
func TestCapsTabsSwitchCategories(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)

	clickCapsTab(t, tt, "技能")
	if _, ok := tt.Find("GitHub Trending"); !ok {
		t.Fatalf("技能标签应列出技能\n文本: %v", tt.Texts())
	}
	if tt.HasText("read_file") || tt.HasText("fs-local") {
		t.Fatalf("技能标签不应混入工具或插件: %v", tt.Texts())
	}
	shot(t, tt, "caps-tabs-skills.png")

	clickCapsTab(t, tt, "插件")
	if _, ok := tt.Find("fs-local"); !ok {
		t.Fatalf("插件标签应列出插件\n文本: %v", tt.Texts())
	}
	if tt.HasText("GitHub Trending") {
		t.Fatal("切到插件标签后不应还显示技能")
	}

	clickCapsTab(t, tt, "工具")
	if _, ok := tt.Find("read_file"); !ok {
		t.Fatalf("切回工具标签应恢复工具列表\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("能力"); !ok {
		t.Fatal("切换标签不应让能力抽屉标题消失")
	}
}

// TestCapsSidebarUnknownWithoutAgent 守住「对端没报告能力」的显示:没有 Caps 时
// 工具与插件显示「—」并说明原因,不假装 0;技能仍然可以统计(它是工作区数据)。
func TestCapsSidebarUnknownWithoutAgent(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: capsWorkspace(t), State: app.BotStopped}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	expandCaps(t, tt)
	if _, ok := tt.Find("—"); !ok {
		t.Fatalf("没有能力清单时工具/插件应显示「—」\n文本: %v", tt.Texts())
	}
	if !tt.HasText("机器人没报告能力") {
		t.Fatalf("应说明为什么是未知\n文本: %v", tt.Texts())
	}
	clickCapsTab(t, tt, "技能")
	if _, ok := tt.Find("天气查询"); !ok {
		t.Fatalf("技能来自工作区,离线时也应列出\n文本: %v", tt.Texts())
	}
}

// TestCapsDrawerScrollsWholeList 守住抽屉是整块滚动：工具再多也不该固定把
// 类目标题钉在原地，缩成一条缝；滚动内容后下面类目仍可正常到达，抽屉标题不动。
func TestCapsDrawerScrollsWholeList(t *testing.T) {
	a := baseApp(t)
	ws := capsWorkspace(t)
	tools := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		tools = append(tools, "tool_"+strconv.Itoa(i))
	}
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", Workspace: ws, State: app.BotRunning,
		Caps: &app.Capabilities{Tools: tools, Plugins: []string{"fs-local"}},
	}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	expandCaps(t, tt)

	lastBefore, ok := tt.Find("tool_39")
	if !ok {
		t.Fatalf("长列表的第 40 个工具应存在\n文本: %v", tt.Texts())
	}
	titleBefore, _ := tt.Find("能力")
	shot(t, tt, "caps-drawer-list.png")

	// 抽屉整个内容区是一条 Scroll：向下滚后末项上移，抽屉标题保持不动。
	tt.Scroll(850, 500, 0, 200)
	tt.Frame()
	lastAfter, ok := tt.Find("tool_39")
	if !ok {
		t.Fatalf("滚动后长列表仍应完整保留: %v", tt.Texts())
	}
	titleAfter, _ := tt.Find("能力")
	if lastAfter.Y >= lastBefore.Y {
		t.Fatalf("抽屉内容应整体滚动:tool_39 y %v → %v", lastBefore.Y, lastAfter.Y)
	}
	if titleAfter.Y != titleBefore.Y {
		t.Fatalf("抽屉标题应固定不动: y %v → %v", titleBefore.Y, titleAfter.Y)
	}
	shot(t, tt, "caps-drawer-list-scroll.png")
}

// TestCapsDrawerToolDetail 守住工具明细：从能力列表点开后能看到说明、只读属性、
// 超时、来源/标签、参数必填与 schema 描述，并能返回列表。
func TestCapsDrawerToolDetail(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)
	if err := tt.Click("查看 read_file 明细"); err != nil {
		t.Fatalf("点工具明细失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"工具", "说明", "只读", "超时", "来源", "标签", "参数", "要读取的文件路径"} {
		if !tt.HasText(want) {
			t.Fatalf("工具明细缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	if !tt.HasText("path（必填） · string") {
		t.Fatalf("工具参数应标出必填与类型: %v", tt.Texts())
	}
	if err := tt.Click("返回能力列表"); err != nil {
		t.Fatalf("返回能力列表失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("read_file") || !tt.HasText("skill_list") {
		t.Fatalf("返回后应恢复工具列表: %v", tt.Texts())
	}
}

// TestCapsDrawerSkillDetail 守住技能明细：版本、作用域、来源、描述与 SKILL.md 正文。
func TestCapsDrawerSkillDetail(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)
	clickCapsTab(t, tt, "技能")
	if err := tt.Click("查看 GitHub Trending 明细"); err != nil {
		t.Fatalf("点技能明细失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"技能", "版本", "1.2.0", "作用域", "项目工作区", "SKILL.md 正文", "抓取趋势榜并生成中文报告。"} {
		if !tt.HasText(want) {
			t.Fatalf("技能明细缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	for _, want := range []string{"视图查看", "源码查看"} {
		if !tt.HasText(want) {
			t.Fatalf("SKILL.md 应有查看方式切换项 %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("## 步骤") {
		t.Fatalf("默认应使用 Markdown 视图，不应显示源码标记: %v", tt.Texts())
	}
	if err := tt.Click("源码查看"); err != nil {
		t.Fatalf("切换 SKILL.md 源码查看失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("## 步骤") {
		t.Fatalf("源码查看应原样显示 SKILL.md 的 Markdown 标记: %v", tt.Texts())
	}
	shot(t, tt, "caps-skill-detail-source.png")
	if err := tt.Click("视图查看"); err != nil {
		t.Fatalf("切回 SKILL.md 视图查看失败: %v", err)
	}
	tt.Frame()
	if tt.HasText("## 步骤") || !tt.HasText("抓取趋势榜并生成中文报告。") {
		t.Fatalf("切回视图查看应继续渲染 SKILL.md 正文: %v", tt.Texts())
	}
	shot(t, tt, "caps-skill-detail.png")
	// 查看方式按文档记：切回源码后回到列表再进同一篇，仍保持源码查看。
	if err := tt.Click("源码查看"); err != nil {
		t.Fatalf("再次切换源码查看失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("返回能力列表"); err != nil {
		t.Fatalf("返回技能列表失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("查看 GitHub Trending 明细"); err != nil {
		t.Fatalf("重新打开技能明细失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("## 步骤") {
		t.Fatalf("重新打开同一篇 SKILL.md 应记住源码查看选择: %v", tt.Texts())
	}
}

// TestCapsDrawerPluginDetail 守住插件明细：版本、说明、能力列表与依赖字段。
func TestCapsDrawerPluginDetail(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)
	clickCapsTab(t, tt, "插件")
	if err := tt.Click("查看 fs-local 明细"); err != nil {
		t.Fatalf("点插件明细失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"插件 ID", "版本", "0.1.0", "用于读写工作区文件", "fs.read", "提供服务", "发布者"} {
		if !tt.HasText(want) {
			t.Fatalf("插件明细缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "caps-plugin-detail.png")
}

// TestCapsDrawerPluginDetailShowsToolsSkillsReadme 守住插件明细把该插件拥有的
// 工具、自带技能与插件 README.md 一并列出，不只是一个清单头部。
func TestCapsDrawerPluginDetailShowsToolsSkillsReadme(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)
	clickCapsTab(t, tt, "插件")
	if err := tt.Click("查看 text-helper 明细"); err != nil {
		t.Fatalf("点 text-helper 插件明细失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"工具（2）", "read_file", "write_file",
		"技能（1）", "文本工具使用说明", "读写、搜索工作区文件的用法与限制",
		"README.md", "视图查看", "源码查看", "text-helper", "用于读写、搜索工作区文本文件。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("插件明细缺少 %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("# text-helper") {
		t.Fatalf("默认应使用 Markdown 视图，不应显示 README.md 源码标记: %v", tt.Texts())
	}
	// 浮卡较矮,README 切换行在卡外时先滚入。
	if r, ok := tt.Find("源码查看"); ok && r.Y > 520 {
		tt.Scroll(r.X+r.W/2, 400, 0, r.Y-420)
		tt.Frame()
	}
	if err := tt.Click("源码查看"); err != nil {
		t.Fatalf("切换 README.md 源码查看失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("# text-helper") {
		t.Fatalf("源码查看应原样显示 README.md: %v", tt.Texts())
	}
	shot(t, tt, "caps-plugin-detail-readme-source.png")
	if err := tt.Click("视图查看"); err != nil {
		t.Fatalf("切回 README.md 视图查看失败: %v", err)
	}
	tt.Frame()
	if tt.HasText("# text-helper") || !tt.HasText("用于读写、搜索工作区文本文件。") {
		t.Fatalf("切回视图查看应继续渲染 README.md: %v", tt.Texts())
	}
	shot(t, tt, "caps-plugin-detail-tools-skills-readme.png")
}

// TestCapsDrawerNoManualSkillCreate 守住桌面不提供手动新建技能:能力抽屉
// 只有重新扫描与技能自检,技能创建只走机器人/AGENT 的 skill_scaffold 等工具;
// 技能列表与明细查看保留。
func TestCapsDrawerNoManualSkillCreate(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)
	if _, ok := tt.Find("新建技能"); ok {
		t.Fatalf("能力抽屉不应再有手动「新建技能」入口\n文本: %v", tt.Texts())
	}
	for _, want := range []string{"重新扫描技能", "技能自检"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("能力抽屉应保留 %q\n文本: %v", want, tt.Texts())
		}
	}
	clickCapsTab(t, tt, "技能")
	if err := tt.Click("查看 GitHub Trending 明细"); err != nil {
		t.Fatalf("点技能明细失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("抓取趋势榜并生成中文报告") {
		t.Fatalf("技能明细应保留查看\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("新建技能"); ok {
		t.Fatal("技能明细页也不应有手动「新建技能」入口")
	}
	shot(t, tt, "caps-no-manual-skill-create.png")
}
