package ui

// 协作页真保留式内容(批 E 第二轮):pageFrame 壳仍 mui,页头/
// 页签/名单表单/任务板全部走快照+For。草稿仍归宿主 collabDraft*
// 字段(跨帧保留、保存才写编排),输入草稿信号写回宿主;外部改值
// (选文件夹/换 leader 重装草稿)经 Watch 同步进草稿,不覆盖正在
// 打的字。移出/删除确认弹窗随 dialogs 批迁,本页只触发。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type collabSnapshot struct {
	LeaderID   int
	LeaderName string
	Tab        int
	HasView    bool
	SaveLabel  string

	// 名单页
	Intro         string
	Members       []collabMemberItem
	MemberCount   int
	CanCreate     bool
	FullNote      string
	SummaryLine   string
	DraftMembers  []collabDraftItem
	Isolation     string
	IsolationHint string
	WorktreeWarn  bool
	DraftWS       string
	DirPicking    bool
	UseGitignore  bool
	CopyExclude   string
	SharePlugins  bool
	Err           string

	// 任务板
	BoardEmptyTitle string
	BoardEmptyDesc  string
	Groups          []collabGroup
}

type collabMemberItem struct {
	BotID int
	Icon  string
	Line  string
}

type collabDraftItem struct {
	BotID    int
	Label    string
	Selected bool
}

type collabGroup struct {
	Status string
	Label  string
	Tone   rkit.TagTone
	Count  int
	Tasks  []collabTaskItem
}

type collabTaskItem struct {
	ID             int
	Title          string
	Conflict       bool
	BotName        string
	BotIcon        string
	BotColor       string
	HasBot         bool
	ReadOnly       bool
	Copy           bool
	Elapsed        string
	Result         string
	CanCancel      bool
	SessionID      int
	Preview        string
	Error          string
	MergeApplied   bool
	Changed        string
	MergeConflicts string
	ResolveLabel   string
	Expanded       bool
	ResolveRows    []collabResolveRow
}

type collabResolveRow struct {
	Path   string
	Status string
	Tone   rkit.TagTone
	Text   string
}

type collabBridge struct {
	*rkit.Bridge[collabSnapshot]
	muiCtx    *mui.Context
	rowBuilds int
}

func (u *UI) collabBridge() *collabBridge {
	if u.collabRetained == nil {
		u.collabRetained = &collabBridge{Bridge: rkit.NewBridge[collabSnapshot]()}
	}
	return u.collabRetained
}

// collabContentPush 帧内折算快照推桥(挂载见 collabMount)。
func (u *UI) collabContentPush(c *mui.Context, tk *theme.Tokens, leader *app.Bot, view *orchView) {
	br := u.collabBridge()
	br.muiCtx = c
	br.Push(u.collabSnapshotOf(leader, view), tk)
}

// collabMount 挂协作页 retained 子树(pageFrame 壳内)。
func (u *UI) collabMount() {
	br := u.collabBridge()
	br.Builds++
	br.view(u)
}

func (u *UI) collabSnapshotOf(leader *app.Bot, view *orchView) *collabSnapshot {
	snap := &collabSnapshot{
		LeaderID: leader.ID, LeaderName: leader.Name, Tab: u.collabTab,
		HasView: view != nil, SaveLabel: "保存",
		Isolation: u.collabDraftIsolation, DraftWS: u.collabDraftWS,
		DirPicking: u.collabDirPicking, UseGitignore: u.collabDraftUseGitignore,
		CopyExclude: u.collabDraftCopyExclude, SharePlugins: u.collabSharePlugins,
		Err: u.collabErr,
	}
	if view == nil {
		snap.SaveLabel = "开启协作"
		snap.Intro = leader.Name + " 还没有开启协作。开启后它就是 leader：可以把任务派给名单成员，成员可同时在多个 leader 的名单里。"
	} else {
		snap.MemberCount = len(view.Members)
		snap.CanCreate = len(view.Members) < app.MaxOrchMembers
		if !snap.CanCreate {
			snap.FullNote = "成员已达上限 " + strconv.Itoa(app.MaxOrchMembers) + " 个；先把不用的成员移出再加。"
		}
		for _, m := range view.Members {
			b := u.App.BotByID(m.BotID)
			if b == nil {
				continue
			}
			role := m.Role
			if role == "" {
				role = app.OrchRoleMember
			}
			snap.Members = append(snap.Members, collabMemberItem{
				BotID: b.ID, Icon: b.Icon,
				Line: "· " + b.Name + "（" + role + "）" + workspaceSuffix(u.App.EffectiveWorkspace(b)),
			})
		}
		snap.SummaryLine = "基准工作区：" + view.Workspace + " · 隔离：" +
			app.IsolationLabel(view.Isolation) + " · 共享插件：" + boolLabel(view.SharePlugins)
		snap.WorktreeWarn = view.Isolation == app.IsolationWorktree
	}
	if snap.Isolation != app.IsolationShared {
		snap.Isolation = app.IsolationCopy
	}
	snap.IsolationHint = orchIsolationHint(snap.Isolation)
	for _, b := range u.App.Bots {
		if b == nil || b.ID == leader.ID {
			continue
		}
		label := b.Name
		if u.collabDraftMembers[b.ID] {
			label = "✓ " + label
		}
		snap.DraftMembers = append(snap.DraftMembers, collabDraftItem{
			BotID: b.ID, Label: label, Selected: u.collabDraftMembers[b.ID],
		})
	}
	if u.collabTab == collabTabBoard {
		u.collabBoardSnapshotOf(snap, view)
	}
	return snap
}

func (u *UI) collabBoardSnapshotOf(snap *collabSnapshot, view *orchView) {
	if view == nil {
		snap.BoardEmptyTitle = "还没有开启协作"
		snap.BoardEmptyDesc = "在「名单」页开启协作并选好成员后，leader 派发的任务会出现在这里。"
		return
	}
	tasks := u.App.BotTaskList(view.ID, "", 0)
	if len(tasks) == 0 {
		snap.BoardEmptyTitle = "还没有任务"
		snap.BoardEmptyDesc = "leader 把任务派发给名单成员后，任务的进度、结果与耗时都会出现在这里。"
		return
	}
	byStatus := make(map[string][]*app.BotTask, len(botTaskStatusOrder))
	// 新的在前:同一状态里刚派发的或刚结束的更容易被看到。
	for i := len(tasks) - 1; i >= 0; i-- {
		byStatus[tasks[i].Status] = append(byStatus[tasks[i].Status], tasks[i])
	}
	for _, status := range botTaskStatusOrder {
		group := byStatus[status]
		if len(group) == 0 {
			continue
		}
		g := collabGroup{
			Status: status, Label: botTaskStatusLabel(status),
			Tone: collabStatusTone(status), Count: len(group),
		}
		for _, task := range group {
			g.Tasks = append(g.Tasks, u.collabTaskItemOf(task))
		}
		snap.Groups = append(snap.Groups, g)
	}
}

func collabStatusTone(status string) rkit.TagTone {
	switch status {
	case app.BotTaskRunning, app.BotTaskQueued:
		return rkit.TagAccent
	case app.BotTaskDone:
		return rkit.TagSuccess
	case app.BotTaskFailed:
		return rkit.TagDanger
	case app.BotTaskTimeout:
		return rkit.TagWarning
	default:
		return rkit.TagNeutral
	}
}

func (u *UI) collabTaskItemOf(task *app.BotTask) collabTaskItem {
	it := collabTaskItem{
		ID: task.ID, Title: task.Title, Conflict: botTaskHasConflict(task),
		BotName: "未分配", ReadOnly: task.ReadOnly,
		Copy: task.Isolation == app.IsolationCopy, Result: task.Result,
		CanCancel: task.Status == app.BotTaskQueued || task.Status == app.BotTaskRunning,
		SessionID: task.SessionID, Preview: botTaskTextPreview(task.Result),
		MergeApplied: task.MergeStatus == app.BotTaskMergeApplied,
		Expanded:     u.taskResolveExpanded[task.ID],
	}
	if bot := u.App.BotByID(task.BotID); bot != nil {
		it.BotName, it.BotIcon, it.BotColor, it.HasBot = bot.Name, bot.Icon, bot.Color, true
	}
	if task.Elapsed > 0 {
		it.Elapsed = "用时 " + formatElapsed(task.Elapsed)
	}
	if task.Error != "" {
		it.Error = "原因：" + app.Clip(task.Error, 180)
	}
	if len(task.ChangedFiles) > 0 {
		text := "改动 " + strconv.Itoa(len(task.ChangedFiles)) + " 文件"
		if task.DiffStat != "" {
			text += "（" + task.DiffStat + "）"
		}
		it.Changed = app.Clip(text, 180)
	}
	if len(task.MergeConflicts) > 0 {
		it.MergeConflicts = "合并冲突：" + app.Clip(strings.Join(task.MergeConflicts, ", "), 180)
	}
	pending := len(task.Conflicts) + len(task.OutOfScope)
	if pending > 0 {
		label := "待裁决 " + strconv.Itoa(pending) + " 个文件"
		if len(task.Conflicts) > 0 {
			label += "（冲突 " + strconv.Itoa(len(task.Conflicts)) + "）"
		}
		if len(task.OutOfScope) > 0 {
			label += "（写集外 " + strconv.Itoa(len(task.OutOfScope)) + "）"
		}
		it.ResolveLabel = label
		if it.Expanded {
			for _, p := range task.Conflicts {
				it.ResolveRows = append(it.ResolveRows, collabResolveRowOf(task, p, "冲突", rkit.TagDanger))
			}
			for _, p := range task.OutOfScope {
				it.ResolveRows = append(it.ResolveRows, collabResolveRowOf(task, p, "写集外", rkit.TagWarning))
			}
		}
	}
	return it
}

func collabResolveRowOf(task *app.BotTask, path, status string, tone rkit.TagTone) collabResolveRow {
	text := path
	if stat := botTaskDiffStatFor(task, path); stat != "" {
		text += " " + stat
	}
	return collabResolveRow{Path: path, Status: status, Tone: tone, Text: app.Clip(text, 72)}
}

func (br *collabBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill),
	).Children(func() {
		br.header(u)
		ui.Column().Style(s.NoShrink(true),
			s.Padding(style.Pad(space2XL, 0, space2XL, spaceLG))).Children(func() {
			rkit.PageTabs(tk, "协作分类", func() []rkit.TabItem {
				tab := 0
				if snap := br.Snap.Get(); snap != nil {
					tab = snap.Tab
				}
				return []rkit.TabItem{
					{Value: "0", Label: "名单", Icon: lucide.Users(), Selected: tab == collabTabRoster},
					{Value: "1", Label: "任务板", Icon: lucide.ListChecks(), Selected: tab == collabTabBoard},
				}
			}, func(v string) {
				u.collabTab, _ = strconv.Atoi(v)
				br.muiCtx.Invalidate()
			})
		})
		rkit.Divider(tk)
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill),
				s.Padding(style.Pad(space2XL, spaceXL, space2XL, space2XL))).Children(func() {
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.Tab == collabTabBoard
				}, func() {
					br.board(u)
				}, func() {
					br.roster(u)
				})
			})
		})
	})
}

func (br *collabBridge) header(u *UI) {
	tk := br.Tk
	ui.Row().Style(
		s.Height(chatHeaderHeight), s.NoShrink(true), s.Align(s.Center),
		s.Gap(spaceLG), s.Padding(style.Pad(spaceLG, space2XL)),
	).Children(func() {
		ui.Icon(lucide.Users()).Style(s.Width(16), s.Height(16), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return "协作 · " + snap.LeaderName
				}
				return "协作"
			}).Style(s.FontSize(15), s.FontWeight(s.Weight(600)), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		})
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(func() string {
				snap := br.Snap.Get()
				if snap == nil {
					return ""
				}
				return strconv.Itoa(snap.Tab) + "\x00" + snap.SaveLabel + "\x00" +
					strconv.FormatBool(snap.HasView)
			}, func(string) {
				snap := br.Snap.Peek()
				if snap == nil {
					return
				}
				if snap.Tab == collabTabRoster {
					rkit.Button(tk, snap.SaveLabel, rkit.BtnPrimary, func() {
						leader := u.App.BotByID(u.collabLeaderID)
						if leader != nil {
							u.saveCollab(br.muiCtx, leader, u.orchViewOf(leader.ID))
						}
						br.muiCtx.Invalidate()
					})
				}
				if snap.HasView {
					rkit.Button(tk, "打开 leader 会话", rkit.BtnOutline, func() {
						u.openLeaderChat(u.collabLeaderID)
						br.muiCtx.Invalidate()
					})
				}
			})
			rkit.BackButton(tk, "返回对话", func() {
				u.collabPage = false
				br.muiCtx.Invalidate()
			})
		})
	})
}

// roster 是名单页:当前名单与编排设置表单。没有编排时表单就是
// 「开启协作」,不再有建组弹窗。
func (br *collabBridge) roster(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && !snap.HasView
		}, func() {
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Intro
				}
				return ""
			}).Style(s.FontSize(fontLabel), s.LineHeight(1.6),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		}, func() {
			br.memberCard(u)
		})
		br.form(u)
	})
}

func (br *collabBridge) memberCard(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Gap(design.SpaceXL), s.Width(s.Fill),
		s.Padding(style.Pad(design.Space20)), s.Radius(design.RadiusCard),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Icon(lucide.Users()).Style(s.Width(15), s.Height(15), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
			ui.Text("名单").Style(s.FontSize(fontLabel), s.FontWeight(s.Weight(600)),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return strconv.Itoa(snap.MemberCount) + " 人"
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.Spacer()
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.CanCreate
			}, func() {
				rkit.Button(tk, "创建成员", rkit.BtnOutline, func() {
					if view := u.orchViewOf(u.collabLeaderID); view != nil {
						u.openOrchMemberDialog(br.muiCtx, view)
					}
					br.muiCtx.Invalidate()
				})
			})
		})
		ui.Column().Style(s.Gap(design.SpaceLG), s.Width(s.Fill)).Children(func() {
			ui.For(func() []collabMemberItem {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Members
				}
				return nil
			}, func(m collabMemberItem) int { return m.BotID }, func(m collabMemberItem) {
				ui.Row().Style(s.Gap(design.SpaceLG), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					tonedIconRetained(tk, botGlyphSVG(m.Icon), 24)
					ui.Text(m.Line).Style(s.FontSize(fontLabel), s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				})
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.FullNote != ""
		}, func() {
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.FullNote
				}
				return ""
			}).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		ui.Text(func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.SummaryLine
			}
			return ""
		}).Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
}

// form 是编排设置表单:成员勾选、基准工作区、隔离、副本排除、
// 共享插件。已有编排时保存即更新;没有编排时点「开启协作」创建。
func (br *collabBridge) form(u *UI) {
	tk := br.Tk
	wsDraft := ui.NewSignal(u.collabDraftWS)
	wsWritten := u.collabDraftWS
	ui.Watch(func() string {
		if snap := br.Snap.Get(); snap != nil {
			return snap.DraftWS
		}
		return ""
	}, func(v, _ string) {
		if v != wsWritten {
			wsWritten = v
			wsDraft.Set(v)
		}
	})
	excludeDraft := ui.NewSignal(u.collabDraftCopyExclude)
	excludeWritten := u.collabDraftCopyExclude
	ui.Watch(func() string {
		if snap := br.Snap.Get(); snap != nil {
			return snap.CopyExclude
		}
		return ""
	}, func(v, _ string) {
		if v != excludeWritten {
			excludeWritten = v
			excludeDraft.Set(v)
		}
	})
	ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
		rkit.FieldRow(tk, "成员", "名单成员可被多个 leader 引用；leader 自动加入。", false, func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.For(func() []collabDraftItem {
					if snap := br.Snap.Get(); snap != nil {
						return snap.DraftMembers
					}
					return nil
				}, func(m collabDraftItem) int { return m.BotID }, func(m collabDraftItem) {
					rkit.Button(tk, m.Label, rkit.BtnOutline, func() {
						if u.collabDraftMembers == nil {
							u.collabDraftMembers = map[int]bool{}
						}
						u.collabDraftMembers[m.BotID] = !u.collabDraftMembers[m.BotID]
						br.muiCtx.Invalidate()
					})
				})
			})
		})
		// 隔离说明随选中模式变,整行 DynamicOn 按模式键重建。
		ui.DynamicOn(func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Isolation + "\x00" + strconv.FormatBool(snap.WorktreeWarn)
			}
			return ""
		}, func(string) {
			snap := br.Snap.Peek()
			if snap == nil {
				return
			}
			rkit.FieldRow(tk, "隔离模式", snap.IsolationHint, false, func() {
				ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill)).Children(func() {
					rkit.Select(tk, "隔离模式", "", []rkit.SelectOption{
						{Value: app.IsolationCopy, Label: "项目副本（copy）"},
						{Value: app.IsolationShared, Label: "共享工作区（shared）"},
					}, func() string {
						if snap := br.Snap.Get(); snap != nil {
							return snap.Isolation
						}
						return ""
					}, func(v string) {
						u.collabDraftIsolation = v
						br.muiCtx.Invalidate()
					})
					if snap.WorktreeWarn {
						ui.Text("这份编排存的是尚未实现的 worktree 隔离，任务不会派发；选一种模式并保存即可恢复。").
							Style(s.FontSize(fontCaption),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Warning }))
					}
				})
			})
		})
		rkit.FieldRow(tk, "基准工作区", "任务在这里执行(copy 任务在它的副本里);成员常驻进程仍用各自的工作区。", false, func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				rkit.Input(tk, wsDraft, "基准工作区", "选择项目文件夹", func() {
					wsWritten = wsDraft.Peek()
					u.collabDraftWS = wsWritten
					br.muiCtx.Invalidate()
				})
				ui.DynamicOn(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.DirPicking
				}, func(picking bool) {
					label := "选择基准工作区"
					if picking {
						label = "选择中…"
					}
					rkit.Button(tk, label, rkit.BtnOutline, func() {
						if !u.collabDirPicking {
							u.pickCollabWorkspace()
							br.muiCtx.Invalidate()
						}
					})
				})
			})
		})
		rkit.FieldRow(tk, "副本排除", "按 .gitignore 排除：开启时被 .gitignore 忽略的未跟踪文件不进副本（已跟踪文件和 .env 仍会进）。", false, func() {
			ui.Row().Style(s.Justify(s.End), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				rkit.Switch(tk, "按 .gitignore 排除", true, func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.UseGitignore
				}, func(v bool) {
					u.collabDraftUseGitignore = v
					br.muiCtx.Invalidate()
				})
			})
		})
		rkit.FieldRow(tk, "排除规则", "一行一条，如 coverage、packages/*/dist；! 开头重新包含。最多 64 条，.git/node_modules 等硬排除改不了。", false, func() {
			rkit.TextArea(tk, excludeDraft, "副本排除规则", "例如：coverage\npackages/*/dist", 3, 6, func() {
				excludeWritten = excludeDraft.Peek()
				u.collabDraftCopyExclude = excludeWritten
				br.muiCtx.Invalidate()
			})
		})
		rkit.FieldRow(tk, "共享插件", "默认开启：任务进程装载编排共享插件目录；关闭后各自只用自己的插件。", false, func() {
			ui.Row().Style(s.Justify(s.End), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				rkit.Switch(tk, "共享插件", true, func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.SharePlugins
				}, func(v bool) {
					u.collabSharePlugins = v
					br.muiCtx.Invalidate()
				})
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Err != ""
		}, func() {
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Err
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.Padding(style.Pad(spaceSM, 0)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.HasView
		}, func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Spacer()
				rkit.Button(tk, "删除协作", rkit.BtnOutline, func() {
					u.collabDeleteID = u.collabLeaderID
					u.collabDeleteUp = true
					br.muiCtx.Invalidate()
				})
			})
		})
	})
}

// board 是任务板:按状态分组的任务卡片,或空态。
func (br *collabBridge) board(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && snap.BoardEmptyTitle != ""
	}, func() {
		ui.DynamicOn(func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.BoardEmptyTitle
			}
			return ""
		}, func(string) {
			snap := br.Snap.Peek()
			if snap != nil {
				rkit.EmptyState(tk, lucide.ListChecks(), snap.BoardEmptyTitle, snap.BoardEmptyDesc, nil)
			}
		})
	}, func() {
		ui.Column().Style(s.Gap(spaceXL), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
				rkit.HintTip(tk, "点击「查看」打开任务会话；任务由 leader 在 leader 会话里派发。")
			})
			ui.For(func() []collabGroup {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Groups
				}
				return nil
			}, func(g collabGroup) string { return g.Status }, func(g collabGroup) {
				br.group(u, g)
			})
		})
	})
}

func (br *collabBridge) group(u *UI, g collabGroup) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
			rkit.Tag(tk, g.Label, g.Tone)
			ui.Text(strconv.Itoa(g.Count)+" 个任务").Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		ui.For(func() []collabTaskItem { return g.Tasks },
			func(t collabTaskItem) int { return t.ID },
			func(t collabTaskItem) { br.taskCard(u, t) })
	})
}

// taskCard 是一张任务卡:标题与状态在上,执行者/耗时/操作在下。
func (br *collabBridge) taskCard(u *UI, task collabTaskItem) {
	br.rowBuilds++
	tk := br.Tk
	ui.Column().Style(
		s.Gap(spaceMD), s.Width(s.Fill),
		s.Padding(style.Pad(space10, spaceXL)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Radius(t.BorderRadius),
				s.Background(t.PrimaryFillQuaternary),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text("#"+strconv.Itoa(task.ID)).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Text(task.Title).Style(s.FontSize(fontBody), s.FontWeight(s.Weight(600)),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if task.Conflict {
				rkit.Tag(tk, "冲突", rkit.TagDanger)
			}
		})
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill), s.Wrap(true)).Children(func() {
			if task.HasBot {
				botAvatarRetained(tk, task.BotIcon, task.BotColor, 18)
			}
			ui.Text(task.BotName).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			for _, meta := range []string{
				boolText(task.ReadOnly, "只读"), boolText(task.Copy, "项目副本"), task.Elapsed,
			} {
				if meta != "" {
					ui.Text(meta).Style(s.FontSize(fontCaption), s.SingleLine(true),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				}
			}
			ui.Spacer()
			if strings.TrimSpace(task.Result) != "" {
				rkit.Button(tk, "复制结果", rkit.BtnGhost, func() {
					br.muiCtx.WriteClipboard(task.Result)
					feedback.ShowToast(br.muiCtx, feedback.ToastProps{
						Title: "任务结果已复制", Type: feedback.ToastSuccess})
					br.muiCtx.Invalidate()
				})
			}
			if task.CanCancel {
				rkit.Button(tk, "取消任务", rkit.BtnGhost, func() {
					if _, err := u.App.CancelBotTaskByUser(task.ID); err != nil {
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "取消失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "任务已取消", Type: feedback.ToastInfo})
					}
					br.muiCtx.Invalidate()
				})
			}
			if task.SessionID != 0 {
				rkit.Button(tk, "查看 #"+strconv.Itoa(task.ID), rkit.BtnGhost, func() {
					u.SelectConversation(task.SessionID)
					br.muiCtx.Invalidate()
				})
			}
		})
		if task.Preview != "" {
			br.taskNote("结果："+task.Preview, fontLabel, 2)
		}
		if task.Error != "" {
			br.taskNote(task.Error, fontLabel, 2)
		}
		if task.MergeApplied {
			br.taskNote("改动已应用回基准工作区。", fontCaption, 0)
		}
		if task.Changed != "" {
			br.taskNote(task.Changed, fontCaption, 1)
		}
		if task.MergeConflicts != "" {
			br.taskNote(task.MergeConflicts, fontLabel, 2)
		}
		br.resolveSection(u, task)
	})
}

func boolText(v bool, label string) string {
	if v {
		return label
	}
	return ""
}

func (br *collabBridge) taskNote(text string, size float32, rows int) {
	tk := br.Tk
	el := ui.Text(text).Style(s.FontSize(size), s.LineHeight(1.55),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	if rows > 0 {
		el.Style(s.MaxLines(rows))
	}
}

// resolveSection 是冲突/写集外文件的逐文件裁决区:默认折叠成一行
// 计数,展开后每文件一行。页面内展开,不新增弹窗。
func (br *collabBridge) resolveSection(u *UI, task collabTaskItem) {
	if task.ResolveLabel == "" {
		return
	}
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill), s.Wrap(true)).Children(func() {
		ui.Text(task.ResolveLabel).Style(s.FontSize(fontLabel), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		toggle := "展开裁决"
		if task.Expanded {
			toggle = "收起"
		}
		rkit.Button(tk, toggle, rkit.BtnGhost, func() {
			if u.taskResolveExpanded == nil {
				u.taskResolveExpanded = map[int]bool{}
			}
			u.taskResolveExpanded[task.ID] = !task.Expanded
			br.muiCtx.Invalidate()
		})
	})
	if !task.Expanded {
		return
	}
	for _, row := range task.ResolveRows {
		r := row
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill), s.Wrap(true)).Children(func() {
			rkit.Tag(tk, r.Status, r.Tone)
			ui.Text(r.Text).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			for _, btn := range []struct{ label, action string }{
				{"取副本", app.ResolveCopy},
				{"取源", app.ResolveSource},
				{"跳过", app.ResolveSkip},
			} {
				b := btn
				rkit.Button(tk, b.label, rkit.BtnGhost, func() {
					if view := u.orchViewOf(u.collabLeaderID); view != nil {
						u.resolveBotTaskFile(br.muiCtx, view, &app.BotTask{ID: task.ID}, r.Path, b.action)
					}
					br.muiCtx.Invalidate()
				})
			}
		})
	}
	br.taskNote("取副本=用副本内容覆盖基准工作区（绕过写集）；取源=丢弃副本改动；跳过=暂不处理。明细见任务目录 diff.patch。",
		fontCaption, 2)
}

// tonedIconRetained/botAvatarRetained 是细线图标头像的 retained
// 形态(tonedIcon/botAvatar 对应件,无色块底衬)。
func tonedIconRetained(tk *ui.Signal[*theme.Tokens], icon *ui.SVG, size float32) {
	ui.Row().Style(s.Width(size), s.Height(size), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Icon(icon).Style(s.Width(size*0.72), s.Height(size*0.72), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	})
}

func botAvatarRetained(tk *ui.Signal[*theme.Tokens], icon, color string, size float32) {
	ui.Row().Style(s.Width(size), s.Height(size), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Icon(botGlyphSVG(icon)).Style(
			s.Width(size*0.72), s.Height(size*0.72), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if t == nil {
					t = theme.Light()
				}
				return s.TextColor(botAccentColor(t, color))
			}))
	})
}
