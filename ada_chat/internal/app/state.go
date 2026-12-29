package app

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ada_chat/internal/bus"
)

// stateSchema 是 state.json 的版本；字段语义变化时升版本，旧文件按「没有状态」处理。
const stateSchema = 1

// statePath 定位机器人/对话的状态文件；测试里替换成临时路径。
var statePath = defaultStatePath

// probeLegacy 控制是否探测历史状态位置;测试/自定义状态路径时关闭,
// 避免把本机真实的 state.json 读进夹具。
var probeLegacy = true

// defaultStatePath 定位机器人/对话的状态文件。
//
// 测试进程一律不用真实位置:漏调 Sandbox/SetStatePath 的用例到这里直接报错,
// 写不进本机真实的 state.json(见 Sandbox)。
func defaultStatePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "ada_chat", "state.json")
	if inTestBinary() {
		return "", fmt.Errorf("测试进程不能使用真实状态文件 %s:请在 TestMain 里调用 app.Sandbox()", path)
	}
	return path, nil
}

// savedState 是落盘的机器人、对话与 id 计数。它是投影,不是真相:
// 一轮的控制面事实（契约/结局/汇报）以机器人家目录 runs/ 日志为准,
// 启动对账按日志修复投影（见 state_reconcile.go 与
// docs/state-ownership.md）。NextID 是 id 高水位,永不回退。
//
// 进程状态（State/PID/Err）与审批队列是瞬时数据，不进文件；重启后统一按
// BotStopped 恢复，等用户发消息或点机器人时再启动进程。
type savedState struct {
	Version   int        `json:"version"`
	NextID    int        `json:"nextId"`
	ActiveID  int        `json:"activeId"`
	Workspace string     `json:"workspace,omitempty"`
	Bots      []*Bot     `json:"bots,omitempty"`
	Sessions  []*Session `json:"sessions,omitempty"`
	Tasks     []*BotTask `json:"tasks,omitempty"`
	// Inbox 是后台任务收件箱条目（批 C）：持久化保证重启不丢结果、
	// 去重记忆不丢；旧 state.json 没有此字段时为空。
	Inbox []*InboxEntry `json:"inbox,omitempty"`
	// BusSubs 是 agent 的消息总线订阅（长期意图）；消息与队列不落盘。
	BusSubs []bus.SubscriptionState `json:"busSubs,omitempty"`
}

// SaveState 同步刷盘:取消待合并的异步落盘,立即 marshal
// 并写盘(与异步写者互斥,代际保证旧快照不覆盖新快照)。
// 关闭窗口/显式保存走它;日常 persist() 走合并异步写。
func (a *App) SaveState() error {
	a.persistMu.Lock()
	if a.persistTimer != nil {
		a.persistTimer.Stop()
		a.persistTimer = nil
	}
	a.persistDirty = false
	a.persistGen++
	gen := a.persistGen
	a.persistMu.Unlock()
	data, err := a.marshalState()
	if err != nil {
		return err
	}
	return a.writeStateBytes(gen, data)
}

// marshalState 在调用方线程(UI 线程)把投影 marshal 成
// 字节快照:指针图只在 UI 线程读,写盘 goroutine 只碰字节。
// 紧凑 marshal:state.json 是机器投影不是人读文档,缩进
// 版实测 10MB 状态 marshal 39ms、紧凑 8ms,文件也更小。
func (a *App) marshalState() ([]byte, error) {
	data, err := json.Marshal(savedState{
		Version: stateSchema, NextID: a.nextID, ActiveID: a.ActiveID,
		Workspace: a.Workspace, Bots: a.Bots, Sessions: a.Sessions,
		Tasks: a.Tasks, Inbox: a.Inbox, BusSubs: a.busStates(),
	})
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// writeStateBytes 把一份快照原子写入状态文件(异步写者与
// SaveState 共用,persistWriteMu 串行化):代际不比已写新
// 的快照直接丢弃,旧异步写不覆盖新同步刷盘。
//
// 只有主文件当前是健康的,才在覆盖前留一份上一版 .bak;主文件损坏时恢复流程
// 会用 .bak 兜底,若这里再无条件拷贝会把唯一备份覆盖成坏文件。
func (a *App) writeStateBytes(gen int64, data []byte) error {
	path, err := statePath()
	if err != nil {
		return err
	}
	a.persistWriteMu.Lock()
	defer a.persistWriteMu.Unlock()
	a.persistMu.Lock()
	if gen <= a.persistWritten {
		a.persistMu.Unlock()
		return nil
	}
	healthy := a.stateHealthy
	a.persistMu.Unlock()
	// .bak 与主文件都走原子写+fsync（writeFileAtomic）:崩溃在备份或
	// 主写任一写入点,留下的都是完整旧版或完整新版,没有半截文件。
	backup := func() {
		if old, rerr := os.ReadFile(path); rerr == nil && len(old) > 0 {
			_ = writeFileAtomic(path+".bak", old)
		}
	}
	if healthy {
		backup()
	} else if _, ok := readState(path); ok {
		// 还没有经过 restore(例如测试或首次运行状态健康)时,主文件能解析才备份;
		// 损坏的主文件不能覆盖唯一的 .bak。
		backup()
	}
	if err := writeFileAtomic(path, data); err != nil {
		return err
	}
	a.persistMu.Lock()
	a.persistWritten = gen
	a.stateHealthy = true
	a.persistMu.Unlock()
	return nil
}

// persistDebounce 是合并落盘窗口:窗口内的多次 persist
// 只 marshal+写盘一次。变量供测试缩短。
var persistDebounce = 200 * time.Millisecond

// persist 是保存的尽力而为版本：保存失败不该打断聊天。
//
// 主轮阻塞审计:旧口径每次 persist 都在 UI 线程全量
// marshalIndent+读旧文件+写 .bak+写主文件(双 fsync),
// 10MB 状态实测约 57ms,且一轮内被调用多次(beginTurn/
// 工具事件/收尾/收件箱),直接卡 UI 帧与新消息响应。
// 新口径:真实窗口(dispatch 已设)时只标脏并合并——
// 窗口到期在 UI 线程 marshal 一次快照,写盘丢 goroutine;
// 无 dispatch(测试/无头)保持同步,行为确定。
// 崩溃语义:投影晚落盘的窗口内崩溃,run 日志仍是控制面
// 真相,启动对账按日志修复投影(孤儿物化/汇报恢复),
// 与既有「日志在而投影旧」对账路径同口径;关闭窗口走
// SaveState 同步刷盘,不丢正常退出的数据。
func (a *App) persist() {
	if a.dispatch == nil {
		_ = a.SaveState()
		return
	}
	a.persistMu.Lock()
	a.persistDirty = true
	if a.persistTimer == nil {
		a.persistTimer = time.AfterFunc(persistDebounce, func() {
			a.apply(a.flushPersistAsync)
		})
	}
	a.persistMu.Unlock()
}

// flushPersistAsync 在 UI 线程 marshal 脏快照并丢给写盘
// goroutine;无脏直接返回。marshal 本身仍在 UI 线程
// (指针图只许 UI 线程读),但合并后一轮至多几次、且
// 紧凑 marshal 量级远小于旧全量同步写。
func (a *App) flushPersistAsync() {
	a.persistMu.Lock()
	a.persistTimer = nil
	if !a.persistDirty {
		a.persistMu.Unlock()
		return
	}
	a.persistDirty = false
	a.persistGen++
	gen := a.persistGen
	a.persistMu.Unlock()
	data, err := a.marshalState()
	if err != nil {
		return
	}
	go func() { _ = a.writeStateBytes(gen, data) }()
}

// SetStatePath 覆盖状态文件位置,返回恢复函数。只给宿主集成测试/工具用;生产代码不要调用。
func SetStatePath(path string) (restore func()) {
	old := statePath
	oldProbe := probeLegacy
	probeLegacy = false
	statePath = func() (string, error) { return path, nil }
	return func() {
		statePath = old
		probeLegacy = oldProbe
	}
}

// legacyStatePaths 返回历史安装可能使用的状态文件位置。
// 只读探测:找不到就忽略,不作为新的写入位置。
func legacyStatePaths(current string) []string {
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		if p == "" || p == current {
			return
		}
		for _, seen := range out {
			if seen == p {
				return
			}
		}
		out = append(out, p)
	}
	// 旧版本可能把状态放在 LocalAppData,或直接放在包/可执行文件旁。
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		add(filepath.Join(local, "ada_chat", "state.json"))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		add(filepath.Join(dir, "state.json"))
		add(filepath.Join(dir, "..", "state.json"))
	}
	return out
}

// StateFilePath 返回状态文件的绝对位置;给启动日志与诊断用。
func StateFilePath() (string, error) { return statePath() }

// legacyTeamData 是旧项目组数据在 state.json 里的残留计数。
// 编排替代项目组是不兼容版:旧 teams/teamItems 不迁移,启动时备份原文件、
// 明示丢弃了什么(见 handleLegacyTeamData)。
type legacyTeamData struct {
	Teams     int
	TeamItems int
	Tasks     int // 带旧 teamId 的任务(没有 leaderId,无法归属,直接丢弃)
}

func (l legacyTeamData) any() bool { return l.Teams > 0 || l.TeamItems > 0 || l.Tasks > 0 }

// readState 读取并校验一份状态文件;缺失、损坏或版本不符都返回 false。
func readState(path string) (savedState, bool) {
	st, _, ok := readStateLegacy(path)
	return st, ok
}

// readStateLegacy 同 readState,另外探测旧项目组字段的残留。
func readStateLegacy(path string) (savedState, legacyTeamData, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return savedState{}, legacyTeamData{}, false
	}
	var st savedState
	if err := json.Unmarshal(data, &st); err != nil || st.Version != stateSchema {
		return savedState{}, legacyTeamData{}, false
	}
	var probe struct {
		Teams     []json.RawMessage `json:"teams"`
		TeamItems []json.RawMessage `json:"teamItems"`
		Tasks     []struct {
			TeamID   int `json:"teamId"`
			LeaderID int `json:"leaderId"`
		} `json:"tasks"`
	}
	_ = json.Unmarshal(data, &probe)
	legacy := legacyTeamData{Teams: len(probe.Teams), TeamItems: len(probe.TeamItems)}
	for _, t := range probe.Tasks {
		if t.TeamID != 0 && t.LeaderID == 0 {
			legacy.Tasks++
		}
	}
	return st, legacy, true
}

// handleLegacyTeamData 处理启动时探测到的旧项目组数据:先把原 state 文件
// 备份为 state.json.bak-legacy-team-<时间>,再明示丢弃内容与旧家目录位置。
// 旧家目录 teams/ 不删除,由用户自行处置。
func (a *App) handleLegacyTeamData(srcPath string, legacy legacyTeamData) {
	if !legacy.any() {
		return
	}
	backup := srcPath + ".bak-legacy-team-" + a.now().Format("20060102-150405")
	if data, err := os.ReadFile(srcPath); err == nil {
		if werr := os.WriteFile(backup, data, 0o600); werr != nil {
			backup = "(备份失败: " + werr.Error() + ")"
		}
	}
	msg := fmt.Sprintf("旧项目组数据已丢弃(编排替代项目组,不兼容迁移):项目组 %d 个、需求/问题登记 %d 条、旧任务 %d 个。原状态文件备份在 %s。",
		legacy.Teams, legacy.TeamItems, legacy.Tasks, backup)
	if dir := a.LegacyTeamsDir(); dir != "" {
		if _, err := os.Stat(dir); err == nil {
			msg += "旧项目组家目录未删除:" + dir + "(技能/记忆/副本都在里面,可自行取回或删除)。"
		}
	}
	log.Print(msg)
	a.appendLegacyNotice(msg)
}

// appendLegacyNotice 累积启动期旧数据提示,界面取走弹一次(TakeLegacyNotice)。
func (a *App) appendLegacyNotice(msg string) {
	if a.legacyNotice != "" {
		a.legacyNotice += "\n"
	}
	a.legacyNotice += msg
}

// noteLegacyTeamMemoryPurged 记录 team: 记忆作用域的清除条数(见 Memory)。
func (a *App) noteLegacyTeamMemoryPurged(n int) {
	msg := fmt.Sprintf("旧团队记忆作用域 team: 已清除 %d 条(共享记忆改用 leader 作用域)。", n)
	log.Print(msg)
	a.appendLegacyNotice(msg)
}

// TakeLegacyNotice 取走启动期旧数据丢弃提示;没有时返回空串。
func (a *App) TakeLegacyNotice() string {
	if a == nil {
		return ""
	}
	msg := a.legacyNotice
	a.legacyNotice = ""
	return msg
}

// restore 读取上次落盘的机器人、对话与 id 计数;主文件缺失或损坏时回退到 .bak。
//
// 之前这里静默返回空工作台:用户重新打包后如果状态文件一时不可读,界面就是空的,
// 下一条操作还会覆盖掉旧文件。现在优先恢复备份,并把失败写进日志而不是静默。
func (a *App) restore() {
	// 统一信箱随 restore 激活（批 1）：本 App 从此拥有投影
	// 与信箱的对账上下文，新写入先入信箱再投影（见
	// mailbox.go 激活口径）。对账在 reconcileState 末尾跑。
	a.mailboxLive = true
	path, err := statePath()
	if err != nil {
		return
	}
	st, legacy, ok := readStateLegacy(path)
	srcPath := path
	if ok {
		a.stateHealthy = true
	} else if st, legacy, ok = readStateLegacy(path + ".bak"); ok {
		srcPath = path + ".bak"
		log.Printf("状态文件不可用,已从备份恢复: %s.bak", path)
	} else {
		// 换包/换安装位置后,旧状态可能落在别的目录:只读探测几个历史位置,
		// 恢复出的内容会在下一次保存时写到当前默认路径。
		probes := []string{}
		if probeLegacy {
			probes = legacyStatePaths(path)
		}
		for _, old := range probes {
			if st, legacy, ok = readStateLegacy(old); ok {
				srcPath = old
				log.Printf("已从旧位置恢复状态: %s", old)
				break
			}
		}
		if !ok {
			_, statErr := os.Stat(path)
			if statErr == nil {
				log.Printf("状态文件损坏且没有可用备份或旧状态: %s", path)
			}
			// 投影全丢也要对账:家目录 run 日志还在,孤儿轮次必须可见
			// （机器人已不在投影里,不能物化会话,但要明示日志位置,
			// 且 nextID 高水位要越过孤儿 id 防撞号）。主文件根本不存在
			// 是首次运行（fresh）,没有孤儿时对账静默,不误报损坏。
			source := "none"
			if os.IsNotExist(statErr) {
				source = "fresh"
			}
			a.reconcileState(0, nil, source)
			return
		}
	}
	// 对账输入先捕获:normalizeRestored 会清 Streaming 等瞬时标记,
	// 「投影落盘时这一轮还在跑」只能在归一前记下。
	a.savedNextID = st.NextID
	wasStreaming := map[int]bool{}
	for _, sess := range st.Sessions {
		if sess == nil {
			continue
		}
		for _, m := range sess.Messages {
			if m != nil && m.Streaming {
				wasStreaming[m.ID] = true
			}
		}
	}
	srcKind := "main"
	if srcPath == path+".bak" {
		srcKind = "bak"
	} else if srcPath != path {
		srcKind = "legacy"
	}
	a.Bots, a.Sessions = st.Bots, st.Sessions
	a.Tasks = st.Tasks
	a.Inbox = st.Inbox
	a.ActiveID, a.Workspace = st.ActiveID, st.Workspace
	a.handleLegacyTeamData(srcPath, legacy)
	a.normalizeRestored()
	// 触发统一记忆的旧 team: 作用域清除并报条数(见 Memory)。
	if a.HomeRoot() != "" {
		_ = a.Memory()
	}
	// 订阅恢复放在机器人/会话归一化之后：owner 已删/归档的条目要按恢复后的
	// 真实状态剪掉，而不是按落盘时的旧状态。
	a.restoreBusSubs(st.BusSubs)
	// 解绑工作区之前的数据还在 <项目目录>/.ada 里,搬一次家(幂等,失败不阻塞启动)。
	a.migrateLegacyHomes()
	a.ensureHomes()
	// 跨存储对账（重构 2，含批 B 断点恢复）：run 日志为控制面真相,
	// 修复 state 投影（孤儿物化/成功汇报恢复/不一致以日志为准）、
	// 重建可丢弃 workbench、核对常驻记忆块指针；修复明示不静默。
	a.reconcileState(st.NextID, wasStreaming, srcKind)
	a.ensureTemplateSkills()
	a.ensureLeaderRoleSkills()
}

// normalizeRestored 把落盘状态里的瞬时字段改成「重启后」的样子，并重建 id 计数。
func (a *App) normalizeRestored() {
	bots := make([]*Bot, 0, len(a.Bots))
	for _, b := range a.Bots {
		if b != nil {
			bots = append(bots, b)
		}
	}
	a.Bots = bots
	maxID := 0
	a.normalizeRestoredOrchs()
	for _, b := range a.Bots {
		b.State, b.PID, b.Err = BotStopped, 0, ""
		ws := a.EffectiveWorkspace(b)
		if ws == "" {
			ws = b.Workspace
		}
		if _, err := os.Stat(ws); err != nil {
			b.State = BotError
			b.Err = "工作目录不存在: " + ws
		}
		if b.ID > maxID {
			maxID = b.ID
		}
	}

	tasks := make([]*BotTask, 0, len(a.Tasks))
	for _, task := range a.Tasks {
		if task == nil || task.ID == 0 || a.OrchestrationOf(task.LeaderID) == nil || a.BotByID(task.BotID) == nil {
			continue
		}
		if task.Status == BotTaskQueued || task.Status == BotTaskRunning {
			// 宿主重启后任务进程已经不在，不能假装它还在跑。
			task.Status = BotTaskFailed
			task.Error = "宿主已重启,任务中断"
			task.EndedAt = a.now()
		}
		if task.ID > maxID {
			maxID = task.ID
		}
		tasks = append(tasks, task)
	}
	a.Tasks = tasks

	sessions := make([]*Session, 0, len(a.Sessions))
	for _, s := range a.Sessions {
		if s == nil || !a.hasBot(s.BotID) {
			continue
		}
		if s.TaskID != 0 && a.BotTaskByID(s.TaskID) == nil {
			// 任务已不存在(旧项目组任务被丢弃/编排已删):会话退回普通会话。
			s.TaskID = 0
		}
		if s.ID > maxID {
			maxID = s.ID
		}
		msgs := make([]*Message, 0, len(s.Messages))
		for _, m := range s.Messages {
			if m == nil {
				continue
			}
			if m.ID > maxID {
				maxID = m.ID
			}
			normalizeMessage(m)
			healBriefSuperseded(m.Brief) // 旧落盘缺取代标注自愈(批5)
			msgs = append(msgs, m)
		}
		s.Messages = msgs
		// 队列与等待标记必须逐项对齐;等待不落盘,恢复后标记一律补 0,
		// 这样排队消息仍会正常发出,只是不会触发已经不存在的唤醒。
		for len(s.QueueTags) < len(s.Queue) {
			s.QueueTags = append(s.QueueTags, 0)
		}
		// 发送记录与队列对齐(旧数据无字段兼容):QueueSentIDs
		// 补 0/截断到队列长,记录 id 计入高水位防撞号,无效
		// 记录(id<=0/空文本/重复 id)丢弃不投影假气泡。
		for len(s.QueueSentIDs) < len(s.Queue) {
			s.QueueSentIDs = append(s.QueueSentIDs, 0)
		}
		if len(s.QueueSentIDs) > len(s.Queue) {
			s.QueueSentIDs = s.QueueSentIDs[:len(s.Queue)]
		}
		seenSent := map[int]bool{}
		keptSent := s.UserSent[:0]
		for _, rec := range s.UserSent {
			if rec.ID <= 0 || strings.TrimSpace(rec.Text) == "" || seenSent[rec.ID] {
				continue
			}
			seenSent[rec.ID] = true
			if rec.ID > maxID {
				maxID = rec.ID
			}
			keptSent = append(keptSent, rec)
		}
		s.UserSent = keptSent
		if s.Todo != nil {
			normalizeTodo(s.Todo)
			assignTodoStepIDs(nil, s.Todo) // 旧数据无步 id:按位置补号,之后稳定
			if len(s.Todo.Steps) == 0 {
				s.Todo = nil
			}
		}
		sessions = append(sessions, s)
	}
	a.Sessions = sessions
	// 旧数据没有 kind:每机器人最近更新的未归档普通会话归一为主会话,
	// 其余旁聊,不丢数据(见 session_modes.go)。
	a.normalizeSessionKinds()
	a.nextID = maxID
	if a.savedNextID > a.nextID {
		// id 高水位不回退:已删消息/会话的 id 不复用,防与 run 日志撞号。
		a.nextID = a.savedNextID
	}
	if a.nextID < 1 {
		a.nextID = 1
	}
	a.normalizeInbox()

	// 审批请求不落盘；同步副本也清空。
	a.Approvals = nil
	a.approvalMu.Lock()
	a.approvalOwner = map[string]Approval{}
	a.approvalMu.Unlock()

	if len(a.Sessions) == 0 {
		a.ActiveID = 0
		return
	}
	for _, s := range a.Sessions {
		if s.ID == a.ActiveID {
			return
		}
	}
	a.ActiveID = a.Sessions[0].ID
}

func (a *App) hasBot(id int) bool {
	for _, b := range a.Bots {
		if b.ID == id {
			return true
		}
	}
	return false
}

// normalizeMessage 把重启前还在生成的消息收尾：停止流式，跑着的工具记为中断。
func normalizeMessage(m *Message) {
	m.Streaming = false
	if m.Compact != nil && m.Compact.State == CompactRunning {
		// 重启打断摘要生成：原文从未被替换，标失败可原地重试。
		m.Compact.State = CompactFailed
		m.Compact.Error = "进程重启，压缩未完成"
		m.Text = ""
		m.Parts = nil
		m.Tools = nil
		return
	}
	for _, c := range m.Tools {
		if c == nil || c.State != ToolRunning {
			continue
		}
		c.State = ToolFailed
		if strings.TrimSpace(c.Result) == "" {
			c.Result = "进程重启，工具调用中断"
		}
	}
	if m.Role == RoleAssistant && strings.TrimSpace(m.Text) == "" {
		m.Text = "（回答未完成）"
		if len(m.Parts) > 0 {
			m.Parts = append(m.Parts, Part{Kind: PartText, Text: m.Text})
		}
	}
}
