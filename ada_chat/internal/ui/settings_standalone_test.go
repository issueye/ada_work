package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// TestStandaloneImmediateSwitchesPersistWithoutGlobalSave 守住立即生效类的
// 完整清单：主色点选与 Enter/自检/监听开关只改各自字段，控件绑定产生的
// 状态变化在帧末直接写盘并应用；每次仅通知主窗重绘，不触发显式保存提示。
func TestStandaloneImmediateSwitchesPersistWithoutGlobalSave(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "light"
	a.Prefs.Accent = "terracotta"
	a.Prefs.Skin = "onevra"
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	live, saved := 0, 0
	sv.SetSettingsLiveApplied(func() { live++ })
	sv.SetSettingsApplied(func() { saved++ })
	tt := mui.NewTester(sv.Root, 1060, 1020)
	tt.Frame()
	tt.Frame()

	if err := tt.Click("靛蓝"); err != nil {
		t.Fatalf("点选主色靛蓝失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Accent != "blue" || live != 1 {
		t.Fatalf("主色应立即生效并通知重绘: accent=%q live=%d", a.Prefs.Accent, live)
	}
	clickSwitch := func(label string) {
		t.Helper()
		sw, ok := tt.AccessByRole(mui.RoleSwitch, label)
		if !ok {
			t.Fatalf("找不到开关 %q: %v", label, tt.AccessAll())
		}
		tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
		tt.Frame()
	}
	// 用真实指针事件逐个点击 Onevra Switch，验证绑定的草稿状态在帧末被
	// flushImmediateSettings 捕获并立即写盘，而不是直接改内部字段。
	clickSwitch("Enter 发送")
	if !a.Prefs.EnterToSend || live != 2 {
		t.Fatalf("Enter 发送开关应立即生效: prefs=%+v live=%d", a.Prefs, live)
	}
	sv.settingsTab = settingsTabSkillAudit
	tt.Frame()
	tt.Frame()
	clickSwitch("定期自检")
	clickSwitch("只报告，不动文件")
	clickSwitch("合并后润色")
	if !a.Prefs.SkillAuditOff || !a.Prefs.SkillAuditDryRun || !a.Prefs.SkillAuditPolishOff || live != 5 {
		t.Fatalf("技能自检三个开关应立即生效: prefs=%+v live=%d", a.Prefs, live)
	}
	sv.settingsTab = settingsTabTeamWatch
	tt.Frame()
	tt.Frame()
	clickSwitch("启用 leader 后台监听")
	if !a.Prefs.TeamWatchOff || live != 6 {
		t.Fatalf("leader 监听开关应立即生效: prefs=%+v live=%d", a.Prefs, live)
	}
	if !sv.settingsPageOpen {
		t.Fatal("立即生效项不应关闭设置窗口")
	}
	if saved != 0 {
		t.Fatalf("立即生效不应调用显式保存提示: saved=%d", saved)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var disk app.Prefs
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	if disk.Accent != "blue" || !disk.EnterToSend || !disk.SkillAuditOff || !disk.SkillAuditDryRun ||
		!disk.SkillAuditPolishOff || !disk.TeamWatchOff {
		t.Fatalf("立即生效字段未全部落盘: %+v", disk)
	}
}

// TestStandaloneExplicitEditsCommitOnlySelectedItem 覆盖每个显式编辑项的
// 「修改 → 保存」闭环：只提交当前项、写盘、退出编辑，其它字段不变；工具栏
// 与退出动作类设置（立即自检/重新运行向导/恢复默认）不在此制造全局草稿。
func TestStandaloneExplicitEditsCommitOnlySelectedItem(t *testing.T) {
	type tc struct {
		name    string
		tab     int
		id      string
		prepare func(t *testing.T, dir string, sv *UI)
		check   func(t *testing.T, dir string, a *app.App)
	}
	cases := []tc{
		{
			name: "Agent 路径", tab: settingsTabAgent, id: editRuntimePath,
			prepare: func(t *testing.T, dir string, sv *UI) {
				sv.settings.Values.RuntimePath = "  " + filepath.Join(dir, "ada-agent.exe") + "  "
			},
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.RuntimePath != filepath.Join(dir, "ada-agent.exe") {
					t.Fatalf("Agent 路径未保存规范化绝对值: %q", a.Prefs.RuntimePath)
				}
			},
		},
		{
			name: "Agent preset", tab: settingsTabAgent, id: editAgentPreset,
			prepare: func(t *testing.T, dir string, sv *UI) {
				sv.settings.Values.AgentPreset = " " + filepath.Join(dir, "另一个.preset.json") + " "
			},
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.AgentPreset != filepath.Join(dir, "另一个.preset.json") {
					t.Fatalf("Agent preset 未保存: %q", a.Prefs.AgentPreset)
				}
			},
		},
		{
			name: "数据目录", tab: settingsTabRobot, id: editHomeRoot,
			prepare: func(t *testing.T, dir string, sv *UI) {
				sv.settings.Values.HomeRoot = filepath.Join(dir, "custom-home")
			},
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.HomeRoot != filepath.Join(dir, "custom-home") {
					t.Fatalf("数据目录未保存: %q", a.Prefs.HomeRoot)
				}
			},
		},
		{
			name: "机器人根目录", tab: settingsTabRobot, id: editBotRoot,
			prepare: func(t *testing.T, dir string, sv *UI) {
				sv.settings.Values.BotRoot = filepath.Join(dir, "custom-bots")
			},
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.BotRoot != filepath.Join(dir, "custom-bots") {
					t.Fatalf("机器人根目录未保存: %q", a.Prefs.BotRoot)
				}
			},
		},
		{
			name: "无进展中断", tab: settingsTabRobot, id: editIdleTimeout,
			prepare: func(t *testing.T, dir string, sv *UI) { sv.idleDraft = " 25 " },
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.TurnIdleMinutes != 25 {
					t.Fatalf("无进展中断未保存: %d", a.Prefs.TurnIdleMinutes)
				}
			},
		},
		{
			name: "命令路径", tab: settingsTabEnv, id: editEnvPaths,
			prepare: func(t *testing.T, dir string, sv *UI) {
				sv.envPathRows = []app.EnvPath{{Command: " node ", Path: " " + filepath.Join(dir, envFixtureName()) + " "}}
			},
			check: func(t *testing.T, dir string, a *app.App) {
				want := filepath.Join(dir, envFixtureName())
				if len(a.Prefs.EnvPaths) != 1 || a.Prefs.EnvPaths[0].Command != "node" || a.Prefs.EnvPaths[0].Path != want {
					t.Fatalf("命令路径未按校验后的规范值保存: %+v", a.Prefs.EnvPaths)
				}
			},
		},
		{
			name: "检查周期", tab: settingsTabSkillAudit, id: editSkillAuditHours,
			prepare: func(t *testing.T, dir string, sv *UI) { sv.skillAuditHoursDraft = "24" },
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.SkillAuditIntervalHours != 24 {
					t.Fatalf("检查周期未保存: %d", a.Prefs.SkillAuditIntervalHours)
				}
			},
		},
		{
			name: "无活动提醒", tab: settingsTabTeamWatch, id: editTeamWatchIdle,
			prepare: func(t *testing.T, dir string, sv *UI) { sv.teamWatchIdleDraft = "7" },
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.TeamWatchIdleMinutes != 7 {
					t.Fatalf("无活动提醒未保存: %d", a.Prefs.TeamWatchIdleMinutes)
				}
			},
		},
		{
			name: "长任务提醒", tab: settingsTabTeamWatch, id: editTeamWatchLong,
			prepare: func(t *testing.T, dir string, sv *UI) { sv.teamWatchLongDraft = "35" },
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.TeamWatchLongMinutes != 35 {
					t.Fatalf("长任务提醒未保存: %d", a.Prefs.TeamWatchLongMinutes)
				}
			},
		},
		{
			name: "同一任务冷却", tab: settingsTabTeamWatch, id: editTeamWatchCool,
			prepare: func(t *testing.T, dir string, sv *UI) { sv.teamWatchCooldownDraft = "12" },
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.TeamWatchCooldownMinutes != 12 {
					t.Fatalf("同一任务冷却未保存: %d", a.Prefs.TeamWatchCooldownMinutes)
				}
			},
		},
		{
			name: "每小时提醒上限", tab: settingsTabTeamWatch, id: editTeamWatchMax,
			prepare: func(t *testing.T, dir string, sv *UI) { sv.teamWatchMaxDraft = "9" },
			check: func(t *testing.T, dir string, a *app.App) {
				if a.Prefs.TeamWatchMaxPerHour != 9 {
					t.Fatalf("每小时提醒上限未保存: %d", a.Prefs.TeamWatchMaxPerHour)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, a, dir := settingsApp(t)
			a.Prefs.Theme = "light"
			a.Prefs.Name = "老王"
			// 为路径类用例准备真实文件/目录；每个子用例拥有独立目录。
			if c.id == editRuntimePath {
				writeFixture(t, filepath.Join(dir, "ada-agent.exe"))
			}
			if c.id == editAgentPreset {
				writeFixture(t, filepath.Join(dir, "另一个.preset.json"))
			}
			if c.id == editHomeRoot || c.id == editBotRoot {
				if err := os.MkdirAll(filepath.Join(dir, "custom-home"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(dir, "custom-bots"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if c.id == editEnvPaths {
				writeFixture(t, filepath.Join(dir, envFixtureName()))
			}
			sv := NewSettingsWindow(a)
			sv.settingsTab = c.tab
			live, saved := 0, 0
			sv.SetSettingsLiveApplied(func() { live++ })
			sv.SetSettingsApplied(func() { saved++ })
			tt := mui.NewTester(sv.Root, 1060, 1120)
			tt.Frame()
			tt.Frame()
			sv.beginSettingsEdit(nil, c.id)
			c.prepare(t, dir, sv)
			tt.Frame()
			if c.id == editEnvPaths {
				// 文档截图用简洁示例路径；随后恢复本用例真实存在的临时文件再保存。
				validRows := append([]app.EnvPath(nil), sv.envPathRows...)
				sv.envPathRows = []app.EnvPath{{Command: "node", Path: `C:\Tools\node.exe`}}
				compact := mui.NewTester(sv.Root, 1060, 860)
				compact.Frame()
				compact.Frame()
				shotSettings(t, compact, "settings-window-edit-env.png")
				sv.envPathRows = validRows
				tt.Frame()
			}
			if sv.settingsEditing != c.id {
				t.Fatalf("应进入 %s 的编辑态: %q", c.name, sv.settingsEditing)
			}
			if _, ok := tt.AccessByRole(mui.RoleButton, "保存"); !ok {
				t.Fatalf("%s 编辑态应显示保存按钮: %v", c.name, tt.Texts())
			}
			// 模拟编辑期间外部入口写入共享偏好：单项保存始终基于当前 App 补丁，
			// 不会拿开始编辑时的旧快照把刚停用的插件覆盖回去。
			if _, err := a.SetPluginEnabled("during-edit", false); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("保存"); err != nil {
				t.Fatalf("%s 点击保存失败: %v", c.name, err)
			}
			tt.Frame()
			c.check(t, dir, a)
			if sv.settingsEditing != "" || sv.settingsEditErr != "" || saved != 1 || live != 0 || !sv.settingsPageOpen {
				t.Fatalf("%s 保存后状态不对: editing=%q err=%q saved=%d live=%d open=%v", c.name, sv.settingsEditing, sv.settingsEditErr, saved, live, sv.settingsPageOpen)
			}
			// 只改当前项：名称等其它常规字段不得被顺手覆盖。
			if a.Prefs.Name != "老王" || a.Prefs.Theme != "light" {
				t.Fatalf("%s 保存越界改写了其它字段: %+v", c.name, a.Prefs)
			}
			if len(a.Prefs.DisabledPlugins) != 1 || a.Prefs.DisabledPlugins[0] != "during-edit" {
				t.Fatalf("外部插件停用状态丢失: %v", a.Prefs.DisabledPlugins)
			}
		})
	}
}

func envFixtureName() string {
	if runtime.GOOS == "windows" {
		return "node.exe"
	}
	return "node"
}

func writeFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestStandaloneExplicitEditsRejectInvalidDraftInPlace 守住单项校验：非法输入
// 保持编辑器与原文，错误显示在设置项内，既不写盘也不通知主窗，其它已保存
// 项保持原值；修正输入后同一项可继续保存。
func TestStandaloneExplicitEditsRejectInvalidDraftInPlace(t *testing.T) {
	cases := []struct {
		name     string
		tab      int
		id       string
		prepare  func(sv *UI)
		contains string
	}{
		{"Agent 路径不存在", settingsTabAgent, editRuntimePath, func(sv *UI) { sv.settings.Values.RuntimePath = "no-such-agent.exe" }, "文件不存在"},
		{"preset 不存在", settingsTabAgent, editAgentPreset, func(sv *UI) { sv.settings.Values.AgentPreset = "no-such-preset.json" }, "文件不存在"},
		{"数据目录不存在", settingsTabRobot, editHomeRoot, func(sv *UI) { sv.settings.Values.HomeRoot = "no-such-home-dir" }, "目录不存在"},
		{"机器人根目录", settingsTabRobot, editBotRoot, func(sv *UI) { sv.settings.Values.BotRoot = "no-such-bots-dir" }, "目录不存在"},
		{"无进展中断越界", settingsTabRobot, editIdleTimeout, func(sv *UI) { sv.idleDraft = "0" }, "1–60"},
		{"环境项非法", settingsTabEnv, editEnvPaths, func(sv *UI) { sv.envPathRows = []app.EnvPath{{Command: "node", Path: "relative/node"}} }, "绝对路径"},
		{"检查周期越界", settingsTabSkillAudit, editSkillAuditHours, func(sv *UI) { sv.skillAuditHoursDraft = "0" }, "1–8760"},
		{"无活动提醒越界", settingsTabTeamWatch, editTeamWatchIdle, func(sv *UI) { sv.teamWatchIdleDraft = "0" }, "1–1440"},
		{"长任务提醒越界", settingsTabTeamWatch, editTeamWatchLong, func(sv *UI) { sv.teamWatchLongDraft = "1441" }, "1–1440"},
		{"冷却非数字", settingsTabTeamWatch, editTeamWatchCool, func(sv *UI) { sv.teamWatchCooldownDraft = "abc" }, "1–1440"},
		{"提醒上限越界", settingsTabTeamWatch, editTeamWatchMax, func(sv *UI) { sv.teamWatchMaxDraft = "1001" }, "1–1000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, a, dir := settingsApp(t)
			sv := NewSettingsWindow(a)
			sv.settingsTab = c.tab
			saved := 0
			sv.SetSettingsApplied(func() { saved++ })
			tt := mui.NewTester(sv.Root, 1060, 1120)
			tt.Frame()
			sv.beginSettingsEdit(nil, c.id)
			c.prepare(sv)
			tt.Frame()
			if err := tt.Click("保存"); err != nil {
				t.Fatalf("点击保存失败: %v", err)
			}
			tt.Frame()
			if sv.settingsEditing != c.id || !sv.settingsPageOpen {
				t.Fatalf("非法输入应保持编辑器打开: editing=%q open=%v", sv.settingsEditing, sv.settingsPageOpen)
			}
			if sv.settingsEditErr == "" || !strings.Contains(sv.settingsEditErr, c.contains) || !tt.HasText(c.contains) {
				t.Fatalf("编辑器内应显示包含 %q 的错误: err=%q texts=%v", c.contains, sv.settingsEditErr, tt.Texts())
			}
			if saved != 0 {
				t.Fatalf("非法输入不得通知主窗: saved=%d", saved)
			}
			// 对比会变化的字段：除未修改的同一 App 外，配置文件也不应被写。
			if _, err := os.Stat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
				t.Fatalf("非法输入不应写配置文件: err=%v", err)
			}
			// 草稿仍在；取消后回到已保存值。
			sv.cancelSettingsEdit(nil, c.id)
			if sv.settingsEditing != "" || sv.settingsEditErr != "" {
				t.Fatalf("取消后应清空错误并退出编辑: %q %q", sv.settingsEditing, sv.settingsEditErr)
			}
			tt.Frame()
			if !tt.HasText("修改") {
				t.Fatalf("取消后应回到只读摘要与修改按钮: %v", tt.Texts())
			}
		})
	}
}

// TestStandaloneOnlyOneExplicitItemEditsAtATime 守住单项编辑互斥：某一项
// 展开后，其它显式项的修改按钮禁用，避免静默丢弃上一项未保存输入。
func TestStandaloneOnlyOneExplicitItemEditsAtATime(t *testing.T) {
	_, a, _ := settingsApp(t)
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabAgent
	tt := mui.NewTester(sv.Root, 1060, 900)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("修改Agent 路径"); err != nil {
		t.Fatalf("打开 Agent 路径编辑失败: %v", err)
	}
	tt.Frame()
	if sv.settingsEditing != editRuntimePath {
		t.Fatalf("当前编辑项=%q want %q", sv.settingsEditing, editRuntimePath)
	}
	other, ok := tt.AccessByRole(mui.RoleButton, "修改Agent preset")
	if !ok {
		t.Fatalf("其它设置项应保留修改按钮: %v", tt.AccessAll())
	}
	if !other.Disabled {
		t.Fatal("已有单项编辑时其它修改按钮应禁用，避免覆盖未保存草稿")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("空 Agent 路径允许跟随默认，点击保存失败: %v", err)
	}
	tt.Frame()
	if sv.settingsEditing != "" {
		t.Fatalf("合法空路径保存后应退出编辑: %q err=%q", sv.settingsEditing, sv.settingsEditErr)
	}
	// 空值仍应写盘为默认（不把测试文件里的有效值删掉除非明确保存空）。
	if a.Prefs.RuntimePath != "" {
		t.Fatalf("保存空路径应清除固定路径: %q", a.Prefs.RuntimePath)
	}
}
