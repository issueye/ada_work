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
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// orchView 是 UI 侧的编排视图:一份编排以 leader 机器人为键,Name 取 leader
// 名字。表面层(组树/文案)批2 再清,这里先把数据面接到新模型。
type orchView struct {
	ID           int // leader botId
	Name         string
	LeaderID     int
	Members      []app.OrchMember
	Workspace    string
	Isolation    string
	SharePlugins bool
	CopyExclude  []string
	orch         *app.Orchestration
}

func (v *orchView) HasMember(botID int) bool { return v != nil && v.orch.HasMember(botID) }
func (v *orchView) MemberIDs() []int {
	if v == nil {
		return nil
	}
	return v.orch.MemberIDs()
}
func (v *orchView) CopyGitignoreEnabled() bool {
	return v != nil && v.orch.CopyGitignoreEnabled()
}

// orchViewOf 按 leader id 取编排视图;没有编排返回 nil。
func (u *UI) orchViewOf(leaderID int) *orchView {
	o := u.App.OrchestrationOf(leaderID)
	if o == nil {
		return nil
	}
	v := &orchView{ID: leaderID, LeaderID: leaderID, Members: o.Members,
		Workspace: o.Workspace, Isolation: o.Isolation, SharePlugins: o.SharePlugins,
		CopyExclude: o.CopyExclude, orch: o}
	if leader := u.App.BotByID(leaderID); leader != nil {
		v.Name = leader.Name
	}
	return v
}

// orchViews 列出全部编排(按 leader 机器人顺序)。
func (u *UI) orchViews() []*orchView {
	var out []*orchView
	for _, b := range u.App.Bots {
		if b != nil && b.Orchestration != nil {
			out = append(out, u.orchViewOf(b.ID))
		}
	}
	return out
}

// teamSection 是侧栏顶部的编排列表(以 leader 为行)。新建项目组已并入顶部的可切换新建按钮,
// 这里只保留说明与列表本身。
func (u *UI) teamSection(c *mui.Context) {
	tk := theme.TokensOf(c)
	if strings.TrimSpace(u.query) != "" {
		return
	}
	mui.Column(c).Gap(spaceXS).Children(func() {
		// 有「未分组」段时全局收起跟着更下面的那个标题；否则留在「项目组」
		// 标题右侧，保证列表区始终只有一个「全部收起」入口。
		u.sectionLabel(c, tk, "编排", !u.hasUngroupedSection())
		active := 0
		if s := u.App.Current(); s != nil && s.TaskID != 0 {
			for _, task := range u.App.Tasks {
				if task != nil && task.ID == s.TaskID {
					active = task.LeaderID
				}
			}
		}
		for _, t := range u.orchViews() {
			if t == nil {
				continue
			}
			u.teamRow(c, tk, t, active == t.ID)
			// 组员机器人画在项目组下面:侧栏只有一棵树,组里的机器人才看得出归属。
			u.orchMembers(c, tk, t)
		}
	})
}

// teamMemberIndent 是组员机器人相对项目组行的缩进;会话再在它下面深 30。
const teamMemberIndent = 20

// orchMembers 把项目组的组员机器人(连同各自的会话)缩进画在组下面。
//
// 默认展开:组里有哪些机器人本来就该一眼看到。收起只在该组行右侧的
// 折叠按钮按下后生效,状态记在 u.teamCollapsed(只活到这次运行)。
func (u *UI) orchMembers(c *mui.Context, tk *theme.Tokens, t *orchView) {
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

func (u *UI) teamRow(c *mui.Context, tk *theme.Tokens, t *orchView, active bool) {
	row := mui.ButtonBase(c).Label(t.Name).Row().Gap(spaceLG).AlignItems(mui.Center).
		Height(32).PaddingX(spaceLG).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).
		AlignSelf(mui.Stretch)
	bg := mui.Transparent
	if active {
		bg = tk.PrimaryBg
	}
	if row.Hovered() {
		if active {
			bg = tk.PrimaryBgHover
		} else {
			bg = tk.PrimaryFillQuaternary
		}
	}
	row.Background(bg)
	hasMembers := len(t.Members) > 0
	collapsed := u.teamCollapsed[t.ID]
	var chev mui.Element
	row.Children(func() {
		mui.Box(c).Shrink(0).Size(22, 22).Radius(tk.BorderRadiusSM).Background(design.AccentSurface(tk)).
			Center().Children(func() {
			mui.Icon(c, lucide.Bot()).FontSize(14).TextColor(tk.PrimaryText)
		})
		mui.Text(c, t.Name).FontSize(13).FontWeight(500).TextColor(tk.Text).SingleLine().
			Grow(1).Basis(0).MinWidth(0)
		kit.Text(c, strconv.Itoa(len(t.Members))+" 人", display.TextProps{
			Type: display.TextSecondary, FontSize: fontCaption,
		})
		// 折叠按钮与机器人行的「收起会话」同形:行本身打开团队汇总，不是 leader 会话。
		if hasMembers {
			label := "收起组员"
			icon := lucide.ChevronDown()
			if collapsed {
				label, icon = "展开组员", lucide.ChevronRight()
			}
			chev = mui.ButtonBase(c).Label(label).Size(22, 22).Shrink(0).Center().
				Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer)
			if chev.Hovered() {
				chev.Background(tk.PrimaryFillQuaternary)
			}
			chev.Children(func() {
				mui.Icon(c, icon).FontSize(14).TextColor(tk.TextTertiary)
			})
		}
	})
	chosen := kit.ContextMenu(c, row, overlay.DropdownMenuProps{Items: []overlay.MenuItem{
		{Key: "overview", Label: "编排概览", Icon: lucide.ListChecks()},
		{Key: "board", Label: "任务板", Icon: lucide.ListChecks()},
		{Key: "member", Label: "创建成员", Icon: lucide.Plus()},
		{Key: "chat", Label: "打开 leader 会话", Icon: lucide.MessageSquare()},
		{Key: "edit", Label: "编辑编排", Icon: lucide.Pencil()},
		{Divider: true},
		{Key: "delete", Label: "删除编排", Icon: lucide.Trash2(), Danger: true},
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
		u.openOrchMemberDialog(c, t)
		return
	case "chat":
		u.openTeamLeaderChat(t)
		return
	case "edit":
		u.openTeamEdit(t)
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
		// 点项目组先看汇总，不直接跳进 leader 会话；汇总页里保留进入对话的入口。
		u.openTeamOverview(t.ID)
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

// openTeamOverview 打开主区的团队汇总界面;点击项目组行、右键「团队概览」都走这里。
// 它和记忆、插件列表一样占用右侧主区而不是弹窗;侧栏保持可用。
// 空组也在这里「创建组员」；有 leader 时页头提供「打开 leader 会话」入口。
func (u *UI) openTeamOverview(teamID int) {
	u.teamOverviewID = teamID
	u.teamOverviewTab = 0
	u.teamOverviewPage = true
	// 同一块主区一次只画一页:从其它宿主页切过来时先收掉它们，返回对话时才不会
	// 又落在一个被盖住的旧页面里。
	u.memoryPage = false
	u.pluginListPage = false
	u.settingsPageOpen = false
	u.providerPageOpen = false
	if u.Plugins != nil {
		u.Plugins.ClosePage()
	}
}

// openTeamLeaderChat 打开 leader 会话。
func (u *UI) openTeamLeaderChat(t *orchView) {
	if t == nil {
		return
	}
	u.teamOverviewPage = false
	u.App.OpenLeaderChat(t.ID)
}

func (u *UI) openTeamDialog(c *mui.Context) {
	u.teamDraftWS = ""
	u.teamEditID = 0
	u.teamDraftLeader = 0
	u.teamDraftMembers = map[int]bool{}
	// 默认 leader 用第一个还没有编排的机器人;没有可用机器人时保存会报错提示先建机器人。
	for _, b := range u.App.Bots {
		if b != nil && b.Orchestration == nil {
			u.teamDraftLeader = b.ID
			break
		}
	}
	if leader := u.App.BotByID(u.teamDraftLeader); leader != nil {
		u.teamDraftWS = leader.Workspace
	} else {
		u.teamDraftWS = u.App.Workspace
	}
	if u.teamDraftLeader != 0 {
		u.teamDraftMembers[u.teamDraftLeader] = true
	}
	u.teamSharePlugins = true
	u.teamDraftIsolation = app.IsolationCopy
	u.teamDraftCopyExclude = ""
	u.teamDraftUseGitignore = true
	u.teamErr = ""
	u.teamUp = true
}

func (u *UI) openTeamEdit(team *orchView) {
	if team == nil {
		return
	}
	u.teamEditID = team.ID
	u.teamDraftWS = team.Workspace
	u.teamDraftLeader = team.LeaderID
	u.teamDraftMembers = map[int]bool{}
	for _, m := range team.Members {
		u.teamDraftMembers[m.BotID] = true
	}
	u.teamSharePlugins = team.SharePlugins
	// 存量数据里可能存着还没实现的 worktree:下拉里没有它,草稿退回 copy,
	// 对话框里给一句提示,保存后才真正改过来。
	u.teamDraftIsolation = team.Isolation
	if u.teamDraftIsolation != app.IsolationShared {
		u.teamDraftIsolation = app.IsolationCopy
	}
	u.teamDraftCopyExclude = strings.Join(team.CopyExclude, "\n")
	u.teamDraftUseGitignore = team.CopyGitignoreEnabled()
	u.teamErr = ""
	u.teamUp = true
}

// teamDialog 是新建/编辑编排的对话框:选 leader 机器人、基准工作区、名单成员、
// 隔离与共享插件。leader 本人就是编排的键,编辑时不能换 leader(换 leader 等于
// 给另一个机器人建编排)。不再在关闭时提前返回:Modal 要靠每帧调用播完退场动画。
func (u *UI) teamDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	title, okText := "新建编排", "创建"
	if u.teamEditID != 0 {
		title, okText = "编辑编排", "保存"
	}
	ok := kit.Modal(c, &u.teamUp, feedback.ModalProps{
		Title: title, Width: formDialogWidth, OkText: okText, CancelText: "取消",
	}, func() {
		mui.Column(c).Children(func() {
			if u.teamEditID == 0 {
				settingsFieldRowSized(c, "leader", "编排落在 leader 机器人身上;它自动在名单首位。已有编排的机器人不能再当 leader。", true, spaceXL, func() {
					leader := strconv.Itoa(u.teamDraftLeader)
					options := make([]field.SelectOption, 0, len(u.App.Bots))
					for _, b := range u.App.Bots {
						if b == nil || b.Orchestration != nil {
							continue
						}
						options = append(options, field.SelectOption{Value: strconv.Itoa(b.ID), Label: b.Name})
					}
					kit.Select(c, &leader, field.SelectProps{
						Variant: field.InputOutlined, Options: options, Placeholder: "选择 leader 机器人",
					}).Label("leader")
					if id, err := strconv.Atoi(leader); err == nil && id != 0 && id != u.teamDraftLeader {
						u.teamDraftLeader = id
						if u.teamDraftMembers == nil {
							u.teamDraftMembers = map[int]bool{}
						}
						u.teamDraftMembers[id] = true
						if b := u.App.BotByID(id); b != nil && strings.TrimSpace(u.teamDraftWS) == "" {
							u.teamDraftWS = b.Workspace
						}
					}
				})
			}
			settingsFieldRowSized(c, "成员", "名单成员可被多个 leader 引用;leader 自动加入。", false, spaceXL, func() {
				if u.teamDraftMembers == nil {
					u.teamDraftMembers = map[int]bool{}
				}
				mui.Row(c).Wrap().Gap(spaceMD).AlignItems(mui.Center).Children(func() {
					for _, b := range u.App.Bots {
						if b == nil || b.ID == u.teamDraftLeader {
							continue
						}
						label := b.Name
						if u.teamDraftMembers[b.ID] {
							label = "✓ " + label
						}
						if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
							u.teamDraftMembers[b.ID] = !u.teamDraftMembers[b.ID]
						}
					}
				})
			})
			if u.teamDraftIsolation != app.IsolationShared {
				u.teamDraftIsolation = app.IsolationCopy
			}
			settingsFieldRowSized(c, "隔离模式", teamIsolationHint(u.teamDraftIsolation), false, spaceXL, func() {
				kit.Select(c, &u.teamDraftIsolation, field.SelectProps{
					Variant: field.InputOutlined,
					Options: []field.SelectOption{
						{Value: app.IsolationCopy, Label: "项目副本（copy）"},
						{Value: app.IsolationShared, Label: "共享工作区（shared）"},
					},
				}).Label("隔离模式")
				if o := u.App.OrchestrationOf(u.teamEditID); o != nil && o.Isolation == app.IsolationWorktree {
					mui.Text(c, "这份编排存的是尚未实现的 worktree 隔离，任务不会派发；选一种模式并保存即可恢复。").
						FontSize(fontCaption).TextColor(tk.Warning)
				}
			})
			settingsFieldRowSized(c, "基准工作区", "任务在这里执行(copy 任务在它的副本里);成员常驻进程仍用各自的工作区。", false, spaceXL, func() {
				mui.Row(c).FillWidth().Gap(spaceMD).AlignItems(mui.Center).Children(func() {
					mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						kit.Input(c, &u.teamDraftWS, field.InputProps{
							Variant: field.InputOutlined, Placeholder: "选择项目文件夹",
						}).Label("基准工作区")
					})
					label := "选择基准工作区"
					if u.teamDirPicking {
						label = "选择中…"
					}
					if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && !u.teamDirPicking {
						u.pickTeamWorkspace()
					}
				})
			})
			settingsFieldRowSized(c, "副本排除", "按 .gitignore 排除：开启时被 .gitignore 忽略的未跟踪文件不进副本（已跟踪文件和 .env 仍会进）。", false, spaceXL, func() {
				settingControlEnd(c, func() {
					components.Switch(c, &u.teamDraftUseGitignore, "按 .gitignore 排除", components.SwitchOptions{HideLabel: true})
				})
			})
			settingsFieldRowSized(c, "排除规则", "一行一条，如 coverage、packages/*/dist；! 开头重新包含。最多 64 条，.git/node_modules 等硬排除改不了。", false, spaceXL, func() {
				kit.TextArea(c, &u.teamDraftCopyExclude, field.TextAreaProps{
					Variant: field.InputOutlined, Placeholder: "例如：coverage\npackages/*/dist",
					MinRows: 3, MaxRows: 6,
				}).Label("副本排除规则")
			})
			settingsFieldRowSized(c, "共享插件", "默认开启：任务进程装载编排共享插件目录；关闭后各自只用自己的插件。", false, spaceXL, func() {
				settingControlEnd(c, func() {
					components.Switch(c, &u.teamSharePlugins, "共享插件", components.SwitchOptions{HideLabel: true})
				})
			})
			if u.teamErr != "" {
				mui.Text(c, u.teamErr).FontSize(fontCaption).TextColor(tk.Error).Padding(spaceSM, 0)
			}
		})
	})
	if !ok {
		return
	}
	u.teamErr = ""
	leaderID := u.teamDraftLeader
	if u.teamEditID != 0 {
		leaderID = u.teamEditID
	}
	if leaderID == 0 {
		u.teamErr = "先选一个 leader 机器人(没有可用机器人时先添加机器人)"
		u.teamUp = true
		c.Invalidate()
		return
	}
	if u.teamDraftMembers == nil {
		u.teamDraftMembers = map[int]bool{}
	}
	u.teamDraftMembers[leaderID] = true
	members := make([]int, 0, len(u.teamDraftMembers))
	for _, b := range u.App.Bots {
		if b != nil && u.teamDraftMembers[b.ID] {
			members = append(members, b.ID)
		}
	}
	share := u.teamSharePlugins
	useGitignore := u.teamDraftUseGitignore
	apply := func(c *mui.Context) {
		_, err := u.App.SetOrchestration(leaderID, app.OrchInput{
			Workspace: strings.TrimSpace(u.teamDraftWS), Members: members,
			SharePlugins: &share, Isolation: u.teamDraftIsolation,
			CopyExclude: parseBotTaskCopyExcludeDraft(u.teamDraftCopyExclude), CopyExcludeSet: true,
			CopyUseGitignore: &useGitignore,
		})
		if err != nil {
			u.teamErr = err.Error()
			u.teamUp = true
			c.Invalidate()
			return
		}
		created := u.teamEditID == 0
		u.teamUp = false
		u.teamEditID = 0
		leaderName := ""
		if b := u.App.BotByID(leaderID); b != nil {
			leaderName = b.Name
		}
		if created {
			u.App.OpenLeaderChat(leaderID)
			feedback.ShowToast(c, feedback.ToastProps{Title: "编排已创建", Description: leaderName, Type: feedback.ToastSuccess})
		} else {
			feedback.ShowToast(c, feedback.ToastProps{Title: "编排已更新", Description: leaderName, Type: feedback.ToastSuccess})
		}
	}
	// 编辑时移出有在途任务的成员会取消其任务:先问一句(见 teamRemoveDialog)。
	if u.teamEditID != 0 {
		if team := u.orchViewOf(u.teamEditID); team != nil {
			var busy []string
			for _, id := range team.MemberIDs() {
				if u.teamDraftMembers[id] || u.App.ActiveTaskCount(id) == 0 {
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
		}
	}
	apply(c)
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
	case app.IsolationShared:
		return "任务在独立进程里直接改基准目录，改动当场生效，没有副本和合并这一步；同成员的 shared 任务串行。"
	default:
		return "每个任务在项目副本里执行，结束后按基线应用回基准目录；和基准冲突的改动记为冲突，不动源文件。"
	}
}

// parseBotTaskCopyExcludeDraft 把多行草稿拆成规则列表:空行丢弃,
// 其余原样交给 app 校验(超限/绝对路径等错误在对话框里显示)。
func parseBotTaskCopyExcludeDraft(draft string) []string {
	var out []string
	for _, line := range strings.Split(draft, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// teamRemoveDialog 确认「要移出的成员手上还有在途任务」:移出会取消这些任务。
// 点「移出」才执行排队的保存动作;取消则回到编辑对话框,草稿还在。
//
// 和 teamDeleteDialog 一样在关闭后继续调用,让确认框淡出而不是瞬间消失。
func (u *UI) teamRemoveDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	wasOpen := u.teamRemoveUp
	if u.teamRemoveApply == nil || u.App.OrchestrationOf(u.teamRemoveID) == nil {
		u.teamRemoveUp = false
	}
	ok := kit.Modal(c, &u.teamRemoveUp, feedback.ModalProps{
		Title: "移出有在途任务的成员？", Width: 480, OkText: "移出", CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(spaceLG).Children(func() {
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Text(c, strings.Join(u.teamRemoveNames, "、")+" 手上还有排队或进行中的任务。").FontSize(12).TextColor(tk.Text)
				hintTip(c, tk, "移出名单会立即取消这个 leader 名下的任务并停掉任务进程；已经写进基准目录的改动不会回滚。")
			})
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
	team := u.orchViewOf(u.teamBoardID)
	if team == nil {
		u.teamBoardUp = false
		return
	}
	ok := kit.Modal(c, &u.teamBoardUp, feedback.ModalProps{
		Title: "任务板 · " + team.Name, Width: 760, NoFooter: true,
	}, func() {
		u.botTaskBoard(c, team, 500)
	})
	if ok {
		u.teamBoardUp = false
	}
}

// teamDeleteDialog 也是：确认框淡出，而不是瞬间消失。
func (u *UI) teamDeleteDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	team := u.orchViewOf(u.teamDeleteID)
	if team == nil {
		u.teamDeleteUp = false
		return
	}
	ok := kit.Modal(c, &u.teamDeleteUp, feedback.ModalProps{
		Title: "删除编排？", Width: 460, OkText: "删除", CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(spaceLG).Children(func() {
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Text(c, "将删除「"+team.Name+"」的编排以及它名下的任务和任务会话。").FontSize(12).TextColor(tk.Text)
				hintTip(c, tk, "机器人本身与基准工作区保留；共享记忆(leader 作用域)会一并清除。")
			})
		})
	})
	if !ok {
		return
	}
	if err := u.App.DeleteOrchestration(team.ID); err != nil {
		u.teamDeleteUp = true
		feedback.ShowToast(c, feedback.ToastProps{Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	u.teamDeleteUp = false
	u.teamDeleteID = 0
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "编排已删除", Description: team.Name, Type: feedback.ToastSuccess,
	})
}

// teamOverviewPageView 把团队汇总画在主区右侧;它不是弹窗，因此不盖住侧栏，
// 也不会挡住聊天里的弹窗层级。页面自己在页头提供「返回对话」。
func (u *UI) teamOverviewPageView(c *mui.Context, tk *theme.Tokens) {
	// 删除项目组等操作可能在页面打开期间把它移走:回到对话，不画空白页。
	team := u.orchViewOf(u.teamOverviewID)
	if team == nil {
		u.teamOverviewPage = false
		u.chatPanel(c)
		return
	}
	// 团队汇总和主对话、page 插槽一样走统一的主区卡片外框。
	u.pageFrame(c, tk, func() {
		u.pageHeader(c, tk, pageHeaderSpec{
			Icon:  lucide.ListChecks(),
			Title: "编排概览 · " + team.Name,
			Actions: func() {
				if team.LeaderID != 0 {
					if kit.Button(c, "打开 leader 会话", action.ButtonProps{Size: theme.Small}).Clicked() {
						u.teamOverviewPage = false
						u.openTeamLeaderChat(team)
					}
				}
				if kit.BackButton(c, "返回对话").Clicked() {
					u.teamOverviewPage = false
				}
			},
		})
		mui.Column(c).Shrink(0).Padding(space2XL, 0, space2XL, spaceLG).Children(func() {
			// 只画页签条；内容在下方唯一的 Scroll 里，选中下标由 Onevra Tabs 绑定。
			onevraPageTabs(c, &u.teamOverviewTab, "编排概览分类",
				[]*mui.SVG{
					lucide.ListChecks(), lucide.MessageSquare(), lucide.ListChecks(),
				},
				[]string{"概览", "共享记忆", "任务"})
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Padding(space2XL, spaceXL, space2XL, space2XL).Children(func() {
				u.teamOverviewPane(c, tk, team, u.teamOverviewTab, 0)
			})
		})
	})
}

// teamOverviewPane 画当前标签页的内容。scrollHeight > 0 时内容自己滚(任务板弹窗
// 沿用旧形态);主区的团队汇总传 0，由页面外层唯一一个 Scroll 滚动，避免嵌套滚动。
func (u *UI) teamOverviewPane(c *mui.Context, tk *theme.Tokens, team *orchView, tab int, scrollHeight float32) {
	switch tab {
	case 1:
		records, count, err := u.App.Memory().List("leader:"+strconv.Itoa(team.ID), 100, 0)
		if err != nil {
			mui.Text(c, err.Error()).FontSize(12).TextColor(tk.Error)
			return
		}
		if len(records) == 0 {
			emptyState(c, emptyStateProps{
				Icon: lucide.MessageSquare(), Title: "共享记忆还是空的",
				Description: "leader 或成员用 memory_write(scope=\"leader\") 记下的决定、约定与接口事实，会展示在这里。",
			})
			return
		}
		mui.Text(c, "共 "+strconv.Itoa(count)+" 条 · 显示最近 100 条").FontSize(fontCaption).TextColor(tk.TextSecondary)
		draw := func() {
			mui.Column(c).Gap(spaceMD).Children(func() {
				for _, r := range records {
					mui.Column(c).Gap(spaceLG).Padding(spaceXL, space2XL).Radius(tk.BorderRadiusLG).
						Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
						body := mui.Text(c, r.Text).FontSize(fontLabel).LineHeight(1.6).TextColor(tk.Text)
						key := strconv.Itoa(team.ID) + ":" + r.ID
						expanded := u.teamMemoryExpanded[key]
						long := len([]rune(r.Text)) > 160 || strings.Count(r.Text, "\n") >= 4
						if long && !expanded {
							body.MaxLines(4)
						}
						if long {
							label := "展开全文"
							if expanded {
								label = "收起全文"
							}
							toggle := kit.Button(c, label, action.ButtonProps{Size: theme.Small, Variant: action.Text}).AlignSelf(mui.Start)
							if toggle.Clicked() {
								if u.teamMemoryExpanded == nil {
									u.teamMemoryExpanded = map[string]bool{}
								}
								u.teamMemoryExpanded[key] = !expanded
								c.Invalidate()
							}
						}
						meta := "#" + r.ID
						if author := r.Meta["botId"]; author != "" {
							if b := u.App.BotByID(atoiOrZero(author)); b != nil {
								meta += " · " + b.Name
							}
						}
						if len(r.Tags) > 0 {
							meta += " · " + strings.Join(r.Tags, " · ")
						}
						mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
							mui.Text(c, meta).FontSize(fontCaption).TextColor(tk.TextTertiary).Grow(1).Basis(0).MinWidth(0)
							if kit.Button(c, "删除", action.ButtonProps{Size: theme.Small}).Clicked() {
								if _, err := u.App.Memory().Forget(r.ID); err != nil {
									feedback.ShowToast(c, feedback.ToastProps{Title: "删除记忆失败", Description: err.Error(), Type: feedback.ToastError})
								} else {
									feedback.ShowToast(c, feedback.ToastProps{Title: "共享记忆已删除", Description: r.ID, Type: feedback.ToastSuccess})
								}
							}
						})
					})
				}
			})
		}
		if scrollHeight > 0 {
			mui.Scroll(c).Height(scrollHeight).Children(draw)
		} else {
			draw()
		}
	case 2:
		u.botTaskBoard(c, team, scrollHeight)
	default:
		leader := u.App.BotByID(team.LeaderID)
		leaderName := ""
		if leader != nil {
			leaderName = leader.Name
		}
		rows := []string{
			"基准工作区：" + team.Workspace,
			"编排目录：" + u.App.OrchHome(team.ID),
			"leader：" + leaderName,
			"隔离模式：" + app.IsolationLabel(team.Isolation),
			"共享插件：" + boolLabel(team.SharePlugins),
			"成员数：" + strconv.Itoa(len(team.Members)),
		}
		mui.Column(c).Gap(space2XL).Children(func() {
			// 概览信息收进一张暖色描边卡片:每行前用赤陶小圆点作视觉锚,
			// 文案本身保持不变(路径等长文本仍在一行里完整呈现)。
			mui.Column(c).Gap(design.SpaceXL).Padding(design.Space20).Radius(design.RadiusCard).
				Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
				for _, line := range rows {
					mui.Row(c).Gap(design.Space10).AlignItems(mui.Start).Children(func() {
						mui.Box(c).Size(5, 5).Shrink(0).Radius(2.5).Margin(design.SpaceLG, 0, 0, 0).Background(tk.Primary)
						mui.Text(c, line).FontSize(fontLabel).LineHeight(1.5).TextColor(tk.Text)
					})
				}
			})
			if len(team.Members) == 0 {
				emptyState(c, emptyStateProps{
					Icon: lucide.Bot(), Title: "名单里只有 leader",
					Description: "创建成员会把新机器人加进名单；已有机器人可在「编辑编排」里勾选加入。",
					Action: func() {
						if kit.Button(c, "创建成员", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
							u.openOrchMemberDialog(c, team)
						}
					},
				})
				return
			}
			memberCard := mui.Column(c).Gap(design.SpaceXL).Padding(design.Space20).Radius(design.RadiusCard).
				Background(tk.BgContainer).Border(1, tk.BorderSecondary)
			memberCard.Children(func() {
				mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
					mui.Icon(c, lucide.Users()).FontSize(15).TextColor(tk.PrimaryText)
					mui.Text(c, "成员").FontSize(fontLabel).FontWeight(600).TextColor(tk.Text)
					mui.Spacer(c)
					// 空组的「创建组员」在下面的空态里，这里只给已有成员的组补人入口。
					if len(team.Members) < app.MaxOrchMembers {
						if kit.Button(c, "创建成员", action.ButtonProps{Size: theme.Small}).Clicked() {
							u.openOrchMemberDialog(c, team)
						}
					}
				})
				for _, m := range team.Members {
					b := u.App.BotByID(m.BotID)
					if b == nil {
						continue
					}
					role := "成员"
					if m.BotID == team.LeaderID {
						role = "leader"
					}
					mui.Row(c).Gap(design.SpaceLG).AlignItems(mui.Center).Children(func() {
						tonedIcon(c, tk, botGlyphSVG(b.Icon), 24)
						mui.Text(c, "· "+b.Name+"（"+role+"）"+workspaceSuffix(u.App.EffectiveWorkspace(b))).
							FontSize(fontLabel).TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
					})
				}
			})
			if len(team.Members) >= app.MaxOrchMembers {
				mui.Text(c, "成员已达上限 "+strconv.Itoa(app.MaxOrchMembers)+" 个；先把不用的成员移出再加。").
					FontSize(fontCaption).TextColor(tk.TextTertiary)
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
	mui.Column(c).Shrink(0).Padding(spaceXL, space2XL, space2XL, space2XL).AlignItems(mui.Center).Children(func() {
		mui.Row(c).Width(conversationWidth).MaxWidthPercent(100).Gap(spaceLG).AlignItems(mui.Center).
			Padding(space10, spaceXL).Radius(tk.BorderRadius).Background(tk.PrimaryBg).Children(func() {
			mui.Icon(c, lucide.ListChecks()).FontSize(15).TextColor(tk.PrimaryText)
			mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				kit.Text(c, "托管任务会话", display.TextProps{FontSize: 12, Strong: true})
				kit.Text(c, "由编排任务创建，只读；在任务板里查看结果或让 leader 处理", display.TextProps{
					Type: display.TextSecondary, FontSize: fontCaption,
				}).SingleLine()
			})
			if leaderID := u.sessionLeaderID(s); leaderID != 0 {
				if kit.Button(c, "任务板", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.teamBoardID = leaderID
					u.teamBoardUp = true
				}
			}
		})
	})
}

func botTaskStatusLabel(status string) string {
	switch status {
	case app.BotTaskQueued:
		return "排队"
	case app.BotTaskRunning:
		return "进行中"
	case app.BotTaskDone:
		return "完成"
	case app.BotTaskFailed:
		return "失败"
	case app.BotTaskCanceled:
		return "取消"
	case app.BotTaskTimeout:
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

func atoiOrZero(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// sessionLeaderID 返回会话对应的 leader:任务会话看任务的 leader;
// leader 自己会话看自己;成员只在一个名单时看那个 leader。否则 0。
func (u *UI) sessionLeaderID(s *app.Session) int {
	if s == nil {
		return 0
	}
	if s.TaskID != 0 {
		for _, task := range u.App.Tasks {
			if task != nil && task.ID == s.TaskID {
				return task.LeaderID
			}
		}
		return 0
	}
	if u.App.OrchestrationOf(s.BotID) != nil {
		return s.BotID
	}
	if leaders := u.App.LeadersOf(s.BotID); len(leaders) == 1 {
		return leaders[0]
	}
	return 0
}
