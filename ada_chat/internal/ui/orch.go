package ui

import (
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
	"ada_chat/internal/ui/rkit"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// orchView 是 UI 侧的编排视图:一份编排以 leader 机器人为键,Name 取 leader
// 名字。侧栏只列机器人,编排的名单/任务板/watch 开关都在协作页里。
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

// 协作页页签:名单(含 watch 开关与编排设置)/ 任务板。
const (
	collabTabRoster = iota
	collabTabBoard
)

// openCollabPage 打开某个机器人的协作页:它有编排时是 leader 的名单与
// 任务板,没有时是「开启协作」的页内表单。tab 取 collabTab*。
func (u *UI) openCollabPage(leaderID, tab int) {
	if u.App.BotByID(leaderID) == nil {
		return
	}
	u.closeHostPages()
	u.collabLeaderID = leaderID
	u.collabTab = tab
	u.collabPage = true
	u.collabDraftLeaderID = 0 // 草稿按当前编排重新装载
}

// openLeaderChat 打开 leader 会话并离开协作页。
func (u *UI) openLeaderChat(leaderID int) {
	u.closeHostPages()
	u.App.OpenLeaderChat(leaderID)
}

// ensureCollabDraft 在协作页换 leader 或保存/删除后把草稿装回当前编排;
// 同一 leader 的未保存草稿跨帧保留,不被每帧重装冲掉。
func (u *UI) ensureCollabDraft(leaderID int) {
	if u.collabDraftLeaderID == leaderID {
		return
	}
	u.collabDraftLeaderID = leaderID
	u.collabErr = ""
	u.collabDraftMembers = map[int]bool{leaderID: true}
	if v := u.orchViewOf(leaderID); v != nil {
		u.collabDraftWS = v.Workspace
		for _, m := range v.Members {
			u.collabDraftMembers[m.BotID] = true
		}
		u.collabSharePlugins = v.SharePlugins
		// 存量数据里可能存着还没实现的 worktree:下拉里没有它,草稿退回 copy,
		// 页里给一句提示,保存后才真正改过来。
		u.collabDraftIsolation = v.Isolation
		if u.collabDraftIsolation != app.IsolationShared {
			u.collabDraftIsolation = app.IsolationCopy
		}
		u.collabDraftCopyExclude = strings.Join(v.CopyExclude, "\n")
		u.collabDraftUseGitignore = v.CopyGitignoreEnabled()
		return
	}
	u.collabDraftWS = u.App.Workspace
	if leader := u.App.BotByID(leaderID); leader != nil && leader.Workspace != "" {
		u.collabDraftWS = leader.Workspace
	}
	u.collabSharePlugins = true
	u.collabDraftIsolation = app.IsolationCopy
	u.collabDraftCopyExclude = ""
	u.collabDraftUseGitignore = true
}

// collabPageView 把协作页画在主区右侧;它不是弹窗，侧栏保持可用。
// 名单页含编排设置表单,任务板页签列任务与裁决。内容真保留式
// (collab_retained.go),这里只留 pageFrame 壳与草稿装载。
func (u *UI) collabPageView(c *mui.Context, tk *theme.Tokens) {
	leader := u.App.BotByID(u.collabLeaderID)
	if leader == nil {
		u.collabPage = false
		u.chatPanel(c)
		return
	}
	u.ensureCollabDraft(leader.ID)
	view := u.orchViewOf(leader.ID)
	u.pageFrame(c, tk, func() {
		u.collabContentView(c, tk, leader, view)
	})
}

// saveCollab 把名单页表单写回编排。移出有在途任务的成员会取消其任务,
// 先走确认框(见 collabRemoveDialog),草稿留在页里不丢。
func (u *UI) saveCollab(c *mui.Context, leader *app.Bot, view *orchView) {
	u.collabErr = ""
	if u.collabDraftMembers == nil {
		u.collabDraftMembers = map[int]bool{}
	}
	u.collabDraftMembers[leader.ID] = true
	members := make([]int, 0, len(u.collabDraftMembers))
	roles := map[int]string{}
	if view != nil {
		for _, m := range view.Members {
			roles[m.BotID] = m.Role
		}
	}
	for _, b := range u.App.Bots {
		if b != nil && u.collabDraftMembers[b.ID] {
			members = append(members, b.ID)
		}
	}
	share := u.collabSharePlugins
	useGitignore := u.collabDraftUseGitignore
	in := app.OrchInput{
		Workspace: strings.TrimSpace(u.collabDraftWS), Members: members, MemberRoles: roles,
		SharePlugins: &share, Isolation: u.collabDraftIsolation,
		CopyExclude: parseBotTaskCopyExcludeDraft(u.collabDraftCopyExclude), CopyExcludeSet: true,
		CopyUseGitignore: &useGitignore,
	}
	apply := func(c *mui.Context) {
		if _, err := u.App.SetOrchestration(leader.ID, in); err != nil {
			u.collabErr = err.Error()
			c.Invalidate()
			return
		}
		created := view == nil
		u.collabDraftLeaderID = 0 // 草稿按保存后的编排重装
		if created {
			feedback.ShowToast(c, feedback.ToastProps{Title: "协作已开启", Description: leader.Name, Type: feedback.ToastSuccess})
		} else {
			feedback.ShowToast(c, feedback.ToastProps{Title: "协作已更新", Description: leader.Name, Type: feedback.ToastSuccess})
		}
		c.Invalidate()
	}
	if view != nil {
		var busy []string
		for _, id := range view.MemberIDs() {
			if u.collabDraftMembers[id] || u.App.ActiveTaskCount(id) == 0 {
				continue
			}
			if b := u.App.BotByID(id); b != nil {
				busy = append(busy, b.Name)
			}
		}
		if len(busy) > 0 {
			u.collabRemoveID = view.ID
			u.collabRemoveNames = busy
			u.collabRemoveApply = apply
			u.collabRemoveUp = true
			return
		}
	}
	apply(c)
}

// orchIsolationHint 用一句话说清当前选的隔离模式意味着什么。
func orchIsolationHint(isolation string) string {
	switch isolation {
	case app.IsolationShared:
		return "任务在独立进程里直接改基准目录，改动当场生效，没有副本和合并这一步；同成员的 shared 任务串行。"
	default:
		return "每个任务在项目副本里执行，结束后按基线应用回基准目录；和基准冲突的改动记为冲突，不动源文件。"
	}
}

// parseBotTaskCopyExcludeDraft 把多行草稿拆成规则列表:空行丢弃,
// 其余原样交给 app 校验(超限/绝对路径等错误在页里显示)。
func parseBotTaskCopyExcludeDraft(draft string) []string {
	var out []string
	for _, line := range strings.Split(draft, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// collabRemoveDialog 确认「要移出的成员手上还有在途任务」:移出会取消这些任务。
// 点「移出」才执行排队的保存动作;取消则回到协作页,草稿还在。
// 真保留式壳(批 E 第三轮)。
func (u *UI) collabRemoveDialog(c *mui.Context) {
	if u.collabRemoveApply == nil || u.App.OrchestrationOf(u.collabRemoveID) == nil {
		u.collabRemoveUp = false
	}
	br := u.modalBridge("collab-remove")
	u.modalRetained(c, "collab-remove", &u.collabRemoveUp, modalSpec{
		Title: "移出有在途任务的成员？", Width: 480, OkText: "移出", CancelText: "取消",
		Body: strings.Join(u.collabRemoveNames, "、") + " 手上还有排队或进行中的任务。",
	}, func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Body
				}
				return ""
			}).Style(s.FontSize(12), s.LineHeight(1.44), s.Grow(1), s.MinWidth(0),
				rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.Text }))
			rkit.HintTip(br.Tk, "移出名单会立即取消这个 leader 名下的任务并停掉任务进程；已经写进基准目录的改动不会回滚。")
		})
	}, func() {
		apply := u.collabRemoveApply
		u.collabRemoveUp = false
		u.collabRemoveApply, u.collabRemoveID, u.collabRemoveNames = nil, 0, nil
		if apply != nil {
			apply(c)
		}
		c.Invalidate()
	}, func() {
		// 取消/关闭:丢弃排队的保存,草稿留在协作页。
		u.collabRemoveUp = false
		u.collabRemoveApply, u.collabRemoveID, u.collabRemoveNames = nil, 0, nil
		c.Invalidate()
	})
}

// collabDeleteDialog 确认删除协作:编排与名下任务清掉,机器人本身保留。
// 真保留式壳(批 E 第三轮)。
func (u *UI) collabDeleteDialog(c *mui.Context) {
	view := u.orchViewOf(u.collabDeleteID)
	if view == nil {
		u.collabDeleteUp = false
	}
	body := ""
	if view != nil {
		body = "将删除「" + view.Name + "」的协作以及它名下的任务和任务会话。"
	}
	br := u.modalBridge("collab-delete")
	u.modalRetained(c, "collab-delete", &u.collabDeleteUp, modalSpec{
		Title: "删除协作？", Width: 460, OkText: "删除", CancelText: "取消",
		Body: body,
	}, func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Body
				}
				return ""
			}).Style(s.FontSize(12), s.LineHeight(1.44), s.Grow(1), s.MinWidth(0),
				rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.Text }))
			rkit.HintTip(br.Tk, "机器人本身与基准工作区保留；共享记忆(leader 作用域)会一并清除。")
		})
	}, func() {
		if view == nil {
			u.collabDeleteUp = false
			c.Invalidate()
			return
		}
		if err := u.App.DeleteOrchestration(view.ID); err != nil {
			u.collabDeleteUp = true
			feedback.ShowToast(c, feedback.ToastProps{Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
			c.Invalidate()
			return
		}
		u.collabDeleteUp = false
		u.collabDeleteID = 0
		u.collabDraftLeaderID = 0
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "协作已删除", Description: view.Name, Type: feedback.ToastSuccess,
		})
		c.Invalidate()
	}, func() {
		u.collabDeleteUp = false
		c.Invalidate()
	})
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
					u.openCollabPage(leaderID, collabTabBoard)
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

func (u *UI) pickCollabWorkspace() {
	if u.collabDirPicking {
		return
	}
	u.collabDirPicking = true
	pick := u.pickCollabDir
	if pick == nil {
		pick = pickFolder
	}
	apply := func(dir string, err error) {
		u.collabDirPicking = false
		if err == nil && dir != "" {
			u.collabDraftWS = dir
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
