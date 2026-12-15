package ui

import (
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// teamSection 是侧栏顶部的项目组列表。没有项目组时只留标题和“+”。
func (u *UI) teamSection(c *mui.Context) {
	tk := theme.TokensOf(c)
	if strings.TrimSpace(u.query) != "" {
		return
	}
	mui.Column(c).Gap(2).Children(func() {
		mui.Row(c).Padding(10, 8, 2, 8).Gap(4).AlignItems(mui.Center).Children(func() {
			display.Text(c, "项目组", display.TextProps{Type: display.TextSecondary, FontSize: 11, Strong: true})
			mui.Spacer(c)
			u.sidebarIconButton(c, tk, lucide.Upload(), "导入项目组", false, u.importTeam)
			u.sidebarIconButton(c, tk, lucide.Plus(), "新建项目组", false, func() { u.openTeamDialog(c) })
		})
		if len(u.App.Teams) == 0 {
			mui.Row(c).Padding(6, 8, 2, 22).Children(func() {
				display.Text(c, "把机器人分组，共享工作区并指派任务", display.TextProps{
					Type: display.TextSecondary, FontSize: 11,
				}).SingleLine()
			})
			return
		}
		active := 0
		if s := u.App.Current(); s != nil {
			active = s.TeamID
		}
		for _, t := range u.App.Teams {
			if t == nil {
				continue
			}
			u.teamRow(c, tk, t, active == t.ID)
			// 组员机器人画在项目组下面:侧栏只有一棵树,组里的机器人才看得出归属。
			u.teamMembers(c, tk, t)
		}
	})
}

// teamMemberIndent 是组员机器人相对项目组行的缩进;会话再在它下面深 30。
const teamMemberIndent = 20

// teamMembers 把项目组的组员机器人(连同各自的会话)缩进画在组下面。
//
// 默认展开:组里有哪些机器人本来就该一眼看到。收起只在该组行右侧的
// 折叠按钮按下后生效,状态记在 u.teamCollapsed(只活到这次运行)。
func (u *UI) teamMembers(c *mui.Context, tk *theme.Tokens, t *app.Team) {
	if t == nil || u.teamCollapsed[t.ID] {
		return
	}
	active := 0
	if s := u.App.Current(); s != nil {
		active = s.BotID
	}
	for _, m := range t.Members {
		b := u.App.BotByID(m.BotID)
		// 机器人被删了但成员记录还在:跳过,别画一行点不开的空气。
		if b == nil {
			continue
		}
		u.botRow(c, tk, b, active == b.ID, teamMemberIndent)
		u.botSessions(c, tk, b, teamMemberIndent)
	}
}

func (u *UI) teamRow(c *mui.Context, tk *theme.Tokens, t *app.Team, active bool) {
	row := mui.ButtonBase(c).Label(t.Name).Row().Gap(8).AlignItems(mui.Center).
		Height(32).PaddingX(8).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).
		AlignSelf(mui.Stretch)
	bg := mui.Transparent
	if active {
		bg = tk.FillTertiary
	}
	if row.Hovered() {
		bg = tk.FillSecondary
	}
	row.Background(bg)
	hasMembers := len(t.Members) > 0
	collapsed := u.teamCollapsed[t.ID]
	var chev mui.Element
	row.Children(func() {
		mui.Box(c).Shrink(0).Size(22, 22).Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).
			Center().Children(func() {
			mui.Icon(c, lucide.Bot()).FontSize(14).TextColor(tk.TextSecondary)
		})
		mui.Text(c, t.Name).FontSize(13).FontWeight(500).TextColor(tk.Text).SingleLine().
			Grow(1).Basis(0).MinWidth(0)
		display.Text(c, strconv.Itoa(len(t.Members))+" 人", display.TextProps{
			Type: display.TextSecondary, FontSize: 11,
		})
		// 折叠按钮与机器人行的「收起会话」同形:行本身还是「打开 leader 会话」。
		if hasMembers {
			label := "收起组员"
			icon := lucide.ChevronDown()
			if collapsed {
				label, icon = "展开组员", lucide.ChevronRight()
			}
			chev = mui.ButtonBase(c).Label(label).Size(22, 22).Shrink(0).Center().
				Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer)
			if chev.Hovered() {
				chev.Background(tk.FillTertiary)
			}
			chev.Children(func() {
				mui.Icon(c, icon).FontSize(14).TextColor(tk.TextTertiary)
			})
		}
	})
	chosen := overlay.ContextMenu(c, row, overlay.DropdownMenuProps{Items: []overlay.MenuItem{
		{Key: "overview", Label: "团队概览", Icon: lucide.ListChecks()},
		{Key: "board", Label: "任务板", Icon: lucide.ListChecks()},
		{Key: "member", Label: "创建组员", Icon: lucide.Plus()},
		{Key: "chat", Label: "打开 leader 会话", Icon: lucide.MessageSquare()},
		{Key: "edit", Label: "编辑项目组", Icon: lucide.Pencil()},
		{Key: "export", Label: "导出项目组…", Icon: lucide.Download()},
		{Divider: true},
		{Key: "delete", Label: "删除项目组", Icon: lucide.Trash2(), Danger: true},
	}})
	switch chosen {
	case "overview":
		u.openTeamOverview(t.ID)
		return
	case "board":
		u.teamBoardID = t.ID
		u.teamBoardUp = true
		return
	case "member":
		u.openTeamMemberDialog(c, t)
		return
	case "chat":
		u.openTeamLeaderChat(t)
		return
	case "edit":
		u.openTeamEdit(t)
		return
	case "export":
		u.exportTeam(t)
		return
	case "delete":
		u.teamDeleteID = t.ID
		u.teamDeleteUp = true
		return
	}
	if hasMembers && chev.Clicked() {
		u.teamCollapsed[t.ID] = !u.teamCollapsed[t.ID]
		return
	}
	if row.Clicked() {
		u.openTeamLeaderChat(t)
	}
}

// dialogExitDelay 是弹窗退场动画的上限（feedback.Modal 用 160ms 淡出）。
// 关掉一个弹窗后要等它退场结束再打开下一个，否则退场动画会被打断。
const dialogExitDelay = 200 * time.Millisecond

// deferAfterDialogClose 把「打开下一个弹窗」排到当前弹窗退场之后：
// 同一帧里关一个、开一个，正在淡出的弹窗会直接消失，新弹窗看起来像凭空闪出来。
func (u *UI) deferAfterDialogClose(c *mui.Context, fn func()) {
	u.pendingDialog = fn
	u.pendingDialogAt = c.Now().Add(dialogExitDelay)
	c.After(dialogExitDelay)
}

// flushDeferredDialog 在排队的时刻执行弹窗动作；早到的帧什么都不做，
// c.After 已经保证到点的帧会来。
func (u *UI) flushDeferredDialog(c *mui.Context) {
	if u.pendingDialog == nil || c.Now().Before(u.pendingDialogAt) {
		return
	}
	fn := u.pendingDialog
	u.pendingDialog, u.pendingDialogAt = nil, time.Time{}
	fn()
	c.Invalidate()
}

// openTeamOverview 打开团队页;团队页也是空组唯一能继续做事的地方
// (创建组员),所以点项目组、右键菜单都收口到这里。
func (u *UI) openTeamOverview(teamID int) {
	u.teamOverviewID = teamID
	u.teamOverviewTab = 0
	u.teamOverviewUp = true
}

// openTeamLeaderChat 打开 leader 会话;组里还没有 leader(空组)时退到团队页,
// 让用户先创建组员,而不是点了没反应。
func (u *UI) openTeamLeaderChat(t *app.Team) {
	if t == nil {
		return
	}
	if t.LeaderID == 0 {
		u.openTeamOverview(t.ID)
		return
	}
	u.App.OpenTeamChat(t.ID)
}

func (u *UI) openTeamDialog(c *mui.Context) {
	u.teamDraftName = ""
	u.teamDraftDesc = ""
	u.teamDraftWS = ""
	u.teamDraftHome = ""
	u.teamDraftLeader = 0
	u.teamEditID = 0
	u.teamTemplateKey = ""
	u.teamDraftMembers = map[int]bool{}
	// 默认 leader 用第一个不在其它项目组里的机器人；一个可用的都没有也不拦着：
	// 空组建好后在团队页里「创建组员」，第一个组员自动成为 leader。
	for _, b := range u.App.Bots {
		if b != nil && u.App.TeamOfBot(b.ID) == nil {
			u.teamDraftLeader = b.ID
			break
		}
	}
	if leader := u.App.BotByID(u.teamDraftLeader); leader != nil {
		u.teamDraftWS = u.App.EffectiveWorkspace(leader)
	} else {
		u.teamDraftWS = u.App.Workspace
	}
	if u.teamDraftLeader != 0 {
		u.teamDraftMembers[u.teamDraftLeader] = true
	}
	u.teamSharePlugins = true
	u.teamDraftIsolation = app.TeamIsolationCopy
	u.teamErr = ""
	u.teamUp = true
}

func (u *UI) openTeamEdit(team *app.Team) {
	if team == nil {
		return
	}
	u.teamEditID = team.ID
	u.teamTemplateKey = ""
	u.teamDraftName = team.Name
	u.teamDraftDesc = team.Description
	u.teamDraftWS = team.Workspace
	u.teamDraftHome = team.Home
	u.teamDraftLeader = team.LeaderID
	u.teamDraftMembers = map[int]bool{}
	for _, m := range team.Members {
		u.teamDraftMembers[m.BotID] = true
	}
	u.teamSharePlugins = team.SharePlugins
	// 存量数据里可能存着还没实现的 worktree:下拉里没有它,草稿退回 copy,
	// 对话框里给一句提示,保存后才真正改过来。
	u.teamDraftIsolation = team.Isolation
	if u.teamDraftIsolation != app.TeamIsolationShared {
		u.teamDraftIsolation = app.TeamIsolationCopy
	}
	u.teamErr = ""
	u.teamUp = true
}

// teamDialog 不再在关闭时提前返回：feedback.Modal 要靠每帧调用才能播完 160ms 的
// 退场动画，提前 return 会让它「啪」地消失，下一个弹窗看起来像是凭空闪出来的。
func (u *UI) teamDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	title, okText := "新建项目组", "创建"
	if u.teamEditID != 0 {
		title, okText = "编辑项目组", "保存"
	}
	ok := feedback.Modal(c, &u.teamUp, feedback.ModalProps{
		Title: title, Width: 620, OkText: okText, CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(12).Children(func() {
			mui.Text(c, "项目组是一块共享基准工作区 + 一个 leader + 若干成员；可以先建组，再在团队页里创建组员。任务默认在项目副本里执行，结果按基线应用。").FontSize(11).TextColor(tk.TextTertiary)
			if u.teamEditID == 0 {
				teamTemplateCards(c, tk, u.teamTemplateKey, u.applyTeamTemplate)
			}
			botField(c, tk, "名称", true, "侧栏和对话里都用这个名字", func() {
				field.Input(c, &u.teamDraftName, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "例如：前端重构组",
				}).Label("名称")
			})
			botField(c, tk, "描述", false, "一句话说明这个组在做什么", func() {
				field.Input(c, &u.teamDraftDesc, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "例如：负责登录页和接口层",
				}).Label("描述")
			})
			mui.Column(c).Gap(4).Children(func() {
				display.Text(c, "隔离模式", display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
				// 下拉里只有实现了的两种;草稿是别的值(空、存量的 worktree)时退回 copy。
				if u.teamDraftIsolation != app.TeamIsolationShared {
					u.teamDraftIsolation = app.TeamIsolationCopy
				}
				field.Select(c, &u.teamDraftIsolation, field.SelectProps{
					Variant: field.InputOutlined,
					Options: []field.SelectOption{
						{Value: app.TeamIsolationCopy, Label: "项目副本（copy）"},
						{Value: app.TeamIsolationShared, Label: "共享工作区（shared）"},
					},
				}).Label("隔离模式")
				display.Text(c, teamIsolationHint(u.teamDraftIsolation), display.TextProps{
					Type: display.TextSecondary, FontSize: 11,
				})
				if team := u.App.TeamByID(u.teamEditID); team != nil && team.Isolation == app.TeamIsolationWorktree {
					mui.Text(c, "这个项目组存的是尚未实现的 worktree 隔离，任务不会派发；选一种模式并保存即可恢复。").
						FontSize(11).TextColor(tk.Warning)
				}
			})
			mui.Column(c).Gap(4).Children(func() {
				display.Text(c, "项目目录（基准工作区）", display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
				mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
					mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						field.Input(c, &u.teamDraftWS, field.InputProps{
							Variant: field.InputOutlined, Placeholder: "选择项目文件夹",
						}).Label("基准工作区")
					})
					label := "选择基准工作区"
					if u.teamDirPicking {
						label = "选择中…"
					}
					if action.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && !u.teamDirPicking {
						u.pickTeamWorkspace()
					}
				})
				// 项目组路径:技能/团队记忆/MCP/任务产物/副本都在这里,与项目目录解绑。
				// 留空按组 id 落在数据目录下;填了就用这个目录(必须是已存在、别的组没占用的)。
				display.Text(c, "项目组路径", display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
				defaultHint := "留空按项目组 id 生成"
				if u.teamEditID != 0 {
					defaultHint = "留空使用 " + u.App.TeamHome(u.teamEditID)
				}
				mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
					mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						field.Input(c, &u.teamDraftHome, field.InputProps{
							Variant: field.InputOutlined, Placeholder: defaultHint,
						}).Label("项目组路径")
					})
					label := "选择项目组路径"
					if u.teamHomePicking {
						label = "选择中…"
					}
					if action.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && !u.teamHomePicking {
						u.pickTeamHome()
					}
				})
				mui.Text(c, defaultHint).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
			})
			if u.teamEditID == 0 && u.teamTemplateKey != "" {
				teamTemplatePreview(c, tk, u.teamTemplateKey)
			} else {
				mui.Column(c).Gap(4).Children(func() {
					display.Text(c, "leader", display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
					leader := strconv.Itoa(u.teamDraftLeader)
					options := make([]field.SelectOption, 0, len(u.App.Bots))
					for _, b := range u.App.Bots {
						if b == nil {
							continue
						}
						if other := u.App.TeamOfBot(b.ID); other != nil && other.ID != u.teamEditID {
							continue
						}
						options = append(options, field.SelectOption{Value: strconv.Itoa(b.ID), Label: b.Name})
					}
					field.Select(c, &leader, field.SelectProps{
						Variant: field.InputOutlined, Options: options, Placeholder: "选择 leader",
					}).Label("leader")
					if id, err := strconv.Atoi(leader); err == nil && id != 0 && id != u.teamDraftLeader {
						u.teamDraftLeader = id
						if u.teamDraftMembers == nil {
							u.teamDraftMembers = map[int]bool{}
						}
						u.teamDraftMembers[id] = true
					}
					if u.teamDraftLeader == 0 {
						display.Text(c, "可以先不指定 leader：创建后在团队页里「创建组员」，第一个组员会成为 leader。", display.TextProps{
							Type: display.TextSecondary, FontSize: 11,
						})
					}
				})
				mui.Column(c).Gap(4).Children(func() {
					display.Text(c, "成员", display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
					display.Text(c, "leader 自动加入；已在其它项目组的机器人不可选。", display.TextProps{
						Type: display.TextSecondary, FontSize: 11,
					})
					if u.teamDraftMembers == nil {
						u.teamDraftMembers = map[int]bool{}
					}
					for _, b := range u.App.Bots {
						if b == nil {
							continue
						}
						if b.ID == u.teamDraftLeader {
							continue
						}
						other := u.App.TeamOfBot(b.ID)
						blocked := other != nil && other.ID != u.teamEditID
						label := b.Name
						if blocked {
							label += "（已在 " + other.Name + "）"
						}
						if u.teamDraftMembers[b.ID] {
							label = "✓ " + label
						}
						btn := action.Button(c, label, action.ButtonProps{Size: theme.Small})
						if btn.Clicked() && !blocked {
							u.teamDraftMembers[b.ID] = !u.teamDraftMembers[b.ID]
						}
					}
				})
			}
			if action.Button(c, u.sharePluginsLabel(), action.ButtonProps{Size: theme.Small}).Clicked() {
				u.teamSharePlugins = !u.teamSharePlugins
			}
			if u.teamErr != "" {
				mui.Text(c, u.teamErr).FontSize(11).TextColor(tk.Error)
			}
		})
	})
	if !ok {
		return
	}
	u.teamErr = ""
	name := strings.TrimSpace(u.teamDraftName)
	if name == "" {
		u.teamErr = "给项目组起个名字"
		u.teamUp = true
		c.Invalidate()
		return
	}
	if u.teamEditID == 0 && u.teamTemplateKey != "" {
		share := u.teamSharePlugins
		team, err := u.App.CreateTeamFromTemplate(u.teamTemplateKey, app.TeamInput{
			Name: name, Description: strings.TrimSpace(u.teamDraftDesc),
			Workspace: strings.TrimSpace(u.teamDraftWS), Home: strings.TrimSpace(u.teamDraftHome),
			SharePlugins: &share, Isolation: u.teamDraftIsolation,
		})
		if err != nil {
			u.teamErr = err.Error()
			u.teamUp = true
			c.Invalidate()
			return
		}
		u.teamUp = false
		u.teamTemplateKey = ""
		u.App.OpenTeamChat(team.ID)
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "项目组已按模板创建", Description: team.Name, Type: feedback.ToastSuccess,
		})
		return
	}
	if u.teamDraftMembers == nil {
		u.teamDraftMembers = map[int]bool{}
	}
	if u.teamDraftLeader != 0 {
		// leader 必须始终在成员里；选择 leader 时补齐，避免保存后组内没有 leader。
		u.teamDraftMembers[u.teamDraftLeader] = true
	}
	members := make([]int, 0, len(u.teamDraftMembers))
	for id, on := range u.teamDraftMembers {
		if on && id != 0 {
			members = append(members, id)
		}
	}
	// 空组是合法起点：先建组、之后再在组里创建组员。反之，选了成员就必须有 leader，
	// 否则「谁是组长」会变成落盘后由恢复逻辑随手挑一个的隐式结果。
	if u.teamDraftLeader == 0 && len(members) > 0 {
		u.teamErr = "选了成员就要指定 leader；也可以先建空组，再创建组员"
		u.teamUp = true
		c.Invalidate()
		return
	}
	share := u.teamSharePlugins
	if u.teamEditID != 0 {
		team := u.App.TeamByID(u.teamEditID)
		if team == nil {
			u.teamErr = "项目组不存在"
			u.teamUp = true
			c.Invalidate()
			return
		}
		selected := map[int]bool{}
		for _, id := range members {
			selected[id] = true
		}
		// 保存动作抽成闭包:要移出的成员手上还有在途任务时,先问一句再执行
		// (见 teamRemoveDialog)。弹窗是即时模式的,所以由调用那一帧传入上下文。
		apply := func(c *mui.Context) {
			fail := func(err error) {
				u.teamErr = err.Error()
				u.teamUp = true
				c.Invalidate()
			}
			saved := false
			// 一次保存可能连着改项目组路径、基准工作区、加人、移人,每一步都会让成员
			// 换进程;攒到一起做,每个成员只换一次。
			u.App.BatchRestarts(func() {
				if _, err := u.App.UpdateTeam(team.ID, app.TeamInput{
					Name: name, Description: strings.TrimSpace(u.teamDraftDesc), SharePlugins: &share,
					Home: strings.TrimSpace(u.teamDraftHome), Isolation: u.teamDraftIsolation,
				}); err != nil {
					fail(err)
					return
				}
				if ws := strings.TrimSpace(u.teamDraftWS); ws != team.Workspace {
					if err := u.App.SetTeamWorkspace(team.ID, ws); err != nil {
						fail(err)
						return
					}
				}
				for _, id := range members {
					if !team.HasMember(id) {
						if err := u.App.AddTeamMember(team.ID, id); err != nil {
							fail(err)
							return
						}
					}
				}
				if u.teamDraftLeader != 0 && team.LeaderID != u.teamDraftLeader {
					if err := u.App.SetTeamLeader(team.ID, u.teamDraftLeader); err != nil {
						fail(err)
						return
					}
				}
				for _, id := range team.MemberIDs() {
					if selected[id] {
						continue
					}
					if err := u.App.RemoveTeamMember(team.ID, id); err != nil {
						fail(err)
						return
					}
				}
				saved = true
			})
			if !saved {
				return
			}
			u.teamUp = false
			u.teamEditID = 0
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "项目组已更新", Description: team.Name, Type: feedback.ToastSuccess,
			})
		}
		// 移出成员会取消对方在途的任务:有人手上还有活时先问一句,不直接动手。
		var busy []string
		for _, id := range team.MemberIDs() {
			if selected[id] || u.App.ActiveTaskCount(id) == 0 {
				continue
			}
			if b := u.App.BotByID(id); b != nil {
				busy = append(busy, b.Name)
			}
		}
		if len(busy) > 0 {
			u.teamUp = false
			u.teamRemoveID = team.ID
			u.teamRemoveNames = busy
			u.teamRemoveApply = apply
			u.deferAfterDialogClose(c, func() { u.teamRemoveUp = true })
			return
		}
		apply(c)
		return
	}
	team, err := u.App.CreateTeam(app.TeamInput{
		Name: name, Description: strings.TrimSpace(u.teamDraftDesc),
		Workspace: strings.TrimSpace(u.teamDraftWS), Home: strings.TrimSpace(u.teamDraftHome), LeaderID: u.teamDraftLeader,
		Members: members, SharePlugins: &share, Isolation: u.teamDraftIsolation,
	})
	if err != nil {
		u.teamErr = err.Error()
		u.teamUp = true
		c.Invalidate()
		return
	}
	u.teamUp = false
	if team.LeaderID != 0 {
		u.App.OpenTeamChat(team.ID)
	} else {
		// 空组没有 leader 会话可打开：等弹窗退场后进团队页，那里有「创建组员」。
		u.deferAfterDialogClose(c, func() { u.openTeamOverview(team.ID) })
	}
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "项目组已创建", Description: team.Name, Type: feedback.ToastSuccess,
	})
}

func (u *UI) sharePluginsLabel() string {
	if u.teamSharePlugins {
		return "✓ 共享插件（默认开启）"
	}
	return "共享插件（已关闭）"
}

// teamIsolationHint 用一句话说清当前选的隔离模式意味着什么。
func teamIsolationHint(isolation string) string {
	switch isolation {
	case app.TeamIsolationShared:
		return "任务直接在成员的常驻进程里执行，改动当场落在基准目录，没有副本和合并这一步。"
	default:
		return "每个任务在项目副本里执行，结束后按基线应用回基准目录；和基准冲突的改动记为冲突，不动源文件。"
	}
}

// teamRemoveDialog 确认「要移出的成员手上还有在途任务」:移出会取消这些任务。
// 点「移出」才执行排队的保存动作;取消则回到编辑对话框,草稿还在。
//
// 和 teamDeleteDialog 一样在关闭后继续调用,让确认框淡出而不是瞬间消失。
func (u *UI) teamRemoveDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	wasOpen := u.teamRemoveUp
	if u.teamRemoveApply == nil || u.App.TeamByID(u.teamRemoveID) == nil {
		u.teamRemoveUp = false
	}
	ok := feedback.Modal(c, &u.teamRemoveUp, feedback.ModalProps{
		Title: "移出有在途任务的成员？", Width: 480, OkText: "移出", CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(8).Children(func() {
			mui.Text(c, strings.Join(u.teamRemoveNames, "、")+" 手上还有排队或进行中的任务。").FontSize(12).TextColor(tk.Text)
			mui.Text(c, "移出项目组会立即取消这些任务并停掉任务进程；已经写进项目目录的改动不会回滚。").
				FontSize(11).TextColor(tk.TextSecondary)
		})
	})
	// Modal 在这一帧被关掉(遮罩、Esc、关闭钮、取消)而上一帧还开着,就是用户取消了。
	// 没人回答之前不清排队的保存动作:确认框要等编辑对话框退场后才弹出来。
	canceled := wasOpen && !u.teamRemoveUp
	if !ok && !canceled {
		return
	}
	apply := u.teamRemoveApply
	u.teamRemoveUp = false
	u.teamRemoveApply, u.teamRemoveID, u.teamRemoveNames = nil, 0, nil
	if ok {
		if apply != nil {
			apply(c)
		}
		return
	}
	// 等确认框退场后回到编辑对话框,草稿还在。
	u.deferAfterDialogClose(c, func() { u.teamUp = true })
}

// teamBoardDialog 是团队行的「任务板」：列出任务、状态、执行者，点击进任务会话。
// teamBoardDialog 同样在关闭时继续调用 Modal，让任务板也能淡出。
func (u *UI) teamBoardDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	team := u.App.TeamByID(u.teamBoardID)
	if team == nil {
		u.teamBoardUp = false
		return
	}
	ok := feedback.Modal(c, &u.teamBoardUp, feedback.ModalProps{
		Title: "任务板 · " + team.Name, Width: 720, NoFooter: true,
	}, func() {
		tasks := u.App.TeamTaskList(team.ID, "", 0)
		counts := u.App.TeamTaskCounts(team.ID)
		if len(tasks) == 0 {
			display.Empty(c, display.EmptyProps{
				Icon: lucide.ListChecks(), Title: "还没有任务",
				Description: "在 leader 会话里让 leader 指派任务，或等团队任务接入后自动出现。",
			})
			return
		}
		bits := make([]string, 0, 6)
		for _, key := range []string{"queued", "running", "done", "failed", "canceled", "timeout"} {
			if counts[key] > 0 {
				bits = append(bits, teamTaskStatusLabel(key)+" "+strconv.Itoa(counts[key]))
			}
		}
		mui.Text(c, strings.Join(bits, " · ")).FontSize(11).TextColor(tk.TextSecondary)
		mui.Scroll(c).Height(420).Children(func() {
			mui.Column(c).Gap(4).Children(func() {
				for i := len(tasks) - 1; i >= 0; i-- {
					task := tasks[i]
					botName := "?"
					if b := u.App.BotByID(task.BotID); b != nil {
						botName = b.Name
					}
					label := "#" + strconv.Itoa(task.ID) + " " + task.Title +
						" · " + teamTaskStatusLabel(task.Status) + " · " + botName
					if task.MergeStatus == app.TeamMergeConflict {
						label += " · 冲突"
					}
					btn := action.Button(c, label, action.ButtonProps{Size: theme.Small})
					if btn.Clicked() {
						if task.SessionID != 0 {
							u.App.SelectSession(task.SessionID)
							u.teamBoardUp = false
						}
					}
					if len(task.Conflicts) > 0 {
						mui.Text(c, "冲突："+strings.Join(task.Conflicts, ", ")).
							FontSize(10).TextColor(tk.Error).Margin(0, 4, 0, 2)
					}
					if len(task.OutOfScope) > 0 {
						mui.Text(c, "写集外："+strings.Join(task.OutOfScope, ", ")).
							FontSize(10).TextColor(tk.Warning).Margin(0, 0, 0, 2)
					}
					if task.Result != "" {
						if action.Button(c, "复制结果", action.ButtonProps{Size: theme.Small}).Clicked() {
							c.WriteClipboard(task.Result)
							feedback.ShowToast(c, feedback.ToastProps{Title: "任务结果已复制", Type: feedback.ToastSuccess})
						}
					}
					if task.Status == app.TeamTaskQueued || task.Status == app.TeamTaskRunning {
						if action.Button(c, "取消任务", action.ButtonProps{Size: theme.Small}).Clicked() {
							if _, err := u.App.CancelTeamTaskByUser(team.ID, task.ID); err != nil {
								feedback.ShowToast(c, feedback.ToastProps{Title: "取消失败", Description: err.Error(), Type: feedback.ToastError})
							}
						}
					}
				}
			})
		})
	})
	if ok {
		u.teamBoardUp = false
	}
}

// teamDeleteDialog 也是：确认框淡出，而不是瞬间消失。
func (u *UI) teamDeleteDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	team := u.App.TeamByID(u.teamDeleteID)
	if team == nil {
		u.teamDeleteUp = false
		return
	}
	ok := feedback.Modal(c, &u.teamDeleteUp, feedback.ModalProps{
		Title: "删除项目组？", Width: 460, OkText: "删除", CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(8).Children(func() {
			mui.Text(c, "将删除项目组「"+team.Name+"」以及它名下的任务和会话。").FontSize(12).TextColor(tk.Text)
			mui.Text(c, "机器人、共享工作区和 .ada/team 里的记忆文件会保留。").
				FontSize(11).TextColor(tk.TextSecondary)
		})
	})
	if !ok {
		return
	}
	if err := u.App.DeleteTeam(team.ID); err != nil {
		u.teamDeleteUp = true
		feedback.ShowToast(c, feedback.ToastProps{Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	u.teamDeleteUp = false
	u.teamDeleteID = 0
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "项目组已删除", Description: team.Name, Type: feedback.ToastSuccess,
	})
}

// teamOverviewDialog 与 teamDialog 同理：关闭时仍然调用 Modal，让退场动画播完；
// 从团队页打开「新建组员」时，团队页在下面淡出、表单在上面淡入，而不是直接闪出来。
func (u *UI) teamOverviewDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	team := u.App.TeamByID(u.teamOverviewID)
	if team == nil {
		u.teamOverviewUp = false
		return
	}
	_ = feedback.Modal(c, &u.teamOverviewUp, feedback.ModalProps{
		Title: "团队 · " + team.Name, Width: 760, NoFooter: true,
	}, func() {
		nav.Tabs(c, &u.teamOverviewTab, nav.TabsProps{
			Variant: nav.TabsSquare, Size: theme.Small,
			Items: []nav.TabItem{
				{Label: "概览", Icon: lucide.ListChecks()},
				{Label: "共享记忆", Icon: lucide.MessageSquare()},
				{Label: "任务", Icon: lucide.ListChecks()},
			},
		}, func(i int) { u.teamOverviewPane(c, tk, team, i) })
	})
}

func (u *UI) teamOverviewPane(c *mui.Context, tk *theme.Tokens, team *app.Team, tab int) {
	switch tab {
	case 1:
		info, err := u.App.TeamMemoryList(team.ID, "", 100)
		if err != nil {
			mui.Text(c, err.Error()).FontSize(12).TextColor(tk.Error)
			return
		}
		if len(info.Records) == 0 {
			display.Empty(c, display.EmptyProps{
				Icon: lucide.MessageSquare(), Title: "团队记忆还是空的",
				Description: "让 leader/成员用 team_memory_add 写入项目决策、约定和接口事实。",
			})
			return
		}
		mui.Text(c, "共 "+strconv.Itoa(info.Count)+" 条；这里展示最近 100 条").FontSize(11).TextColor(tk.TextSecondary)
		mui.Scroll(c).Height(380).Children(func() {
			mui.Column(c).Gap(6).Children(func() {
				for _, r := range info.Records {
					mui.Column(c).Gap(2).Padding(8, 10).Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).Children(func() {
						line := r.Text
						if r.Pinned {
							line = "[固定] " + line
						}
						mui.Text(c, line).FontSize(12).TextColor(tk.Text)
						meta := "#" + r.ID + " · " + r.BotName
						if len(r.Tags) > 0 {
							meta += " · " + strings.Join(r.Tags, ", ")
						}
						mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
							mui.Text(c, meta).FontSize(10).TextColor(tk.TextTertiary).Grow(1).Basis(0).MinWidth(0)
							if action.Button(c, "删除", action.ButtonProps{Size: theme.Small}).Clicked() {
								if err := u.App.TeamMemoryForgetByUser(team.ID, r.ID); err != nil {
									feedback.ShowToast(c, feedback.ToastProps{Title: "删除记忆失败", Description: err.Error(), Type: feedback.ToastError})
								} else {
									feedback.ShowToast(c, feedback.ToastProps{Title: "团队记忆已删除", Description: r.ID, Type: feedback.ToastSuccess})
								}
							}
						})
					})
				}
			})
		})
	case 2:
		tasks := u.App.TeamTaskList(team.ID, "", 0)
		counts := u.App.TeamTaskCounts(team.ID)
		if len(tasks) == 0 {
			display.Empty(c, display.EmptyProps{
				Icon: lucide.ListChecks(), Title: "还没有任务",
				Description: "在 leader 会话里让 leader 用 team_assign 指派任务。",
			})
			return
		}
		bits := make([]string, 0, 6)
		for _, key := range []string{"queued", "running", "done", "failed", "canceled", "timeout"} {
			if counts[key] > 0 {
				bits = append(bits, teamTaskStatusLabel(key)+" "+strconv.Itoa(counts[key]))
			}
		}
		mui.Text(c, strings.Join(bits, " · ")).FontSize(11).TextColor(tk.TextSecondary)
		mui.Scroll(c).Height(380).Children(func() {
			mui.Column(c).Gap(4).Children(func() {
				for i := len(tasks) - 1; i >= 0; i-- {
					task := tasks[i]
					botName := "?"
					if b := u.App.BotByID(task.BotID); b != nil {
						botName = b.Name
					}
					label := "#" + strconv.Itoa(task.ID) + " " + task.Title +
						" · " + teamTaskStatusLabel(task.Status) + " · " + botName
					if task.MergeStatus == app.TeamMergeConflict {
						label += " · 冲突"
					}
					if action.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && task.SessionID != 0 {
						u.App.SelectSession(task.SessionID)
						u.teamOverviewUp = false
					}
				}
			})
		})
	default:
		leader := u.App.BotByID(team.LeaderID)
		leaderName := "未指定（第一个组员自动成为 leader）"
		if leader != nil {
			leaderName = leader.Name
		}
		rows := []string{
			"项目目录：" + team.Workspace,
			"组家目录：" + u.App.TeamHome(team.ID),
			"leader：" + leaderName,
			"隔离模式：" + app.IsolationLabel(team.Isolation),
			"共享插件：" + boolLabel(team.SharePlugins),
			"成员数：" + strconv.Itoa(len(team.Members)),
		}
		mui.Column(c).Gap(6).Children(func() {
			for _, line := range rows {
				mui.Text(c, line).FontSize(12).TextColor(tk.Text)
			}
			if len(team.Members) > 0 {
				mui.Row(c).Gap(8).AlignItems(mui.Center).Margin(8, 0, 0, 0).Children(func() {
					mui.Text(c, "成员").FontSize(12).FontWeight(600).TextColor(tk.Text)
					mui.Spacer(c)
					// 空组的「创建组员」在下面的空态里，这里只给已有成员的组补人入口。
					if len(team.Members) < app.MaxTeamMembers {
						if action.Button(c, "创建组员", action.ButtonProps{Size: theme.Small}).Clicked() {
							u.openTeamMemberDialog(c, team)
						}
					}
				})
			}
			if len(team.Members) == 0 {
				display.Empty(c, display.EmptyProps{
					Icon: lucide.Bot(), Title: "还没有组员",
					Description: "先建组、再建组员：创建后的组员自动加入这个项目组，第一个组员会成为 leader。",
					Action: func() {
						if action.Button(c, "创建组员", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
							u.openTeamMemberDialog(c, team)
						}
					},
				})
				return
			}
			for _, m := range team.Members {
				b := u.App.BotByID(m.BotID)
				if b == nil {
					continue
				}
				role := "成员"
				if m.BotID == team.LeaderID {
					role = "leader"
				}
				mui.Text(c, "· "+b.Name+"（"+role+"）"+workspaceSuffix(u.App.EffectiveWorkspace(b))).
					FontSize(11).TextColor(tk.TextSecondary)
			}
			if len(team.Members) >= app.MaxTeamMembers {
				mui.Text(c, "成员已达上限 "+strconv.Itoa(app.MaxTeamMembers)+" 个；先把不用的成员移出再加。").
					FontSize(11).TextColor(tk.TextTertiary)
			}
		})
	}
}

func boolLabel(v bool) string {
	if v {
		return "开启"
	}
	return "关闭"
}

func workspaceSuffix(ws string) string {
	if ws == "" {
		return ""
	}
	return " · " + compactPath(ws)
}

func (u *UI) taskLockedBar(c *mui.Context, s *app.Session, tk *theme.Tokens) {
	mui.Column(c).Shrink(0).Padding(12, 16, 14, 16).AlignItems(mui.Center).Children(func() {
		mui.Row(c).Width(conversationWidth).MaxWidthPercent(100).Gap(8).AlignItems(mui.Center).
			Padding(10, 12).Radius(tk.BorderRadius).Background(tk.FillSecondary).Children(func() {
			mui.Icon(c, lucide.ListChecks()).FontSize(15).TextColor(tk.TextSecondary)
			mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				display.Text(c, "托管任务会话", display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
				display.Text(c, "由项目组创建，只读；在任务板里查看结果或让 leader 处理", display.TextProps{
					Type: display.TextSecondary, FontSize: 11,
				}).SingleLine()
			})
			if s.TeamID != 0 {
				if action.Button(c, "任务板", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.teamBoardID = s.TeamID
					u.teamBoardUp = true
				}
			}
		})
	})
}

func teamTaskStatusLabel(status string) string {
	switch status {
	case app.TeamTaskQueued:
		return "排队"
	case app.TeamTaskRunning:
		return "进行中"
	case app.TeamTaskDone:
		return "完成"
	case app.TeamTaskFailed:
		return "失败"
	case app.TeamTaskCanceled:
		return "取消"
	case app.TeamTaskTimeout:
		return "超时"
	default:
		return status
	}
}

func (u *UI) pickTeamWorkspace() {
	if u.teamDirPicking {
		return
	}
	u.teamDirPicking = true
	pick := u.pickTeamDir
	if pick == nil {
		pick = pickFolder
	}
	apply := func(dir string, err error) {
		u.teamDirPicking = false
		if err == nil && dir != "" {
			u.teamDraftWS = dir
		}
	}
	dispatch := u.dispatch
	if dispatch == nil {
		dir, err := pick()
		apply(dir, err)
		return
	}
	go func() {
		dir, err := pick()
		dispatch(func() { apply(dir, err) })
	}()
}

// pickTeamHome 选「项目组路径」:目录必须已存在;取消时不动草稿。
func (u *UI) pickTeamHome() {
	if u.teamHomePicking {
		return
	}
	u.teamHomePicking = true
	pick := u.pickTeamDir
	if pick == nil {
		pick = pickFolder
	}
	apply := func(dir string, err error) {
		u.teamHomePicking = false
		if err == nil && strings.TrimSpace(dir) != "" {
			u.teamDraftHome = dir
		}
		if err != nil {
			u.teamErr = err.Error()
		}
	}
	if u.dispatch == nil {
		dir, err := pick()
		apply(dir, err)
		return
	}
	go func() {
		dir, err := pick()
		u.dispatch(func() { apply(dir, err) })
	}()
}
