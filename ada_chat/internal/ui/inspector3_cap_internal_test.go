package ui

// 检查器深化批8守卫(inspector3 能力页):汇总行三分类
// 计数、consent 待确认横幅(同意并记录/拒绝/看申请明细、
// 同意后需对话再次激活、无申请不占行)、搜索过滤+清空+
// 无匹配空态、计数行 N 与搜索 N/总数、技能作用域标签/
// 锁定/描述·来源·用过次数+无开关说明行、工具需确认/
// 工作台标签+描述·非只读·超时·来源+没启动计数「—」、
// 插件等级/覆盖标签+switch 只改当前机器人三态(与插件
// 管理页同一真相源)+开启后仍需 consent 明示去确认+
// 明细(版本/提供工具/信任/等级/覆盖)、320 窄、深色、
// 空状态。截图 inspector3-cap-*。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// inspector3CapFixture 造设计稿同构态:研究员技能 3
// (私有导入用过 3 次/项目锁定/项目)、工具 3(shell 需
// 确认/write_file 工作台/read_file 只读)、插件 3
// (ada_index 全局信任内置/computer_use 待同意+覆盖关/
// ada_pty),consent 申请一条待确认。
func inspector3CapFixture(t *testing.T) *app.App {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	ws := t.TempDir()
	now := time.Now()
	a := &app.App{
		ActiveID: 1,
		Bots: []*app.Bot{{
			ID: 1, Name: "研究员", Workspace: ws, Icon: "bot",
			State:           app.BotRunning,
			PluginOverrides: map[string]bool{"computer_use": false},
			Caps: &app.Capabilities{
				RuntimeVersion: "0.4.0", RuntimeCommit: app.Commit,
				Tools:   []string{"shell", "write_file", "read_file"},
				Plugins: []string{"index-helper", "ada_pty"},
				ToolDetails: []app.CapTool{
					{Name: "shell", Summary: "执行命令，危险命令需确认",
						TimeoutMs: 120000, Source: "builtin",
						Tags: []string{"confirm", "exec"}},
					{Name: "write_file", Summary: "工作台内读写，写入记入改动统计",
						Source: "builtin", Tags: []string{"workbench", "write"}},
					{Name: "read_file", Summary: "读取工作区文件",
						ReadOnly: true, TimeoutMs: 15000, Source: "builtin"},
				},
				PluginDetails: []app.CapPlugin{
					{ID: "index-helper", Name: "ada_index", Version: "0.4.0",
						Description: "代码索引与 search_code", Trust: "builtin",
						Tools: []string{"search_code"}},
					{ID: "ada_pty", Version: "0.4.0",
						Description: "真终端与 SFTP", Trust: "official"},
					{ID: "computer_use", Version: "0.4.0",
						Description: "桌面接管，需手动确认"},
				},
			},
		}},
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "总结昨日", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "帮我安装这个 skill",
					At: now.Add(-time.Hour)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-time.Hour),
					ExecMode: app.ExecModeRobot, Text: "已安装 luobo-ppt。",
					Report: &app.ExecReport{Conclusion: "已安装。"}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	a.Prefs.HomeRoot = t.TempDir()
	skill := func(root, id, desc string, meta *app.SkillMeta) {
		d := filepath.Join(root, id)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		raw := "---\nname: " + id + "\ndescription: " + desc + "\n---\n\n正文。\n"
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"),
			[]byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if meta != nil {
			meta.ContentHash = app.SkillContentHash(raw)
			if meta.CreatedAt.IsZero() {
				meta.CreatedAt = now
			}
			if err := app.WriteSkillMeta(d, *meta); err != nil {
				t.Fatal(err)
			}
		}
	}
	skill(a.BotSkillDir(1), "luobo-ppt",
		"PPT 生成与美化，scripts 不执行写操作",
		&app.SkillMeta{Origin: app.SkillOriginImport, UsageCount: 3})
	skill(filepath.Join(ws, "skills"), "frontend_design",
		"界面设计两遍法：先 token 计划自查，再构建",
		&app.SkillMeta{Origin: app.SkillOriginUser, Locked: true})
	skill(filepath.Join(ws, "skills"), "baseline_ui",
		"去 AI 味抛光 pass：间距、层级、排版清理", nil)
	writeConsentDoc(t, a, `{"pluginId":"computer_use","dir":"`+
		filepath.Join(a.BotPluginsDir(1), "computer_use")+
		`","scope":"private","name":"computer_use","pluginVersion":"0.4.0",`+
		`"status":"pending","surface":{"caps":["exec"]},`+
		`"expansion":["caps:exec","ui:desktop.takeover"]}`)
	return a
}

func capsTexts(t *testing.T, tt *hostui.Tester, wants ...string) string {
	t.Helper()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range wants {
		if !strings.Contains(texts, want) {
			t.Fatalf("能力页应显示 %q:\n%s", want, texts)
		}
	}
	return texts
}

func TestInspector3CapPage(t *testing.T) {
	a := inspector3CapFixture(t)
	u := New(a)
	u.inspectorDrawerW = 400
	u.openInspector(inspectorTabCaps)
	tt := hostui.NewTester(u.Root(), 1600, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 技能分类(默认):汇总行/横幅/三分类计数/计数行/
	// 作用域标签/锁定/描述·来源·用过次数/无开关说明行。
	texts := capsTexts(t, tt,
		"研究员可用能力 · 技能3 · 工具3 · 插件3",
		"记忆块 ›", "重新扫描技能", "技能自检",
		"● 1 项权限申请待确认",
		"插件 computer_use 申请扩大权限面：能力 exec、界面能力 desktop.takeover。同意前不挂载面板，同一权限面不会重复申请。",
		"同意并记录", "拒绝", "看申请明细 ›",
		"同意后需在对话里让机器人再次激活，面板才会挂载。",
		"技能（3 个技能）", "工具（3 个工具）", "插件（3 个插件）",
		"3 个技能", "扫描 skills/ 与机器人家目录",
		"luobo-ppt", "机器人私有",
		"PPT 生成与美化，scripts 不执行写操作 · 导入 · 用过 3 次",
		"frontend_design", "项目工作区",
		"界面设计两遍法：先 token 计划自查，再构建 · 用户 · 已锁定",
		"baseline_ui", "去 AI 味抛光 pass：间距、层级、排版清理",
		"技能无启用开关：靠作用域装配，锁定只防自检自动合并 / 归档。桌面不手动新建技能。",
	)
	if strings.Contains(texts, "只改当前机器人") {
		t.Fatalf("技能行不应有开关:\n%s", texts)
	}
	shotInternal(t, tt, "inspector3-cap.png")

	// 看申请明细行内展开落点与条目。
	if err := tt.Click("看申请明细 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	capsTexts(t, tt, "落点：", "（机器人层）", "扩大条目：能力 exec；界面能力 desktop.takeover")
	if err := tt.Click("收起申请明细"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 工具分类:需确认/工作台标签、描述·非只读·超时·来源。
	u.capsTab = 1
	tt.Frame()
	texts = capsTexts(t, tt,
		"3 个工具",
		"shell", "需确认",
		"执行命令，危险命令需确认 · 非只读 · 超时 2 分钟 · 来源 builtin",
		"write_file", "工作台",
		"工作台内读写，写入记入改动统计 · 非只读 · 来源 builtin",
		"read_file", "读取工作区文件 · 只读 · 超时 15 秒 · 来源 builtin",
		"工具无禁用开关",
	)
	if strings.Contains(texts, "只改当前机器人") {
		t.Fatalf("工具行不应有开关:\n%s", texts)
	}

	// 搜索过滤:计数 N/总数、清空入口、没有更多匹配。
	if err := tt.Click("搜索能力"); err != nil {
		t.Fatal(err)
	}
	tt.Type("shell")
	tt.Frame()
	tt.Frame()
	texts = capsTexts(t, tt,
		"1 / 3 个工具", "清空搜索", "shell",
		"没有更多匹配",
		"试试更短的名称、用途关键词，或清空搜索查看全部 3 个工具。",
	)
	if strings.Contains(texts, "write_file") {
		t.Fatalf("搜索应过滤掉 write_file:\n%s", texts)
	}
	shotInternal(t, tt, "inspector3-cap-search.png")
	// 无匹配空态。
	tt.Type("zzz不存在")
	tt.Frame()
	tt.Frame()
	capsTexts(t, tt, "0 / 3 个工具", "没有匹配")
	// 清空搜索恢复全部。
	if err := tt.Click("清空搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	capsTexts(t, tt, "3 个工具", "write_file", "read_file")

	// 插件分类:等级/信任/覆盖标签、switch、consent 明示。
	u.capsTab = 2
	tt.Frame()
	texts = capsTexts(t, tt,
		"3 个插件", "开关只改当前机器人",
		"ada_index", "全局", "信任：内置",
		"代码索引与 search_code · v0.4.0 · 提供 search_code 工具",
		"computer_use", "需确认", "本机器人覆盖：关",
		"桌面接管，需手动确认 · v0.4.0 · 权限申请待确认，同意前不挂载",
		"开启后仍需先同意权限申请。", "去确认",
		"ada_pty", "真终端与 SFTP · v0.4.0",
		"开关写当前机器人三态覆盖，不改全局默认",
	)
	shotInternal(t, tt, "inspector3-cap-plugin.png")

	// switch 只改当前机器人:拨开 computer_use 写覆盖开
	// (全局默认开→跟随全局折算前先验三态函数),管理页
	// 同一真相源 pluginRows 立刻同步。
	if got := pluginSwitchOverride(true, true); got != app.OverrideFollow {
		t.Fatalf("全局开拨开应跟随全局,得 %v", got)
	}
	if got := pluginSwitchOverride(true, false); got != app.OverrideOff {
		t.Fatalf("全局开拨关应仅此机器人关,得 %v", got)
	}
	if got := pluginSwitchOverride(false, true); got != app.OverrideOn {
		t.Fatalf("全局关拨开应仅此机器人开,得 %v", got)
	}
	if got := pluginSwitchOverride(false, false); got != app.OverrideFollow {
		t.Fatalf("全局关拨关应跟随全局,得 %v", got)
	}
	sw, ok := tt.AccessByRole(mygoui.RoleSwitch, "computer_use 只改当前机器人")
	if !ok {
		t.Fatalf("插件行应有 switch:\n%s", texts)
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tt.Frame()
	tt.Frame()
	if got := a.BotPluginOverride(1, "computer_use"); got != app.OverrideFollow {
		t.Fatalf("拨开后覆盖应跟随全局(全局开),得 %v", got)
	}
	rows, _, _ := u.pluginRows()
	if r := findRow(rows, "computer_use"); r == nil ||
		r.Override != app.OverrideFollow {
		t.Fatalf("管理页同一真相源应同步: %+v", r)
	}
	texts = capsTexts(t, tt, "开启后仍需先同意权限申请。", "去确认")
	if strings.Contains(texts, "本机器人覆盖：关") {
		t.Fatalf("拨开后不应再标覆盖关:\n%s", texts)
	}
	// 拨关写仅此机器人关。
	sw, ok = tt.AccessByRole(mygoui.RoleSwitch, "computer_use 只改当前机器人")
	if !ok {
		t.Fatal("拨开后 switch 应还在")
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tt.Frame()
	tt.Frame()
	if got := a.BotPluginOverride(1, "computer_use"); got != app.OverrideOff {
		t.Fatalf("拨关后覆盖应仅此机器人关,得 %v", got)
	}
	capsTexts(t, tt, "本机器人覆盖：关")

	// 去确认展开横幅明细。
	if err := tt.Click("去确认"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	capsTexts(t, tt, "扩大条目：能力 exec；界面能力 desktop.takeover")

	// 插件明细:版本/提供工具/信任/等级/覆盖。
	if err := tt.Click("查看 ada_index 明细"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	capsTexts(t, tt,
		"能力明细", "ada_index", "版本", "0.4.0",
		"信任等级", "内置", "等级", "全局",
		"全局默认", "本机器人覆盖", "跟随全局",
		"工具（1）", "search_code",
	)
	if err := tt.Click("返回能力列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 同意并记录:横幅消失(无申请不占行),记录落盘,
	// 明示需对话再次激活。
	if err := tt.Click("同意并记录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "项权限申请待确认") ||
		strings.Contains(texts, "同意并记录") {
		t.Fatalf("同意后横幅应消失:\n%s", texts)
	}
	if pending, err := a.PluginConsentPending(1); err != nil ||
		len(pending) != 0 {
		t.Fatalf("同意后不应再有待确认: %v %v", pending, err)
	}
	if !strings.Contains(u.pluginNoticeText, "再次激活") {
		t.Fatalf("同意后应明示再次激活: %q", u.pluginNoticeText)
	}

	// 320 窄档:插件页标签/开关/计数不挤叠。
	u.inspectorDrawerW = 320
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	capsTexts(t, tt, "3 个插件", "ada_index", "computer_use",
		"开关只改当前机器人")
	shotInternal(t, tt, "inspector3-cap-320.png")

	// 深色同口径。
	a.Prefs.Theme = "dark"
	u2 := New(a)
	u2.inspectorDrawerW = 400
	u2.openInspector(inspectorTabCaps)
	u2.capsTab = 2
	tt2 := hostui.NewTester(u2.Root(), 1600, 900)
	tt2.Frame()
	tt2.Advance(300 * time.Millisecond)
	tt2.Frame()
	capsTexts(t, tt2, "ada_index", "全局", "computer_use", "本机器人覆盖：关")
	shotInternal(t, tt2, "inspector3-cap-dark.png")
}

// TestInspector3CapUnknownAndEmpty 守住机器人没启动时
// 工具/插件计数「—」不假装 0、空技能空状态+下一步、
// consent 拒绝后横幅消失。
func TestInspector3CapUnknownAndEmpty(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	now := time.Now()
	a := &app.App{
		ActiveID: 1,
		Bots: []*app.Bot{{
			ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot",
			State: app.BotStopped,
		}},
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "总结昨日", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
		}},
	}
	a.Prefs.Onboarded = true
	a.Prefs.HomeRoot = t.TempDir()
	writeConsentDoc(t, a, pendingRecordJSON(t, a, "dyn-card", "private"))
	u := New(a)
	u.inspectorDrawerW = 400
	u.openInspector(inspectorTabCaps)
	tt := hostui.NewTester(u.Root(), 1600, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	// 技能空状态+汇总行工具/插件「—」+横幅在。
	texts := capsTexts(t, tt,
		"研究员可用能力 · 技能0 · 工具— · 插件1",
		"● 1 项权限申请待确认",
		"0 个技能", "还没有技能",
		"让机器人在对话里创建或安装技能后会出现在这里",
	)
	shotInternal(t, tt, "inspector3-cap-empty.png")
	// 工具未报告:计数「—」+原因,不假装 0。
	u.capsTab = 1
	tt.Frame()
	texts = capsTexts(t, tt, "机器人没报告能力", "它没启动")
	if strings.Contains(texts, "0 个工具") {
		t.Fatalf("没启动工具计数不应假装 0:\n%s", texts)
	}
	// 拒绝:横幅消失,同一权限面不重复申请口径留痕。
	if err := tt.Click("拒绝"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "项权限申请待确认") {
		t.Fatalf("拒绝后横幅应消失:\n%s", texts)
	}
	if pending, err := a.PluginConsentPending(1); err != nil ||
		len(pending) != 0 {
		t.Fatalf("拒绝后不应再有待确认: %v %v", pending, err)
	}
}
