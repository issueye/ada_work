package app

// orchestration.go 是「机器人编排」:编排不再是独立的项目组实体,而是挂在
// leader 机器人自己身上的一份名单与任务基准。
//
// 模型:
//   - leader 就是拥有 Orchestration 的那个机器人;没有单独的组 id、组名、组家目录。
//   - Members 是名单(botId + 角色),leader 本人也在名单里(role=leader);
//     成员可以同时出现在多个 leader 的名单里(一机器人一组约束已删)。
//   - Workspace 是任务的基准工作区,是**任务属性**:派单时快照进 BotTask.Workspace。
//     成员的常驻进程仍用它自己的 Bot.Workspace,不被编排改写。
//   - Isolation copy(默认,每个任务在基准的副本里跑)| shared(任务直接在基准
//     工作区跑,同成员串行且与成员自身会话互斥,见 bot_task_ops.go)。
//     worktree 仍未实现:设置时拒绝,存量值派单时明确报错。

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	MaxOrchMembers = 8

	IsolationCopy     = "copy"
	IsolationShared   = "shared"
	IsolationWorktree = "worktree"

	// OrchRoleLeader 是名单里 leader 本人的角色;其余成员的 Role 是自由文本
	// (如「前端」「测试」),空表示未指定,展示时按 OrchRoleMember 理解。
	OrchRoleLeader = "leader"
	OrchRoleMember = "member"
)

// Orchestration 是 leader 机器人身上的编排配置;nil 表示这个机器人没有编排。
type Orchestration struct {
	// LeaderID 是拥有这份编排的机器人 id。落盘时它就是所在 Bot 的 id,不重复存;
	// 运行时由 OrchestrationOf/归一化填好,方便引擎按 leader 键工作。
	LeaderID int          `json:"-"`
	Members  []OrchMember `json:"members,omitempty"`
	// Workspace 是任务基准工作区;派单时快照进任务,之后改这里不影响已派任务。
	Workspace string `json:"workspace"`
	// Isolation 是隔离模式:copy(默认)| shared;worktree 未实现(见文件头)。
	Isolation string `json:"isolation,omitempty"`
	// CopyExclude 是副本自定义排除规则(上限 MaxCopyExcludes 条,模式语义
	// 见 bot_task_copy_exclude.go)。
	CopyExclude []string `json:"copyExclude,omitempty"`
	// CopyUseGitignore 控制副本是否按 .gitignore 排除未跟踪文件;
	// nil 表示默认开,显式 false 才关。
	CopyUseGitignore *bool `json:"copyUseGitignore,omitempty"`
	// SharePlugins 为 true 时任务进程装载编排共享插件目录(OrchPluginsDir);
	// 创建编排时默认开启。
	SharePlugins bool `json:"sharePlugins,omitempty"`
	// Watch 是这份编排的 leader 监听覆盖;nil 表示跟随全局偏好/环境变量。
	Watch     *OrchWatch `json:"watch,omitempty"`
	CreatedAt time.Time  `json:"createdAt,omitempty"`
	UpdatedAt time.Time  `json:"updatedAt,omitempty"`
}

// OrchMember 是名单里的一个机器人;leader 本人也在内,Role 为 leader。
type OrchMember struct {
	BotID    int       `json:"botId"`
	Role     string    `json:"role,omitempty"`
	JoinedAt time.Time `json:"joinedAt,omitempty"`
}

// OrchWatch 是单份编排的监听覆盖;零值字段表示该项跟随全局。
type OrchWatch struct {
	Off             bool `json:"off,omitempty"`
	IdleMinutes     int  `json:"idleMinutes,omitempty"`
	LongMinutes     int  `json:"longMinutes,omitempty"`
	CooldownMinutes int  `json:"cooldownMinutes,omitempty"`
	MaxPerHour      int  `json:"maxPerHour,omitempty"`
}

// OrchInput 是创建/修改编排的输入。Members 可含可不含 leader 本人(自动并入);
// MemberRoles 给成员的自由文本角色(leader 的角色恒为 leader,忽略此表)。
type OrchInput struct {
	Workspace    string
	Members      []int
	MemberRoles  map[int]string
	Isolation    string
	SharePlugins *bool
	// CopyExclude 只在 CopyExcludeSet 时改(区分「没传」与「传空列表清空」)。
	CopyExclude      []string
	CopyExcludeSet   bool
	CopyUseGitignore *bool
	Watch            *OrchWatch
	WatchSet         bool
}

// OrchestrationOf 返回某个 leader 的编排;机器人不存在或没有编排时返回 nil。
func (a *App) OrchestrationOf(leaderID int) *Orchestration {
	b := a.BotByID(leaderID)
	if b == nil || b.Orchestration == nil {
		return nil
	}
	b.Orchestration.LeaderID = leaderID
	return b.Orchestration
}

// LeadersOf 返回 botID 出现在哪些 leader 的名单里(含它自己的编排),按机器人顺序。
func (a *App) LeadersOf(botID int) []int {
	if botID == 0 {
		return nil
	}
	var out []int
	for _, b := range a.Bots {
		if b != nil && b.Orchestration != nil && b.Orchestration.HasMember(botID) {
			out = append(out, b.ID)
		}
	}
	return out
}

// HasMember 判断机器人是否在名单里(leader 本人也算)。
func (o *Orchestration) HasMember(botID int) bool {
	if o == nil {
		return false
	}
	for _, m := range o.Members {
		if m.BotID == botID {
			return true
		}
	}
	return false
}

// MemberRole 返回成员角色;不是成员时为空,成员未填角色时为 member。
func (o *Orchestration) MemberRole(botID int) string {
	if o == nil {
		return ""
	}
	for _, m := range o.Members {
		if m.BotID == botID {
			if strings.TrimSpace(m.Role) == "" {
				return OrchRoleMember
			}
			return m.Role
		}
	}
	return ""
}

// MemberIDs 返回名单 id 的稳定副本(按加入顺序,含 leader)。
func (o *Orchestration) MemberIDs() []int {
	if o == nil {
		return nil
	}
	out := make([]int, 0, len(o.Members))
	for _, m := range o.Members {
		out = append(out, m.BotID)
	}
	return out
}

// RosterIDs 返回除 leader 外的成员 id;空表示编排还没有可派单的名单。
func (o *Orchestration) RosterIDs() []int {
	if o == nil {
		return nil
	}
	out := make([]int, 0, len(o.Members))
	for _, m := range o.Members {
		if m.BotID != o.LeaderID {
			out = append(out, m.BotID)
		}
	}
	return out
}

// EffectiveWorkspace 返回机器人进程实际使用的工作区:
// 任务进程克隆(TaskWorkspace 非空)用任务的目录(copy 副本或 shared 基准),
// 常驻进程用机器人自己的 Workspace——编排不再改写成员的常驻 cwd。
func (a *App) EffectiveWorkspace(b *Bot) string {
	if b == nil {
		return ""
	}
	if b.TaskWorkspace != "" {
		return b.TaskWorkspace
	}
	return b.Workspace
}

// SetOrchestration 给 leader 创建或整体更新编排并落盘。
// 已有编排时按输入覆盖名单与配置(未传的 CopyExclude/Watch/SharePlugins 保持原值,
// 语义见 OrchInput);成员可同时在多个 leader 名单里,不做互斥检查。
func (a *App) SetOrchestration(leaderID int, in OrchInput) (*Orchestration, error) {
	leader := a.BotByID(leaderID)
	if leader == nil {
		return nil, fmt.Errorf("leader 机器人不存在")
	}
	if err := checkIsolation(in.Isolation); err != nil {
		return nil, err
	}
	ws, err := orchWorkspace(in.Workspace)
	if err != nil {
		return nil, err
	}
	members, err := a.orchMembers(leaderID, in.Members, in.MemberRoles)
	if err != nil {
		return nil, err
	}
	var copyExclude []string
	// 新建时传了规则就生效;更新时靠 CopyExcludeSet 区分没传与传空清空。
	if in.CopyExcludeSet || (leader.Orchestration == nil && in.CopyExclude != nil) {
		copyExclude, err = validateCopyExclude(in.CopyExclude)
		if err != nil {
			return nil, err
		}
	}
	now := a.now()
	o := leader.Orchestration
	created := o == nil
	var removed []int
	if !created {
		keep := map[int]bool{}
		for _, m := range members {
			keep[m.BotID] = true
		}
		for _, m := range o.Members {
			if !keep[m.BotID] {
				removed = append(removed, m.BotID)
			}
		}
	}
	shareChanged := false
	if !created && in.SharePlugins != nil && *in.SharePlugins != o.SharePlugins {
		shareChanged = true
	}
	if created {
		o = &Orchestration{CreatedAt: now, SharePlugins: true}
	}
	o.LeaderID = leaderID
	o.Workspace = ws
	o.Members = members
	if strings.TrimSpace(in.Isolation) != "" || created {
		o.Isolation = normalizeIsolation(in.Isolation)
	}
	if in.SharePlugins != nil {
		o.SharePlugins = *in.SharePlugins
	}
	if in.CopyExcludeSet || (created && in.CopyExclude != nil) {
		o.CopyExclude = copyExclude
	}
	if in.CopyUseGitignore != nil {
		o.CopyUseGitignore = in.CopyUseGitignore
	}
	if in.WatchSet {
		o.Watch = in.Watch
	}
	o.UpdatedAt = now
	leader.Orchestration = o
	// 整体更新移出的成员与 RemoveOrchMember 同口径:它名下本 leader 的
	// 未结束任务先收掉,结果不再应用回基准;别的 leader 的任务不受影响。
	for _, botID := range removed {
		a.cancelTasksOfMember(leaderID, botID, "执行者已移出编排名单")
		if a.Bus != nil {
			a.Bus.RemoveForBotTopics(botID, "sys/bot/"+strconv.Itoa(leaderID)+"/task",
				"sys/bot/"+strconv.Itoa(leaderID)+"/#", "sys/bot/"+strconv.Itoa(leaderID)+"/+")
		}
	}
	if err := a.ensureOrchDirs(leaderID); err != nil {
		return nil, err
	}
	a.ensureLeaderRoleSkill(leaderID)
	a.persist()
	// leader 常驻进程的环境带编排技能/插件目录:新建编排或切换共享插件后
	// 换一次进程才生效;有轮次在跑就等它结束(调用方自己建编排时不打断本轮)。
	// 成员常驻进程不受名单影响,不重启。
	if created || shareChanged {
		a.restartForOrchChange(leaderID)
	}
	return o, nil
}

// DeleteOrchestration 删除 leader 的编排:取消并清掉它名下的任务与任务会话,
// 共享记忆 leader 作用域一并清掉;机器人与成员本身不动。
func (a *App) DeleteOrchestration(leaderID int) error {
	leader := a.BotByID(leaderID)
	if leader == nil || leader.Orchestration == nil {
		return fmt.Errorf("编排不存在")
	}
	for _, task := range a.Tasks {
		if task == nil || task.LeaderID != leaderID {
			continue
		}
		if task.Status == BotTaskRunning {
			if a.Engine != nil && task.Turn != 0 {
				_ = a.Engine.Cancel(task.BotID, task.Turn)
			}
			a.stopTaskProcess(task)
		}
		_ = os.RemoveAll(a.BotTaskCopyDir(leaderID, task.ID))
		_ = os.RemoveAll(a.BotTaskDir(leaderID, task.ID))
		a.closeBotTaskWait(task)
	}
	tasks := a.Tasks[:0]
	for _, task := range a.Tasks {
		if task != nil && task.LeaderID != leaderID {
			tasks = append(tasks, task)
		}
	}
	a.Tasks = tasks
	sessions := a.Sessions[:0]
	removedActive := false
	for _, s := range a.Sessions {
		if s != nil && s.TaskID != 0 && a.BotTaskByID(s.TaskID) == nil {
			// 上面刚清掉的任务的会话;别的 leader 的任务会话 BotTaskByID 还查得到。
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
	if a.Bus != nil {
		a.Bus.RemoveForLeader(leaderID)
	}
	a.forgetLeaderMemoryScope(leaderID)
	leader.Orchestration = nil
	a.persist()
	return nil
}

// SetOrchWatch 只切换某份编排的 leader 监听开关:名单、角色、阈值覆盖与
// 其余编排配置原样保留。关是本编排覆盖(OrchWatch.Off),开则清掉 Off
// 回到跟随全局;全局本身关闭时开也只是解除本编排的关闭。
func (a *App) SetOrchWatch(leaderID int, on bool) error {
	o := a.OrchestrationOf(leaderID)
	if o == nil {
		return fmt.Errorf("编排不存在")
	}
	w := OrchWatch{}
	if o.Watch != nil {
		w = *o.Watch
	}
	w.Off = !on
	o.Watch = &w
	o.UpdatedAt = a.now()
	a.persist()
	return nil
}

// OrchWatchEnabled 报告某份编排此刻是否真的在监听:全局开关与本编排
// 覆盖都开才算开。没有编排返回 false。
func (a *App) OrchWatchEnabled(leaderID int) bool {
	o := a.OrchestrationOf(leaderID)
	if o == nil {
		return false
	}
	return a.WatchConfig().forOrch(o).Enabled
}

// AddOrchMember 把机器人加进 leader 的名单(可同时在多个名单里)。
func (a *App) AddOrchMember(leaderID, botID int, role string) error {
	o := a.OrchestrationOf(leaderID)
	if o == nil {
		return fmt.Errorf("编排不存在")
	}
	if a.BotByID(botID) == nil {
		return fmt.Errorf("机器人不存在")
	}
	if o.HasMember(botID) {
		return fmt.Errorf("机器人已经在名单里")
	}
	if len(o.Members) >= MaxOrchMembers {
		return fmt.Errorf("编排成员已达上限 %d", MaxOrchMembers)
	}
	o.Members = append(o.Members, OrchMember{BotID: botID, Role: cleanOrchRole(role), JoinedAt: a.now()})
	o.UpdatedAt = a.now()
	a.persist()
	return nil
}

// CreateOrchMember 直接新建一名成员并加进名单:机器人记录与成员身份一次成型。
// 新成员的常驻工作区默认用编排基准(它自己的 Workspace,之后可单独改)。
func (a *App) CreateOrchMember(leaderID int, b Bot) (*Bot, error) {
	o := a.OrchestrationOf(leaderID)
	if o == nil {
		return nil, fmt.Errorf("编排不存在")
	}
	if len(o.Members) >= MaxOrchMembers {
		return nil, fmt.Errorf("编排成员已达上限 %d", MaxOrchMembers)
	}
	if strings.TrimSpace(b.Workspace) == "" {
		b.Workspace = o.Workspace
	}
	bot, err := a.newBot(b)
	if err != nil {
		return nil, err
	}
	o.Members = append(o.Members, OrchMember{BotID: bot.ID, Role: OrchRoleMember, JoinedAt: a.now()})
	o.UpdatedAt = a.now()
	a.StartBot(bot.ID)
	a.persist()
	return bot, nil
}

// RemoveOrchMember 把成员移出名单;leader 本人不能移(删编排用 DeleteOrchestration)。
// 它名下未结束的任务先收掉,结果不再应用回基准工作区。
func (a *App) RemoveOrchMember(leaderID, botID int) error {
	o := a.OrchestrationOf(leaderID)
	if o == nil {
		return fmt.Errorf("编排不存在")
	}
	if botID == leaderID {
		return fmt.Errorf("leader 不能移出自己的编排;要解散请删除编排")
	}
	for i, m := range o.Members {
		if m.BotID != botID {
			continue
		}
		a.cancelTasksOfMember(leaderID, botID, "执行者已移出编排名单")
		o.Members = append(o.Members[:i], o.Members[i+1:]...)
		if a.Bus != nil {
			a.Bus.RemoveForBotTopics(botID, "sys/bot/"+strconv.Itoa(leaderID)+"/task",
				"sys/bot/"+strconv.Itoa(leaderID)+"/#", "sys/bot/"+strconv.Itoa(leaderID)+"/+")
		}
		o.UpdatedAt = a.now()
		a.persist()
		return nil
	}
	return fmt.Errorf("机器人不在名单里")
}

// detachDeletedBotFromOrchs 把刚被删掉的机器人从所有名单里摘掉;
// 它自己的编排随机器人一起消失,名下任务由删除路径先取消(见 bot_remove.go)。
func (a *App) detachDeletedBotFromOrchs(botID int) {
	for _, b := range a.Bots {
		if b == nil || b.Orchestration == nil || b.ID == botID {
			continue
		}
		o := b.Orchestration
		kept := o.Members[:0]
		for _, m := range o.Members {
			if m.BotID != botID {
				kept = append(kept, m)
			}
		}
		if len(kept) != len(o.Members) {
			o.Members = kept
			o.UpdatedAt = a.now()
		}
	}
}

// restartForOrchChange 在进程级编排输入(共享插件/技能目录)变化后换进程;
// 有轮次在跑就等它结束,空闲就立刻重启(见 restartWhenIdle)。
func (a *App) restartForOrchChange(botID int) {
	a.restartWhenIdle(botID)
}

func cleanOrchRole(role string) string {
	role = strings.TrimSpace(role)
	if role == OrchRoleLeader {
		return OrchRoleMember
	}
	if r := []rune(role); len(r) > 24 {
		role = string(r[:24])
	}
	return role
}

func normalizeIsolation(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case IsolationShared:
		return IsolationShared
	case IsolationWorktree:
		return IsolationWorktree
	default:
		return IsolationCopy
	}
}

// checkIsolation 拒绝还没实现的隔离模式。worktree 只有常量和归一化,没有实现:
// 选了它会被原样保存,任务却悄悄按 shared 跑。归一化仍认它,是为了让存量数据
// 保持原样,由派单明确拒绝。
func checkIsolation(raw string) error {
	if strings.EqualFold(strings.TrimSpace(raw), IsolationWorktree) {
		return fmt.Errorf("worktree 隔离尚未实现，可选 copy（任务副本）或 shared（共享工作区）")
	}
	return nil
}

// IsolationLabel 是隔离模式给人看的名字;worktree 尚未实现,名字里直接说明。
func IsolationLabel(isolation string) string {
	switch isolation {
	case IsolationShared:
		return "共享工作区（shared）"
	case IsolationWorktree:
		return "git worktree（尚未实现，任务不会派发）"
	default:
		return "任务副本（copy）"
	}
}

// orchWorkspace 校验编排基准工作区:必须是已存在的目录。
// 不再要求跨编排唯一/不嵌套:多个 leader 可以编排同一个项目,
// copy 靠基线应用报冲突,shared 靠写集与同成员串行调度。
func orchWorkspace(raw string) (string, error) {
	ws := strings.TrimSpace(raw)
	if ws == "" {
		return "", fmt.Errorf("编排基准工作区不能为空")
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return "", fmt.Errorf("工作区路径非法: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("工作区不存在或不是文件夹: %s", abs)
	}
	return abs, nil
}

// orchMembers 组装名单:leader 自动并入且恒在首位,成员去重并校验存在。
// 不查它是否已在别的名单里——多 leader 引用同一成员是新模型的常态。
func (a *App) orchMembers(leaderID int, ids []int, roles map[int]string) ([]OrchMember, error) {
	now := a.now()
	seen := map[int]bool{leaderID: true}
	out := []OrchMember{{BotID: leaderID, Role: OrchRoleLeader, JoinedAt: now}}
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		if a.BotByID(id) == nil {
			return nil, fmt.Errorf("机器人 #%d 不存在", id)
		}
		seen[id] = true
		role := cleanOrchRole(roles[id])
		if role == "" {
			role = OrchRoleMember
		}
		out = append(out, OrchMember{BotID: id, Role: role, JoinedAt: now})
	}
	if len(out) > MaxOrchMembers {
		return nil, fmt.Errorf("编排成员不能超过 %d 个", MaxOrchMembers)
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

// normalizeRestoredOrchs 清理落盘的编排:丢弃坏成员、补 leader 本人、
// 补默认隔离模式;基准工作区为空的编排整份丢弃(没有基准就没法派单)。
func (a *App) normalizeRestoredOrchs() {
	for _, b := range a.Bots {
		if b == nil || b.Orchestration == nil {
			continue
		}
		o := b.Orchestration
		if strings.TrimSpace(o.Workspace) == "" {
			b.Orchestration = nil
			continue
		}
		o.LeaderID = b.ID
		o.Isolation = normalizeIsolation(o.Isolation)
		seen := map[int]bool{}
		members := make([]OrchMember, 0, len(o.Members)+1)
		members = append(members, OrchMember{BotID: b.ID, Role: OrchRoleLeader})
		seen[b.ID] = true
		for _, m := range o.Members {
			if m.BotID == 0 || seen[m.BotID] || a.BotByID(m.BotID) == nil {
				continue
			}
			seen[m.BotID] = true
			role := cleanOrchRole(m.Role)
			if role == "" {
				role = OrchRoleMember
			}
			members = append(members, OrchMember{BotID: m.BotID, Role: role, JoinedAt: m.JoinedAt})
			if len(members) >= MaxOrchMembers {
				break
			}
		}
		o.Members = members
	}
}

// OpenLeaderChat 打开 leader 自己的会话(没有就新建)。
func (a *App) OpenLeaderChat(leaderID int) bool {
	if a.OrchestrationOf(leaderID) == nil {
		return false
	}
	return a.OpenBotChat(leaderID)
}
