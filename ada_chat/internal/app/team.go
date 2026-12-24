package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 项目组的规模与隔离模式。任务/记忆的常量在各自的文件里。
const (
	MaxTeams       = 8
	MaxTeamMembers = 8

	TeamIsolationCopy     = "copy"
	TeamIsolationShared   = "shared"
	TeamIsolationWorktree = "worktree"

	TeamRoleLeader = "leader"
	TeamRoleMember = "member"
)

// Team 是一个项目组：共享基准工作区 + 一个 leader + 若干成员机器人。
//
// 组可以先建、组员后建：没有成员时 LeaderID 为 0；第一个加入的成员自动成为 leader，
// 此后 leader 一定是成员（组里至少要有一个成员时才有 leader）。
//
// 成员自己的 Bot.Workspace 不被改写；进程实际使用的目录由 EffectiveWorkspace
// 决定（copy 默认会在任务里换成任务副本，见后续 team_task.go）。
type Team struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Workspace   string `json:"workspace"`
	// Home 是项目组自己的目录(技能、团队记忆、MCP、任务产物与副本);
	// 留空表示按 id 落在数据目录下(<数据目录>/teams/<id>),填了就按这个绝对路径。
	Home     string       `json:"home,omitempty"`
	LeaderID int          `json:"leaderId"`
	Members  []TeamMember `json:"members,omitempty"`
	// SessionID 是 leader 的主会话；被删后下次打开团队页时重建。
	SessionID int    `json:"sessionId,omitempty"`
	Icon      string `json:"icon,omitempty"`
	Color     string `json:"color,omitempty"`
	// SharePlugins 在创建团队时默认开启；false 才关闭共享插件。
	SharePlugins bool `json:"sharePlugins,omitempty"`
	// Isolation 是隔离模式：copy（默认，每个任务在项目副本里跑）| shared（任务直接在
	// 成员的常驻进程里跑）。worktree 尚未实现:建组、改组会被拒绝,存量 worktree 组
	// 由 TeamTaskAssign 明确报错。
	Isolation string `json:"isolation,omitempty"`
	// CopyExclude 是副本自定义排除规则（上限 MaxCopyExcludes 条，模式语义
	// 见 team_copy_exclude.go）；旧 state.json 无此字段即零值。
	CopyExclude []string `json:"copyExclude,omitempty"`
	// CopyUseGitignore 控制副本是否按 .gitignore 排除未跟踪文件；
	// nil 表示默认开（兼容旧数据），显式 false 才关。
	CopyUseGitignore *bool     `json:"copyUseGitignore,omitempty"`
	CreatedAt        time.Time `json:"createdAt,omitempty"`
	UpdatedAt        time.Time `json:"updatedAt,omitempty"`
}

// TeamMember 是项目组里的一个机器人；leader 也是成员，role 为 leader。
type TeamMember struct {
	BotID    int       `json:"botId"`
	Role     string    `json:"role"`
	JoinedAt time.Time `json:"joinedAt,omitempty"`
}

// TeamInput 是创建/修改项目组的输入；给了成员就必须给 LeaderID（它会自动并入成员），
// 两者都不给表示先建一个空组。
type TeamInput struct {
	Name         string
	Description  string
	Workspace    string
	Home         string
	LeaderID     int
	Members      []int
	Icon         string
	Color        string
	SharePlugins *bool
	Isolation    string
	// CopyExclude 是副本排除规则；UpdateTeam 只在 CopyExcludeSet 时改它
	// （区分「没传」与「传空列表清空」）。
	CopyExclude    []string
	CopyExcludeSet bool
	// CopyUseGitignore 为 nil 表示不改（创建时即默认开）。
	CopyUseGitignore *bool
}

// TeamByID 返回项目组；不存在时返回 nil。
func (a *App) TeamByID(id int) *Team {
	for _, t := range a.Teams {
		if t != nil && t.ID == id {
			return t
		}
	}
	return nil
}

// TeamOfBot 返回机器人所属的项目组；一个机器人最多属于一个项目组。
func (a *App) TeamOfBot(botID int) *Team {
	if botID == 0 {
		return nil
	}
	for _, t := range a.Teams {
		if t != nil && t.HasMember(botID) {
			return t
		}
	}
	return nil
}

// HasMember 判断机器人是不是项目组成员。
func (t *Team) HasMember(botID int) bool {
	if t == nil {
		return false
	}
	for _, m := range t.Members {
		if m.BotID == botID {
			return true
		}
	}
	return false
}

// MemberRole 返回成员角色；不是成员时为空。
func (t *Team) MemberRole(botID int) string {
	if t == nil {
		return ""
	}
	for _, m := range t.Members {
		if m.BotID == botID {
			return m.Role
		}
	}
	return ""
}

// MemberIDs 返回成员 id 的稳定副本（按加入顺序）。
func (t *Team) MemberIDs() []int {
	if t == nil {
		return nil
	}
	out := make([]int, 0, len(t.Members))
	for _, m := range t.Members {
		out = append(out, m.BotID)
	}
	return out
}

// EffectiveWorkspace 返回机器人进程实际使用的工作区：
// 正式版会按 copy/worktree 任务细分；当前先返回项目组基准工作区。
func (a *App) EffectiveWorkspace(b *Bot) string {
	if b == nil {
		return ""
	}
	if b.TaskWorkspace != "" {
		return b.TaskWorkspace
	}
	if t := a.TeamOfBot(b.ID); t != nil {
		return t.Workspace
	}
	return b.Workspace
}

// teamHomeInput 校验项目组自己的目录:留空表示跟随默认(按 id 落在数据目录下),
// 非空必须是已存在的绝对路径,且不能和别的组共用——两个组共用一个家目录,
// 记忆与任务产物会互相踩。
func (a *App) teamHomeInput(raw string, selfID int) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("项目组目录非法: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("项目组目录不存在或不是文件夹: %s", abs)
	}
	for _, other := range a.Teams {
		if other == nil || other.ID == selfID {
			continue
		}
		if samePath(a.teamHomeOf(other), abs) {
			return "", fmt.Errorf("目录已被项目组「%s」使用: %s", other.Name, abs)
		}
	}
	return abs, nil
}

// teamHomeOf 返回某个项目组的家目录:自定义优先,否则按 id 落在数据目录下。
func (a *App) teamHomeOf(t *Team) string {
	if t == nil {
		return ""
	}
	if home := strings.TrimSpace(t.Home); home != "" {
		if abs, err := filepath.Abs(home); err == nil {
			return abs
		}
	}
	return homePath(a.HomeRoot(), "teams", strconv.Itoa(t.ID))
}

// CreateTeam 创建项目组并落盘。
//
// 允许先建空组（LeaderID=0 且不给成员），之后再从组里新建成员；
// 给了 leader 时 leader 会并入成员，且所有机器人都不在其它项目组。
func (a *App) CreateTeam(in TeamInput) (*Team, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("项目组名字不能为空")
	}
	if len([]rune(name)) > 48 {
		return nil, fmt.Errorf("项目组名字不能超过 48 个字符")
	}
	if a.teamNameTaken(name, 0) {
		return nil, fmt.Errorf("已有同名项目组: %s", name)
	}
	if len(a.Teams) >= MaxTeams {
		return nil, fmt.Errorf("项目组数量已达上限 %d", MaxTeams)
	}
	if err := checkTeamIsolation(in.Isolation); err != nil {
		return nil, err
	}
	copyExclude, err := validateTeamCopyExclude(in.CopyExclude)
	if err != nil {
		return nil, err
	}
	ws, err := a.teamWorkspace(in.Workspace, 0)
	if err != nil {
		return nil, err
	}
	home, err := a.teamHomeInput(in.Home, 0)
	if err != nil {
		return nil, err
	}
	leader := in.LeaderID
	var members []TeamMember
	if leader == 0 {
		// 空组：先有组、后建组员。给了成员却没给 leader 说明调用方漏了字段，
		// 静默替它选一个 leader 会让「谁是组长」变成隐式行为。
		if len(in.Members) > 0 {
			return nil, fmt.Errorf("选择成员前先指定 leader")
		}
	} else {
		if a.BotByID(leader) == nil {
			return nil, fmt.Errorf("leader 机器人不存在")
		}
		members, err = a.teamMembers(leader, in.Members, 0)
		if err != nil {
			return nil, err
		}
	}
	now := a.now()
	t := &Team{
		ID:               a.id(),
		Name:             name,
		Description:      strings.TrimSpace(in.Description),
		Workspace:        ws,
		Home:             home,
		LeaderID:         leader,
		Members:          members,
		Icon:             in.Icon,
		Color:            in.Color,
		Isolation:        normalizeTeamIsolation(in.Isolation),
		CopyExclude:      copyExclude,
		CopyUseGitignore: in.CopyUseGitignore,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if in.SharePlugins == nil || *in.SharePlugins {
		t.SharePlugins = true
	}
	if err := a.ensureTeamDirs(t); err != nil {
		return nil, err
	}
	a.Teams = append(a.Teams, t)
	if leader != 0 {
		a.ensureLeaderRoleSkill(leader)
	}
	for _, id := range t.MemberIDs() {
		if b := a.BotByID(id); b != nil {
			b.TeamID = t.ID
			a.restartForTeamChange(id)
		}
	}
	a.persist()
	return t, nil
}

// UpdateTeam 只改资料字段；工作区/成员/leader 有各自的入口，避免一次改太多。
func (a *App) UpdateTeam(id int, in TeamInput) (*Team, error) {
	t := a.TeamByID(id)
	if t == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("项目组名字不能为空")
	}
	if len([]rune(name)) > 48 {
		return nil, fmt.Errorf("项目组名字不能超过 48 个字符")
	}
	if a.teamNameTaken(name, id) {
		return nil, fmt.Errorf("已有同名项目组: %s", name)
	}
	home, err := a.teamHomeInput(in.Home, id)
	if err != nil {
		return nil, err
	}
	// 先校验再改字段:被拒绝时不能留下改了一半的项目组。
	if strings.TrimSpace(in.Isolation) != "" {
		if err := checkTeamIsolation(in.Isolation); err != nil {
			return nil, err
		}
	}
	var copyExclude []string
	if in.CopyExcludeSet {
		var err error
		copyExclude, err = validateTeamCopyExclude(in.CopyExclude)
		if err != nil {
			return nil, err
		}
	}
	// 项目组路径和共享插件开关是进程级输入:技能目录、插件目录、MCP 文件都跟着路径走,
	// 开关决定要不要把插件目录给成员进程。改了要换进程才生效,同样等当前这一轮结束。
	processInputsChanged := home != t.Home || (in.SharePlugins != nil && *in.SharePlugins != t.SharePlugins)
	t.Name = name
	t.Description = strings.TrimSpace(in.Description)
	t.Home = home
	t.Icon, t.Color = in.Icon, in.Color
	if in.SharePlugins != nil {
		t.SharePlugins = *in.SharePlugins
	}
	if strings.TrimSpace(in.Isolation) != "" {
		t.Isolation = normalizeTeamIsolation(in.Isolation)
	}
	if in.CopyExcludeSet {
		t.CopyExclude = copyExclude
	}
	if in.CopyUseGitignore != nil {
		t.CopyUseGitignore = in.CopyUseGitignore
	}
	t.UpdatedAt = a.now()
	a.persist()
	if processInputsChanged {
		for _, id := range t.MemberIDs() {
			a.restartForTeamChange(id)
		}
	}
	return t, nil
}

// DeleteTeam 删除项目组记录；不删工作区、不删机器人，但清掉它名下的任务和会话。
func (a *App) DeleteTeam(id int) error {
	for i, t := range a.Teams {
		if t == nil || t.ID != id {
			continue
		}
		for _, task := range a.Tasks {
			if task == nil || task.TeamID != id {
				continue
			}
			if task.Status == TeamTaskRunning {
				if a.Engine != nil && task.Turn != 0 {
					_ = a.Engine.Cancel(task.BotID, task.Turn)
				}
				a.stopTaskProcess(task)
			}
			_ = os.RemoveAll(a.TeamCopyDir(t.ID, task.ID))
			_ = os.RemoveAll(a.TeamTaskDir(t.ID, task.ID))
			a.closeTeamTaskWait(task)
		}
		tasks := a.Tasks[:0]
		for _, task := range a.Tasks {
			if task != nil && task.TeamID != id {
				tasks = append(tasks, task)
			}
		}
		a.Tasks = tasks
		items := a.TeamItems[:0]
		for _, item := range a.TeamItems {
			if item != nil && item.TeamID != id {
				items = append(items, item)
			}
		}
		a.TeamItems = items
		sessions := a.Sessions[:0]
		removedActive := false
		for _, s := range a.Sessions {
			if s != nil && s.TeamID == id {
				if s.ID == a.ActiveID {
					removedActive = true
				}
				if a.Bus != nil {
					a.Bus.RemoveForSession(s.BotID, s.ID)
				}
				continue
			}
			sessions = append(sessions, s)
		}
		a.Sessions = sessions
		if removedActive {
			a.ActiveID = 0
		}
		for _, botID := range t.MemberIDs() {
			if b := a.BotByID(botID); b != nil && b.TeamID == t.ID {
				b.TeamID = 0
				a.restartForTeamChange(botID)
			}
		}
		if a.Bus != nil {
			a.Bus.RemoveForTeam(id)
		}
		a.forgetTeamMemoryScope(id)
		a.Teams = append(a.Teams[:i], a.Teams[i+1:]...)
		a.persist()
		return nil
	}
	return fmt.Errorf("项目组不存在")
}

// SetTeamWorkspace 修改基准工作区；项目组有运行中任务时由调用方先确认。
func (a *App) SetTeamWorkspace(id int, workspace string) error {
	t := a.TeamByID(id)
	if t == nil {
		return fmt.Errorf("项目组不存在")
	}
	ws, err := a.teamWorkspace(workspace, id)
	if err != nil {
		return err
	}
	t.Workspace = ws
	if err := a.ensureTeamDirs(t); err != nil {
		return err
	}
	t.UpdatedAt = a.now()
	for _, id := range t.MemberIDs() {
		a.restartForTeamChange(id)
	}
	a.persist()
	return nil
}

// AddTeamMember 把机器人加入项目组；不能同时在两个项目组。
// 组里还没有 leader 时（空组），加入的机器人自动成为 leader。
func (a *App) AddTeamMember(teamID, botID int) error {
	t := a.TeamByID(teamID)
	if t == nil {
		return fmt.Errorf("项目组不存在")
	}
	if a.BotByID(botID) == nil {
		return fmt.Errorf("机器人不存在")
	}
	if t.HasMember(botID) {
		return fmt.Errorf("机器人已经在项目组里")
	}
	if other := a.TeamOfBot(botID); other != nil {
		return fmt.Errorf("机器人已在项目组「%s」里", other.Name)
	}
	if len(t.Members) >= MaxTeamMembers {
		return fmt.Errorf("项目组成员已达上限 %d", MaxTeamMembers)
	}
	a.attachTeamMember(t, botID)
	a.persist()
	return nil
}

// CreateTeamMember 直接在项目组里新建一名组员：机器人记录、成员身份与进程
// 一次成型——进程启动时团队身份（cwd 与 InstanceKey）已经写好。
// 组里还没有 leader 时，它自动成为 leader。
func (a *App) CreateTeamMember(teamID int, b Bot) (*Bot, error) {
	t := a.TeamByID(teamID)
	if t == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	if len(t.Members) >= MaxTeamMembers {
		return nil, fmt.Errorf("项目组成员已达上限 %d", MaxTeamMembers)
	}
	bot, err := a.newBot(b)
	if err != nil {
		return nil, err
	}
	a.attachTeamMember(t, bot.ID)
	a.StartBot(bot.ID)
	a.persist()
	return bot, nil
}

// attachTeamMember 把机器人挂到组里并同步 Bot.TeamID；调用方负责校验与落盘。
// 组里没有 leader 时补成 leader：空组加入的第一个成员就是组长，不需要再单独指定。
func (a *App) attachTeamMember(t *Team, botID int) {
	role := TeamRoleMember
	if t.LeaderID == 0 {
		role = TeamRoleLeader
		t.LeaderID = botID
		a.ensureLeaderRoleSkill(botID)
	}
	t.Members = append(t.Members, TeamMember{BotID: botID, Role: role, JoinedAt: a.now()})
	if b := a.BotByID(botID); b != nil {
		b.TeamID = t.ID
		a.restartForTeamChange(botID)
	}
	t.UpdatedAt = a.now()
}

// detachDeletedBotFromTeam 把刚被删掉的机器人从项目组里摘掉。
//
// 成员记录指向一个不存在的机器人时,侧栏的「N 人」会与实际画出来的组员对不上,
// 团队页也会列一个点不开的成员。重启时的 normalizeRestoredTeams 会清掉这类脏记录,
// 但用户删完立刻就看得到,所以删除路径自己先摘干净。
//
// leader 顺延给还在的第一个成员;组里一个人都不剩就退回空组
// (空组合法:用户可以再往组里建组员)。
func (a *App) detachDeletedBotFromTeam(botID int) {
	t := a.TeamOfBot(botID)
	if t == nil {
		return
	}
	kept := make([]TeamMember, 0, len(t.Members))
	for _, m := range t.Members {
		if m.BotID != botID {
			kept = append(kept, m)
		}
	}
	t.Members = kept
	if t.LeaderID == botID {
		// leader 换了人:缓存的 leader 会话属于上一任,清掉,下次按新 leader 重建。
		t.LeaderID, t.SessionID = 0, 0
		if len(kept) > 0 {
			t.LeaderID = kept[0].BotID
			kept[0].Role = TeamRoleLeader
			a.ensureLeaderRoleSkill(t.LeaderID)
		}
	}
	t.UpdatedAt = a.now()
}

// reattachRestoredBot 把「撤销移除」回来的机器人放回项目组。
//
// 撤销的是成员就按成员回去;撤销的是 leader 就夺回 leader 位,原来顺延上来的
// 那个成员降回 member——撤销的语义是「回到移除前的样子」,不是「重新入组」。
func (a *App) reattachRestoredBot(t *Team, botID int, role string) {
	if t == nil || t.HasMember(botID) {
		return
	}
	if role == TeamRoleLeader || t.LeaderID == 0 {
		for i := range t.Members {
			t.Members[i].Role = TeamRoleMember
		}
		role = TeamRoleLeader
		t.LeaderID = botID
		// 缓存的 leader 会话可能已经重建过,清掉让它重新指向这个人。
		t.SessionID = 0
		a.ensureLeaderRoleSkill(botID)
	}
	t.Members = append(t.Members, TeamMember{BotID: botID, Role: role, JoinedAt: a.now()})
	t.UpdatedAt = a.now()
}

// RemoveTeamMember 移出成员；leader 必须先转移，避免项目组没有 leader。
func (a *App) RemoveTeamMember(teamID, botID int) error {
	t := a.TeamByID(teamID)
	if t == nil {
		return fmt.Errorf("项目组不存在")
	}
	if t.LeaderID == botID {
		return fmt.Errorf("先转移 leader 再移出")
	}
	for i, m := range t.Members {
		if m.BotID != botID {
			continue
		}
		// 成员要离开这个组了:它名下还没结束的任务先收掉。留着的话任务进程会在它
		// 退出之后继续跑,结果再应用回一个它已经不属于的项目组。
		a.cancelTasksOfBot(botID, "执行者已移出项目组")
		t.Members = append(t.Members[:i], t.Members[i+1:]...)
		if b := a.BotByID(botID); b != nil && b.TeamID == t.ID {
			b.TeamID = 0
			a.restartForTeamChange(botID)
		}
		// 组内订阅随成员身份失效：离开组后不该继续收到 team/<id> 的事件。
		if a.Bus != nil {
			a.Bus.RemoveForBotTopics(botID, "team/"+strconv.Itoa(teamID)+"/", "sys/team/"+strconv.Itoa(teamID)+"/")
		}
		t.UpdatedAt = a.now()
		a.persist()
		return nil
	}
	return fmt.Errorf("机器人不在项目组里")
}

// SetTeamLeader 把 leader 转给现有成员，并同步 Members 里的 role。
//
// 同时要让缓存的 leader 会话失效:它属于上一任,继续留着会让聊天头部显示
// 旧机器人。这里清掉 SessionID,由 OpenTeamChat 按新 leader 重新找/建,
// 并把新 leader 的进程按团队工作区重启(他是成员的自动入组)。
func (a *App) SetTeamLeader(teamID, botID int) error {
	t := a.TeamByID(teamID)
	if t == nil {
		return fmt.Errorf("项目组不存在")
	}
	if !t.HasMember(botID) {
		return fmt.Errorf("leader 必须是项目组成员")
	}
	for i := range t.Members {
		if t.Members[i].BotID == botID {
			t.Members[i].Role = TeamRoleLeader
		} else if t.Members[i].Role == TeamRoleLeader {
			t.Members[i].Role = TeamRoleMember
		}
	}
	t.LeaderID = botID
	a.ensureLeaderRoleSkill(botID)
	// 缓存的会话若不属于新 leader,立刻清掉——不要等下一次 OpenTeamChat
	// 才发现(它虽然也会自愈,但在此之前界面已经渲染过旧机器人了)。
	if s := a.SessionByID(t.SessionID); s == nil || s.BotID != botID {
		t.SessionID = 0
	}
	t.UpdatedAt = a.now()
	a.persist()
	return nil
}

// TeamSnapshot 返回给 UI/测试的只读成员列表（按加入顺序）。
func (a *App) TeamSnapshot(id int) ([]TeamMember, bool) {
	t := a.TeamByID(id)
	if t == nil {
		return nil, false
	}
	return append([]TeamMember(nil), t.Members...), true
}

// TeamBots 返回项目组的成员机器人（顺序与 Members 一致）。
func (a *App) TeamBots(id int) []*Bot {
	t := a.TeamByID(id)
	if t == nil {
		return nil
	}
	out := make([]*Bot, 0, len(t.Members))
	for _, m := range t.Members {
		if b := a.BotByID(m.BotID); b != nil {
			out = append(out, b)
		}
	}
	return out
}

// OpenTeamChat 打开项目组的 leader 主会话；没有时新建一条。
// 团队页/侧栏都用它，避免每次点项目组都新建会话。
//
// 不变量:缓存会话必须属于**当前** leader。
// 换过 leader 之后,旧会话的 BotID 还是上一任——直接复用会让聊天头部继续显示
// 旧机器人(界面报的现象:leader 已改成「项目经理」,标题旁仍写着「通用助手」)。
// 所以这里比对 BotID,不匹配就丢掉缓存、按新 leader 重新找/建。
func (a *App) OpenTeamChat(teamID int) *Session {
	t := a.TeamByID(teamID)
	if t == nil {
		return nil
	}
	if s := a.SessionByID(t.SessionID); s != nil && s.TeamID == t.ID && !s.Archived &&
		s.BotID == t.LeaderID {
		a.SelectSession(s.ID)
		return s
	}
	leader := a.BotByID(t.LeaderID)
	if leader == nil {
		return nil
	}
	// 换 leader 前可能已经有他的会话(他先前以成员身份聊过):优先复用,
	// 免得同一个机器人挂出两条「项目组 · X」。
	if s := a.teamSessionOf(leader.ID, t.ID); s != nil {
		t.SessionID = s.ID
		t.UpdatedAt = a.now()
		a.SelectSession(s.ID)
		a.persist()
		return s
	}
	s := &Session{
		ID: a.id(), Title: "项目组 · " + t.Name, Preview: "项目组 leader 会话",
		Updated: a.now(), BotID: leader.ID, TeamID: t.ID,
	}
	a.Sessions = append([]*Session{s}, a.Sessions...)
	t.SessionID = s.ID
	t.UpdatedAt = a.now()
	a.SelectSession(s.ID)
	a.persist()
	return s
}

// teamSessionOf 找某个机器人在这个项目组里已有的未归档会话(最新的一条)。
// 任务会话不算:成员升为 leader 时,他名下最新的会话很可能是一条任务会话,
// 把它当成 leader 主会话缓存起来,点项目组进的就是一个没法输入的只读会话。
func (a *App) teamSessionOf(botID, teamID int) *Session {
	for _, s := range a.Sessions {
		if s != nil && s.BotID == botID && s.TeamID == teamID && s.TaskID == 0 && !s.Archived {
			return s
		}
	}
	return nil
}

// restartForTeamChange 在成员加入/退出/换基准工作区之后让成员换一个进程:
// 进程的 cwd 在启动时确定，不重启就会继续用旧目录。
// 有轮次在跑就等它结束,空闲就立刻重启;本来就没在跑的机器人不动(见 restartWhenIdle)。
func (a *App) restartForTeamChange(botID int) {
	a.restartWhenIdle(botID)
}

func (a *App) teamNameTaken(name string, exceptID int) bool {
	for _, t := range a.Teams {
		if t == nil || t.ID == exceptID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(t.Name), name) {
			return true
		}
	}
	return false
}

func normalizeTeamIsolation(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case TeamIsolationShared:
		return TeamIsolationShared
	case TeamIsolationWorktree:
		return TeamIsolationWorktree
	default:
		return TeamIsolationCopy
	}
}

// checkTeamIsolation 拒绝还没实现的隔离模式。worktree 只有常量和归一化,没有任何实现:
// 以前选了它会被原样保存,任务却悄悄按 shared 跑。
// 归一化仍然认它,是为了让存量数据保持原样,由 TeamTaskAssign 明确拒绝派单。
func checkTeamIsolation(raw string) error {
	if strings.EqualFold(strings.TrimSpace(raw), TeamIsolationWorktree) {
		return fmt.Errorf("worktree 隔离尚未实现，可选 copy（项目副本）或 shared（共享工作区）")
	}
	return nil
}

// IsolationLabel 是隔离模式给人看的名字;worktree 尚未实现,名字里直接说明。
func IsolationLabel(isolation string) string {
	switch isolation {
	case TeamIsolationShared:
		return "共享工作区（shared）"
	case TeamIsolationWorktree:
		return "git worktree（尚未实现，任务不会派发）"
	default:
		return "项目副本（copy）"
	}
}

func (a *App) teamWorkspace(raw string, exceptID int) (string, error) {
	ws := strings.TrimSpace(raw)
	if ws == "" {
		return "", fmt.Errorf("项目组工作区不能为空")
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return "", fmt.Errorf("工作区路径非法: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("工作区不存在或不是文件夹: %s", abs)
	}
	for _, t := range a.Teams {
		if t == nil || t.ID == exceptID {
			continue
		}
		if samePath(t.Workspace, abs) {
			return "", fmt.Errorf("工作区已被项目组「%s」使用", t.Name)
		}
		if pathWithin(t.Workspace, abs) || pathWithin(abs, t.Workspace) {
			return "", fmt.Errorf("工作区不能与项目组「%s」的工作区嵌套", t.Name)
		}
	}
	return abs, nil
}

func (a *App) teamMembers(leader int, ids []int, exceptTeam int) ([]TeamMember, error) {
	seen := map[int]bool{}
	order := make([]int, 0, len(ids)+1)
	add := func(id int) error {
		if id == 0 || seen[id] {
			return nil
		}
		b := a.BotByID(id)
		if b == nil {
			return fmt.Errorf("机器人 #%d 不存在", id)
		}
		if other := a.TeamOfBot(id); other != nil && other.ID != exceptTeam {
			return fmt.Errorf("机器人「%s」已在项目组「%s」里", b.Name, other.Name)
		}
		seen[id] = true
		order = append(order, id)
		return nil
	}
	if err := add(leader); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err := add(id); err != nil {
			return nil, err
		}
	}
	if len(order) > MaxTeamMembers {
		return nil, fmt.Errorf("项目组成员不能超过 %d 个", MaxTeamMembers)
	}
	now := a.now()
	out := make([]TeamMember, 0, len(order))
	for _, id := range order {
		role := TeamRoleMember
		if id == leader {
			role = TeamRoleLeader
		}
		out = append(out, TeamMember{BotID: id, Role: role, JoinedAt: now})
	}
	return out, nil
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if filepath.Clean(aa) == filepath.Clean(bb) {
		return true
	}
	// Windows 盘符/大小写不敏感;其它平台按原样比较。
	if os.PathSeparator == '\\' {
		return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
	}
	return false
}

// normalizeRestoredTeams 清理落盘的项目组：丢弃坏成员、补默认隔离模式、
// 处理 leader 缺失/重复归属。返回清理后的团队；调用方在 normalizeRestored 里赋值。
func (a *App) normalizeRestoredTeams(teams []*Team) []*Team {
	out := make([]*Team, 0, len(teams))
	claimed := map[int]bool{}
	for _, b := range a.Bots {
		if b != nil {
			b.TeamID = 0
		}
	}
	for _, t := range teams {
		if t == nil || t.ID == 0 || strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Workspace) == "" {
			continue
		}
		t.Isolation = normalizeTeamIsolation(t.Isolation)
		members := make([]TeamMember, 0, len(t.Members))
		seen := map[int]bool{}
		for _, m := range t.Members {
			if m.BotID == 0 || seen[m.BotID] || a.BotByID(m.BotID) == nil {
				continue
			}
			if claimed[m.BotID] {
				continue
			}
			seen[m.BotID] = true
			claimed[m.BotID] = true
			role := TeamRoleMember
			if m.BotID == t.LeaderID {
				role = TeamRoleLeader
			}
			members = append(members, TeamMember{BotID: m.BotID, Role: role, JoinedAt: m.JoinedAt})
		}
		if len(members) == 0 {
			// 空组要保留：用户可以先建组、再在组里创建组员。
			// 以前把成员数不足的组当作脏数据丢掉，重启后空组会无声消失。
			t.Members, t.LeaderID = nil, 0
			out = append(out, t)
			continue
		}
		leaderOK := false
		for _, m := range members {
			if m.BotID == t.LeaderID {
				leaderOK = true
				break
			}
		}
		if !leaderOK {
			t.LeaderID = members[0].BotID
			for i := range members {
				if members[i].BotID == t.LeaderID {
					members[i].Role = TeamRoleLeader
				} else {
					members[i].Role = TeamRoleMember
				}
			}
		}
		t.Members = members
		for _, m := range members {
			if b := a.BotByID(m.BotID); b != nil {
				b.TeamID = t.ID
			}
		}
		out = append(out, t)
	}
	return out
}

// teamTaskIDs 给恢复时推进 nextID 用；任务/记忆层加入后继续扩展。
