package ui

// 常规设置页真保留式(批 E 第三轮):onevra Settings 壳 + form
// 字段行 + 各分类控件全部脱 mui。目录元数据(分类/分组/条目/
// 关键词)仍由 settings_pane.go/settings_env.go 声明,每帧折算
// 进快照;控件按条目 ID 分发构建,值读写宿主草稿(form.Values
// 与辅助草稿),校验错误经快照 Errors 展示在条目下。独立窗单项
// 编辑语义(摘要/修改/保存/取消、一次一项、立即生效项 flush)
// 与旧版一致,动作仍走 settings_standalone.go 宿主方法。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui/rkit"
)

// settingsItemMeta 是一条设置项的目录元数据(控件按 ID 分发)。
type settingsItemMeta struct {
	ID, Title, Description, ErrName string
	Keywords                        []string
	Stacked                         bool
}

type settingsGroupMeta struct {
	ID, Title string
	Items     []settingsItemMeta
}

type settingsCatMeta struct {
	ID, Title, Section, Icon, Description string
	Groups                                []settingsGroupMeta
}

// settingsCompRow 是关于页五件逐件核对的一行快照。
type settingsCompRow struct {
	Name, Label, Value, Status, Detail string
	StatusKind                         int // 0 同批/1 不一致或缺失/2 未报告
}

type settingsSnapshot struct {
	Tab        int
	Query      string
	Narrow     bool
	Standalone bool
	Cats       []settingsCatMeta

	Name, RuntimePath, AgentPreset, HomeRoot, BotRoot string
	IdleDraft, SkillAuditHoursDraft                   string
	SkillAuditOn, SkillAuditDry, SkillAuditPolishOn   bool
	Theme, Accent, Skin                               string
	EnterToSend                                       bool
	Errors                                            map[string]string

	Editing, EditErr string
	Summaries        map[string]string

	EnvRows     []app.EnvPath
	EnvNotice   string
	EnvErr      string
	PathPicking string

	SkillAuditBusy    bool
	SkillAuditNotice  string
	SkillAuditSummary string

	HomeRootDefault string
	SystemDark      bool

	AppVersion    string
	HasCompReport bool
	CompRows      []settingsCompRow
	PluginsCount  string
	CompProbing   bool
	HealthText    string
	HealthDesc    string
}

type settingsBridge struct {
	*rkit.Bridge[settingsSnapshot]
	muiCtx *mui.Context
}

func (u *UI) settingsBridge() *settingsBridge {
	if u.settingsRetained == nil {
		u.settingsRetained = &settingsBridge{Bridge: rkit.NewBridge[settingsSnapshot]()}
	}
	return u.settingsRetained
}

func (br *settingsBridge) snap() *settingsSnapshot { return br.Snap.Get() }

func (u *UI) settingsSnapshotOf(c *mui.Context) *settingsSnapshot {
	f := u.settings
	width, _ := c.Size()
	snap := &settingsSnapshot{
		Tab: u.settingsTab, Query: u.settingsQuery,
		Narrow: width < settingsWideWidth, Standalone: u.standaloneSettings,
		Cats:                 u.settingsCategoriesMeta(),
		Name:                 f.Values.Name,
		RuntimePath:          f.Values.RuntimePath,
		AgentPreset:          f.Values.AgentPreset,
		HomeRoot:             f.Values.HomeRoot,
		BotRoot:              f.Values.BotRoot,
		IdleDraft:            u.idleDraft,
		SkillAuditHoursDraft: u.skillAuditHoursDraft,
		SkillAuditOn:         u.skillAuditOnDraft,
		SkillAuditDry:        f.Values.SkillAuditDryRun,
		SkillAuditPolishOn:   u.skillAuditPolishOnDraft,
		Theme:                f.Values.Theme,
		Accent:               f.Values.Accent,
		Skin:                 f.Values.Skin,
		EnterToSend:          f.Values.EnterToSend,
		Editing:              u.settingsEditing,
		EditErr:              u.settingsEditErr,
		EnvRows:              append([]app.EnvPath(nil), u.envPathRows...),
		EnvNotice:            u.envPathNotice,
		EnvErr:               u.envPathErr,
		PathPicking:          u.pathPicking,
		SkillAuditBusy:       u.skillAuditBusy,
		HomeRootDefault:      u.App.HomeRoot(),
		SystemDark:           u.systemDark,
		AppVersion:           app.VersionText(),
		CompProbing:          u.compProbing,
	}
	if u.skillAuditBusy {
		snap.SkillAuditNotice = "正在后台自检,完成后这里会显示结果。"
	} else {
		snap.SkillAuditNotice = u.skillAuditNotice
	}
	snap.SkillAuditSummary = u.skillAuditSettingsSummaryText()
	if errs := u.settingsErrors(); len(errs) > 0 {
		snap.Errors = errs
	}
	if u.standaloneSettings {
		snap.Summaries = map[string]string{}
		for _, id := range []string{editName, editRuntimePath, editAgentPreset,
			editHomeRoot, editBotRoot, editIdleTimeout, editEnvPaths,
			editSkillAuditHours} {
			snap.Summaries[id] = u.settingSummary(id)
		}
	}
	u.ensureComponentProbe(false)
	if u.compReport != nil {
		snap.HasCompReport = true
		snap.PluginsCount = pluginsCountText(u.compReport)
		for _, comp := range u.compReport.Components {
			detail := comp.Detail
			if comp.Path != "" {
				if detail != "" {
					detail += " · "
				}
				detail += comp.Path
			}
			kind := 2
			switch {
			case comp.Status == app.ComponentOK:
				kind = 0
			case comp.Status.Bad():
				kind = 1
			}
			snap.CompRows = append(snap.CompRows, settingsCompRow{
				Name: comp.Name, Label: comp.Label,
				Value: componentValueText(comp), Status: comp.Status.Label(),
				StatusKind: kind, Detail: detail,
			})
		}
	}
	health := plugins.BuiltinHealth{Expected: plugins.ExpectedBuiltinCount()}
	snap.HealthDesc = "插件宿主未启动，内置面板未装载"
	if u.Plugins != nil {
		health = u.Plugins.BuiltinHealth()
		snap.HealthDesc = "builtinIDs 口径；缺失=目录不存在或装载失败（原因见宿主日志），已停用是用户选择不算缺失"
		if health.Root != "" {
			snap.HealthDesc += "。插件根: " + health.Root
		} else {
			snap.HealthDesc += "。未找到插件根（需 exe 旁 plugins/ 配套目录）"
		}
	}
	snap.HealthText = builtinHealthText(health)
	return snap
}

// settingsErrors 复制 form 字段错误进快照(校验仍走 fieldError)。
func (u *UI) settingsErrors() map[string]string {
	out := map[string]string{}
	for _, name := range []string{"name", "runtime", "preset", "homeroot",
		"botroot", "idle", "skillaudit", "skillaudithours", "skillauditdry",
		"skillauditpolish", "theme", "accent", "skin", "enter", "envpaths"} {
		if msg := u.settings.Error(name); msg != "" {
			out[name] = msg
		}
	}
	return out
}

// settingsContentView 在 mui 帧里推送快照并挂 retained 子树;
// 独立窗立即生效项在本帧绘制后 flush(旧口径)。
func (u *UI) settingsContentView(c *mui.Context, tk *theme.Tokens) {
	br := u.settingsBridge()
	br.muiCtx = c
	br.Push(u.settingsSnapshotOf(c), tk)
	mui.Custom(c, "settings-retained", func() {
		br.Builds++
		br.view(u)
	}).Grow(1).Basis(0).FillWidth().MinWidth(0).MinHeight(0)
	if u.standaloneSettings {
		u.flushImmediateSettings(c)
	}
}

func settingsCatIcon(key string) *ui.SVG {
	switch key {
	case "agent":
		return lucide.CPU()
	case "robot":
		return lucide.Bot()
	case "env":
		return lucide.Terminal()
	case "appearance-input":
		return lucide.Palette()
	case "skill-audit":
		return lucide.ShieldCheck()
	case "plugin-settings":
		return lucide.Puzzle()
	case "other":
		return lucide.Settings()
	default:
		return lucide.User()
	}
}

// view 是设置页保留式根:窄屏分类选择器在顶,宽屏左导航;
// 正文按分类/搜索词重建(控件草稿从宿主值播种),同分类内
// 快照变化只更新绑定。
func (br *settingsBridge) view(u *UI) {
	tk := br.Tk
	// 根可聚焦:正文按分类重建时被卸载控件的焦点落回这里,
	// Esc 等全局快捷键才能继续冒泡到 mui 根收集(否则焦点
	// 悬空,按键无处投递)。
	ui.Column().Focusable().Style(s.Grow(1), s.MinHeight(0),
		s.MinWidth(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		br.viewBody(u, tk)
	})
}

func (br *settingsBridge) viewBody(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() bool {
		v := br.snap()
		return v != nil && v.Narrow
	}, func(narrow bool) {
		if narrow {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0),
				s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				br.nav(u, true)
				br.body(u)
			})
		} else {
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0),
				s.Width(s.Fill), s.Height(s.Fill),
				s.Align(s.Stretch)).Children(func() {
				br.nav(u, false)
				rkit.Divider(tk)
				br.body(u)
			})
		}
	})
}

func (br *settingsBridge) nav(u *UI, narrow bool) {
	tk := br.Tk
	inv := func() { br.muiCtx.Invalidate() }
	query := newDraftField("", func() string {
		if v := br.snap(); v != nil {
			return v.Query
		}
		return ""
	})
	navStyle := []s.Attr{
		s.Gap(4), s.Padding(12), s.NoShrink(true), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Background(theme.Mix(t.BgContainer, t.Text, 0.035))
		}),
	}
	if narrow {
		navStyle = append(navStyle, s.Width(s.Fill))
	} else {
		navStyle = append(navStyle, s.Width(220), s.Height(s.Fill))
	}
	ui.Column().Style(navStyle...).Children(func() {
		ui.Text("设置").Style(s.FontSize(16), s.FontWeight(s.Weight(600)),
			s.PaddingX(8),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
			rkit.SearchInput(tk, query.draft, "搜索设置", "搜索设置", func() {
				query.written = query.draft.Peek()
				u.settingsQuery = query.written
				inv()
			})
		})
		if narrow {
			br.narrowCatSelect(u)
			return
		}
		ui.Column().Style(s.Width(s.Fill),
			s.Justify(s.Start), s.AlignContent(s.Start)).Children(func() {
			br.navRows(u)
		})
		ui.Spacer()
	})
}

func (br *settingsBridge) navRows(u *UI) {
	tk := br.Tk
	inv := func() { br.muiCtx.Invalidate() }
	type navRow struct {
		Key, Section, CatID, Title, Icon string
		Selected                         bool
	}
	ui.For(func() []navRow {
		v := br.snap()
		if v == nil {
			return nil
		}
		var rows []navRow
		section := ""
		for _, cat := range v.Cats {
			if cat.Section != section {
				section = cat.Section
				if section != "" {
					rows = append(rows, navRow{Key: "sec:" + section, Section: section})
				}
			}
			rows = append(rows, navRow{
				Key: "cat:" + cat.ID, CatID: cat.ID, Title: cat.Title,
				Icon: cat.Icon,
				Selected: settingsCategoryID(v.Tab) == cat.ID &&
					strings.TrimSpace(v.Query) == "",
			})
		}
		return rows
	}, func(r navRow) string { return r.Key }, func(r navRow) {
		if r.Section != "" {
			ui.Text(r.Section).Style(s.FontSize(11),
				s.FontWeight(s.Weight(600)), s.PaddingX(8), s.PaddingY(4),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			return
		}
		catID := r.CatID
		ui.ButtonBase().Label(r.Title).Role(ui.RoleButton).
			AccessSelected(r.Selected).
			OnClick(func() {
				if tab, ok := settingsTabOfCategory(catID); ok {
					u.settingsTab = tab
				}
				u.settingsQuery = ""
				inv()
			}).Style(
			s.Height(34), s.PaddingX(8), s.Radius(6), s.Gap(8),
			s.Width(s.Fill), s.Justify(s.Start),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if r.Selected {
					return s.Of(s.Background(t.PrimaryBg),
						s.TextColor(t.Text))
				}
				return s.Of(s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.PrimaryFillQuaternary)))
			}),
		).Children(func() {
			ui.Icon(settingsCatIcon(r.Icon)).Style(
				s.Width(15), s.Height(15), s.NoShrink(true))
			ui.Text(r.Title).Style(s.FontSize(13), s.SingleLine(true))
		})
	})
}

// narrowCatSelect 是窄屏分类选择器:触发器显示当前分类,点开
// 下拉选其它分类,切分类清搜索词(旧 onevra 窄屏口径)。
func (br *settingsBridge) narrowCatSelect(u *UI) {
	tk := br.Tk
	inv := func() { br.muiCtx.Invalidate() }
	ui.DynamicOn(func() string {
		v := br.snap()
		if v == nil {
			return ""
		}
		ids := make([]string, 0, len(v.Cats))
		for _, cat := range v.Cats {
			ids = append(ids, cat.ID)
		}
		return strings.Join(ids, ",")
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		opts := make([]rkit.SelectOption, 0, len(v.Cats))
		for _, cat := range v.Cats {
			opts = append(opts, rkit.SelectOption{
				Value: cat.ID, Label: cat.Title, Icon: settingsCatIcon(cat.Icon),
			})
		}
		rkit.Select(tk, "设置分类", "", opts, func() string {
			if v := br.snap(); v != nil {
				return settingsCategoryID(v.Tab)
			}
			return ""
		}, func(id string) {
			if tab, ok := settingsTabOfCategory(id); ok {
				u.settingsTab = tab
			}
			u.settingsQuery = ""
			inv()
		})
	})
}

func (br *settingsBridge) body(u *UI) {
	ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(4), s.Padding(20), s.MaxWidth(760),
			s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			ui.DynamicOn(func() string {
				v := br.snap()
				if v == nil {
					return ""
				}
				return strconv.Itoa(v.Tab) + "\x00" + strings.TrimSpace(v.Query)
			}, func(string) {
				ui.Column().Style(s.Gap(4), s.Width(s.Fill),
					s.Height(s.Fill), s.Justify(s.Start),
					s.AlignContent(s.Start)).Children(func() {
					br.bodyContent(u)
				})
			})
			ui.Spacer()
		})
	})
}

func (br *settingsBridge) bodyContent(u *UI) {
	tk := br.Tk
	v := br.snap()
	if v == nil {
		return
	}
	if q := strings.TrimSpace(v.Query); q != "" {
		ui.Text("搜索结果").Style(s.FontSize(16),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		found := 0
		for _, cat := range v.Cats {
			for _, g := range cat.Groups {
				for _, it := range g.Items {
					if settingsItemMatch(it, q) {
						found++
						br.itemRow(u, it)
					}
				}
			}
		}
		if found == 0 {
			ui.Text("没有找到匹配的设置项").Style(s.FontSize(13),
				s.PaddingY(24),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		}
		return
	}
	for _, cat := range v.Cats {
		if cat.ID != settingsCategoryID(v.Tab) {
			continue
		}
		ui.Text(cat.Title).Style(s.FontSize(16),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		if cat.Description != "" {
			ui.Text(cat.Description).Style(s.FontSize(12),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		}
		for _, g := range cat.Groups {
			if g.Title != "" {
				ui.Text(g.Title).Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.PaddingY(8),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
			}
			for _, it := range g.Items {
				br.itemRow(u, it)
			}
		}
	}
}

func settingsItemMatch(it settingsItemMeta, query string) bool {
	q := strings.ToLower(query)
	if strings.Contains(strings.ToLower(it.Title), q) ||
		strings.Contains(strings.ToLower(it.Description), q) {
		return true
	}
	for _, k := range it.Keywords {
		if strings.Contains(strings.ToLower(k), q) {
			return true
		}
	}
	return false
}

// itemRow 画一条设置项:标题/说明 + 控件 + 字段错误 + 发丝线。
// Stacked 时控件占满整行,否则标题左、控件右。
func (br *settingsBridge) itemRow(u *UI, it settingsItemMeta) {
	tk := br.Tk
	head := func() {
		if it.Title != "" {
			ui.Text(it.Title).Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		}
		// 说明可能随快照变化(关于页健康说明/数据目录默认路径)。
		ui.Show(func() bool { return br.itemDesc(it) != "" }, func() {
			ui.Text(func() string { return br.itemDesc(it) }).Style(
				s.FontSize(12), s.LineHeight(1.44),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
	}
	errLine := func() {
		if it.ErrName == "" {
			return
		}
		ui.Show(func() bool {
			v := br.snap()
			return v != nil && v.Errors[it.ErrName] != ""
		}, func() {
			ui.Text(func() string {
				if v := br.snap(); v != nil {
					return v.Errors[it.ErrName]
				}
				return ""
			}).Style(s.FontSize(12),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.ErrorText }))
		})
	}
	if it.Stacked {
		ui.Column().Style(s.Gap(8), s.PaddingY(12), s.Width(s.Fill)).Children(func() {
			head()
			br.itemControl(u, it)
			errLine()
		})
	} else {
		ui.Row().Style(s.Align(s.Center), s.Gap(16), s.PaddingY(12),
			s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				head()
				errLine()
			})
			br.itemControl(u, it)
		})
	}
	rkit.Divider(tk)
}

// itemDesc 返回条目说明:动态说明从快照取,其余用元数据。
func (br *settingsBridge) itemDesc(it settingsItemMeta) string {
	v := br.snap()
	if v == nil {
		return it.Description
	}
	switch it.ID {
	case "home-root":
		return "技能、长期记忆、MCP 与任务清单的根目录；留空用 " + v.HomeRootDefault
	case "builtin-plugin-health":
		return v.HealthDesc
	}
	return it.Description
}
