// Package bot 管理机器人进程:一个工作目录一个 agent 进程,pty 外的事件
// 都经 stdio 回到这里（自研 RPC）,
// 再由这里写成会话消息/工具卡片/计划。
package bot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

// 一轮回答的时长策略见 app.TurnIdleTimeout / app.TurnMaxTimeout:
// 真正判死的是「多久没有新进展」,不是总时长 —— 工具多的长任务几分钟没有事件
// 是正常的,写死的短阈值会把它们误杀(context deadline exceeded 多半就是这么来的)。

// Supervisor 按工作目录管理进程实例:同目录的多个机器人共享一个 RPC 进程与
// 一条连接,也不会因此启动第二个进程。
type Supervisor struct {
	app  *app.App
	args []string

	mu        sync.Mutex
	instances map[string]*instance
	nextID    int
	closing   atomic.Bool
	// keeper 是「期望运行」的集合,按 InstanceKey 索引;崩溃后按退避重试,
	// 用户主动停止或成员被删光就撤掉目标。字段初始化见 keeperNew。
	desired       map[string]*keepTarget
	restartBase   time.Duration
	restartMax    time.Duration
	restartLimit  int
	restartWindow time.Duration
	stableAfter   time.Duration
	// startFn 让测试替换实际启动(默认是 s.start);保活策略与进程启动解耦。
	startFn func(*app.Bot, bool) error
	// cancels 保存每一轮正在进行的调用；canceled 标记由用户主动终止的轮次。
	cancels  map[int]context.CancelFunc
	canceled map[int]bool
	// reqSeq 给审批与提问的 id 提供宿主内唯一的序号(见 nextRequestSeq)。
	reqSeq atomic.Int64
	// terminal 是桌面插件宿主里的共享 PTY 控制台；pty_console 的 agent 工具
	// 经 host.invoke 的 terminal 扩展读写它，与右侧抽屉看到的是同一个会话。
	terminal atomic.Pointer[plugins.Host]
	// rpcLink 是桌面 RPC 连接子进程（供移动端监听或中继）的状态与生命周期。
	rpcLink rpcLinkState
}

type instance struct {
	id int
	// key 是实例键(目录 + 环境指纹);workspace 只用于展示与 cwd。
	key       string
	workspace string
	cmd       *exec.Cmd
	log       string
	state     app.BotState
	pid       int
	err       string

	rpc          engine
	rpcReady     chan struct{}
	rpcErr       string
	rpcCreateMu  sync.Mutex
	rpcSessions  map[int]string
	rpcBindings  map[string]rpcBinding
	rpcTurns     map[int]string
	rpcApprovals map[string]chan bool
	rpcQuestions map[string]chan []app.ItemAnswer
	rpcA2UI      map[string]chan a2uiResult
	// caps 是 agent 在 initialize 里报告的能力清单;进程级,同工作区的机器人共享。
	// nil 表示对端没报告(非 ada 的 RPC agent),界面显示「未知」而不是 0。
	caps *app.Capabilities

	// lastActivity 是最近一次收到进展的时间(会话更新/工具事件/审批请求),
	// idleHit 记这一轮是不是被「长时间没有新进展」掐断的。
	lastActivity atomic.Int64
	idleHit      atomic.Bool
	// 同机器人可并发多个回合（不同会话）；空闲看门狗必须按 turn 分别记进展，
	// 否则 A 会话卡住时 B 的进展会一直给 A 续命。无 turn 的打点（测试/全局事件）
	// 仍落到 lastActivity，idleFor 读取。
	activityMu   sync.Mutex
	turnActivity map[int]time.Time
	turnIdleHits map[int]bool

	bots     map[int]struct{}
	stopping atomic.Bool
}

// touch 记录一次进展(会话更新、工具事件、审批请求都算)。
func (r *instance) touch() { r.lastActivity.Store(time.Now().UnixNano()) }

// touchTurn 记某一轮自身的进展；共用 lastActivity 只作为没有 turn 的踢点兜底。
func (r *instance) touchTurn(turn int) {
	now := time.Now()
	r.lastActivity.Store(now.UnixNano())
	if turn == 0 {
		return
	}
	r.activityMu.Lock()
	if r.turnActivity == nil {
		r.turnActivity = map[int]time.Time{}
	}
	r.turnActivity[turn] = now
	r.activityMu.Unlock()
}

// idleForTurn 返回这一轮自己的沉默时长；没有按 turn 的记录（旧测试只调
// touch）才回落到实例级 lastActivity。
func (r *instance) idleForTurn(turn int) time.Duration {
	r.activityMu.Lock()
	last, ok := r.turnActivity[turn]
	r.activityMu.Unlock()
	if !ok {
		return r.idleFor()
	}
	if last.IsZero() {
		return 0
	}
	return time.Since(last)
}

func (r *instance) clearTurnIdle(turn int) {
	r.idleHit.Store(false)
	r.activityMu.Lock()
	if r.turnIdleHits != nil {
		delete(r.turnIdleHits, turn)
	}
	r.activityMu.Unlock()
}

func (r *instance) markTurnIdle(turn int) {
	r.idleHit.Store(true)
	r.activityMu.Lock()
	if r.turnIdleHits == nil {
		r.turnIdleHits = map[int]bool{}
	}
	r.turnIdleHits[turn] = true
	r.activityMu.Unlock()
}

func (r *instance) turnIdleHit(turn int) bool {
	r.activityMu.Lock()
	defer r.activityMu.Unlock()
	return r.turnIdleHits[turn]
}

func (r *instance) forgetTurnActivity(turn int) {
	r.activityMu.Lock()
	delete(r.turnActivity, turn)
	delete(r.turnIdleHits, turn)
	r.activityMu.Unlock()
}

// idleFor 返回距离最近一次进展的时长;还没打过点时按 0 处理。
func (r *instance) idleFor() time.Duration {
	last := r.lastActivity.Load()
	if last == 0 {
		return 0
	}
	return time.Since(time.Unix(0, last))
}

// watchIdle 是「长时间没有新进展」的看门狗:超过 idle 没有事件时,先让 agent
// 停下这一轮(session/cancel),再取消本地等待。总时长仍由 maxCtx 兜底。
func (s *Supervisor) watchIdle(r *instance, turn int, idle time.Duration, maxCtx context.Context, cancel context.CancelFunc, stop <-chan struct{}) {
	tick := time.Second
	if idle > 0 && idle < tick {
		tick = idle
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-maxCtx.Done():
			return
		case <-t.C:
			if r.idleForTurn(turn) <= idle {
				continue
			}
			r.markTurnIdle(turn)
			s.mu.Lock()
			sid := r.rpcTurns[turn]
			s.mu.Unlock()
			if sid != "" && r.rpc != nil {
				cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = r.rpc.Cancel(cctx, sid)
				ccancel()
			}
			cancel()
			return
		}
	}
}

// touchAgentSession 把 agent 的 session 级事件记到它当前绑定那一轮上：同机器人
// 多会话并发时，A 的进展不能替 B 续命。结束后的迟到事件不再给已收尾的轮次续命。
func (s *Supervisor) touchAgentSession(r *instance, sessionID string) {
	s.mu.Lock()
	bind := r.rpcBindings[sessionID]
	s.mu.Unlock()
	if bind.Turn != 0 && !bind.Ended {
		r.touchTurn(bind.Turn)
		return
	}
	r.touch()
}

// rpcBinding 把 agent 侧 sessionId 关联到发起这一轮的会话。
type rpcBinding struct {
	BotID int
	Turn  int
	// SessionID 是宿主侧会话 id;等待唤醒登记与「完成后唤醒发起方」需要它。
	SessionID int
	// Ended 表示这一轮已经收尾。绑定不删:回顾在回合结束后才写记忆、才上报结果,
	// 删掉会让 host.memory.write 认不出调用方。但结束之后只接受回顾结果,
	// 其它晚到的更新会改写已经收尾的消息,仍然丢弃。
	Ended bool
	// Child 表示子代理会话的身份绑定:继承父机器人供反向方法
	// (search_code/memory 等)认机器人,但子会话自身的流式更新
	// 不经它落界面——进度走父轮卡片、续聊走完成回调,双路落
	// 会重复显示。
	Child bool
}

// BotForAgentSession 返回某个 agent 会话所属的机器人。宿主扩展(统一记忆)用它
// 把「agent 侧传来的 sessionId」解析成身份;解析不到就拒绝写入,不允许匿名全局写。
func (s *Supervisor) BotForAgentSession(id string) (int, bool) {
	if s == nil || strings.TrimSpace(id) == "" {
		return 0, false
	}
	s.mu.Lock()
	for _, r := range s.instances {
		if r == nil {
			continue
		}
		if b, ok := r.rpcBindings[id]; ok {
			s.mu.Unlock()
			return b.BotID, true
		}
	}
	s.mu.Unlock()
	// 子代理会话继承父机器人(与 binding 同口径)。
	if s.app != nil {
		if botID, _, _, _, found := s.app.SubagentParentOf(id); found {
			return botID, true
		}
	}
	return 0, false
}

// NewSupervisor 用宿主设置构造进程管理(agent 路径缺省回落 ADA_BOT_RUNTIME)。
func NewSupervisor(a *app.App) (*Supervisor, error) {
	args, err := runtimeArgs(os.Getenv("ADA_BOT_RUNTIME_ARGS"))
	if err != nil {
		return nil, err
	}
	sup := &Supervisor{
		app: a, args: args,
		instances:     map[string]*instance{},
		cancels:       map[int]context.CancelFunc{},
		canceled:      map[int]bool{},
		desired:       map[string]*keepTarget{},
		restartBase:   defaultRestartBase,
		restartMax:    defaultRestartMax,
		restartLimit:  defaultRestartLimit,
		restartWindow: defaultRestartWindow,
		stableAfter:   defaultStableAfter,
	}
	// 桌面新建会话实时推给已连接的移动端;网关未启动/机器人未选中时转发层自会丢弃。
	a.SetSessionCreatedHook(func(info app.SessionCreatedInfo) {
		sup.rpcLink.forwardSessionCreated(info)
	})
	return sup, nil
}

// runtimeArgs 把 ADA_BOT_RUNTIME_ARGS 解析成命令行参数数组(JSON 字符串数组)。
func runtimeArgs(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var args []string
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil, fmt.Errorf("ADA_BOT_RUNTIME_ARGS 必须是 JSON 字符串数组: %w", err)
	}
	return args, nil
}

var _ app.BotEngine = (*Supervisor)(nil)

// InstanceInfo is a read-only view of one workspace process, for diagnostics
// and a future process panel.
type InstanceInfo struct {
	Key       string
	Workspace string
	PID       int
	Bots      int
	State     app.BotState
	Err       string
}

// Instances returns the live workspace instances.
func (s *Supervisor) Instances() []InstanceInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]InstanceInfo, 0, len(s.instances))
	for _, r := range s.instances {
		out = append(out, InstanceInfo{
			Key: r.key, Workspace: r.workspace, PID: r.pid, Bots: len(r.bots),
			State: r.state, Err: r.err,
		})
	}
	return out
}

// StopInstance 结束一个工作区进程实例所服务的全部机器人；与 Stop 的逐成员
// 停止组合，最后一个成员离开时现有清理逻辑会杀进程并停止自动重启。
func (s *Supervisor) StopInstance(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("缺少进程实例 key")
	}
	s.mu.Lock()
	r := s.instances[key]
	if r == nil {
		s.mu.Unlock()
		return nil
	}
	ids := make([]int, 0, len(r.bots))
	for id := range r.bots {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		if err := s.Stop(id); err != nil {
			return err
		}
	}
	return nil
}

// Start 确保机器人的工作区有一个进程,并把它加为成员。
// 这是手动/按需入口(用户点机器人、发消息、agent 调 bot_send),会清零保活预算。
func (s *Supervisor) Start(b *app.Bot) error { return s.start(b, true) }

// start 是 Start 的实现。manual 为 false 时是保活重试:不能把重试预算清零,
// 否则会退化成无限重启。
func (s *Supervisor) start(b *app.Bot, manual bool) error {
	if b == nil {
		return errors.New("机器人不存在")
	}
	runtimePath, err := s.runtimePath()
	if err != nil {
		return err
	}
	key := app.InstanceKey(b)
	if manual {
		s.resetForManualStart(key)
	}
	s.mu.Lock()
	if s.closing.Load() {
		s.mu.Unlock()
		return errors.New("窗口正在关闭")
	}
	if r, ok := s.instances[key]; ok {
		r.bots[b.ID] = struct{}{}
		s.mu.Unlock()
		s.noteMember(key, b.ID)
		state, pid, errText := r.state, r.pid, r.err
		workspace, caps := r.workspace, r.caps
		s.app.SetBotState(b.ID, state, pid, errText)
		// 同工作区的机器人共享进程,也共享这份能力清单。
		s.app.SetBotCaps(b.ID, caps)
		if state == app.BotRunning {
			s.app.SetBotInfo(b.ID, workspace)
		}
		return nil
	}
	ws := s.app.EffectiveWorkspace(b)
	info, err := os.Stat(ws)
	if err != nil || !info.IsDir() {
		s.mu.Unlock()
		return configErrorf("工作目录不存在或不是文件夹: %s", ws)
	}
	// 临时文件目录在进程启动前就建好：os.TempDir() 只读环境变量，不会替我们建目录。
	// 对 copy 任务，ws 是任务副本，所以这里建的是副本自己的 .ada_tmp，不会污染基准项目。
	if err := os.MkdirAll(app.WorkspaceTempDir(ws), 0o755); err != nil {
		s.mu.Unlock()
		return configErrorf("创建临时目录失败: %v", err)
	}
	s.nextID++
	members := s.app.BotIDsInWorkspace(b)
	if len(members) == 0 {
		members = []int{b.ID}
	}
	bots := make(map[int]struct{}, len(members))
	for _, id := range members {
		bots[id] = struct{}{}
	}
	r := &instance{
		id: s.nextID, workspace: ws, key: key,
		state: app.BotStarting, bots: bots,
		rpcReady:     make(chan struct{}),
		rpcSessions:  map[int]string{},
		rpcBindings:  map[string]rpcBinding{},
		rpcTurns:     map[int]string{},
		rpcApprovals: map[string]chan bool{},
		rpcQuestions: map[string]chan []app.ItemAnswer{},
		rpcA2UI:      map[string]chan a2uiResult{},
	}
	s.instances[key] = r
	s.mu.Unlock()
	for _, id := range members {
		s.noteMember(key, id)
	}

	s.setState(r, app.BotStarting, 0, "")
	return s.startRPC(r, b, runtimePath)
}

// baseEnv 是 agent 进程的环境:机器人身份 + 供应商 + 机器人自定义变量。
func (s *Supervisor) baseEnv(b *app.Bot) []string {
	ws := s.app.EffectiveWorkspace(b)
	env := append(os.Environ(),
		EnvName+"="+b.Name,
		EnvModel+"="+b.Model,
		// 系统提示拼装顺序:SOUL.md(人格)在前、Instruction(职责)在后,
		// 临时文件规则最后追加。契约见 app.BotInstructionWithSoul。
		EnvInstruction+"="+workspaceTempInstruction(s.app.BotInstructionWithSoul(b), ws),
		EnvWorkspace+"="+ws,
		EnvPermission+"="+app.EffectivePermission(b.Permission),
		EnvPlannerModel+"="+strings.TrimSpace(b.PlannerModel),
		EnvExecutorModel+"="+strings.TrimSpace(b.ExecutorModel),
		EnvTurnTokenBudget+"="+strconv.Itoa(max(b.TurnTokenBudget, 0)),
	)
	if preset := strings.TrimSpace(s.app.Prefs.AgentPreset); preset != "" {
		env = setEnv(env, "ADA_GO_AGENT_PRESET", preset)
	}
	if provider := strings.TrimSpace(s.app.Prefs.Provider); provider != "" {
		env = setEnv(env, "ADA_LLM_PROVIDER", provider)
		// 会话回顾要多调一次模型:回放 preset 默认关着它,真实供应商下才打开。
		// 用户在插件列表里停用它仍然优先——agent 侧先应用 enable,再应用 disable。
		if provider != "replay" {
			env = setEnv(env, "ADA_RPC_ENABLE_PLUGINS", "retrospect")
		}
	}
	if endpoint := strings.TrimSpace(s.app.Prefs.Endpoint); endpoint != "" {
		env = setEnv(env, "ADA_LLM_ENDPOINT", endpoint)
	}
	// 模型优先用这个机器人自己选的;没选才跟随供应商默认(全局设置)。
	model := strings.TrimSpace(b.Model)
	if model == "" {
		model = strings.TrimSpace(s.app.Prefs.Model)
	}
	if model != "" {
		env = setEnv(env, "ADA_LLM_MODEL", model)
	}
	// 模型窗口与摘要阈值来自桌面供应商配置：运行时据此判断何时自动压缩；
	// 未配置时不下发，由 agent-loop 使用默认阈值/保守窗口。
	if window := s.app.ContextWindowFor(model); window > 0 {
		env = setEnv(env, "ADA_LLM_CONTEXT_WINDOW", strconv.Itoa(window))
	}
	if threshold := s.app.SummaryThresholdFor(model); threshold > 0 {
		env = setEnv(env, "ADA_LLM_SUMMARY_THRESHOLD", strconv.Itoa(threshold))
	}
	// 思考等级同样只对这个机器人生效:显式选择优先,否则跟随模型配置。
	// 空值不注入,让 agent 不必区分「没设置」与「设为空」。
	if thinking := strings.TrimSpace(s.app.EffectiveThinking(b)); thinking != "" {
		env = setEnv(env, "ADA_LLM_THINKING", thinking)
	}
	if key := strings.TrimSpace(s.app.Prefs.APIKey); key != "" {
		env = setEnv(env, "ADA_LLM_API_KEY", key)
	}
	// 全局技能目录(所有机器人共享):配置目录下的 .ada/skills。
	// 只给绝对路径;目录不存在也没关系,agent 侧按「没有全局技能」处理。
	if cfgFile, err := app.ConfigFile(); err == nil && cfgFile != "" {
		env = setEnv(env, "ADA_SKILL_GLOBAL", filepath.Join(filepath.Dir(cfgFile), ".ada", "skills"))
	}
	// 私有与组技能都在家目录:与工作区解绑,换项目/删项目都不影响。
	env = setEnv(env, "ADA_SKILL_BOT", s.app.BotSkillDir(b.ID))
	// 家目录里的 MCP/定时任务清单交给插件:agent 进程的 cwd 是**项目目录**,这些文件不在
	// /workspace 下,所以必须给绝对路径,由 fs 的白名单放行。
	env = setEnv(env, "ADA_RPC_MCP_FILE", s.app.MCPFileFor(b))
	env = setEnv(env, "ADA_RPC_SCHEDULES_FILE", s.app.BotSchedulesFile(b.ID))
	// consent 记录显式注入:机器人进程写 pending、桌面读同一份
	// 行内确认(批 G2/G3),不靠 schedules 同目录等推导猜位置。
	// 任务克隆进程也用成员机器人自己的记录(同意是按机器人的)。
	// 家目录不可用时写空值清掉父进程残留,机器人侧按未注入推导。
	env = setEnv(env, "ADA_RPC_PLUGIN_CONSENT_FILE", s.app.BotPluginConsentFile(b.ID))
	// 插件目录按等级注入(等级模型见 docs/plugin-levels.md):每项
	// `等级=路径`,顺序即等级序——全局、编排共享、项目、机器人。
	// 等级决定同 id 冲突的覆盖权,由 agent 侧裁决并报告冲突。
	// 编排上下文:任务进程克隆带 LeaderID,用所属 leader 的共享技能/插件;
	// leader 常驻进程用自己编排的;普通成员常驻进程不带任何编排共享目录
	// (它可能在多个名单里,常驻时不替它选)。
	leaderID := b.LeaderID
	if leaderID == 0 && b.Orchestration != nil {
		leaderID = b.ID
	}
	pluginDirs := make([]string, 0, 4)
	if dir := app.GlobalPluginsDir(); dir != "" {
		pluginDirs = append(pluginDirs, "global="+dir)
	}
	if o := s.app.OrchestrationOf(leaderID); o != nil {
		env = setEnv(env, "ADA_SKILL_LEADER", s.app.OrchSkillDir(leaderID))
		// 「共享插件」开关只在这里生效:关着就不把编排插件目录交给进程。
		if o.SharePlugins {
			pluginDirs = append(pluginDirs, "shared="+s.app.OrchPluginsDir(leaderID))
		}
	}
	if ws := s.app.EffectiveWorkspace(b); ws != "" {
		pluginDirs = append(pluginDirs, "workspace="+filepath.Join(ws, ".ada", "plugins"))
	}
	pluginDirs = append(pluginDirs, "private="+s.app.BotPluginsDir(b.ID))
	env = setEnv(env, "ADA_RPC_PLUGIN_DIRS", strings.Join(pluginDirs, string(os.PathListSeparator)))
	// 有效停用集:全局层默认叠加这个机器人的显式覆盖(见
	// app.EffectiveDisabledPluginIDs)。与固定停用取并集:固定停用是
	// 数据一致性的硬约束,机器人显式开也覆盖不了它。
	if s.app != nil {
		merged := mergeDisabledCSV(env, s.app.EffectiveDisabledPluginIDs(b))
		if merged != "" {
			env = setEnv(env, "ADA_RPC_DISABLE_PLUGINS", merged)
		}
	}
	env = applyBotEnv(env, b.Env)
	// 「环境」页保存的工具路径优先于机器人自己的 PATH 与系统 PATH：它明确指定了
	// 本机要用哪一个可执行文件。必须在 applyBotEnv 之后，否则会被机器人变量盖掉。
	env = applyConfiguredEnvPaths(env, s.app.Prefs.EnvPaths)
	// 必须在机器人自己的环境变量之后写：TEMP/TMP/TMPDIR 是硬边界，不允许被改回
	// 系统临时目录；setWorkspaceTempEnv 同时处理 Windows 的大小写写法。
	return setWorkspaceTempEnv(env, ws)
}

// mergeDisabledCSV 把有效停用集与 env 里已有的固定停用取并集(去重、排序)。
// 固定停用只进不出:机器人显式开某个插件也不能把它从并集里摘掉。
func mergeDisabledCSV(env []string, effective []string) string {
	set := map[string]bool{}
	if cur, ok := findEnv(env, "ADA_RPC_DISABLE_PLUGINS"); ok {
		for _, id := range strings.Split(cur, ",") {
			if id = strings.TrimSpace(id); id != "" {
				set[id] = true
			}
		}
	}
	for _, id := range effective {
		set[id] = true
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// findEnv 在 key=value 列表里找一个变量。
func findEnv(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix), true
		}
	}
	return "", false
}

// rpcArgs 返回 RPC 模式的命令行参数。
//
// 默认是 `rpc --preset <AgentPreset>`(ada_go 的 `ada rpc`);
// ADA_BOT_RUNTIME_ARGS 非空时按它整组覆盖,便于接任意 RPC agent。
func (s *Supervisor) rpcArgs() []string {
	if len(s.args) > 0 {
		return append([]string(nil), s.args...)
	}
	if preset := strings.TrimSpace(s.app.Prefs.AgentPreset); preset != "" {
		return []string{"rpc", "--preset", preset}
	}
	return nil
}

// startRPC 启动一个 RPC agent 进程;连接建立后由 rpcConnect 完成握手。
func (s *Supervisor) startRPC(r *instance, b *app.Bot, runtimePath string) error {
	args := s.rpcArgs()
	if len(args) == 0 {
		err := errors.New("需要 Agent preset 或 ADA_BOT_RUNTIME_ARGS")
		s.setState(r, app.BotError, 0, err.Error())
		s.drop(r)
		return err
	}
	cmd, logPath, cli, err := s.spawnRPC(b, runtimePath, args)
	if err != nil {
		s.setState(r, app.BotError, 0, err.Error())
		s.drop(r)
		return err
	}
	// 宿主日志也记下进程生命周期:界面上的那行错误会被下一次操作覆盖,
	// 日志不会,排查「为什么反复重启」只能靠它。
	log.Printf("[bot] 已启动 %s(pid %d, 工作区 %s)", b.Name, cmd.Process.Pid, cmd.Dir)
	r.cmd, r.log, r.rpc = cmd, logPath, cli
	s.bindRPC(r)
	go s.rpcConnect(r, b)
	go s.wait(r)
	return nil
}

func (s *Supervisor) spawnRPC(b *app.Bot, runtimePath string, args []string) (*exec.Cmd, string, engine, error) {
	// 日志落到 <配置目录>/logs/bot-<id>.log,用户能在「运行日志」面板里直接看到;
	// 以前用 os.CreateTemp 丢在 %TEMP%,名字随机、没人会去找。
	f, logPath, err := app.OpenBotLog(b.ID, "启动 agent("+b.Name+")")
	if err != nil {
		return nil, "", nil, err
	}
	cmd := exec.Command(runtimePath, args...)
	cmd.Dir = s.app.EffectiveWorkspace(b)
	cmd.Env = s.baseEnv(b)
	cmd.Stderr = f
	hideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = f.Close()
		return nil, "", nil, fmt.Errorf("RPC stdin 不可用: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = f.Close()
		return nil, "", nil, fmt.Errorf("RPC stdout 不可用: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		return nil, "", nil, fmt.Errorf("启动 RPC agent 失败: %w", err)
	}
	// 子进程已经继承了句柄;父进程这一份关掉,免得 Windows 上锁着文件
	// 让面板/用户无法打开它。
	_ = f.Close()
	return cmd, logPath, newEngine(stdout, stdin), nil
}

// bindRPC 把 agent 的通知/反向请求接到当前实例;必须在 Initialize 前完成。
// 扩展 handler 全部由 hello 登记表注册(见 hello_registry.go,注册即
// 声明),这里只接事件与协议核心方法 session.permission。
func (s *Supervisor) bindRPC(r *instance) {
	// 事件:control.Update 直达 rpcUpdate(见 update_map.go);没有 RPC 词表。
	r.rpc.OnUpdate(func(u control.Update) {
		s.touchAgentSession(r, u.SessionID)
		s.rpcUpdate(r, u)
	})
	r.rpc.Handle(control.MethodSessionPermission, func(ctx context.Context, params json.RawMessage) (any, error) {
		return s.permission(r, ctx, params)
	})
	registerHelloDesktop(s, r, r.rpc)
}

// rpcBotList 返回机器人只读列表;调用方由 sessionId 的绑定确定。
func (s *Supervisor) rpcBotList(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("bot.list 需要 sessionId")
	}
	self, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var bots []app.BotOpsInfo
	if !s.app.OnUI(func() { bots = s.app.BotList(self) }) {
		return nil, errors.New("界面线程未响应")
	}
	return map[string]any{"bots": bots}, nil
}

// rpcBotSend 把当前会话所属机器人 A 的消息发给目标机器人 B。
// 发送失败不自动重试;是否等待 B 的回答由 B 自己的会话继续处理。
func (s *Supervisor) rpcBotSend(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID  string `json:"sessionId"`
		To         string `json:"to"`
		Text       string `json:"text"`
		NewSession bool   `json:"newSession,omitempty"`
		Await      bool   `json:"await,omitempty"`
		Note       string `json:"note,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("bot.send 参数非法")
	}
	if p.SessionID == "" {
		return nil, errors.New("bot.send 需要 sessionId")
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		res BotSendResultView
		op  error
	)
	if !s.app.OnUI(func() {
		target, rerr := s.app.ResolveBot(p.To)
		if rerr != nil {
			op = rerr
			return
		}
		sent, serr := s.app.SendBotMessage(bind.BotID, bind.SessionID, target.ID, p.Text, p.NewSession, p.Await, p.Note)
		if serr != nil {
			op = serr
			return
		}
		res = BotSendResultView{To: sent.To, SessionID: sent.SessionID, Queued: sent.Queued, Waiting: sent.Waiting}
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return res, nil
}

// BotWakeResultView 是 bot/wake 的结果。
type BotWakeResultView struct {
	To        app.BotOpsInfo `json:"to"`
	SessionID int            `json:"sessionId"`
	Queued    bool           `json:"queued"`
}

// rpcBotWake 是「主动唤醒」:发起方把消息送进目标机器人的会话并开始一轮。
func (s *Supervisor) rpcBotWake(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID       string `json:"sessionId"`
		To              string `json:"to"`
		Text            string `json:"text,omitempty"`
		TargetSessionID int    `json:"targetSessionId,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("bot.wake 参数非法")
	}
	if p.SessionID == "" {
		return nil, errors.New("bot.wake 需要 sessionId")
	}
	if strings.TrimSpace(p.To) == "" {
		return nil, errors.New("bot.wake 需要 to")
	}
	self, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		res BotWakeResultView
		op  error
	)
	if !s.app.OnUI(func() {
		got, werr := s.app.WakeBot(self, p.To, p.TargetSessionID, p.Text)
		if werr != nil {
			op = werr
			return
		}
		res = BotWakeResultView{To: got.To, SessionID: got.SessionID, Queued: got.Queued}
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return res, nil
}

// rpcBotRead 返回目标机器人最近一条会话的末尾消息,用于查看回复。
func (s *Supervisor) rpcBotRead(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID       string `json:"sessionId"`
		To              string `json:"to"`
		TargetSessionID int    `json:"targetSessionId,omitempty"`
		Limit           int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("bot.read 参数非法")
	}
	if p.SessionID == "" {
		return nil, errors.New("bot.read 需要 sessionId")
	}
	if _, err := s.bindingBot(r, p.SessionID); err != nil {
		return nil, err
	}
	var (
		res BotReadResultView
		op  error
	)
	if !s.app.OnUI(func() {
		target, rerr := s.app.ResolveBot(p.To)
		if rerr != nil {
			op = rerr
			return
		}
		got, rerr := s.app.BotRecentMessages(target.ID, p.TargetSessionID, p.Limit)
		if rerr != nil {
			op = rerr
			return
		}
		res = BotReadResultView{To: got.To, SessionID: got.SessionID, Messages: got.Messages}
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return res, nil
}

// BotReadResultView 是 RPC 返回的只读消息结果;显式定义跨进程 JSON 契约。
type BotReadResultView struct {
	To        app.BotOpsInfo       `json:"to"`
	SessionID int                  `json:"sessionId,omitempty"`
	Messages  []app.BotMessageInfo `json:"messages"`
}

// rpcBotSearch 在会话历史里做跨机器人检索(context_find)。
//
// 身份仍由会话绑定确定:模型只能给过滤条件(query/to/sessionId/role),
// 不能冒充别的机器人或越权改数据;它只读会话快照。
func (s *Supervisor) rpcBotSearch(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID       string `json:"sessionId"`
		Query           string `json:"query"`
		To              string `json:"to,omitempty"`
		TargetSessionID int    `json:"targetSessionId,omitempty"`
		Role            string `json:"role,omitempty"`
		Limit           int    `json:"limit,omitempty"`
		IncludeArchived bool   `json:"includeArchived,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("bot.search 参数非法")
	}
	if p.SessionID == "" {
		return nil, errors.New("bot.search 需要 sessionId")
	}
	if strings.TrimSpace(p.Query) == "" && strings.TrimSpace(p.Role) == "" {
		return nil, errors.New("bot.search 需要 query 或 role")
	}
	if _, err := s.bindingBot(r, p.SessionID); err != nil {
		return nil, err
	}
	var (
		res app.BotContextResult
		op  error
	)
	if !s.app.OnUI(func() {
		q := app.BotContextQuery{
			SessionID:       p.TargetSessionID,
			Role:            p.Role,
			Limit:           p.Limit,
			IncludeArchived: p.IncludeArchived,
		}
		if strings.TrimSpace(p.To) != "" {
			target, rerr := s.app.ResolveBot(p.To)
			if rerr != nil {
				op = rerr
				return
			}
			q.To = target.ID
		}
		res, op = s.app.SearchBotContext(p.Query, q)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return res, nil
}

// BotTemplateView 是 bot/templates 的结果:可用模板摘要。
type BotTemplateView struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Permission  string `json:"permission,omitempty"`
	Model       string `json:"model,omitempty"`
}

// rpcBotTemplates 列出宿主里的机器人模板。
//
// 不需要 sessionId:模板是全局配置,不因发起方不同而不同。
// 给模型的作用是「先查有没有模板,有就用 key 创建」。
func (s *Supervisor) rpcBotTemplates(_ *instance, _ json.RawMessage) (any, error) {
	var (
		res []BotTemplateView
		op  error
	)
	if !s.app.OnUI(func() {
		list := s.app.BotTemplates()
		res = make([]BotTemplateView, 0, len(list))
		for _, t := range list {
			res = append(res, BotTemplateView{
				Key: t.Key, Name: t.Name, Description: t.Description,
				Permission: t.Permission, Model: t.Model,
			})
		}
	}) {
		op = errors.New("bot.templates: UI 线程无响应")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"templates": res}, nil
}

// BotAddResultView 是 bot/add 的结果:新建机器人的只读快照。
type BotAddResultView struct {
	Bot app.BotOpsInfo `json:"bot"`
}

// BotUpdateResultView 是 bot/update 的结果:更新后机器人的只读快照。
type BotUpdateResultView struct {
	Bot app.BotOpsInfo `json:"bot"`
}

// rpcBotAdd 新建一个机器人。发起方由 sessionId 的绑定确定,权限档位不能高于发起方
// (见 App.AddBotByOps);工作目录为空时落在发起方的工作目录。
func (s *Supervisor) rpcBotAdd(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		app.BotCreateInput
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("bot.add 参数非法")
	}
	if p.SessionID == "" {
		return nil, errors.New("bot.add 需要 sessionId")
	}
	self, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		res BotAddResultView
		op  error
	)
	if !s.app.OnUI(func() {
		info, aerr := s.app.AddBotByOps(self, p.BotCreateInput)
		if aerr != nil {
			op = aerr
			return
		}
		res = BotAddResultView{Bot: info}
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return res, nil
}

// rpcBotUpdate 修改一个机器人的资料。目标先按 id 或唯一名字解析;权限上限、
// 「不能改自己的进程级配置」等规则都在 App.UpdateBotByOps 里。
func (s *Supervisor) rpcBotUpdate(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		To        string `json:"to"`
		app.BotUpdateInput
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("bot.update 参数非法")
	}
	if p.SessionID == "" {
		return nil, errors.New("bot.update 需要 sessionId")
	}
	if strings.TrimSpace(p.To) == "" {
		return nil, errors.New("bot.update 需要 to")
	}
	self, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		res BotUpdateResultView
		op  error
	)
	if !s.app.OnUI(func() {
		info, uerr := s.app.UpdateBotByOps(self, p.To, p.BotUpdateInput)
		if uerr != nil {
			op = uerr
			return
		}
		res = BotUpdateResultView{Bot: info}
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return res, nil
}

// BotSendResultView 是 RPC 返回的发送结果;与 app.BotSendResult 同形,
// 但显式定义让跨进程 JSON 契约不依赖内部类型改动。
type BotSendResultView struct {
	To        app.BotOpsInfo `json:"to"`
	SessionID int            `json:"sessionId"`
	Queued    bool           `json:"queued"`
	Waiting   bool           `json:"waiting,omitempty"`
}

// binding 从 RPC sessionId 找到发起这一轮的绑定;没有绑定就拒绝。
// 子代理会话不在 rpcBindings 里(宿主只登记主会话):按父卡片
// 归属反查并登记身份绑定继承父机器人,与审批冒泡同一口径——
// 否则子代理里 search_code/memory 等反向方法一律认不出机器人。
func (s *Supervisor) binding(r *instance, sessionID string) (rpcBinding, error) {
	s.mu.Lock()
	bind, ok := r.rpcBindings[sessionID]
	s.mu.Unlock()
	if ok {
		return bind, nil
	}
	if s.app != nil {
		if botID, turn, hostSessionID, _, found := s.app.SubagentParentOf(sessionID); found {
			bind = rpcBinding{BotID: botID, Turn: turn, SessionID: hostSessionID, Child: true}
			s.mu.Lock()
			if r.rpcBindings == nil {
				r.rpcBindings = map[string]rpcBinding{}
			}
			if existing, ok := r.rpcBindings[sessionID]; ok {
				bind = existing
			} else {
				r.rpcBindings[sessionID] = bind
			}
			s.mu.Unlock()
			return bind, nil
		}
	}
	return rpcBinding{}, errors.New("会话没有绑定机器人:该会话不是桌面启动的机器人会话(或其子代理),请在桌面选一个机器人启动后再用;代码检索可先回退 search_files")
}

// bindingBot 是 binding 的只取机器人版本。
func (s *Supervisor) bindingBot(r *instance, sessionID string) (int, error) {
	bind, err := s.binding(r, sessionID)
	if err != nil {
		return 0, err
	}
	return bind.BotID, nil
}

// appCapabilities 把 RPC 客户端的能力类型转成界面用的类型;nil 原样返回,
// 界面据此区分「对端没报告」与「报告了 0 个」。
func appCapabilities(c *client.Capabilities) *app.Capabilities {
	if c == nil {
		return nil
	}
	out := &app.Capabilities{RuntimeVersion: c.RuntimeVersion, RuntimeCommit: c.RuntimeCommit, Tools: c.Tools, Plugins: c.Plugins}
	if len(c.ToolDetails) > 0 {
		out.ToolDetails = make([]app.CapTool, 0, len(c.ToolDetails))
		for _, t := range c.ToolDetails {
			out.ToolDetails = append(out.ToolDetails, app.CapTool{
				Name: t.Name, Summary: t.Summary, ReadOnly: t.ReadOnly, TimeoutMs: t.TimeoutMs,
				Source: t.Source, Tags: append([]string(nil), t.Tags...), Input: t.Input,
			})
		}
	}
	if len(c.PluginDetails) > 0 {
		out.PluginDetails = make([]app.CapPlugin, 0, len(c.PluginDetails))
		for _, p := range c.PluginDetails {
			d := app.CapPlugin{
				ID: p.ID, Name: p.Name, Version: p.Version, Kind: p.Kind, Description: p.Description,
				Publisher: p.Publisher, Trust: p.Trust,
				Caps: append([]string(nil), p.Caps...), Provide: append([]string(nil), p.Provide...),
				Requires: append([]string(nil), p.Requires...), Optional: append([]string(nil), p.Optional...),
				Tools: append([]string(nil), p.Tools...), Readme: p.Readme,
			}
			if p.Degradation != nil {
				d.Degradation = &app.CapPluginDegradation{
					Group: p.Degradation.Group, Name: p.Degradation.Name,
					Loss: p.Degradation.Loss, Order: p.Degradation.Order,
				}
			}
			for _, s := range p.Skills {
				d.Skills = append(d.Skills, app.CapPluginSkill{Name: s.Name, Description: s.Description})
			}
			out.PluginDetails = append(out.PluginDetails, d)
		}
	}
	return out
}

func (s *Supervisor) rpcConnect(r *instance, b *app.Bot) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	caps, err := r.rpc.Initialize(ctx)
	if err != nil {
		s.mu.Lock()
		r.rpcErr = "RPC 初始化失败: " + errText(err)
		s.mu.Unlock()
		close(r.rpcReady)
		if r.stopping.Load() || !s.current(r) {
			return
		}
		s.failed(r, "RPC 初始化失败: "+errText(err))
		return
	}
	// 能力清单在 rpcReady 关闭前写入,后加入同工作区的机器人才能拿到它。
	appCaps := appCapabilities(caps)
	s.mu.Lock()
	r.caps = appCaps
	s.mu.Unlock()
	close(r.rpcReady)
	if r.stopping.Load() || !s.current(r) {
		return
	}
	s.setState(r, app.BotRunning, r.cmd.Process.Pid, "")
	// 跑起来不等于稳定:连续失败预算要等它稳定运行一段时间才清零,
	// 否则「启动 2 秒后崩」也会被当成成功。
	s.markStable(r.key)
	s.mu.Lock()
	members := s.members(r)
	s.mu.Unlock()
	for _, id := range members {
		s.app.SetBotCaps(id, appCaps)
		// 进程 cwd 可能是团队基准工作区,但机器人自己的 Workspace 不能被覆盖:
		// 退出编排后还要回到原目录。
		if mb := s.app.BotByID(id); mb != nil {
			s.app.SetBotInfo(id, mb.Workspace)
		}
	}
}

// waitRPC 等待 initialize 完成;失败时把初始化错误带回本轮。
func (s *Supervisor) waitRPC(ctx context.Context, r *instance) error {
	select {
	case <-r.rpcReady:
		s.mu.Lock()
		errText := r.rpcErr
		s.mu.Unlock()
		if errText != "" {
			return errors.New(errText)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-r.rpc.Done():
		return errors.New("RPC 连接已关闭")
	}
}

// rpcSessionFor 返回 ada_chat 会话对应的 agent sessionId;首次发送时创建。
// created 为 true 表示这是新的 agent 会话,调用方需要补历史上下文。
func (s *Supervisor) rpcSessionFor(ctx context.Context, r *instance, b *app.Bot, sessionID int) (string, bool, error) {
	s.mu.Lock()
	id := r.rpcSessions[sessionID]
	s.mu.Unlock()
	if id != "" {
		return id, false, nil
	}
	r.rpcCreateMu.Lock()
	defer r.rpcCreateMu.Unlock()
	s.mu.Lock()
	id = r.rpcSessions[sessionID]
	s.mu.Unlock()
	if id != "" {
		return id, false, nil
	}
	// agent 进程重启后可以按上次记录的 sessionId 恢复;回放通知没有绑定,
	// 回放期没有会话绑定,update 会被 update_map 丢弃,界面继续用本机消息。
	if pid := s.app.SessionRPCID(sessionID); pid != "" {
		if err := r.rpc.LoadSession(ctx, pid, s.app.EffectiveWorkspace(b)); err == nil {
			s.mu.Lock()
			r.rpcSessions[sessionID] = pid
			s.mu.Unlock()
			return pid, false, nil
		}
		s.app.SetSessionRPCID(sessionID, "")
	}
	// 创建时声明模式投影(批 1):agent 侧 ada:session.current()
	// 从第一轮起就能按机器人/AGENT、主/旁聊分流。
	proj := s.app.SessionModeProjection(s.app.SessionByID(sessionID))
	id, err := r.rpc.NewSession(ctx, s.app.EffectiveWorkspace(b), proj.ExecMode, proj.Kind)
	if err != nil {
		return "", false, err
	}
	// 进程内重建了 agent 会话:清掉旧会话遗留的计划/用量,避免任务面板与
	// plan_show 各自显示一份。
	s.app.ClearAgentDerived(sessionID)
	s.app.SetSessionRPCID(sessionID, id)
	s.mu.Lock()
	r.rpcSessions[sessionID] = id
	s.mu.Unlock()
	return id, true, nil
}

// permission 把 agent 的 session.permission 请求转成宿主审批面板,并等待用户决定。
//
// 返回 control.PermissionDecision:用户选中的 optionId,或 {cancelled:true}。
// 未知选项按取消处理(fail-closed),不猜文案。
func (s *Supervisor) permission(r *instance, ctx context.Context, params json.RawMessage) (any, error) {
	var p control.PermissionRequest
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return control.PermissionDecision{Cancelled: true}, nil
	}
	s.mu.Lock()
	bind, ok := r.rpcBindings[p.SessionID]
	s.mu.Unlock()
	approvalSource := "宿主"
	if !ok {
		// 审批冒泡(批3):子代理工具审批的 sessionId 是子会话,
		// 无父轮绑定。按子会话反查父卡片归属,审批面板标明
		// 子代理让用户可处理;查不到仍 fail-closed 取消。
		botID, turn, sessionID, label, found := s.app.SubagentParentOf(p.SessionID)
		if !found {
			return control.PermissionDecision{Cancelled: true}, nil
		}
		bind = rpcBinding{BotID: botID, Turn: turn, SessionID: sessionID, Ended: true}
		approvalSource = "子代理「" + label + "」"
	}
	r.touchTurn(bind.Turn) // 权限请求本身也是一次进展
	allowOption := permissionOption(p.Options, true)
	if allowOption == "" {
		return control.PermissionDecision{Cancelled: true}, nil
	}
	rejectOption := permissionOption(p.Options, false)
	// 序号取宿主级的,不由实例自己数:同一个机器人可能同时有常驻实例和任务实例
	// (copy 任务),各数各的会拼出相同的审批 id,用户的一次决定就分不清该送给谁。
	seq := s.nextRequestSeq()
	id := fmt.Sprintf("approval:%d:%d", bind.BotID, seq)
	if p.ToolCallID != "" {
		id = "approval:" + p.ToolCallID + ":" + strconv.Itoa(seq)
	}
	ch := make(chan bool, 1)
	s.mu.Lock()
	r.rpcApprovals[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(r.rpcApprovals, id)
		s.mu.Unlock()
	}()
	title := p.Title
	if title == "" {
		title = p.Detail
	}
	if title == "" {
		title = "工具调用"
	}
	op := p.Tool
	if op == "" {
		op = "tool"
	}
	s.app.BotApproval(bind.BotID, bind.Turn, app.Approval{
		ID: id, Source: approvalSource, Op: op, Target: title,
		Reason: "agent 请求执行工具,需要你确认", Timeout: 30 * time.Second,
	})
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case allow := <-ch:
		if allow {
			return control.PermissionDecision{OptionID: allowOption}, nil
		}
		if rejectOption == "" {
			return control.PermissionDecision{Cancelled: true}, nil
		}
		return control.PermissionDecision{OptionID: rejectOption}, nil
	case <-timer.C:
		return control.PermissionDecision{Cancelled: true}, nil
	case <-ctx.Done():
		return control.PermissionDecision{Cancelled: true}, nil
	}
}

// permissionOption 从 agent 给出的选项里挑放行/拒绝项;只看 kind 与 id,不猜文案。
func permissionOption(options []control.PermissionOption, allow bool) string {
	for _, o := range options {
		key := strings.ToLower(o.Kind + " " + o.ID)
		if allow && strings.Contains(key, "allow") {
			return o.ID
		}
		if !allow && (strings.Contains(key, "reject") || strings.Contains(key, "deny")) {
			return o.ID
		}
	}
	return ""
}

// applyBotEnv 把机器人自己的环境变量写进子进程,跳过宿主保留的变量:
// ADA_BOT_NAME/MODEL/INSTRUCTION/WORKSPACE 与 preset 由宿主决定,不能被覆盖。
func applyBotEnv(env []string, extra map[string]string) []string {
	for name, value := range extra {
		if reservedBotEnv[name] || reservedBotEnv[strings.ToUpper(name)] {
			continue
		}
		env = setEnv(env, name, value)
	}
	return env
}

// reservedBotEnv 是宿主自己写入、机器人不能覆盖的变量。
var reservedBotEnv = map[string]bool{
	EnvName: true, EnvModel: true,
	EnvInstruction: true, EnvWorkspace: true, EnvPermission: true, "ADA_GO_AGENT_PRESET": true,
	"ADA_RPC_DISABLE_PLUGINS": true,
	"ADA_RPC_ENABLE_PLUGINS":  true,
	"ADA_RPC_PLUGIN_DIRS":     true, "ADA_RPC_MCP_FILE": true,
	"ADA_RPC_PLUGIN_CONSENT_FILE": true, "ADA_RPC_SCHEDULES_FILE": true,
	"TEMP": true, "TMP": true, "TMPDIR": true,
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := env[:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, prefix+value)
}

// wait reaps the child and records an unexpected exit.
func (s *Supervisor) wait(r *instance) {
	err := r.cmd.Wait()
	if r.stopping.Load() || s.closing.Load() {
		return
	}
	reason := "进程退出"
	if err != nil {
		reason += ": " + logTail(r.log)
	}
	s.dropped(r, reason, false)
}

func (s *Supervisor) failed(r *instance, reason string) {
	s.dropped(r, reason, false)
}

// removeAgentPreamble 回收成员机器人 agent 侧 preamble 登记:
// 进程没了,段声明与预提交文本不能残留注入后续轮次(插件重启
// 后重新 register/set)。
func (s *Supervisor) removeAgentPreamble(members map[int]struct{}) {
	if s.app == nil {
		return
	}
	for id := range members {
		s.app.RemoveAgentPreambleForBot(id)
	}
}

// dropped 收尾一个不再可用的实例:摘出实例表、关连接、杀进程、结束在途轮次,
// 最后按保活策略安排重启。fatal 表示「重试也不会成功」的配置类失败。
func (s *Supervisor) dropped(r *instance, reason string, fatal bool) {
	already := r.stopping.Swap(true)
	members := s.membersSnapshot(r)
	s.removeAgentPreamble(members)
	if !already {
		log.Printf("[bot] %s 退出: %s(成员 %d 个)", redactKey(r.key), reason, len(members))
		s.removeInstance(r)
		if r.rpc != nil {
			_ = r.rpc.Close()
		}
		if r.cmd != nil && r.cmd.Process != nil {
			_ = r.cmd.Process.Kill()
		}
		// 先把状态与重试安排好,再收尾轮次:收尾可能触发 drainQueue 立即重发排队消息,
		// 那条路径会启动新实例;收尾放在后面才不会把新实例的状态又改回 Error。
		s.setState(r, app.BotError, 0, strings.TrimSpace(reason))
		s.scheduleRestart(r.key, members, reason, fatal)
		s.finalizeTurns(r, reason)
		return
	}
	s.setState(r, app.BotError, 0, strings.TrimSpace(reason))
}

// membersSnapshot 返回实例当前成员的副本;需要在加锁时读。
func (s *Supervisor) membersSnapshot(r *instance) map[int]struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int]struct{}, len(r.bots))
	for id := range r.bots {
		out[id] = struct{}{}
	}
	return out
}

// finalizeTurns 在进程消失时收尾它名下的轮次:通知 UI 失败、解除本地等待、
// 拒绝挂起的审批。它只做一次(由 dropped 的 stopping.Swap 保证)。
func (s *Supervisor) finalizeTurns(r *instance, reason string) {
	s.mu.Lock()
	bindings := make([]rpcBinding, 0, len(r.rpcBindings))
	for _, b := range r.rpcBindings {
		if b.Ended {
			// 已收尾的轮次不再报失败(进程退出时它们本来就已经完成)。
			continue
		}
		bindings = append(bindings, b)
	}
	cancels := make([]context.CancelFunc, 0, len(r.rpcTurns))
	for turn := range r.rpcTurns {
		if c := s.cancels[turn]; c != nil {
			cancels = append(cancels, c)
		}
	}
	for id := range r.rpcQuestions {
		delete(r.rpcQuestions, id)
	}
	approvals := make([]chan bool, 0, len(r.rpcApprovals))
	for id, ch := range r.rpcApprovals {
		approvals = append(approvals, ch)
		delete(r.rpcApprovals, id)
	}
	r.rpcBindings = map[string]rpcBinding{}
	r.rpcTurns = map[int]string{}
	s.mu.Unlock()

	for _, b := range bindings {
		s.app.BotTurnFailed(b.BotID, b.Turn, "机器人进程已退出（"+reason+"）")
	}
	for _, cancel := range cancels {
		cancel()
	}
	for _, ch := range approvals {
		select {
		case ch <- false:
		default:
		}
	}
}

// Send 让工作区进程回答一轮;流式更新经 session/update 回到发起这一轮的会话。
// sessionID 标识宿主侧的对话,runtime 按它隔离 agent session。
func (s *Supervisor) Send(b *app.Bot, turn int, text string, sessionID int) error {
	return s.send(b, turn, text, nil, sessionID)
}

// InjectContext 把用户补充上下文插入正在运行的 RPC 会话。
func (s *Supervisor) InjectContext(sessionID int, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("插入上下文不能为空")
	}
	s.mu.Lock()
	var (
		client  engine
		rpcSess string
	)
	for _, r := range s.instances {
		if id, ok := r.rpcSessions[sessionID]; ok && id != "" && r.rpc != nil {
			client, rpcSess = r.rpc, id
			break
		}
	}
	s.mu.Unlock()
	if client == nil || rpcSess == "" {
		return errors.New("当前会话没有运行中的 agent")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return client.Inject(ctx, rpcSess, text)
}

// InjectContextForTurn 只把上下文注入 turn 这一轮:按
// rpcTurns 找该轮绑定的 RPC 会话并核对会话 id 与未收尾
// 状态;turn 已结束/已换下一轮时报错,不落到会话的下一轮
// (预算/收敛提示迟到不串轮)。
func (s *Supervisor) InjectContextForTurn(sessionID, turn int, text, key string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("插入上下文不能为空")
	}
	s.mu.Lock()
	var (
		client  engine
		rpcSess string
	)
	for _, r := range s.instances {
		sess, ok := r.rpcTurns[turn]
		if !ok || sess == "" || r.rpc == nil {
			continue
		}
		bind, ok := r.rpcBindings[sess]
		if !ok || bind.Turn != turn || bind.SessionID != sessionID || bind.Ended {
			continue
		}
		client, rpcSess = r.rpc, sess
		break
	}
	s.mu.Unlock()
	if client == nil || rpcSess == "" {
		return errors.New("目标轮次已结束，不注入到其它轮次")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// 线协议带 turn 标识+幂等键(批3):agent 侧落盘前复核
	// 当前轮身份,同 key 重试不重复写入——宿主侧绑定核对与
	// agent 落盘之间的 TOCTOU/歧义双份都在 agent 侧收口。
	return client.InjectTurn(ctx, rpcSess, text, turn, key)
}

// ContinueSubagent 把一条消息直发既有子会话续聊:上下文在 agent
// 进程的子会话里保留,档案范围由控制层按落盘记录续跑。异步执行,
// 完成回调正文或错误;超时与子代理默认限额同口径(30 分钟兜底)。
func (s *Supervisor) ContinueSubagent(b *app.Bot, childSessionID, text string, done func(text string, err error)) error {
	if b == nil || strings.TrimSpace(childSessionID) == "" || strings.TrimSpace(text) == "" {
		return errors.New("子会话续聊参数不完整")
	}
	key := app.InstanceKey(b)
	s.mu.Lock()
	r := s.instances[key]
	s.mu.Unlock()
	if r == nil {
		if err := s.Start(b); err != nil {
			return err
		}
		s.mu.Lock()
		r = s.instances[key]
		s.mu.Unlock()
	}
	if r == nil {
		return errors.New("这个工作区的机器人进程还没有运行")
	}
	// 续聊前登记子会话身份绑定:续聊轮里 search_code/memory 等
	// 反向方法按此认机器人,不靠父卡片反查的时机。
	s.mu.Lock()
	if r.rpcBindings == nil {
		r.rpcBindings = map[string]rpcBinding{}
	}
	if _, ok := r.rpcBindings[childSessionID]; !ok {
		r.rpcBindings[childSessionID] = rpcBinding{BotID: b.ID, Child: true}
	}
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 31*time.Minute)
		defer cancel()
		if err := s.waitRPC(ctx, r); err != nil {
			done("", err)
			return
		}
		// 子会话续聊不声明模式投影:它不是机器人/AGENT 定性会话,
		// ada:session.current() 投影缺省,不伪造。
		pr, err := r.rpc.PromptWithImages(ctx, childSessionID, text, nil, app.ModeProjection{}, 0)
		if err != nil {
			done("", err)
			return
		}
		done(pr.Text, nil)
	}()
	return nil
}

// SteerSubagent 给运行中/排队子代理发消息(批3):同步等
// agent 侧送达状态(delivered/queued),失败明示。进程不在
// 时不补启动——子代理只活在原进程里,新进程注册表为空,
// 补启动只会假装送达。
func (s *Supervisor) SteerSubagent(b *app.Bot, handleID, childSessionID, text string) (string, error) {
	r, err := s.runningInstance(b)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return r.rpc.SteerSubagent(ctx, handleID, childSessionID, text)
}

// StopSubagent 单独停止一条运行中子代理(批3)。
func (s *Supervisor) StopSubagent(b *app.Bot, handleID, childSessionID string) (bool, error) {
	r, err := s.runningInstance(b)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return r.rpc.StopSubagent(ctx, handleID, childSessionID)
}

// runningInstance 取机器人正在运行的进程实例;不在明示报错。
func (s *Supervisor) runningInstance(b *app.Bot) (*instance, error) {
	if b == nil {
		return nil, errors.New("机器人不存在")
	}
	s.mu.Lock()
	r := s.instances[app.InstanceKey(b)]
	s.mu.Unlock()
	if r == nil || r.rpc == nil {
		return nil, errors.New("机器人进程未运行,子代理不在运行中(可能已随进程结束)")
	}
	return r, nil
}

// SendImages 是带图片版本:图片在这里读成 base64 并随 prompt 一起发送。
func (s *Supervisor) SendImages(b *app.Bot, turn int, text string, images []app.ImageAttachment, sessionID int) error {
	return s.send(b, turn, text, images, sessionID)
}

func (s *Supervisor) send(b *app.Bot, turn int, text string, images []app.ImageAttachment, sessionID int) error {
	key := app.InstanceKey(b)
	s.mu.Lock()
	r := s.instances[key]
	s.mu.Unlock()
	if r == nil {
		// 进程实例不在（上一轮启动失败或状态失配）时，Send 自己补一次启动，
		// 不让第一条消息落在“机器人进程还没有运行”上。
		if err := s.Start(b); err != nil {
			return err
		}
		s.mu.Lock()
		r = s.instances[key]
		s.mu.Unlock()
	}
	if r == nil {
		return errors.New("这个工作区的机器人进程还没有运行")
	}
	rpcImages, err := encodeImages(images)
	if err != nil {
		return err
	}
	return s.sendRPC(r, b, turn, text, rpcImages, sessionID)
}

// encodeImages 把附件读成 RPC 的 base64 图片块;总量按 RPC 单行上限收口。
func encodeImages(images []app.ImageAttachment) ([]client.Image, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if len(images) > app.MaxImagesPerMessage {
		return nil, fmt.Errorf("一条消息最多带 %d 张图片", app.MaxImagesPerMessage)
	}
	out := make([]client.Image, 0, len(images))
	total := 0
	for _, img := range images {
		data, err := os.ReadFile(img.Path)
		if err != nil {
			return nil, fmt.Errorf("读取图片 %s 失败: %w", img.Name, err)
		}
		total += len(data)
		if total > app.MaxImagesTotalBytes {
			return nil, fmt.Errorf("图片合计超过 %d KB,请减少图片或先压缩", app.MaxImagesTotalBytes/1024)
		}
		mime := img.Mime
		if mime == "" {
			mime = strings.SplitN(http.DetectContentType(data), ";", 2)[0]
		}
		out = append(out, client.Image{MimeType: mime, Data: base64.StdEncoding.EncodeToString(data)})
	}
	return out, nil
}

// sendRPC 在 RPC 连接上跑一轮:创建/复用 agent session,转发流式更新,最后结束消息。
func (s *Supervisor) sendRPC(r *instance, b *app.Bot, turn int, text string, images []client.Image, sessionID int) error {
	ctx, cancel := context.WithCancel(context.Background())
	maxCtx, maxCancel := context.WithTimeout(ctx, s.app.TurnMaxTimeout())
	s.mu.Lock()
	s.cancels[turn] = cancel
	s.mu.Unlock()
	r.clearTurnIdle(turn)
	r.touchTurn(turn)
	stopWatch := make(chan struct{})
	// 批 U 收尾保底预警:剩 10/5 分钟注入收敛,不等到限才掐。
	var convergeTimers []*time.Timer
	if max := s.app.TurnMaxTimeout(); sessionID > 0 && max > 10*time.Minute {
		for _, remain := range []time.Duration{10 * time.Minute, 5 * time.Minute} {
			remain := remain
			convergeTimers = append(convergeTimers, time.AfterFunc(max-remain, func() {
				s.app.OnUI(func() {
					_ = s.app.InsertContextForTurn(sessionID, turn, app.TurnConvergeText(remain), "收敛", fmt.Sprintf("converge:%d:%d:%d", sessionID, turn, int(remain/time.Minute)))
				})
			}))
		}
	}

	go func() {
		defer func() {
			for _, t := range convergeTimers {
				t.Stop()
			}
			close(stopWatch)
			maxCancel()
			cancel()
			s.mu.Lock()
			delete(s.cancels, turn)
			delete(s.canceled, turn)
			s.mu.Unlock()
			r.forgetTurnActivity(turn)
		}()
		go s.watchIdle(r, turn, s.app.TurnIdleTimeout(), maxCtx, cancel, stopWatch)
		if err := s.waitRPC(maxCtx, r); err != nil {
			s.app.BotTurnFailed(b.ID, turn, "RPC 尚未就绪: "+errText(err))
			return
		}
		session, created, err := s.rpcSessionFor(maxCtx, r, b, sessionID)
		if err != nil {
			if s.takeCanceled(turn) {
				s.app.BotTurnDone(b.ID, turn, "")
				return
			}
			s.app.BotTurnFailed(b.ID, turn, "RPC 创建会话失败: "+errText(err))
			return
		}
		s.mu.Lock()
		if r.stopping.Load() || s.instances[r.key] != r {
			s.mu.Unlock()
			s.app.BotTurnFailed(b.ID, turn, "机器人进程已经停止")
			return
		}
		r.rpcBindings[session] = rpcBinding{BotID: b.ID, Turn: turn, SessionID: sessionID}
		r.rpcTurns[turn] = session
		s.mu.Unlock()

		prompt := text
		original := text
		if pre := s.app.TakePreamble(sessionID); pre != "" {
			prompt = pre + "\n\n" + prompt
			// 重试时也要带编排说明，否则重发的一轮会失去自己的角色。
			original = pre + "\n\n" + original
		}
		if created {
			// RPC agent 的会话随进程重建;宿主还有对话记录,把最后一条用户
			// 消息之前的上下文作为 preamble 发过去,接上已存在的会话。
			if hist := s.app.TakeHistoryPrompt(sessionID); hist != "" {
				prompt = "以下是本会话此前已经发生的对话,用于恢复上下文。请把它当作背景,不要逐条复述,也不要直接回答其中的旧问题。\n\n" +
					hist + "\n\n当前用户消息:\n" + prompt
			}
		} else {
			// 旧会话已经有 agent 上下文,预计算的 preamble 不再使用。
			_ = s.app.TakeHistoryPrompt(sessionID)
		}
		// 本轮模式投影(批 1)随 prompt 声明:agent 侧工具插件经
		// ada:session.current() 读本轮模式/契约,不嗅探 preamble。
		proj := s.app.TurnModeProjection(sessionID, turn)
		pr, perr, retries := s.promptWithRetry(maxCtx, r, b, turn, session, prompt, original, images, proj)
		// 批 U 到限收尾:总时长闸触发(非手动停、非 idle)不直接掐死,
		// 先强制一轮无工具收尾(只许正文+plan_update,3 分钟);
		// 收尾也无产出则宿主拼阶段小结,长轮到限必有结论/小结。
		wrapupFailed := false
		if perr != nil && maxCtx.Err() == context.DeadlineExceeded &&
			!s.canceledNow(turn) && !r.turnIdleHit(turn) {
			wctx, wcancel := context.WithTimeout(ctx, 3*time.Minute)
			wpr, werr := r.rpc.PromptWithImages(wctx, session, app.TurnWrapupPrompt, nil, proj, turn)
			wcancel()
			if werr == nil && strings.TrimSpace(wpr.Text) != "" {
				pr, perr = wpr, nil
			} else if werr == nil {
				// 收尾轮跑完但无正文:仍算无产出,走宿主小结。
				wrapupFailed = true
			} else {
				wrapupFailed = true
			}
		}
		// 用量在取消/成功两种结局都可能带回来:先落盘,再决定这一轮怎么结束。
		if perr == nil && pr.Usage != nil {
			s.app.BotUsage(b.ID, turn, app.Usage{
				InputTokens: pr.Usage.InputTokens, OutputTokens: pr.Usage.OutputTokens, ReasoningTokens: pr.Usage.ReasoningTokens,
				CacheRead: pr.Usage.CacheRead, ContextUsed: pr.Usage.ContextUsed,
				LastInputTokens: pr.Usage.LastInputTokens, LastCacheRead: pr.Usage.LastCacheRead,
				ContextWindow: pr.Usage.ContextWindow, Model: pr.Usage.Model,
			})
		}

		s.mu.Lock()
		if bind, ok := r.rpcBindings[session]; ok && bind.Turn == turn {
			// 绑定保留并标记收尾:回顾要在这之后才写记忆、上报结果,
			// 身份(host.memory.*)与迟到的那一条 control/update 都还要用它。
			bind.Ended = true
			r.rpcBindings[session] = bind
		}
		delete(r.rpcTurns, turn)
		s.mu.Unlock()

		manual := s.takeCanceled(turn)
		if manual || pr.StopReason == "cancelled" {
			s.app.BotTurnDone(b.ID, turn, "")
			return
		}
		if perr != nil {
			if wrapupFailed {
				// 收尾轮也无产出:宿主阶段小结落界面,不零回答。
				s.app.BotTurnDone(b.ID, turn, s.app.TurnStageSummary(b.ID, turn))
				return
			}
			if r.turnIdleHit(turn) {
				s.app.BotTurnFailed(b.ID, turn, "长时间没有新进展("+s.app.TurnIdleTimeout().String()+"),已中止这一轮")
				return
			}
			reason := "RPC 请求失败: " + errText(perr)
			if human := app.HumanizeTurnError(reason); human != "" {
				reason = human
			}
			if retries > 0 {
				reason = fmt.Sprintf("自动重试 %d 次后仍失败: %s", retries, errText(perr))
			}
			if stop, ok := protectionStopReason(perr); ok {
				reason = stop
			}
			s.app.BotTurnFailed(b.ID, turn, reason)
			return
		}
		s.app.BotTurnDone(b.ID, turn, pr.Text)
	}()
	return nil
}

// promptAttempts 是一轮 RPC 请求的总尝试次数(首次 + 2 次重试)。超时与传输中断
// 往往是瞬时的:直接结束这一轮会让上游机器人以为任务失败,重试期间界面显示「正在重试」。
const promptAttempts = 3

// promptRetryDelayFor 是两次尝试之间的等待:第 1 次短一点,第 2 次给进程/磁盘缓一口气。
func promptRetryDelayFor(retry int) time.Duration {
	if retry <= 1 {
		return 800 * time.Millisecond
	}
	return 2 * time.Second
}

// promptWithRetry 发一轮 prompt;可重试的错误先报「重试中」再重发,返回用掉的额外重试次数。
// 只在同一条 RPC 会话上重发:进程已经退出时交给保活与排队逻辑,不在半死的连接上打转。
func (s *Supervisor) promptWithRetry(ctx context.Context, r *instance, b *app.Bot, turn int, session, first, original string, images []client.Image, proj app.ModeProjection) (client.TurnResult, error, int) {
	return retryRPCPrompt(first, original,
		func(text string) (client.TurnResult, error) {
			return r.rpc.PromptWithImages(ctx, session, text, images, proj, turn)
		},
		func(used int, err error) bool {
			if r.stopping.Load() || s.canceledNow(turn) || ctx.Err() != nil {
				return false
			}
			if !retryablePromptError(err) {
				return false
			}
			s.app.BotTurnRetrying(b.ID, turn, used+1, promptAttempts, errText(err))
			return true
		},
		func(next int) bool {
			select {
			case <-time.After(promptRetryDelayFor(next)):
				return true
			case <-ctx.Done():
				return false
			}
		})
}

// retryRPCPrompt 是重试循环本体:call 发一次请求,shouldRetry 决定要不要再试一次,
// wait 负责退避(返回 false 表示被打断)。返回值里的 used 是已经用掉的额外重试次数。
func retryRPCPrompt(first, original string, call func(string) (client.TurnResult, error), shouldRetry func(used int, err error) bool, wait func(next int) bool) (client.TurnResult, error, int) {
	text := first
	for used := 0; ; {
		pr, err := call(text)
		if err == nil {
			return pr, nil, used
		}
		if used >= promptAttempts-1 || !shouldRetry(used, err) {
			return pr, err, used
		}
		used++
		if !wait(used) {
			return pr, err, used
		}
		text = retryPromptText(original, err)
	}
}

// canceledNow 只读地看用户是否按过停止;真正的清理仍由 takeCanceled 做。
func (s *Supervisor) canceledNow(turn int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canceled[turn]
}

// retryablePromptError 判断 RPC 请求失败是否值得重试:用户取消、参数/权限/会话不存在
// 这类错误重发也不会成功;超时、连接中断、内部错误按瞬时故障处理。
// ELIMIT 是 agent-loop 的确定性预算熔断(步数/Token/重复失败),不是传输抖动:
// 整轮重发会拿到全新预算再跑一轮,让用户看到无声的多次重试和成倍消耗，必须直接交还原因。
func retryablePromptError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, bad := range []string{
		"invalid params", "einvalid", "permission denied", "not supported",
		"unauthorized", "forbidden", "no such session", "session not found",
		"elimit:",
		"已经停止", "已取消", "取消", "cancel",
	} {
		if strings.Contains(msg, bad) {
			return false
		}
	}
	return true
}

// protectionStopReason 把多层 RPC/控制包装里的确定性 ELIMIT 提取成人能读懂的中止原因；
// 外层 EUNAVAILABLE 只是传输壳，不应展示成连接中断。
func protectionStopReason(err error) (string, bool) {
	raw := errText(err)
	i := strings.LastIndex(strings.ToUpper(raw), "ELIMIT:")
	if i < 0 {
		return "", false
	}
	detail := strings.TrimSpace(raw[i+len("ELIMIT:"):])
	if detail == "" {
		detail = "本轮预算保护已触发"
	}
	return "保护机制触发：" + detail, true
}

// retryPromptText 是重发时的提示:带上原任务,要求从中断处继续。
// 已完成的工具调用不重放,避免重复写文件、重复跑命令。
func retryPromptText(original string, err error) string {
	return "（系统提示）上一轮请求在传输中被中断了（" + errText(err) + "）。" +
		"请从中断处继续完成原任务，不要重复已经成功完成的工具调用；" +
		"如果工作已经完成，直接给出最终结论。\n\n原任务：\n" + original
}

// Cancel 终止某轮正在进行的调用:先发 session/cancel 通知,再取消本地等待。
// 取消标记让 Send 把这次失败当作“用户停止”,而不是写一条错误到对话里。
func (s *Supervisor) Cancel(botID, turn int) error {
	_ = botID
	s.mu.Lock()
	cancel := s.cancels[turn]
	if cancel != nil {
		s.canceled[turn] = true
	}
	var client engine
	var session string
	for _, r := range s.instances {
		if sid := r.rpcTurns[turn]; sid != "" && r.rpc != nil {
			client, session = r.rpc, sid
			break
		}
	}
	s.mu.Unlock()
	if client != nil {
		cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = client.Cancel(cctx, session)
		ccancel()
	}
	if cancel == nil {
		return errors.New("这一轮已经结束")
	}
	cancel()
	return nil
}

func (s *Supervisor) takeCanceled(turn int) bool {
	s.mu.Lock()
	v := s.canceled[turn]
	delete(s.canceled, turn)
	s.mu.Unlock()
	return v
}

// rpcAskItems 把共享 client 解析好的题目映射成界面题目(渲染映射留桌面)。
func rpcAskItems(p client.AskParams) []app.QuestionItem {
	questions := p.NormalizedQuestions()
	items := make([]app.QuestionItem, 0, len(questions))
	for _, q := range questions {
		item := app.QuestionItem{ID: q.ID, Question: q.Question, AllowFreeText: q.AllowFreeText, Multiple: q.Multiple}
		for _, o := range q.Options {
			item.Options = append(item.Options, app.QuestionOption{ID: o.ID, Label: o.Label, Description: o.Description})
		}
		items = append(items, item)
	}
	return items
}

// rpcAsk 把 agent 的提问(一题或多题)转成界面表单,并等待用户一次答完。
func (s *Supervisor) rpcAsk(r *instance, ctx context.Context, params json.RawMessage) (any, error) {
	var p client.AskParams
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || len(p.Questions) == 0 {
		return client.AskCancelled(), nil
	}
	s.mu.Lock()
	bind, ok := r.rpcBindings[p.SessionID]
	s.mu.Unlock()
	if !ok {
		return client.AskCancelled(), nil
	}
	r.touchTurn(bind.Turn)
	items := rpcAskItems(p)
	if len(items) == 0 {
		return client.AskCancelled(), nil
	}
	timeout := p.TimeoutDuration()

	// 与审批共用宿主级序号:同一机器人的常驻实例与任务实例不会拼出相同的提问 id。
	seq := s.nextRequestSeq()
	id := fmt.Sprintf("ask:%d:%d", bind.BotID, seq)
	ch := make(chan []app.ItemAnswer, 1)
	s.mu.Lock()
	r.rpcQuestions[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(r.rpcQuestions, id)
		s.mu.Unlock()
	}()

	s.app.BotQuestion(bind.BotID, bind.Turn, app.Question{
		ID: id, Items: items, Timeout: timeout, At: time.Now(),
	})

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case answers := <-ch:
		if len(answers) == 0 {
			return client.AskCancelled(), nil
		}
		out := make([]map[string]any, 0, len(answers))
		for _, a := range answers {
			m := map[string]any{"id": a.ID, "optionId": a.OptionID, "text": a.Text}
			// 多选回 optionIds;单选不回空列表,免得 agent 侧以为漏了字段。
			if len(a.OptionIDs) > 0 {
				m["optionIds"] = a.OptionIDs
			}
			out = append(out, m)
		}
		return map[string]any{"outcome": "answered", "answers": out}, nil
	case <-timer.C:
		return client.AskCancelled(), nil
	case <-ctx.Done():
		return client.AskCancelled(), nil
	}
}

// a2uiResult 是一次界面等待的结果:action 非 nil 为用户动作,
// nil 为取消;dataModel 是回送时的模型快照。
type a2uiResult struct {
	action    *app.A2UIAction
	dataModel json.RawMessage
}

// rpcA2UIRender 把 agent 的 A2UI surface 转成界面弹窗,并等待用户
// 动作/取消/超时。参照 rpcAsk:身份由会话绑定决定,模型不能伪造
// 归属;组件语义校验在 agent 侧 a2ui-helper,桌面只复核限额
// (组件数/载荷),超限明示 cancelled 不入队。
func (s *Supervisor) rpcA2UIRender(r *instance, ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionID  string          `json:"sessionId"`
		SurfaceID  string          `json:"surfaceId"`
		Title      string          `json:"title"`
		Components json.RawMessage `json:"components"`
		DataModel  json.RawMessage `json:"dataModel"`
		TimeoutMs  int             `json:"timeoutMs"`
	}
	cancelled := map[string]any{"outcome": "cancelled"}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.SurfaceID == "" {
		return cancelled, nil
	}
	var comps []json.RawMessage
	if err := json.Unmarshal(p.Components, &comps); err != nil || len(comps) == 0 || len(comps) > 200 {
		return cancelled, nil
	}
	if len(p.Components)+len(p.DataModel) > 256*1024 {
		return cancelled, nil
	}
	s.mu.Lock()
	bind, ok := r.rpcBindings[p.SessionID]
	s.mu.Unlock()
	if !ok {
		return cancelled, nil
	}
	r.touchTurn(bind.Turn)
	timeout := time.Duration(p.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	if timeout > 900*time.Second {
		timeout = 900 * time.Second
	}
	seq := s.nextRequestSeq()
	id := fmt.Sprintf("a2ui:%d:%d", bind.BotID, seq)
	ch := make(chan a2uiResult, 1)
	s.mu.Lock()
	if r.rpcA2UI == nil {
		r.rpcA2UI = map[string]chan a2uiResult{}
	}
	r.rpcA2UI[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(r.rpcA2UI, id)
		s.mu.Unlock()
	}()

	s.app.BotA2UI(bind.BotID, bind.Turn, app.A2UISurface{
		ID: id, SurfaceID: p.SurfaceID, Title: p.Title,
		Components: p.Components, DataModel: p.DataModel,
		Timeout: timeout, At: time.Now(),
	})

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		if res.action == nil {
			return cancelled, nil
		}
		out := map[string]any{
			"outcome": "action",
			"action": map[string]any{
				"name":              res.action.Name,
				"sourceComponentId": res.action.SourceComponentID,
			},
		}
		if len(res.action.Context) > 0 {
			out["action"].(map[string]any)["context"] = res.action.Context
		}
		if len(res.dataModel) > 0 {
			out["dataModel"] = res.dataModel
		}
		return out, nil
	case <-timer.C:
		return map[string]any{"outcome": "timeout"}, nil
	case <-ctx.Done():
		return cancelled, nil
	}
}

// A2UIAction 把用户动作路由回等待中的界面请求;找不到时宽容处理
// (同 Answer:按请求 id 找通道,不先按机器人挑实例)。
func (s *Supervisor) A2UIAction(botID int, id string, action *app.A2UIAction, dataModel json.RawMessage) error {
	_ = botID
	if ch := s.takeA2UI(id); ch != nil {
		select {
		case ch <- a2uiResult{action: action, dataModel: dataModel}:
		default:
		}
	}
	return nil
}

// takeA2UI 取走一条等待动作的界面通道;没有时返回 nil。
func (s *Supervisor) takeA2UI(id string) chan a2uiResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.instances {
		if ch := r.rpcA2UI[id]; ch != nil {
			delete(r.rpcA2UI, id)
			return ch
		}
	}
	return nil
}

// rpcNotify 处理单向通知:立刻返回,不等用户。
func (s *Supervisor) rpcNotify(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Title     string `json:"title"`
		Text      string `json:"text"`
		Level     string `json:"level"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || strings.TrimSpace(p.Text) == "" {
		return map[string]any{}, nil
	}
	s.mu.Lock()
	bind, ok := r.rpcBindings[p.SessionID]
	s.mu.Unlock()
	if !ok {
		return map[string]any{}, nil
	}
	s.app.BotNotice(bind.BotID, p.Title, p.Text, p.Level)
	return map[string]any{}, nil
}

// nextRequestSeq 给审批与提问的 id 提供宿主内唯一的序号。
func (s *Supervisor) nextRequestSeq() int { return int(s.reqSeq.Add(1)) }

// Answer 把用户回答路由回等待中的 RPC 提问;找不到请求时宽容处理。
//
// 按请求 id 找通道,不先按机器人挑实例:同一个机器人可能同时有常驻实例和任务实例
// (copy 任务),提问从哪一个发出,通道就在哪一个里。先按机器人挑实例会挑错,
// 用户的回答被丢掉,agent 侧只能等到超时。
func (s *Supervisor) Answer(botID int, id string, answers []app.ItemAnswer) error {
	_ = botID
	if ch := s.takeQuestion(id); ch != nil {
		select {
		case ch <- answers:
		default:
		}
	}
	return nil
}

// takeQuestion 取走一条等待回答的提问通道;没有时返回 nil。
func (s *Supervisor) takeQuestion(id string) chan []app.ItemAnswer {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.instances {
		if ch := r.rpcQuestions[id]; ch != nil {
			delete(r.rpcQuestions, id)
			return ch
		}
	}
	return nil
}

// Approve 回答一次 RPC 权限请求;请求只能经发起它的实例送达。
//
// 与 Answer 同理,按请求 id 找通道。
func (s *Supervisor) Approve(botID int, id string, allow bool, reason string) error {
	_ = reason // RPC 的 outcome 只带 optionId,没有自由文本理由
	if s.app.BotByID(botID) == nil {
		return errors.New("机器人不存在")
	}
	if ch := s.takeApproval(id); ch != nil {
		select {
		case ch <- allow:
		default:
		}
	}
	// 找不到等待中的请求:多半已超时或该轮已结束,与 DecideApproval 的宽容语义一致。
	return nil
}

// takeApproval 取走一条等待决定的审批通道;没有时返回 nil。
func (s *Supervisor) takeApproval(id string) chan bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.instances {
		if ch := r.rpcApprovals[id]; ch != nil {
			delete(r.rpcApprovals, id)
			return ch
		}
	}
	return nil
}

// StartTask 为任务启动独立实例:cwd 是任务工作区(copy 副本或 shared 基准),InstanceKey 带 bot+task 维度。
func (s *Supervisor) StartTask(b *app.Bot, taskID int) error {
	if b == nil {
		return errors.New("任务机器人不存在")
	}
	clone := *b
	clone.TaskID = taskID
	clone.LeaderID = b.LeaderID
	clone.State = app.BotStarting
	return s.Start(&clone)
}

// StopTask 只停任务实例，不影响成员自己的常驻进程。
func (s *Supervisor) StopTask(b *app.Bot, taskID int) error {
	if b == nil {
		return nil
	}
	clone := *b
	clone.TaskID = taskID
	clone.LeaderID = b.LeaderID
	key := app.InstanceKey(&clone)
	s.mu.Lock()
	r := s.instances[key]
	if r == nil {
		s.mu.Unlock()
		return nil
	}
	delete(s.instances, key)
	r.stopping.Store(true)
	s.mu.Unlock()
	s.dropTarget(key)
	if r.rpc != nil {
		_ = r.rpc.Close()
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	return nil
}

// Stop detaches one bot. The shared process is killed only when its last bot
// leaves. 同时把它从保活目标里摘掉:主动停止的机器人不会被自动拉起。
func (s *Supervisor) Stop(id int) error {
	s.mu.Lock()
	var r *instance
	for _, inst := range s.instances {
		if _, ok := inst.bots[id]; ok {
			r = inst
			break
		}
	}
	if r == nil {
		s.mu.Unlock()
		if s.app != nil {
			s.app.RemoveAgentPreambleForBot(id)
		}
		s.dropMember(id)
		// 主动停止是明确的「不要再跑」:清掉重试展示,别让界面停在「X 秒后重启」。
		s.setRetry(map[int]struct{}{id: {}}, 0, time.Time{}, "")
		return nil
	}
	delete(r.bots, id)
	last := len(r.bots) == 0
	if last {
		delete(s.instances, r.key)
		r.stopping.Store(true)
	}
	s.mu.Unlock()
	if s.app != nil {
		s.app.RemoveAgentPreambleForBot(id)
	}
	s.dropMember(id)
	s.setRetry(map[int]struct{}{id: {}}, 0, time.Time{}, "")
	if !last {
		return nil
	}
	if r.rpc != nil {
		_ = r.rpc.Close()
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	return nil
}

// Close stops every workspace process instance, 并取消所有待执行的重启。
func (s *Supervisor) Close() error {
	s.RPCLinkClose()
	s.closing.Store(true)
	s.mu.Lock()
	runs := make([]*instance, 0, len(s.instances))
	for key, r := range s.instances {
		r.stopping.Store(true)
		runs = append(runs, r)
		delete(s.instances, key)
	}
	for key, t := range s.desired {
		if t.timer != nil {
			t.timer.Stop()
		}
		if t.stableTimer != nil {
			t.stableTimer.Stop()
		}
		delete(s.desired, key)
	}
	s.mu.Unlock()
	for _, r := range runs {
		s.removeAgentPreamble(s.membersSnapshot(r))
		if r.rpc != nil {
			_ = r.rpc.Close()
		}
		if r.cmd != nil && r.cmd.Process != nil {
			_ = r.cmd.Process.Kill()
		}
	}
	return nil
}

func (s *Supervisor) setState(r *instance, state app.BotState, pid int, errText string) {
	s.mu.Lock()
	r.state, r.pid, r.err = state, pid, errText
	members := s.members(r)
	s.mu.Unlock()
	for _, id := range members {
		s.app.SetBotState(id, state, pid, errText)
	}
}

func (s *Supervisor) members(r *instance) []int {
	out := make([]int, 0, len(r.bots))
	for id := range r.bots {
		out = append(out, id)
	}
	return out
}

func (s *Supervisor) current(r *instance) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.instances[r.key] == r
}

func (s *Supervisor) removeInstance(r *instance) {
	s.mu.Lock()
	if s.instances[r.key] == r {
		delete(s.instances, r.key)
	}
	s.mu.Unlock()
}

func (s *Supervisor) drop(r *instance) {
	s.removeInstance(r)
	r.stopping.Store(true)
	s.removeAgentPreamble(s.membersSnapshot(r))
}

func errText(err error) string {
	if err == nil {
		return "未知错误"
	}
	return err.Error()
}

// redactKey 是写进日志的实例键:去掉环境变量指纹那一段。
// 指纹是模型、思考等级、权限和机器人环境变量的截断哈希;环境变量里可能有密钥,
// 没必要让它落在日志文件里。区分实例靠同一条日志里的名字、pid 与工作区。
func redactKey(key string) string {
	if i := strings.Index(key, "|env:"); i >= 0 {
		return key[:i] + "|env:…"
	}
	return key
}

// logTail returns the last line of the bot's log, for a failure reason.
func logTail(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return filepath.Base(path)
	}
	if len(last) > 240 {
		last = last[len(last)-240:]
	}
	return last
}
