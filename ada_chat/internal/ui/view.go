// Package ui 画出窗口：标题栏、侧栏、对话、输入框和对话框。它只读 app 的状态。
package ui

import (
	"time"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/memory"
	"ada_chat/internal/plugins"

	adaplugin "github.com/issueye/ada_go_v2/platform/plugin"
)

// TitleBarHeight 是窗口自绘标题栏的高度，与 window.go 的窗口参数共用。
//
// 取 36：Windows 11 自己的标题栏是 32，Linux 桌面用 header bar 的高度；
// 44 会让顶部留白比内容区还高，而 24 的头像 + 13 号标题在 36 里仍有 6px 余量。
// 标题栏行本身读 c.TitleBar().Height，所以这里一处调，窗口按钮区与自绘行一起变。
const TitleBarHeight = 36

// UI 是视图自己的状态：面板开合、搜索词、当前展开的菜单、表单和滚动位置。
type UI struct {
	App *app.App

	// win is the window this view draws in. On Windows the title bar is
	// frameless and its minimize/maximize/close controls call back into it.
	win *mygo.Window
	// standaloneSettings 表示这是一个专属「设置」窗口：Root 只画标题栏、
	// 设置面板和反馈层，不画工作区侧栏/对话；由 NewSettingsWindow 创建。
	standaloneSettings bool
	// standalonePlugin 是独立插件窗口的 owner（空串表示普通主窗口）；由
	// NewPluginWindow 创建，Root 只画该插件在 window.main 槽位的组件。
	standalonePlugin string
	// pluginWinW/H 是上次已通知插件的独立窗口内容尺寸，用于 window.resize
	// 事件去重（只在尺寸变化时发，不逐帧广播）。
	pluginWinW, pluginWinH float32
	// standalonePet 表示这是应用启动即显示的桌面宠物透明窗口；由
	// NewDesktopPetWindow 创建，Root 只画 window.pet 槽位的宠物组件。
	standalonePet bool
	// openPluginWindow 由桌面宿主注入：主窗口点 window.main 插件时创建/聚焦
	// 它的独立原生窗口。nil 时（测试/嵌入）明确提示窗口不可用。
	openPluginWindow func(pluginID string) bool
	// settingsWindowHooks 由桌面宿主注入：保存成功时刷新主窗口提示/重绘。
	// 为 nil 时沿用旧的内嵌整页行为（测试与无独立窗口环境）。
	openSettingsWindow func()
	settingsApplied    func()
	// settingsLiveApplied 只在独立设置视图由宿主注入：立即生效类设置写盘
	// 后仅请求主窗重绘，不弹「设置已保存」；显式点「保存」仍走 settingsApplied。
	settingsLiveApplied func()
	// sharedPrefsChanged 只在主视图使用：外部（主窗）改写了共享偏好时通知
	// 已打开的独立设置窗重绘，并在下一帧同步未编辑的外观字段。
	sharedPrefsChanged func()
	// rerunOnboarding 只在独立设置视图使用：请求宿主把「重新运行向导」转交
	// 主窗口；没有宿主回调时留在设置页，绝不进入既无设置也无向导的空壳。
	rerunOnboarding func()
	// settingsSavedPending 只在主视图使用：独立设置窗口保存成功后由回调置位，
	// 下一帧在主窗口顶部显示一次保存成功提示。
	settingsSavedPending bool

	sidebarWidth float32
	sidebarOpen  bool
	// frameTk/sidebarOpenSignal 是帧同步信号(retained 壳绑定)。
	frameTk           *ui.Signal[*theme.Tokens]
	sidebarOpenSignal *ui.Signal[bool]
	// hostCtx 是最近一帧的宿主上下文(retained 动作回调请求帧)。
	hostCtx *hostui.Context
	// routeSignal/slotIDsSignal/winWidthSignal
	// 是帧同步信号,retained 布局绑定(见 root_build.go)。
	routeSignal    *ui.Signal[string]
	slotIDsSignal  *ui.Signal[string]
	winWidthSignal *ui.Signal[float32]
	// createMode 是侧栏顶部分段的当前模式(robot/agent,空=机器人):
	// 下方主按钮文案随它变(新建机器人/新建 AGENT),点击按此模式创建,
	// 模式在创建时定性并固定到新机器人的主会话。
	createMode string

	query string
	// railSearch 是窄窗图标轨的搜索浮层开关:轨上没有搜索框位置,
	// 点搜索图标在轨右侧展开单层浮层(输入框+结果),不挤主区。
	railSearch bool
	// focusSearch 是一次性的键盘聚焦请求：侧栏「搜索对话」现在常显，
	// Ctrl/⌘+K 不再展开/收起它，而是在下一帧把输入焦点交给它。
	focusSearch bool
	// botExpanded 记录哪些机器人的会话列表被手动展开。
	botExpanded map[int]bool
	// botCollapsed 记录哪些机器人的会话列表被整个收起:只留机器人行,侧栏更紧凑。
	botCollapsed map[int]bool
	// processOpen 记录哪些已结束的「过程」行被手动展开;默认收起,只留最终汇报。
	processOpen map[int]bool
	// reportOpen 记录汇报折叠行(契约核对/验证)展开态,键为
	// "消息ID:段名";默认折叠成一行状态,点开页内展开看证据。
	reportOpen map[string]bool

	chatMenu bool

	settings *prefsForm[app.Prefs]
	// settingsEditing/settingsEditErr 是独立设置窗的单项编辑态：一次只编辑
	// 一个有「修改」按钮的设置项，点「保存」才提交该项，取消/关窗丢弃草稿。
	// 其它立即生效项不进入全局待保存状态，修改即写盘并应用。
	settingsEditing string
	settingsEditErr string
	// settingsPrefsBaseline 是打开/保存/放弃时整份共享偏好的深拷贝基线。
	// 独立窗保存时用它做三方合并：草稿相对基线真正改过的字段才覆盖当前
	// App.Prefs，主窗期间对主题、插件停用、模板等的写入不会被旧快照抹掉。
	settingsPrefsBaseline app.Prefs
	// systemDark 是本帧 SetTheme 前的系统明暗（不受固定皮肤强制覆盖），
	// 用于设置页预览「跟随系统」时默认皮肤与双色包的真实外观。
	systemDark bool
	// settingsPageOpen 表示常规设置占用整页；它不是弹窗，打开时隐藏对话侧栏，
	// 由标题栏的「返回对话」回到原工作区；只有确有待保存修改时才显示
	// 「保存并返回」与「放弃更改」，Esc 在有改动时先询问，不再静默提交。
	settingsPageOpen bool
	// settingsAuxBaseline 是打开设置（或保存/放弃）时 form.Form 之外几组草稿的
	// 快照：环境路径、空闲/自检数值与开关。与 settings.IsDirty() 一起决定
	// 页面是否真的存在未保存改动。
	settingsAuxBaseline settingsAuxState
	// settingsLeaveConfirm 是「有未保存修改时按 Esc」的确认弹窗。
	settingsLeaveConfirm bool
	// providerPageOpen 表示供应商管理占用主区；它与常规设置页互斥，也可被侧栏切会话关掉。
	providerPageOpen bool
	// providerQuery 是供应商页左栏「搜索供应商」的当前关键词；空串显示全部。
	providerQuery  string
	providerTab    int
	providerList   []app.Provider
	providerIdx    int
	providerActive string
	providerErr    string
	// providerEditor 是添加/修改供应商的基本信息弹窗；providerEdit<0 表示新增，
	// 否则为草稿列表下标。弹窗只写 providerDraft，确认成功后才更新草稿列表。
	providerEditor   bool
	providerEdit     int
	providerDraft    app.Provider
	providerDraftErr string
	modelEditor      bool
	modelEdit        int
	modelID          string
	modelCtx         string
	modelMax         string
	modelSummary     string
	// 单价草稿(USD/百万 token):输入/输出/缓存读,空=未配不估费用。
	modelPriceIn     string
	modelPriceOut    string
	modelPriceCache  string
	modelThinking    string
	modelErr         string
	providerTags     []string
	newTag           string
	providerDeleteUp bool
	modelDeleteUp    bool
	modelDeleteIdx   int
	userMenu         bool
	// idleDraft 是「无进展中断(分钟)」的输入草稿;留空表示跟随默认(10 分钟)。
	idleDraft string
	showKey   bool
	// compReport 是五件套版本检测快照(footer/关于页/详情弹窗共用,
	// 见 component_versions.go);compProbing 防重复探测,compDialogUp
	// 是详情弹窗开合。
	compReport   *app.ComponentReport
	compProbing  bool
	compDialogUp bool
	renameUp     bool
	renameDraft  string
	confirmDel   bool
	// deleteID 是「移除」要删的对话;0 表示用当前对话(旧入口的默认)。
	deleteID   int
	approvalUp bool
	// contextHintDismissed 记录上下文行内提示被忽略时的占用量(批 S,
	// 按会话);上下文再涨 5 万 token 才重新提示。不落盘:重启后
	// 重新提示一次是可接受的提醒,不是骚扰。
	contextHintDismissed map[int]int
	// subagentUp 是子代理会话抽屉:展示过程并可继续发消息续聊。
	// 保存来源(turn/tool id),每帧从 App 读最新 details,运行中也能持续刷新。
	subagentUp bool
	// subagentRetained 是子代理抽屉真保留式桥(批 E)。
	subagentRetained  *subagentBridge
	subagentDraft     string
	subagentView      subagentDetails
	subagentSessionID int
	subagentTurn      int
	subagentToolID    string
	// subagentProcFilter/subagentProcOpen/subagentConclusionOpen
	// 是子会话抽屉全量过程筛选与展开真相(宿主持有,快照
	// 逐秒刷新不重建按钮节点);打开新子任务时重置。
	subagentProcFilter     int
	subagentProcOpen       map[int]bool
	subagentConclusionOpen bool
	// 子代理列表在检查器子代理页签(旧停靠/sheet
	// 壳已整删);subPanelSendKey 是展开的那条投影 Key
	// (检查器批6:同一时刻只展开一行,计划/用量/steer/
	// 停止确认都在展开区),subPanelDraft 是其草稿,
	// subPanelFilter 是全部/活跃/已结束筛选,
	// subPanelStopKey 是行内停止确认展开的那条。列表
	// 跟随当前会话。
	subPanelRetained *subPanelBridge
	subPanelSendKey  string
	subPanelDraft    string
	subPanelFilter   int
	subPanelStopKey  string
	// inspectorOpen/inspectorTab 是检查器右侧抽屉壳:四页签
	// 运行/子代理/产出/能力恒定存在,宽窗贴右入流、窄窗
	// 右侧覆盖+遮罩。默认关,开合与页签只记运行期状态;
	// 异常/新产出只亮头部徽标,不自动弹开。
	inspectorOpen bool
	// menuSignals 是自绘 ··· 菜单的开合信号登记(批7 Esc
	// 分层):菜单开着时 Esc 只关菜单不关抽屉。行重建产生
	// 的旧信号恒关,登记超限时 prune 只留开着的。
	menuSignals []*ui.Signal[bool]
	// menuEscAt 是自绘菜单最近一次 Esc 关菜单的时刻:同一
	// 次 Esc 的宿主 Shortcut 查询可能在菜单已关之后才跑,
	// 靠它分层不连抽屉一起关。
	menuEscAt time.Time
	// inspectorDrawerW 是抽屉左缘拖拽调宽的当前宽度(钳制
	// 320-720,松手落 Prefs);inspectorDragging 拖动中浮出
	// 宽度提示。winWidth 是最近一帧窗口宽,窄窗拖拽钳制用。
	inspectorDrawerW  float32
	inspectorDragging bool
	winWidth          float32
	inspectorTab      int
	inspectorRetained *inspectorBridge
	// statusCardsRetained 是任务/回顾浮卡桥(对话区右上,
	// 窄窗左上;收缩状态插件按会话/宿主兜底落 Prefs)。
	statusCardsRetained *statusCardsBridge
	// routeOptionsOpen 是输入区路由 chip 的改道展开行(批3,
	// 内联展开不弹窗);草稿/会话变化时由快照口径自然收起。
	routeOptionsOpen bool
	// bgSessionID/bgTurn 是检查器运行页签一级轮次详情选中
	// 的轮次(旧下钻层整删,打开运行页签即当前轮次详情,
	// 步进器切历史轮次):只记来源每帧读最新快照,执行中
	// 实时刷新,深度 ≤1。
	bgSessionID int
	bgTurn      int
	// bgFollow:详情停在最新一轮时跟随新轮次;手动切到旧轮
	// 即停跟随,不打断查看。bgTickAt 是详情实时刷新下一次
	// 定时帧的截止时刻(防重复链,关闭清零)。
	bgFollow bool
	bgTickAt time.Time
	// statusTickAt 是头部状态条实时刷新下一次定时帧截止
	// (防重复链,非执行中清零):完成事件不保证有宿主帧,
	// 无兜底状态条会冻在「执行中」残留。
	statusTickAt time.Time
	// inspectorTickAt 是检查器实时刷新下一次定时帧截止
	// (防重复链,关检查器/无活跃清零):子代理页签列表
	// 与当前轮次行靠它拾取步数/工具/用时——MarkSpinnerActive
	// 只对无头 Tester 有效,真机不排帧,异步子代理在主轮
	// 结束后进度事件之外用时与活动会冻住。
	inspectorTickAt time.Time
	// subTickAt 是子会话抽屉实时刷新下一次定时帧截止
	// (同上口径,抽屉关/子代理结束清零)。
	subTickAt time.Time
	// inboxUp 是后台任务收件箱弹窗（批 C）：任务页「通知与
	// 里程碑」入口打开，条目定位先关它再开任务弹窗，深度 ≤1。
	inboxUp bool
	// taskModal* 是任务弹窗(任务三段式批2):坐标/待拍板
	// 条目/过程筛选展开/左栏选中步与定位行/续聊草稿;
	// pending 是点选步骤后待揭示的过程行(等一帧布局)。
	taskModalUp             bool
	taskModalRetained       *taskModalBridge
	taskModalSessionID      int
	taskModalTurn           int
	taskModalCallID         string
	taskModalEntryID        int
	taskModalDraft          string
	taskModalProcFilter     int
	taskModalProcOpen       map[int]bool
	taskModalConclusionOpen bool
	taskModalSelStep        string
	taskModalSelProc        int
	taskModalPendingProc    int
	taskModalPendingFrames  int
	taskModalTickAt         time.Time

	// 看板协作页签(批3 协作整页并入看板):名单/任务板在
	// 看板页内,不是弹窗,侧栏保持可用。collabLeaderID 是
	// 当前看的 leader(= boardBotID,没有编排时是待开启
	// 协作的机器人),collabTab 是名单/任务板子页签。
	collabLeaderID int
	collabTab      int
	// 单机器人看板页(批 M):boardTab 看板/协作两页签;
	// boardSteer* 是行内留言纠偏草稿。
	boardPage         bool
	boardTab          int
	boardBotID        int
	boardSteerSession int
	boardSteerText    string
	// boardSelSession 是看板 chips 选中会话:-1 默认第一个,0 全部。
	// boardShowAll 展开紧凑行折叠;boardStepOpen 记步骤证据展开(键 会话/步)。
	boardSelSession int
	boardShowAll    bool
	// boardChipsExpanded 是会话 chips 超 4 时「更多」展开态;
	// boardTickAt 是看板运行中 1 秒定时帧防重复链截止。
	boardChipsExpanded bool
	boardTickAt        time.Time
	boardStepOpen      map[string]bool
	// boardGraphOpen 是看板任务图预期/证据展开(设计稿段头动作)。
	boardGraphOpen bool
	// pendingDialog/pendingDialogAt 是「等当前弹窗退场动画播完再打开下一个」的排队动作：
	// 同一帧里关一个、开一个会打断退场动画，新弹窗看起来像是凭空闪出来的。
	pendingDialog   func()
	pendingDialogAt time.Time
	// 协作页名单表单草稿;collabDraftLeaderID 标记草稿属于哪个 leader,
	// 换 leader 或保存后重装(见 ensureCollabDraft)。
	collabDraftLeaderID     int
	collabDraftWS           string
	collabDraftMembers      map[int]bool
	collabSharePlugins      bool
	collabDraftIsolation    string
	collabDraftCopyExclude  string
	collabDraftUseGitignore bool
	collabErr               string
	collabDirPicking        bool
	pickCollabDir           func() (string, error)
	// collabRemove* 是「移出的成员手上还有在途任务」的确认框:移出会取消
	// 对方的任务,先问一句;点「移出」后才执行排队的保存动作。
	collabRemoveUp    bool
	collabRemoveID    int
	collabRemoveNames []string
	collabRemoveApply func(*hostui.Context)
	collabDeleteUp    bool
	collabDeleteID    int
	// taskResolveExpanded 记录哪些任务卡的冲突/写集外逐文件裁决区被展开；
	// 页面内展开，不新增弹窗。键为任务 id，仅影响显示。
	taskResolveExpanded map[int]bool
	contextUp           bool
	contextDraft        string
	contextErr          string
	// cmdPanelUp/cmdSel/cmdFocusPending 是输入区「+」指令面板的开合、
	// 键盘选中行与待聚焦标记(见 commands.go)。
	cmdPanelUp       bool
	commandsRetained *commandsBridge
	cmdSel           int
	cmdFocusPending  bool
	// compactOpen 记录哪些摘要卡展开了被压缩的原文;默认收起。
	compactOpen map[int]bool
	// compactWatchID 是正在生成摘要的消息 id:它完成并移到列表
	// 顶部时滚过去看摘要,不让列表停在压缩前的滚动偏移上空白一片。
	compactWatchID int

	// 插件列表页:桌面与机器人插件合并成一张表,带启用/停用开关。
	//
	// 它是宿主自绘的整页(page.main 区域),不是弹窗:列表要放下来源、槽位、
	// 能力与开关,弹窗高度不够;而且启停时用户还想对照侧栏的机器人/会话。
	// 与插件自己占 page.main 互斥——宿主页优先,免得插件把列表盖掉。
	pluginListPage bool
	// pluginListRetained 是插件列表页真保留式实现的桥(批 D 试点,
	// 见 plugin_list_retained.go):信号跨开合保留,子树随页挂载/卸载。
	pluginListRetained *pluginListBridge
	// memoryRetained 是记忆页真保留式桥(批 E)。
	memoryRetained *memoryBridge
	// logsRetained 是运行日志面板真保留式桥(批 E)。
	logsRetained *logsBridge
	// inboxRetained 是任务收件箱真保留式桥(批 E)。
	inboxRetained *inboxBridge
	// taskPageRetained 是任务整页真保留式桥(任务三段式)。
	taskPageRetained *taskPageBridge
	// boardRetained 是单机器人看板真保留式桥(批 E)。
	boardRetained *boardBridge
	// compRetained 是 footer/版本检测真保留式桥(批 E)。
	compRetained *compBridge
	// skillAuditRetained 是技能自检真保留式桥(批 E)。
	skillAuditRetained *skillAuditBridge
	// onboardRetained 是首次引导页真保留式桥(批 E)。
	onboardRetained *onboardBridge
	// titleBarRetained 是标题栏真保留式桥(批 E)。
	titleBarRetained *titleBarBridge
	// capsRetained 是能力页签真保留式桥(批 E 第二轮)。
	capsRetained *capsBridge
	// collabRetained 是协作页真保留式桥(批 E 第二轮)。
	collabRetained *collabBridge
	// providerRetained/providerEditorRetained/modelEditorRetained
	// 是供应商页与编辑弹窗字段真保留式桥(批 E 第二轮)。
	providerRetained       *providerBridge
	providerEditorRetained *providerEditorBridge
	modelEditorRetained    *modelEditorBridge
	// modalBridges 是各弹窗保留式壳的桥(批 E 第三轮,见
	// modal_retained.go):按弹窗 key 常驻,开合信号跨开合保留。
	modalBridges map[string]*modalBridge
	// modalCoordinator 是弹窗全局互斥协调器(UI v2 批3):
	// 宿主弹窗与插件 Modal 同一队列单开排队。
	modalCoordinator *hostui.ModalCoordinator
	// pluginModalSeq 给插件弹窗申请编号(协调器 id 唯一)。
	pluginModalSeq int
	// settingsRetained 是常规设置页真保留式桥(批 E 第三轮)。
	settingsRetained *settingsBridge
	// envPathSink 是环境行已删除时选择器回调的兜底落点。
	envPathSink string

	// skillAuditUp 是「技能自检」对话框;skillAuditConfirm 是归档区里
	// 等待第二次点击确认彻底删除的归档名(两段式确认,避免误删)。
	skillAuditUp      bool
	skillAuditConfirm string
	// 设置页「技能自检」的草稿:开关用反义字段存 Prefs,周期用文本输入。
	skillAuditOnDraft       bool
	skillAuditPolishOnDraft bool
	skillAuditHoursDraft    string
	// skillAuditBusy/Notice 是「立即自检」的后台状态:自检不能在点击回调里同步跑
	// (默认润色会给模型端点发请求),完成后经 dispatch 回到 UI 线程再显示结果。
	skillAuditBusy   bool
	skillAuditNotice string

	// logsUp/logSel/logBody 是「运行日志」面板:选中宿主或某个机器人的日志,
	// 显示最近若干行并按 2 秒节拍自动刷新。logAt 是上次读盘时间(节拍控制)。
	logsUp  bool
	logSel  string
	logBody string
	logErr  string
	logAt   time.Time
	// logQuery/logFilter 是运行日志的即时视图筛选：关键词（空白分词、全匹配）
	// 与 0=全部 / 1=仅错误与警告；都不改写磁盘日志，切换文件时保留筛选条件。
	logQuery  string
	logFilter int
	// logClearConfirm 是「清空这个日志」的二次确认；清空不可恢复，不能因为
	// 悬停变红后仍是一击即清而误触。
	logClearConfirm bool

	botDraft  app.Bot
	botEditID int
	// botCollabLeaderID 非零表示这次创建是在给哪个 leader 建成员：保存后
	// 自动进它的名单。
	botCollabLeaderID int
	// botCollabPick 是「添加机器人」表单里选中的 leader id；0 表示不加入
	// 任何名单。它与 botCollabLeaderID 是两件事：前者由协作页入口写死
	// （表单不可改），后者由用户在表单里选，选中后走 AddBot + AddOrchMember。
	botCollabPick int
	botErr        string
	botDirErr     string
	// botEnvRows/botEnvErr 是「环境变量」编辑器的行与校验错误。
	botEnvRows []botEnvRow
	botEnvErr  string
	// botTab 是机器人对话框当前的页:0 基本 / 1 提示词 / 2 灵魂 / 3 环境变量。
	botTab int
	// botSoulOrig 是编辑时读到的 SOUL.md 原文;保存时与草稿比对,没改就不写盘。
	// botSoulTruncated 表示原文超注入上限,灵魂页据此明示。
	botSoulOrig      string
	botSoulTruncated bool
	// botTemplateKey 是新建机器人对话框里选中的模板 key(空表示不用模板)。
	botTemplateKey string
	// botAutoName 是选中角色模板时自动填入的名字；用户没改过它时，
	// 换另一个角色会自动跟着换名。
	botAutoName string
	// botDisciplineConfirm 是编辑页「同步工具纪律」的行内确认态
	// (批 R):点同步先展开差异要点+确认/取消,不叠弹窗(深度 0)。
	botDisciplineConfirm bool
	botUp                bool
	// botDeleteUp/botDeleteID 是「移除机器人」的确认弹窗与目标机器人。
	botDeleteUp bool
	botDeleteID int
	// botDialogRetained 是机器人新建/编辑/移除弹窗真保留式桥
	// (批 E 第四轮,见 bots_retained.go)。
	botDialogRetained *botDialogBridge
	// sidebarRetained 是侧栏+图标轨真保留式桥(批 E 第四轮,
	// 见 sidebar_retained.go)。
	sidebarRetained *sidebarBridge
	// bgExecRetained 是轮次详情真保留式桥(运行页签一级呈现)。
	bgExecRetained *bgExecBridge
	// chatHeaderRetained 是对话标题栏真保留式桥(批 E 第五轮)。
	chatHeaderRetained *chatHeaderBridge
	// transcriptRetained 是对话消息流真保留式桥(批 E 第五轮)。
	transcriptRetained *transcriptBridge
	// composerRetained 是输入区真保留式桥(批 E 第五轮)。
	composerRetained *composerBridge
	// chatShellRetained 是对话骨架真保留式桥(批 E 第五轮)。
	chatShellRetained *chatShellBridge
	// previewRetained 是图片预览层真保留式桥(批 E 第五轮)。
	previewRetained *previewBridge
	// chatShown 是长会话分页窗口当前展开行数(0=默认尾部 300)。
	chatShown int

	dirPicking bool
	pickDir    func() (string, error)
	// 图片附件:imgPicking/pickImages 让测试注入文件选择;imageCache 缓存解码后的
	// 位图,避免每帧重新读盘解码;attachErr 显示添加失败的最近原因。
	imgPicking bool
	pickImages func() ([]string, error)
	imageCache map[string]*ui.Bitmap
	attachErr  string
	// previewImg 是正在看的大图(Path 为空表示没打开);previewBmp/previewFor/
	// previewSide 缓存它按窗口尺寸解出来的位图,关闭时一起放掉。
	previewImg  app.ImageAttachment
	previewBmp  *ui.Bitmap
	previewFor  string
	previewSide int

	pathPicking string
	pickFile    func(kind string) (string, error)
	// 机器人包:导出进行中时禁用重复入口;结果作为下一帧的 toast 展示。
	bundleBusy     string
	pickSaveBundle func(name string) (string, error)
	dispatch       func(func())
	// redraw 是自有窗口的重绘入口（测试/嵌入可注入）；真实桌面由
	// invalidateOwnWindow 直接 Invalidate u.win。只用于异步完成后的自发刷新。
	redraw func()

	activeID int
	// scrollAway 表示对话列表不在末尾:此时输入框上方显示「回到底部」按钮。
	scrollAway bool
	// archiveOpen 是侧栏「归档」分组是否展开;默认收缩。
	archiveOpen bool
	// 能力/产出/任务插件卡都在检查器页签内(信息架构批2,
	// 旧能力栏/工作台/右上浮层壳与各自开合 flag 已整删,
	// 开合只认 inspectorOpen/inspectorTab)。
	// workbenchFile 是产出页签工作台当前查看的文件。
	workbenchFile string
	// workbenchPreview 是「在工作台中预览」的非四文件覆盖态:
	// 绝对路径,面板只读渲染该文件;选四文件页签即清空。
	// workbenchRaw 是渲染/原文切换(默认渲染,deliverable 同)。
	workbenchPreview string
	workbenchRaw     bool
	// workbenchStepOpen 记 plan 页签步骤证据展开(键 目录+步)。
	workbenchStepOpen map[string]bool
	// capsTab 是能力页签选中的分类：0 技能、1 工具、2 插件(批2 重组)。
	capsTab int
	// capsQuery 是能力页签的即时筛选词；不改变条目本身，只收窄当前视图。
	capsQuery string
	// capsDetail 是能力页签当前打开的技能/工具/插件明细键；空串表示显示能力列表。
	capsDetail string
	// capsDocSource 记录能力明细里的 README.md / SKILL.md 是否选择「源码查看」；
	// 没有记录的文档默认用 Markdown 渲染的视图查看。
	capsDocSource map[string]bool
	// capsConsentOpen 记录能力页 consent 横幅哪些申请展开了
	// 明细(键 pluginId+dir,批8);决定本身走
	// decidePluginConsent,与插件管理页同一真相源。
	capsConsentOpen map[string]bool

	// pluginTrayUp 是左侧插件抽屉的开合;pluginTrayFocus 是「从抽屉进入插件」时
	// 在插件列表页高亮的那一行(空串表示不高亮)。
	pluginTrayUp    bool
	pluginTrayFocus string
	// pluginTrayRetained 是插件托盘+右侧插件抽屉的真保留式桥(批 E)。
	pluginTrayRetained *pluginTrayBridge
	// pluginTechOpen 记录插件列表里哪些行明确展开了槽位/能力技术详情；
	// 默认收起，从托盘点进的那一行仍自动展开以便对照。
	pluginTechOpen map[string]bool
	// pluginLevelFilter 是插件列表页的等级筛选(全部/内置/全局/编排/
	// 项目/机器人/未知);pluginLevelCache 是四层目录扫描结果缓存,
	// 打开列表页时失效,避免每帧读盘(见 plugin_levels.go)。
	pluginLevelFilter   pluginLevelFilter
	pluginLevelCache    map[string]pluginLevel
	pluginLevelCacheKey string
	// pluginMisplacedCache 是误放落点诊断缓存(见 plugin_misplaced.go),
	// 与等级扫描同口径失效,避免每帧读盘。
	pluginMisplacedCache    []adaplugin.Misplaced
	pluginMisplacedCacheKey string
	// pluginHealth 是当前机器人 agent 进程的插件健康快照(plugin.health
	// 拉取,见 plugin_health.go);pluginHealthBotID 标记它属于哪个机器人,
	// 切机器人后旧快照作废。pluginHealthErr 非空表示上次拉取失败(明示
	// 在健康区,不静默);pluginHealthNoProcess 表示机器人没在跑(空态)。
	pluginHealth          []app.PluginHealthInfo
	pluginHealthBotID     int
	pluginHealthErr       string
	pluginHealthNoProcess bool
	pluginHealthLoading   bool
	pluginHealthStale     bool
	// pluginConsent 是当前机器人待同意的插件权限申请(读
	// plugin-consent.json,见 plugin_consent.go);pluginConsentLoaded
	// 为假或机器人变化时重读,激活/待同意通知与手动刷新时失效。
	// 桌面重启后靠它展示,不只靠事件。pluginConsentConfirm 记录
	// 行内二次确认进行到哪一步(键 id+dir,值 approve/reject)。
	// pluginNoticeText 是最近一次动态激活/重扫的结果说明。
	pluginConsent        []app.PluginConsentRecord
	pluginConsentBotID   int
	pluginConsentErr     string
	pluginConsentLoaded  bool
	pluginConsentConfirm map[string]string
	pluginNoticeText     string

	// settingsTab 是常规设置左栏选中的大项(见 settings_pane.go)。
	settingsTab int
	// settingsQuery 是常规设置左栏「搜索设置」的当前关键词；空串显示全部大项。
	settingsQuery string
	// envPathRows/envPathNotice/envPathErr 是「环境」页的草稿、检测结果与校验错误。
	// Prefs.EnvPaths 仍是保存后的唯一事实来源；打开设置时从它复制一份。
	envPathRows   []app.EnvPath
	envPathNotice string
	envPathErr    string
	// detectEnvPaths 可在测试里注入，避免依赖运行测试的机器上装了哪些命令。
	detectEnvPaths func() []app.EnvPath

	// taskPage 是宿主「任务」整页(任务三段式:跨机器人
	// 任务列表,原任务收件箱入口升级);taskFilter 是筛选
	// chips 选中项,taskTickAt 是运行中 1 秒定时帧截止。
	taskPage   bool
	taskFilter int
	taskTickAt time.Time
	// memoryPage 是宿主「记忆」整页(查看/搜索/删除统一记忆)。
	memoryPage  bool
	memQuery    string
	memScope    string
	memAll      []memory.Record
	memErr      string
	memDeleteID string
	// memExpanded 记住哪些长记忆被用户明确展开；默认折叠为可扫读的摘要。
	memExpanded map[string]bool
	// 记忆块区（批 D）：选中机器人的四块视图与行内编辑状态，全部页内
	// 展开，弹窗深度 0。memEditIdx=-1 表示没在编辑条目。
	memBotID       int
	memBlocks      []app.MemoryBlockView
	memBlockErr    string
	memEditKind    string
	memEditIdx     int
	memEditText    string
	memAddKind     string
	memAddText     string
	memPersonaText string
	memClearKind   string

	// onboardActive 表示当前在首次引导页;onboard 是它的草稿,onboardErr 是校验错误,
	// onboardStep 是当前步号(0..onboardSteps-1)。
	onboardActive bool
	onboardStep   int
	onboard       onboardDraft
	onboardErr    string

	// Plugins 是插件宿主（可空：没有插件时界面与原来完全一致）。
	Plugins *plugins.Host
}

// New 把视图接到一份应用状态上。
func New(a *app.App) *UI {
	u := &UI{
		App:          a,
		sidebarWidth: sidebarDefault,
		sidebarOpen:  true,
		settings:     newPrefsForm(a.Prefs),
		botDraft:     app.Bot{Workspace: a.Workspace},
		activeID:     a.ActiveID,
		imageCache:   map[string]*ui.Bitmap{},
		// 分段记住上次待创建模式,重启恢复,不每次回落机器人。
		createMode: app.NormalizeExecMode(a.Prefs.CreateExecMode),
		// 抽屉宽度恢复上次拖拽结果,钳制 320-720。
		inspectorDrawerW: clampInspectorDrawerW(
			float32(a.Prefs.InspectorDrawerWidth)),
		botExpanded:  map[int]bool{},
		botCollapsed: map[int]bool{},
		processOpen:  map[int]bool{},
		memExpanded:  map[string]bool{},
	}
	// 每次打开窗口都从「全部收起」开始：侧栏只留机器人行，
	// 不把上次运行中展开的会话带回来（这些状态本来就只在本次运行里）。
	// 语义索引模型下载进度在后台变化:通知时重绘本窗口,设置页状态行
	// 才看得到进度/失败/就绪(回调已在 App 侧节流)。
	a.AddIndexModelListener(func() { u.invalidateOwnWindow() })
	u.collapseAllSidebar()
	// 第一次启动且还没有机器人:先看引导页。已有机器人的老用户不打扰。
	u.onboardActive = a.NeedsOnboarding()
	if u.onboardActive {
		u.startOnboarding()
	}
	return u
}

// SetDispatch 让目录选择这类异步 UI 改动回到 UI 线程。
func (u *UI) SetDispatch(fn func(func())) { u.dispatch = fn }

// SetImagePicker 换掉「添加图片」用的文件选择器,给测试注入用;
// 传 nil 回到系统选择器。没有 dispatch 时同步调用。
func (u *UI) SetImagePicker(fn func() ([]string, error)) { u.pickImages = fn }

// SetWindow 把窗口交给视图，标题栏的窗口按钮用它最小化、最大化与关闭。
func (u *UI) SetWindow(w *mygo.Window) { u.win = w }

// closeHostPageFlags 关掉全部宿主整页标记(设置/供应商/
// 插件列表/记忆/协作/看板):主区一次只显示一页,打开任一
// 整页或切回会话前先全关,不留被盖住的旧页在返回时冒头,
// 也不让优先级高的旧页挡住刚点的页(如插件列表挡记忆页)。
func (u *UI) closeHostPageFlags() {
	u.settingsPageOpen = false
	u.providerPageOpen = false
	u.pluginListPage = false
	u.memoryPage = false
	u.boardPage = false
	u.taskPage = false
}

// closeHostPages 关全部整页(含插件 page.main),回到对话。
func (u *UI) closeHostPages() {
	u.closeHostPageFlags()
	if u.Plugins != nil {
		u.Plugins.ClosePage()
	}
}

// SelectConversation 从托盘等窗口外的入口切换会话：先退出会盖住对话的
// 全部整页（设置/供应商/插件列表/记忆/协作/看板/插件整页），再选中
// 目标会话。主窗口随后由调用方显示并触发重绘；这里不抢焦点，方便
// 无窗口测试。侧栏点会话也走这里,看板等页点会话主区不再被旧页盖。
func (u *UI) SelectConversation(id int) {
	if u == nil || u.App.SessionByID(id) == nil {
		return
	}
	u.closeHostPages()
	u.railSearch = false
	u.App.SelectSession(id)
	if u.win != nil {
		u.win.Invalidate()
	}
}

// SetPlugins 接上插件宿主（在开窗前调用）。同时注册插件动态
// 激活通知钩子:机器人激活/待同意通知到达时重扫挂载面板、
// 刷新列表与工具明细(见 plugin_consent.go)。
func (u *UI) SetPlugins(h *plugins.Host) {
	u.Plugins = h
	if h != nil {
		// 插件自发开整页(page.open)或宿主入口开插件页时关
		// 宿主整页标记(批5):宿主页优先级更高,不关会盖住
		// 插件页,返回对话后插件页又陈旧冒头。只关标记不关
		// 插件页本身。
		h.SetOnPageOpen(u.closeHostPageFlags)
		// 插件 Modal/AlertDialog 进主窗弹窗协调器同一队列
		// (UI v2 批3 S1-3):只由主窗绑定,独立设置/插件/宠物
		// 窗共享同一插件宿主时不覆盖主窗的门——插件弹窗在
		// 哪个窗挂载都与主窗弹窗互斥单开。
		if !u.standaloneSettings && !u.standalonePet &&
			u.standalonePlugin == "" {
			h.SetModalGate(u.pluginModalGate)
		}
	}
	if u.App != nil {
		u.App.SetPluginNoticeHook(u.onPluginNotice)
	}
}

// frame 是宿主帧:每帧折算快照推桥、处理快捷键、同步路由/
// 槽位/抽屉信号;retained 布局见 root_build.go 的 build。
func (u *UI) frame(c *hostui.Context) {
	u.hostCtx = c
	u.applyTheme(c)
	tk := theme.TokensOf(c.Beta())
	u.syncFrameSignals(tk)
	if w, _ := c.Size(); u.winWidthSig().Peek() != w {
		u.winWidthSig().Set(w)
	}
	// 插件槽位成员信号:全部槽位 id 串,成员增删重建槽位子树。
	if u.Plugins != nil {
		ids := u.Plugins.AllSlotViewIDs()
		if u.slotIDsSig().Peek() != ids {
			u.slotIDsSig().Set(ids)
		}
	}
	if u.standalonePet {
		u.petWindowFrame(c, tk)
		u.setRoute("pet")
		return
	}
	if u.standalonePlugin != "" {
		u.pluginWindowFrame(c, tk)
		u.setRoute("pluginwin")
		return
	}
	if u.standaloneSettings {
		u.settingsWindowFrame(c, tk)
		u.setRoute("settingswin")
		return
	}
	if !c.Vibrancy() {
		c.SetRootBackground(tk.BgLayout)
	}
	if u.settingsSavedPending {
		u.settingsSavedPending = false
		hostui.ShowToast(c, hostui.ToastProps{Title: "设置已保存", Type: hostui.ToastSuccess})
	}
	u.handleShortcuts(c)
	// 插件:发布只读快照(服务线程不直接读 App)、外观切换时下发主题,
	// 并把队首提问推给提问表单(内置弹窗已交给插件)。
	if u.Plugins != nil {
		u.Plugins.Publish(u.App)
		u.Plugins.SyncTheme(tk)
		u.Plugins.SyncAsk()
	}
	u.titleBar(c)
	route := u.mainRoutePush(c, tk)
	u.setRoute(route)
	if u.inspectorCapsOpen() && u.capsAvailable() {
		// 检查器能力页签是能力内容唯一落点,快照在此推送。
		u.capsPush(c, tk)
	}
	u.appFooter(c, tk)
	u.componentDialog(c, tk)
	u.renameDialog(c)
	u.deleteDialog(c)
	u.botDialog(c)
	u.collabRemoveDialog(c)
	u.collabDeleteDialog(c)
	u.contextDialog(c)
	u.botDeleteDialog(c)
	u.skillAuditDialog(c)
	u.settingsLeaveDialog(c)
	u.logsDialog(c)
	u.approvalDialog(c)
	u.flushDeferredDialog(c)
	u.flushNotices(c)
	u.inboxDialog(c)
	u.taskModalDialog(c)
	u.subagentPanel(c)
	u.subagentDrawer(c)
	u.pluginDrawer(c)
	u.pluginTray(c, tk)
	u.imagePreview(c, tk)
}

// mainRoutePush 判定主区路由并推送该页快照,返回路由串。
func (u *UI) mainRoutePush(c *hostui.Context, tk *theme.Tokens) string {
	if u.onboardActive {
		// 引导页占满主区:此时还没有机器人/会话可看,侧栏是空的。
		// 标题栏齿轮仍能用:常规设置/供应商替换引导内容。
		if u.settingsPageOpen {
			u.settingsPageView(c, tk)
			return "onboard-settings"
		}
		if u.providerPageOpen {
			u.providerPageView(c, tk)
			return "onboard-provider"
		}
		u.onboardingPage(c, tk)
		return "onboard"
	}
	// 常规设置独占标题栏以下整版:对话侧栏暂时隐藏。
	if u.settingsPageOpen {
		u.settingsPageView(c, tk)
		return "settings"
	}
	u.sidebar(c)
	if u.providerPageOpen {
		u.providerPageView(c, tk)
		return "provider"
	}
	// 宿主自绘整页优先于插件页:插件列表不能被别的插件盖掉。
	if u.pluginListPage {
		u.pluginListPageView(c)
		return "pluginlist"
	}
	if u.memoryPage {
		u.memoryPageView(c, tk)
		return "memory"
	}
	if u.taskPage {
		u.taskPageView(c, tk)
		return "tasks"
	}
	if u.boardPage {
		if u.App.BotByID(u.boardBotID) == nil {
			u.boardPage = false
		} else {
			u.botBoardPageView(c, tk)
			return "board"
		}
	}
	// 整页槽位:有插件占着 page.main 时主区换它的页;侧栏保留。
	if owner := u.pluginPageOwner(); owner != "" {
		return "pluginpage:" + owner
	}
	u.chatPanel(c)
	return "chat"
}

// resetListIfSwitched 让列表在切换会话后从新的一头开始，不带着上一条对话的滚动位置。
func (u *UI) resetListIfSwitched() {
	if u.activeID == u.App.ActiveID {
		return
	}
	u.activeID = u.App.ActiveID
	u.capsDetail = ""
	u.chatShown = 0
	if u.transcriptRetained != nil {
		u.transcriptRetained.scroll = ui.NewScrollState()
	}
	u.scrollAway = false
}

// applyTheme 按偏好的明暗模式切换主题;偏好为空时跟随系统。
func (u *UI) applyTheme(c *hostui.Context) {
	// 记下本次 SetTheme 之前由系统给出的明暗；固定皮肤随后会覆盖 c 的
	// 外观，但设置页预览默认/双色包时仍需要真实的系统外观。
	u.systemDark = theme.TokensOf(c.Beta()).Dark
	cfg := design.ConfigForSkin(u.App.Prefs.Accent, u.App.Prefs.Skin)
	// 单色皮肤包（只提供 light 或 dark 调色板）像 Bowel 一样固定外观；
	// 双色包与默认 Onevra 继续跟随 Theme/系统。
	if fixed := design.SkinFixedMode(u.App.Prefs.Skin); fixed != "" {
		c.SetTheme(cfg.Theme(fixed == "dark"))
		return
	}
	switch u.App.Prefs.Theme {
	case "light":
		c.SetTheme(cfg.Theme(false))
	case "dark":
		c.SetTheme(cfg.Theme(true))
	default:
		c.SetThemes(theme.Themes(cfg))
	}
}
