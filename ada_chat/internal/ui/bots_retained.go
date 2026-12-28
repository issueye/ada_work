package ui

// 机器人弹窗真保留式(批 E 第四轮):新建/编辑表单与移除确认脱
// kit.Modal,壳走 modalRetained(原生 ui.Dialog),正文 retained
// 自绘。草稿真相仍在宿主 u.botDraft/botEnvRows, mui 帧折算
// 快照推送;文本字段草稿信号播种自快照、外部改值(模板填入/
// 纪律同步/选目录)经 draftField Watch 同步,打字写回宿主不
// 回灌。提交/删除动作回调宿主原有逻辑(submitBotDialog/
// confirmBotDelete),校验失败保持打开并切到出错页。
// 侧栏机器人区(botSection)随 sidebar 一件迁,见 sidebar_retained.go。

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type botOrchOption struct {
	ID    int
	Label string
}

type botTemplateItem struct {
	Key, Name, Description, Icon, Color string
	Selected                            bool
}

// botDialogSnapshot 是机器人弹窗一帧要读的全部数据(纯读折算,
// 全部可 DeepEqual;选项清单也在内,变化只重建对应选择器)。
type botDialogSnapshot struct {
	Tab            int
	EditID         int
	CollabLeaderID int
	TemplateKey    string
	TemplateDesc   string
	Templates      []botTemplateItem

	Name, Description, Instruction, Soul, Workspace string
	Icon, Color                                     string
	Model, PlannerModel, ExecutorModel              string
	Thinking, Permission, DefaultExecMode           string
	Budget                                          int
	CollabPick                                      int

	Err, DirErr, EnvErr string
	SoulTruncated       bool
	DisciplineConfirm   bool
	DisciplineNeeded    bool
	DisciplinePoints    []string
	DirPicking          bool
	EnvRows             []botEnvRow

	ModelChoices    []string
	EffectiveModel  string
	ThinkingChoices []string
	ThinkingHint    string
	OrchOptions     []botOrchOption

	// 移除确认正文(与表单共用一座桥,两处推送同一份快照不打架)。
	DeleteName, DeleteWorkspace, DeleteDetail string
	DeleteIcon, DeleteColor                   string
}

type botDialogBridge struct {
	*rkit.Bridge[botDialogSnapshot]
	muiCtx *mui.Context
}

func (u *UI) botDialogBridge() *botDialogBridge {
	if u.botDialogRetained == nil {
		u.botDialogRetained = &botDialogBridge{Bridge: rkit.NewBridge[botDialogSnapshot]()}
	}
	return u.botDialogRetained
}

func (br *botDialogBridge) snap() *botDialogSnapshot { return br.Snap.Peek() }

func (br *botDialogBridge) inv() {
	if br.muiCtx != nil {
		br.muiCtx.Invalidate()
	}
}

// botDialogSnapshotOf 纯读折算:草稿/错误/选项/模板/删除目标。
func (u *UI) botDialogSnapshotOf() *botDialogSnapshot {
	d := &u.botDraft
	snap := &botDialogSnapshot{
		Tab: u.botTab, EditID: u.botEditID, CollabLeaderID: u.botCollabLeaderID,
		TemplateKey: u.botTemplateKey,
		Name:        d.Name, Description: d.Description, Instruction: d.Instruction,
		Soul: d.Soul, Workspace: d.Workspace, Icon: d.Icon,
		Color: botGlyphColor(d.Icon),
		Model: d.Model, PlannerModel: d.PlannerModel, ExecutorModel: d.ExecutorModel,
		Thinking: d.Thinking, Permission: app.EffectivePermission(d.Permission),
		DefaultExecMode: d.DefaultExecMode, Budget: d.TurnTokenBudget,
		CollabPick: u.botCollabPick,
		Err:        u.botErr, DirErr: u.botDirErr, EnvErr: u.botEnvErr,
		SoulTruncated: u.botSoulTruncated, DisciplineConfirm: u.botDisciplineConfirm,
		DirPicking:      u.dirPicking,
		ModelChoices:    u.App.ModelChoices(),
		EffectiveModel:  u.App.EffectiveModel(nil),
		ThinkingChoices: u.App.ThinkingChoices(),
		ThinkingHint:    u.botThinkingHint(d),
	}
	if len(u.botEnvRows) > 0 {
		snap.EnvRows = append([]botEnvRow(nil), u.botEnvRows...)
	}
	if u.botEditID != 0 {
		preview := app.PreviewToolDisciplineSync(d.Instruction)
		snap.DisciplineNeeded = preview.Needed
		snap.DisciplinePoints = preview.Points
	}
	// 角色模板(只新建时展示;说明随选中项变)。
	snap.TemplateDesc = "挑一个起点快速填入名称、提示词与权限；创建后会自动安装配套技能，名称与工作目录仍可修改。"
	if t := u.App.BotTemplateByKey(u.botTemplateKey); t != nil && t.Builtin {
		snap.TemplateDesc = "已选 " + t.Name + "：" + t.Description + " 创建后自动安装配套技能，名称与工作目录仍可修改。"
	}
	for _, t := range app.BuiltinBotTemplates() {
		snap.Templates = append(snap.Templates, botTemplateItem{
			Key: t.Key, Name: t.Name, Description: t.Description,
			Icon: t.Icon, Color: t.Color, Selected: u.botTemplateKey == t.Key,
		})
	}
	for _, t := range u.orchViews() {
		label := t.Name
		if len(t.Members) >= app.MaxOrchMembers {
			label += "（成员已满）"
		}
		snap.OrchOptions = append(snap.OrchOptions, botOrchOption{ID: t.ID, Label: label})
	}
	if b := u.App.BotByID(u.botDeleteID); b != nil {
		sessions := 0
		for _, sess := range u.App.Sessions {
			if sess.BotID == b.ID {
				sessions++
			}
		}
		detail := "这个机器人会从侧栏移除，它的进程会停下。"
		if sessions > 0 {
			detail = fmt.Sprintf("它名下的 %d 条对话会一起移除；提示里的「撤销」能把机器人和对话一起放回来。", sessions)
		}
		snap.DeleteName, snap.DeleteWorkspace, snap.DeleteDetail = b.Name, b.Workspace, detail
		snap.DeleteIcon, snap.DeleteColor = b.Icon, b.Color
	}
	return snap
}

func (u *UI) pushBotDialogSnapshot(c *mui.Context) *botDialogBridge {
	br := u.botDialogBridge()
	br.muiCtx = c
	br.Push(u.botDialogSnapshotOf(), theme.TokensOf(c))
	return br
}

// botDialog 是新建/编辑机器人弹窗:壳 retained,确认走
// submitBotDialog(校验失败不关),取消/Esc/遮罩只关壳——
// 成员上下文由下一次 openBotDialog 统一重置,不在这里清。
func (u *UI) botDialog(c *mui.Context) {
	u.botDraft.Color = botGlyphColor(u.botDraft.Icon)
	title, okText := "新建机器人", "创建"
	if app.NormalizeExecMode(u.botDraft.DefaultExecMode) == app.ExecModeAgent {
		title = "新建 AGENT"
	}
	if u.botEditID != 0 {
		title, okText = "编辑机器人", "保存"
	}
	if u.botCollabLeaderID != 0 {
		title = "新建成员"
	}
	br := u.pushBotDialogSnapshot(c)
	u.modalRetained(c, "bot", &u.botUp, modalSpec{
		Title: title, Width: formDialogWidth, OkText: okText, CancelText: "取消",
	}, func() {
		br.Builds++
		br.formView(u)
	}, func() {
		u.submitBotDialog(br.muiCtx)
	}, func() {
		u.botUp = false
		br.inv()
	})
}

// submitBotDialog 是确认键的宿主逻辑(原 botDialog 在 Modal
// 返回 true 后的整段):校验失败写错误并切页、保持打开。
func (u *UI) submitBotDialog(c *mui.Context) {
	// 每次提交都从干净的错误状态开始，失败原因只保留到下一次提交。
	u.botErr, u.botDirErr, u.botEnvErr = "", "", ""
	u.botDraft.Name = strings.TrimSpace(u.botDraft.Name)
	if u.botDraft.Name == "" {
		u.botErr = "给它起个名字，侧栏里才认得出来"
		u.botTab = 0
		c.Invalidate()
		return
	}
	env, envErr := rowsToEnv(u.botEnvRows)
	if envErr != "" {
		u.botEnvErr = envErr
		u.botTab = 3
		c.Invalidate()
		return
	}
	u.botDraft.Env = env
	if u.botEditID != 0 {
		// 灵魂正本是家目录 SOUL.md,不在 Bot 记录里:改了才写,写失败就停在
		// 灵魂页报错,不先把其它资料存了再让用户以为灵魂也存上了。
		if strings.TrimSpace(u.botDraft.Soul) != strings.TrimSpace(u.botSoulOrig) {
			if err := u.App.WriteBotSoul(u.botEditID, u.botDraft.Soul); err != nil {
				u.botErr = err.Error()
				u.botTab = 2
				c.Invalidate()
				return
			}
			u.botSoulOrig = strings.TrimSpace(u.botDraft.Soul)
		}
		bot, err := u.App.UpdateBot(u.botEditID, u.botDraft)
		if err != nil {
			u.botDirErr = err.Error()
			u.botTab = 0
			c.Invalidate()
			return
		}
		u.botUp = false
		u.botEditID = 0
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "机器人信息已更新", Description: bot.Name, Type: feedback.ToastSuccess,
		})
		c.Invalidate()
		return
	}
	leaderID := u.botCollabLeaderID
	var bot *app.Bot
	var err error
	if leaderID != 0 {
		// 成员的机器人记录、成员身份与进程一次成型。
		bot, err = u.App.CreateOrchMember(leaderID, u.botDraft)
	} else {
		bot, err = u.App.AddBot(u.botDraft)
	}
	if err != nil {
		u.botDirErr = err.Error()
		u.botTab = 0
		c.Invalidate()
		return
	}
	// 表单里选了编排:机器人已建成,再补成员身份。入名单失败不必回滚
	// 机器人——名单满这类错误只影响成员身份,机器人本身仍然可用。
	// 失败要明说,不能让用户以为它进了名单。
	picked := u.botCollabPick
	if leaderID == 0 && picked != 0 {
		if joinErr := u.App.AddOrchMember(picked, bot.ID, ""); joinErr != nil {
			u.botUp = false
			u.botCollabPick = 0
			feedback.ShowToast(c, feedback.ToastProps{
				Title:       "机器人已添加，但没能加入编排名单",
				Description: bot.Name + "：" + joinErr.Error(),
				Type:        feedback.ToastWarning,
			})
			u.App.OpenBotChat(bot.ID)
			c.Invalidate()
			return
		}
	}
	u.botUp = false
	u.botCollabLeaderID = 0
	u.botCollabPick = 0
	if leaderID != 0 {
		if view := u.orchViewOf(leaderID); view != nil {
			// 等成员表单退场后再回协作页（协作页本来就开着时这个调用是幂等的）。
			u.deferAfterDialogClose(c, func() { u.openCollabPage(view.ID, collabTabRoster) })
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "成员已创建", Description: bot.Name + " 已加入「" + view.Name + "」的名单",
				Type: feedback.ToastSuccess,
			})
			c.Invalidate()
			return
		}
	}
	u.App.OpenBotChat(bot.ID)
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "机器人已添加", Description: bot.Name, Type: feedback.ToastSuccess,
	})
	c.Invalidate()
}

// botDeleteDialog 是「移除机器人」确认框:壳 retained,正文
// 头像+名字+工作区+后果说明,确认后提示带「撤销」。
func (u *UI) botDeleteDialog(c *mui.Context) {
	if !u.botDeleteUp {
		u.botDeleteID = 0
	} else if u.App.BotByID(u.botDeleteID) == nil {
		u.botDeleteUp, u.botDeleteID = false, 0
	}
	br := u.pushBotDialogSnapshot(c)
	// 每帧都调用保证 Custom 位置稳定;关着时壳不画。
	u.modalRetained(c, "bot-delete", &u.botDeleteUp, modalSpec{
		Title: "移除机器人", Width: 440, OkText: "确认移除", CancelText: "保留",
	}, func() {
		br.deleteView(u)
	}, func() {
		u.confirmBotDelete(br.muiCtx)
	}, func() {
		u.botDeleteUp = false
		br.inv()
	})
}

func (u *UI) confirmBotDelete(c *mui.Context) {
	b := u.App.BotByID(u.botDeleteID)
	if b == nil {
		u.botDeleteUp, u.botDeleteID = false, 0
		c.Invalidate()
		return
	}
	rem, removed := u.App.DeleteBot(b.ID)
	u.botDeleteUp, u.botDeleteID = false, 0
	if !removed {
		c.Invalidate()
		return
	}
	svc := c.Services()
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "机器人已移除", Description: app.Clip(b.Name, 40), Type: feedback.ToastInfo,
		Action: "撤销",
		OnAction: func() {
			u.App.RestoreBot(rem)
			svc.Invalidate()
		},
	})
	c.Invalidate()
}

func (br *botDialogBridge) deleteView(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return strings.Join([]string{v.DeleteName, v.DeleteWorkspace,
			v.DeleteDetail, v.DeleteIcon, v.DeleteColor}, "\x00")
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				botAvatarRetained(tk, v.DeleteIcon, v.DeleteColor, 26)
				ui.Text(v.DeleteName).Style(s.FontSize(14),
					s.FontWeight(s.Weight(500)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			})
			ui.Text(v.DeleteWorkspace).Style(s.FontSize(12), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Text(v.DeleteDetail).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
	})
}

// formView 是表单主体:左栏大项导航、右栏明细(原 botFormBody
// 口径:高度随当前页信息量,基本页 620/文本页 360/环境页 300)。
func (br *botDialogBridge) formView(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.Align(s.Stretch), s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			height := float32(620)
			if v := br.Snap.Get(); v != nil {
				if v.Tab == 1 || v.Tab == 2 {
					height = 360
				} else if v.Tab == 3 {
					height = 300
				}
			}
			return s.Height(height)
		})).Children(func() {
		ui.Column().Style(s.Width(settingsNavWidth), s.NoShrink(true), s.Justify(s.Start),
			s.Padding(style.Pad(0, space2XL, 0, 0))).Children(func() {
			br.tabsView(u)
		})
		ui.Box().Style(s.Width(1), s.NoShrink(true),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Border }))
		// 切页只重建右栏;草稿真相在宿主,输入框重新播种不丢字。
		ui.DynamicOn(func() int {
			if v := br.Snap.Get(); v != nil {
				return v.Tab
			}
			return 0
		}, func(tab int) {
			if tab == 1 || tab == 2 {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Justify(s.Start),
					s.Padding(style.Pad(0, space2XL, 0, space2XL))).Children(func() {
					br.paneView(u, tab)
				})
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Padding(style.Pad(0, space2XL, 0, space2XL)),
					s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					br.paneView(u, tab)
				})
			})
		})
	})
}

var botTabItems = []struct {
	label string
	icon  func() *ui.SVG
}{
	{"基本", lucide.Bot},
	{"提示词", lucide.MessageSquare},
	{"灵魂", lucide.Sparkles},
	{"环境变量", lucide.Terminal},
}

// tabsView 是左栏四项导航(设置页 navRows 同口径:选中主色淡底)。
func (br *botDialogBridge) tabsView(u *UI) {
	tk := br.Tk
	type tabRow struct {
		Idx      int
		Label    string
		Selected bool
	}
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Gap(2), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			ui.For(func() []tabRow {
				tab := 0
				if v := br.Snap.Get(); v != nil {
					tab = v.Tab
				}
				rows := make([]tabRow, 0, len(botTabItems))
				for i, it := range botTabItems {
					rows = append(rows, tabRow{Idx: i, Label: it.label, Selected: tab == i})
				}
				return rows
			}, func(r tabRow) string { return r.Label }, func(r tabRow) {
				idx := r.Idx
				ui.ButtonBase().Label(r.Label).AccessSelected(r.Selected).
					OnClick(func() {
						u.botTab = idx
						br.inv()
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
					ui.Icon(botTabItems[idx].icon()).Style(
						s.Width(15), s.Height(15), s.NoShrink(true))
					ui.Text(r.Label).Style(s.FontSize(13), s.SingleLine(true))
				})
			})
		})
	})
}

// draftText 是绑定草稿字符串字段的输入:播种自快照,外部改值
// 同步,打字写回宿主字段。
func (br *botDialogBridge) draftText(label, placeholder string, area bool,
	get func(*botDialogSnapshot) string, set func(string)) {
	initial := ""
	if v := br.snap(); v != nil {
		initial = get(v)
	}
	d := newDraftField(initial, func() string {
		if v := br.Snap.Get(); v != nil {
			return get(v)
		}
		return ""
	})
	onChange := func() {
		d.written = d.draft.Peek()
		set(d.written)
		br.inv()
	}
	if area {
		rkit.TextArea(br.Tk, d.draft, label, placeholder, 2, 3, onChange)
		return
	}
	rkit.Input(br.Tk, d.draft, label, placeholder, onChange)
}

// bigTextArea 是提示词/灵魂整宽文本域(12–18 行)。
func (br *botDialogBridge) bigTextArea(label, placeholder string,
	get func(*botDialogSnapshot) string, set func(string)) {
	initial := ""
	if v := br.snap(); v != nil {
		initial = get(v)
	}
	d := newDraftField(initial, func() string {
		if v := br.Snap.Get(); v != nil {
			return get(v)
		}
		return ""
	})
	rkit.TextArea(br.Tk, d.draft, label, placeholder, 12, 18, func() {
		d.written = d.draft.Peek()
		set(d.written)
		br.inv()
	})
}

// errText 是绑定快照错误槽位的红字行,空串不画。
func (br *botDialogBridge) errText(pick func(*botDialogSnapshot) string) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && pick(v) != ""
	}, func() {
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return pick(v)
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
			s.Padding(style.Pad(spaceSM, 0, 0, 0)),
			rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.Error }))
	})
}

// selectField 是下拉字段:选项/选中值变化只重建这一颗选择器
// (rkit.Select 的当前项勾在构建时定,重建才跟得上)。
func (br *botDialogBridge) selectField(label, placeholder string,
	options func(*botDialogSnapshot) []rkit.SelectOption,
	get func(*botDialogSnapshot) string, set func(string)) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		var sb strings.Builder
		sb.WriteString(get(v))
		for _, o := range options(v) {
			sb.WriteString("\x00" + o.Value + "=" + o.Label)
		}
		return sb.String()
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		rkit.Select(br.Tk, label, placeholder, options(v), func() string {
			if cur := br.Snap.Get(); cur != nil {
				return get(cur)
			}
			return ""
		}, func(picked string) {
			set(picked)
			br.inv()
		})
	})
}

// modelOptions 折算模型下拉:跟随项 + 当前供应商模型 + 已保存
// 但不在列表里的当前值(换过供应商也不消失)。
func modelOptions(choices []string, current, follow string) []rkit.SelectOption {
	options := []rkit.SelectOption{{Value: "", Label: follow}}
	known := current == ""
	for _, id := range choices {
		options = append(options, rkit.SelectOption{Value: id, Label: id})
		if id == current {
			known = true
		}
	}
	if !known {
		options = append(options, rkit.SelectOption{Value: current, Label: current})
	}
	return options
}

func (br *botDialogBridge) modelPicker(label, followLabel string,
	get func(*botDialogSnapshot) string, set func(string)) {
	br.selectField("模型", followLabel, func(v *botDialogSnapshot) []rkit.SelectOption {
		follow := followLabel
		if v.EffectiveModel != "" && followLabel == "跟随供应商" {
			follow += "（" + v.EffectiveModel + "）"
		}
		return modelOptions(v.ModelChoices, get(v), follow)
	}, get, set)
	// 只有当前供应商确实没有模型时才出现的状态说明。
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && len(v.ModelChoices) == 0
	}, func() {
		ui.Text("当前供应商还没有模型；先在「供应商」里添加模型。").Style(
			s.FontSize(fontCaption), s.LineHeight(1.44),
			s.Padding(style.Pad(spaceSM, 0, 0, 0)),
			rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	})
	_ = label
}

// paneView 是右栏一页。校验错误按页归位:保存失败时由
// submitBotDialog 切到对应页,不把用户丢在一屏之外。
func (br *botDialogBridge) paneView(u *UI, tab int) {
	tk := br.Tk
	switch tab {
	case 1:
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			br.paneTitle("系统提示词", "每轮对话都会放在最前面，告诉它该怎么做")
			// 纪律同步行只在编辑已有机器人时出现。
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.EditID != 0
			}, func() { br.disciplineRow(u) })
			br.bigTextArea("系统提示词", "例如：回答前先读一遍相关代码，再给出具体改动",
				func(v *botDialogSnapshot) string { return v.Instruction },
				func(sv string) { u.botDraft.Instruction = sv })
		})
	case 2:
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			br.paneTitle("灵魂 SOUL.md", "人格、语气与价值观。进程启动时注入在系统提示词之前，冲突时以职责为准；保存后下次启动生效。新建机器人会自动生成模板，编辑时清空保存则删除该文件。")
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.SoulTruncated
			}, func() {
				ui.Text("当前 SOUL.md 超过注入上限，注入时会被截断并明示；请精简。").Style(
					s.FontSize(fontCaption), s.LineHeight(1.44),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			})
			br.errText(func(v *botDialogSnapshot) string { return v.Err })
			br.bigTextArea("灵魂 SOUL.md", "# 人格\n- 直接、可靠…",
				func(v *botDialogSnapshot) string { return v.Soul },
				func(sv string) { u.botDraft.Soul = sv })
		})
	case 3:
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			br.paneTitle("环境变量", "只对这个机器人的进程生效；同名变量覆盖全局设置，环境不同会各起一个进程。")
			br.envEditor(u)
		})
	default:
		br.basicPane(u)
	}
}

func (br *botDialogBridge) paneTitle(title, desc string) {
	ui.Text(title).Style(s.FontSize(fontBody), s.FontWeight(s.Weight(500)),
		rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.Text }))
	ui.Text(desc).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
		rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
}

// disciplineRow 是编辑页提示词页的「同步工具纪律」行内区:
// 行内展开差异要点+确认/取消,不叠弹窗;同步只改草稿文本域,
// 点「保存」才落盘。已是最新时只明示状态。
func (br *botDialogBridge) disciplineRow(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%v|%v|%s", v.DisciplineNeeded, v.DisciplineConfirm,
			strings.Join(v.DisciplinePoints, "\x00"))
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		if !v.DisciplineNeeded {
			ui.Text("工具纪律:已是当前版,无需同步。").Style(
				s.FontSize(fontCaption), s.LineHeight(1.44),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
			return
		}
		if !v.DisciplineConfirm {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text("工具纪律:与当前模板不一致,可一键同步(只动纪律段,不改你写的内容)。").Style(
					s.FontSize(fontCaption), s.LineHeight(1.44), s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
				rkit.Button(tk, "同步工具纪律", rkit.BtnOutline, func() {
					u.botDisciplineConfirm = true
					br.inv()
				})
			})
			return
		}
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
			ui.Text("将同步以下差异到下方提示词,点「保存」后生效:").Style(
				s.FontSize(fontCaption), s.FontWeight(s.Weight(500)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			for _, point := range v.DisciplinePoints {
				ui.Text("· "+point).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
			}
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				rkit.Button(tk, "确认同步", rkit.BtnOutline, func() {
					u.botDraft.Instruction = app.SyncToolDiscipline(u.botDraft.Instruction)
					u.botDisciplineConfirm = false
					br.inv()
				})
				rkit.Button(tk, "取消", rkit.BtnOutline, func() {
					u.botDisciplineConfirm = false
					br.inv()
				})
			})
		})
	})
}

// basicPane 是基本页:模板画廊(仅新建)+ 字段行。
func (br *botDialogBridge) basicPane(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		// 只在新建时给模板入口:编辑已有机器人时用模板覆盖会毁掉它的资料。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.EditID == 0 && len(v.Templates) > 0
		}, func() { br.templateGallery(u) })
		rkit.FieldRow(tk, "名称", "侧栏和对话里都用这个名字", true, func() {
			br.draftText("名称", "例如：代码助手", false,
				func(v *botDialogSnapshot) string { return v.Name },
				func(sv string) { u.botDraft.Name = sv })
		})
		br.errText(func(v *botDialogSnapshot) string { return v.Err })
		rkit.FieldRow(tk, "模型", "仅对本机器人生效；换模型后下次启动时重新装配", false, func() {
			br.modelPicker("模型", "跟随供应商",
				func(v *botDialogSnapshot) string { return v.Model },
				func(sv string) { u.botDraft.Model = sv })
		})
		rkit.FieldRow(tk, "规划/审查模型", "可选；规划与审查子任务用它，空=跟随主模型", false, func() {
			br.modelPicker("规划/审查模型", "跟随主模型",
				func(v *botDialogSnapshot) string { return v.PlannerModel },
				func(sv string) { u.botDraft.PlannerModel = sv })
		})
		rkit.FieldRow(tk, "执行模型", "可选；批量执行子任务用它，空=跟随主模型", false, func() {
			br.modelPicker("执行模型", "跟随主模型",
				func(v *botDialogSnapshot) string { return v.ExecutorModel },
				func(sv string) { u.botDraft.ExecutorModel = sv })
		})
		rkit.FieldRow(tk, "单轮预算", "80/100/200% 分档软提醒并注入模型收敛提示，里程碑汇报，不中断任务；不限=不提醒", false, func() {
			br.selectField("单轮预算", "不限", func(v *botDialogSnapshot) []rkit.SelectOption {
				options := []rkit.SelectOption{
					{Value: "0", Label: "不限"},
					{Value: "200000", Label: "20 万 token"},
					{Value: "500000", Label: "50 万 token"},
					{Value: "1000000", Label: "100 万 token"},
					{Value: "2000000", Label: "200 万 token"},
				}
				cur := strconv.Itoa(v.Budget)
				for _, o := range options {
					if o.Value == cur {
						return options
					}
				}
				return append(options, rkit.SelectOption{Value: cur, Label: cur + " token"})
			}, func(v *botDialogSnapshot) string {
				return strconv.Itoa(v.Budget)
			}, func(sv string) {
				if n, err := strconv.Atoi(sv); err == nil {
					u.botDraft.TurnTokenBudget = n
				}
			})
		})
		// 思考等级说明带动态提示,字段行随提示重建(控件列不丢草稿)。
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.ThinkingHint
			}
			return ""
		}, func(hint string) {
			rkit.FieldRow(tk, "思考等级", "仅对本机器人生效；决定回答前的思考时间。"+hint, false, func() {
				br.selectField("思考等级", "跟随模型", func(v *botDialogSnapshot) []rkit.SelectOption {
					return modelOptions(v.ThinkingChoices, v.Thinking, "跟随模型")
				}, func(v *botDialogSnapshot) string { return v.Thinking },
					func(sv string) { u.botDraft.Thinking = sv })
			})
		})
		rkit.FieldRow(tk, "工作目录", "机器人进程在这个目录里启动，也是它的工作区", true, func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					br.draftText("工作目录", "选择或输入一个目录", false,
						func(v *botDialogSnapshot) string { return v.Workspace },
						func(sv string) { u.botDraft.Workspace = sv })
				})
				ui.DynamicOn(func() bool {
					v := br.Snap.Get()
					return v != nil && v.DirPicking
				}, func(picking bool) {
					label := "选择目录"
					if picking {
						label = "选择中…"
					}
					rkit.Button(tk, label, rkit.BtnOutline, func() {
						if !u.dirPicking {
							u.pickWorkspaceDir()
							br.inv()
						}
					})
				})
			})
			br.errText(func(v *botDialogSnapshot) string { return v.DirErr })
		})
		// 权限说明随档位变,字段行随说明重建。
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.Permission
			}
			return ""
		}, func(perm string) {
			rkit.FieldRow(tk, "权限", "决定它能改哪些文件、能不能执行命令；改档位会重启进程。当前："+permissionDesc(perm)+"。", false, func() {
				br.selectField("权限", "", func(v *botDialogSnapshot) []rkit.SelectOption {
					options := make([]rkit.SelectOption, 0, len(botPermissionOptions))
					for _, opt := range botPermissionOptions {
						options = append(options, rkit.SelectOption{
							Value: opt.value, Label: opt.label, Icon: opt.icon(),
						})
					}
					return options
				}, func(v *botDialogSnapshot) string { return v.Permission },
					func(sv string) { u.botDraft.Permission = sv })
			})
		})
		// 只有「添加」能选编排:编辑/协作页创建成员时不给选择。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.EditID == 0 && v.CollabLeaderID == 0 && len(v.OrchOptions) > 0
		}, func() {
			rkit.FieldRow(tk, "编排", "加入该 leader 的名单；常驻工作区仍是上面填的目录，任务在编排基准工作区执行", false, func() {
				br.selectField("编排", "不加入编排", func(v *botDialogSnapshot) []rkit.SelectOption {
					options := []rkit.SelectOption{{Value: "", Label: "不加入编排"}}
					for _, o := range v.OrchOptions {
						options = append(options, rkit.SelectOption{
							Value: strconv.Itoa(o.ID), Label: o.Label,
						})
					}
					return options
				}, func(v *botDialogSnapshot) string {
					if v.CollabPick == 0 {
						return ""
					}
					return strconv.Itoa(v.CollabPick)
				}, func(sv string) {
					id, err := strconv.Atoi(strings.TrimSpace(sv))
					if err != nil || id <= 0 || u.App.OrchestrationOf(id) == nil {
						u.botCollabPick = 0
						return
					}
					u.botCollabPick = id
				})
			})
		})
		rkit.FieldRow(tk, "介绍", "一句话说明它擅长什么", false, func() {
			br.draftText("介绍", "例如：帮我读代码，算清楚每一步", true,
				func(v *botDialogSnapshot) string { return v.Description },
				func(sv string) { u.botDraft.Description = sv })
		})
		rkit.FieldRow(tk, "默认对话模式", "新建会话默认机器人模式还是 AGENT 模式;模式创建时选定、之后固定", false, func() {
			ui.DynamicOn(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.DefaultExecMode
				}
				return ""
			}, func(mode string) {
				ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center), s.Wrap(true)).Children(func() {
					agentVariant, robotVariant := rkit.BtnOutline, rkit.BtnOutline
					if mode == app.ExecModeRobot {
						robotVariant = rkit.BtnPrimary
					} else {
						agentVariant = rkit.BtnPrimary
					}
					rkit.Button(tk, "AGENT 模式", agentVariant, func() {
						u.botDraft.DefaultExecMode = app.ExecModeAgent
						br.inv()
					})
					rkit.Button(tk, "机器人模式", robotVariant, func() {
						u.botDraft.DefaultExecMode = app.ExecModeRobot
						br.inv()
					})
				})
			})
		})
		rkit.FieldRow(tk, "图标", "挑一个一眼认得出的符号", false, func() {
			br.iconPicker(u)
		})
	})
}

// templateGallery 是新建表单里的内置角色卡片:点选把模板填进
// 草稿(名称/目录不覆盖用户已填的,见 applyBotTemplate)。
func (br *botDialogBridge) templateGallery(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Padding(style.Pad(0, 0, spaceXL, 0)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary), s.BorderStyle(s.Solid))
		})).Children(func() {
		ui.Text("角色模板").Style(s.FontSize(fontBody), s.FontWeight(s.Weight(500)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.TemplateDesc
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
		ui.Row().Style(s.Wrap(true), s.Gap(spaceMD)).Children(func() {
			ui.For(func() []botTemplateItem {
				if v := br.Snap.Get(); v != nil {
					return v.Templates
				}
				return nil
			}, func(it botTemplateItem) string { return it.Key }, func(it botTemplateItem) {
				ui.ButtonBase().Label("使用角色模板 "+it.Name).
					AccessSelected(it.Selected).
					OnClick(func() {
						if t := u.App.BotTemplateByKey(it.Key); t != nil {
							u.botTemplateKey = t.Key
							u.applyBotTemplate(*t)
						}
						br.inv()
					}).Style(
					s.Width(118), s.Padding(spaceMD), s.Radius(6), s.Gap(5),
					s.Direction(s.Horizontal), s.Align(s.Center),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						edge := t.BorderSecondary
						attrs := []s.Attr{
							s.BorderWidth(style.Pad(1)), s.BorderStyle(s.Solid),
							s.Hover(s.Background(t.PrimaryFillQuaternary)),
						}
						if it.Selected {
							edge = t.PrimaryText
							attrs = append(attrs, s.Background(t.PrimaryBg),
								s.Hover(s.Background(t.PrimaryBg)))
						}
						attrs = append(attrs, s.BorderColor(edge))
						return s.Of(attrs...)
					}),
				).Children(func() {
					botAvatarRetained(tk, it.Icon, it.Color, 20)
					ui.Text(it.Name).Style(s.FontSize(12),
						s.FontWeight(s.Weight(600)), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				})
			})
		})
	})
}

// iconPicker 是图标单选行:未选主色淡底,选中加深+身份色。
func (br *botDialogBridge) iconPicker(u *UI) {
	tk := br.Tk
	type glyphItem struct {
		Key, Label, Color string
		Selected          bool
	}
	ui.Row().Label("图标").Style(s.Wrap(true), s.Gap(spaceMD)).Children(func() {
		ui.For(func() []glyphItem {
			icon := ""
			if v := br.Snap.Get(); v != nil {
				icon = v.Icon
			}
			items := make([]glyphItem, 0, len(botGlyphs))
			for _, g := range botGlyphs {
				items = append(items, glyphItem{
					Key: g.key, Label: g.label, Color: g.color,
					Selected: icon == g.key,
				})
			}
			return items
		}, func(it glyphItem) string { return it.Key }, func(it glyphItem) {
			ui.ButtonBase().Label(it.Label).Tooltip(it.Label).
				AccessSelected(it.Selected).
				OnClick(func() {
					u.botDraft.Icon = it.Key
					u.botDraft.Color = botGlyphColor(it.Key)
					br.inv()
				}).Style(
				s.Width(32), s.Height(32), s.Radius(8), s.NoShrink(true),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if it.Selected {
						return s.Of(s.Background(t.PrimaryBg),
							s.TextColor(botAccentColor(t, it.Color)),
							s.Hover(s.Background(t.PrimaryBgHover)))
					}
					return s.Of(s.Background(t.PrimaryFillQuaternary),
						s.TextColor(t.TextSecondary),
						s.Hover(s.Background(t.PrimaryBg)))
				}),
			).Children(func() {
				ui.Icon(botGlyphSVG(it.Key)).Style(
					s.Width(17), s.Height(17), s.NoShrink(true))
			})
		})
	})
}

// envEditor 是环境变量编辑行:每行 变量名 + 值 + 删除,底部
// 添加。行数变化重建整组,打字只写回宿主行不重建。
func (br *botDialogBridge) envEditor(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		ui.DynamicOn(func() int {
			if v := br.Snap.Get(); v != nil {
				return len(v.EnvRows)
			}
			return 0
		}, func(count int) {
			for i := 0; i < count; i++ {
				idx := i
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(170), s.NoShrink(true)).Children(func() {
						br.draftText("变量名", "ADA_LLM_API_KEY", false,
							func(v *botDialogSnapshot) string {
								if idx < len(v.EnvRows) {
									return v.EnvRows[idx].Key
								}
								return ""
							}, func(sv string) {
								if idx < len(u.botEnvRows) {
									u.botEnvRows[idx].Key = sv
								}
							})
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						br.draftText("变量值", "值（留空等于不设置）", false,
							func(v *botDialogSnapshot) string {
								if idx < len(v.EnvRows) {
									return v.EnvRows[idx].Value
								}
								return ""
							}, func(sv string) {
								if idx < len(u.botEnvRows) {
									u.botEnvRows[idx].Value = sv
								}
							})
					})
					rkit.IconButton(tk, lucide.Trash2(), "删除变量", true, func() {
						if idx < len(u.botEnvRows) {
							u.botEnvRows = append(u.botEnvRows[:idx], u.botEnvRows[idx+1:]...)
						}
						br.inv()
					})
				})
			}
		})
		br.errText(func(v *botDialogSnapshot) string { return v.EnvErr })
		ui.Row().Children(func() {
			rkit.Button(tk, "添加变量", rkit.BtnOutline, func() {
				u.botEnvRows = append(u.botEnvRows, botEnvRow{})
				br.inv()
			})
		})
	})
}
