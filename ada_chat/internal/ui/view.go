// Package ui 画出窗口：标题栏、侧栏、对话、输入框和对话框。它只读 app 的状态。
package ui

import (
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"github.com/egoist/mygo"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/memory"
	"ada_chat/internal/plugins"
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

	query string
	// focusSearch 是一次性的键盘聚焦请求：侧栏「搜索对话」现在常显，
	// Ctrl/⌘+K 不再展开/收起它，而是在下一帧把输入焦点交给它。
	focusSearch bool
	// createTeamMode 是侧栏 FloatingButtonGroup 当前的新建目标：false=添加机器人，
	// true=新建项目组。由工具条里的图标切换项切换，主操作按钮的文案随之变化。
	createTeamMode bool
	// botExpanded 记录哪些机器人的会话列表被手动展开。
	botExpanded map[int]bool
	// botCollapsed 记录哪些机器人的会话列表被整个收起:只留机器人行,侧栏更紧凑。
	botCollapsed map[int]bool
	// teamCollapsed 记录哪些项目组把组员机器人收起来;默认展开——组员显示在
	// 项目组下面才是「组」的样子,收起只是给侧栏太长时留的余地。
	teamCollapsed map[int]bool
	// processOpen 记录哪些已结束的「过程」行被手动展开;默认收起,只留最终汇报。
	processOpen map[int]bool

	chatMenu bool

	settings *form.Form[app.Prefs]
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
	// 快照：环境路径、空闲/自检/监听数值与开关。与 settings.IsDirty() 一起决定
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
	modelThinking    string
	modelErr         string
	providerTags     []string
	newTag           string
	providerDeleteUp bool
	modelDeleteUp    bool
	modelDeleteIdx   int
	userMenu         bool
	// idleDraft 是「无进展中断(分钟)」的输入草稿;留空表示跟随默认(10 分钟)。
	idleDraft   string
	showKey     bool
	renameUp    bool
	renameDraft string
	confirmDel  bool
	// deleteID 是「移除」要删的对话;0 表示用当前对话(旧入口的默认)。
	deleteID   int
	approvalUp bool
	// composerCardH 是输入卡片高度,供上方浮动槽位定位。
	composerCardH float32
	// subagentUp 是子代理会话的只读抽屉:只展示,不给输入框。
	// 保存来源(turn/tool id),每帧从 App 读最新 details,运行中也能持续刷新。
	subagentUp        bool
	subagentView      subagentDetails
	subagentSessionID int
	subagentTurn      int
	subagentToolID    string
	subagentList      mui.ListState
	// subagentCalls 复用子会话工具卡片的指针,折叠状态才不会每帧重建后丢失。
	subagentCalls map[string]*app.ToolCall

	// 项目组对话框:名字/基准工作区/leader/成员/共享插件/隔离模式。
	teamUp bool
	// pendingDialog/pendingDialogAt 是「等当前弹窗退场动画播完再打开下一个」的排队动作：
	// 同一帧里关一个、开一个会打断退场动画，新弹窗看起来像是凭空闪出来的。
	pendingDialog   func()
	pendingDialogAt time.Time
	teamDraftName   string
	teamDraftDesc   string
	teamDraftWS     string
	// teamTemplateKey 是新建项目组时选中的模板；编辑项目组不复用模板。
	teamTemplateKey string
	// teamDraftHome 是「项目组自己的目录」草稿;留空表示按 id 落在数据目录下。
	teamDraftHome    string
	teamHomePicking  bool
	teamDraftLeader  int
	teamDraftMembers map[int]bool
	teamSharePlugins bool
	teamErr          string
	teamDirPicking   bool
	pickTeamDir      func() (string, error)
	teamEditID       int
	// teamDraftIsolation 是隔离模式草稿:copy(项目副本)| shared(共享工作区)。
	teamDraftIsolation string
	// teamDraftCopyExclude 是副本排除规则草稿:一行一条,保存时拆行。
	teamDraftCopyExclude string
	// teamDraftUseGitignore 是副本按 .gitignore 排除的开关草稿(有效值)。
	teamDraftUseGitignore bool
	// teamRemoveUp/teamRemoveID/teamRemoveNames/teamRemoveApply 是「移出的成员手上
	// 还有在途任务」的确认框:移出会取消对方的任务,先问一句;点「移出」后才执行排队的
	// 保存动作。
	teamRemoveUp    bool
	teamRemoveID    int
	teamRemoveNames []string
	teamRemoveApply func(*mui.Context)
	// 任务板弹窗：团队行右键打开。
	teamBoardUp bool
	teamBoardID int
	// teamResolveExpanded 记录哪些任务卡的冲突/写集外逐文件裁决区被展开；
	// 页面内展开，不新增弹窗。键为任务 id，仅影响显示。
	teamResolveExpanded map[int]bool
	teamDeleteUp        bool
	teamDeleteID        int
	// teamOverviewPage 表示团队汇总占用右侧主区；它不是弹窗，侧栏仍然可用。
	teamOverviewPage bool
	teamOverviewID   int
	teamOverviewTab  int
	contextUp        bool
	contextDraft     string
	contextErr       string

	// 插件列表页:桌面与机器人插件合并成一张表,带启用/停用开关。
	//
	// 它是宿主自绘的整页(page.main 区域),不是弹窗:列表要放下来源、槽位、
	// 能力与开关,弹窗高度不够;而且启停时用户还想对照侧栏的机器人/会话。
	// 与插件自己占 page.main 互斥——宿主页优先,免得插件把列表盖掉。
	pluginListPage bool

	// skillDraft/skillUp/skillErr 是「新建技能」对话框:作用域(机器人/项目组/
	// 组内成员)+ 内容,保存前会预览将写入哪些目录。
	skillDraft app.SkillCreateInput
	skillUp    bool
	skillErr   string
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
	// 设置页「leader 监听」的草稿:开关用反义字段存 Prefs,数字留空表示用默认。
	teamWatchOnDraft       bool
	teamWatchIdleDraft     string
	teamWatchLongDraft     string
	teamWatchCooldownDraft string
	teamWatchMaxDraft      string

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
	// botTeamID 非零表示这次创建是在给哪个项目组建组员：保存后自动入组，
	// 组里还没有 leader 时它就是 leader。
	botTeamID int
	// botTeamPick 是「添加机器人」表单里选中的项目组 id；0 表示不加入任何项目组。
	// 它与 botTeamID 是两件事：botTeamID 由团队页入口写死（表单不可改），
	// botTeamPick 由用户在表单里选，选中后走 AddBot + AddTeamMember。
	botTeamPick int
	botErr      string
	botDirErr   string
	// botEnvRows/botEnvErr 是「环境变量」编辑器的行与校验错误。
	botEnvRows []botEnvRow
	botEnvErr  string
	// botTab 是机器人对话框当前的页:0 基本 / 1 提示词 / 2 环境变量。
	botTab int
	// botTemplateKey 是新建机器人对话框里选中的模板 key(空表示不用模板)。
	botTemplateKey string
	// botAutoName 是选中角色模板时自动填入的名字；用户没改过它时，
	// 换另一个角色会自动跟着换名。
	botAutoName string
	botUp       bool
	// botDeleteUp/botDeleteID 是「移除机器人」的确认弹窗与目标机器人。
	botDeleteUp bool
	botDeleteID int

	dirPicking bool
	pickDir    func() (string, error)
	// 图片附件:imgPicking/pickImages 让测试注入文件选择;imageCache 缓存解码后的
	// 位图,避免每帧重新读盘解码;attachErr 显示添加失败的最近原因。
	imgPicking bool
	pickImages func() ([]string, error)
	imageCache map[string]*mui.Bitmap
	attachErr  string
	// previewImg 是正在看的大图(Path 为空表示没打开);previewBmp/previewFor/
	// previewSide 缓存它按窗口尺寸解出来的位图,关闭时一起放掉。
	previewImg  app.ImageAttachment
	previewBmp  *mui.Bitmap
	previewFor  string
	previewSide int

	pathPicking string
	pickFile    func(kind string) (string, error)
	// 机器人/项目组包:导出进行中时禁用重复入口;结果作为下一帧的 toast 展示。
	bundleBusy     string
	bundleToast    *feedback.ToastProps
	pickSaveBundle func(name string) (string, error)
	dispatch       func(func())
	// redraw 是自有窗口的重绘入口（测试/嵌入可注入）；真实桌面由
	// invalidateOwnWindow 直接 Invalidate u.win。只用于异步完成后的自发刷新。
	redraw func()

	chatList mui.ListState
	activeID int
	// scrollAway 表示对话列表不在末尾:此时输入框上方显示「回到底部」按钮。
	scrollAway bool
	// archiveOpen 是侧栏「归档」分组是否展开;默认收缩。
	archiveOpen bool
	// pending 是列表行发起的改动，等列表建完再执行。
	pending func()
	// capsOpen 是对话区右侧「能力」栏的展开状态；默认收起，把宽度让给对话，
	// 开关在标题栏右上角，需要时再展开。
	capsOpen bool
	// capsTab 是能力抽屉里选中的标签页：0 工具、1 技能、2 插件。
	capsTab int
	// capsQuery 是能力抽屉的即时筛选词；不改变条目本身，只收窄当前视图。
	capsQuery string
	// capsDetail 是能力抽屉当前打开的工具/技能/插件明细键；空串表示显示能力列表。
	capsDetail string
	// capsDocSource 记录能力明细里的 README.md / SKILL.md 是否选择「源码查看」；
	// 没有记录的文档默认用 Markdown 渲染的视图查看。
	capsDocSource map[string]bool

	// pluginTrayUp 是左侧插件抽屉的开合;pluginTrayFocus 是「从抽屉进入插件」时
	// 在插件列表页高亮的那一行(空串表示不高亮)。
	pluginTrayUp    bool
	pluginTrayFocus string
	// pluginTechOpen 记录插件列表里哪些行明确展开了槽位/能力技术详情；
	// 默认收起，从托盘点进的那一行仍自动展开以便对照。
	pluginTechOpen map[string]bool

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

	// memoryPage 是宿主「记忆」整页(查看/搜索/删除统一记忆)。
	memoryPage  bool
	memQuery    string
	memScope    string
	memAll      []memory.Record
	memErr      string
	memDeleteID string
	memDeleteUp bool
	// memExpanded 记住哪些长记忆被用户明确展开；默认折叠为可扫读的摘要。
	memExpanded map[string]bool
	// teamMemoryExpanded 同上，键为 teamID:recordID，仅影响显示不删除内容。
	teamMemoryExpanded map[string]bool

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
		App:                a,
		sidebarWidth:       sidebarDefault,
		sidebarOpen:        true,
		settings:           form.New(a.Prefs),
		botDraft:           app.Bot{Workspace: a.Workspace},
		activeID:           a.ActiveID,
		imageCache:         map[string]*mui.Bitmap{},
		botExpanded:        map[int]bool{},
		botCollapsed:       map[int]bool{},
		teamCollapsed:      map[int]bool{},
		processOpen:        map[int]bool{},
		memExpanded:        map[string]bool{},
		teamMemoryExpanded: map[string]bool{},
	}
	// 每次打开窗口都从「全部收起」开始：项目组只留组行、机器人只留机器人行，
	// 不把上次运行中展开的组员/会话带回来（这些状态本来就只在本次运行里）。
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

// SelectConversation 从托盘等窗口外的入口切换会话：先退出会盖住对话的
// 整页（记忆、插件列表、插件整页），再选中目标会话。主窗口随后由调用方
// 显示并触发重绘；这里不抢焦点，方便无窗口测试。
func (u *UI) SelectConversation(id int) {
	if u == nil || u.App.SessionByID(id) == nil {
		return
	}
	u.memoryPage = false
	u.pluginListPage = false
	u.teamOverviewPage = false
	u.settingsPageOpen = false
	u.providerPageOpen = false
	if u.Plugins != nil {
		u.Plugins.ClosePage()
	}
	u.App.SelectSession(id)
	if u.win != nil {
		u.win.Invalidate()
	}
}

// SetPlugins 接上插件宿主（在开窗前调用）。
func (u *UI) SetPlugins(h *plugins.Host) { u.Plugins = h }

// Root 是窗口的内容：每帧由 MyGo 调用，按状态重建。
func (u *UI) Root(c *mui.Context) {
	u.applyTheme(c)
	tk := theme.TokensOf(c)
	if u.standalonePet {
		u.petWindowRoot(c, tk)
		return
	}
	if u.standalonePlugin != "" {
		u.pluginWindowRoot(c, tk)
		return
	}
	if u.standaloneSettings {
		u.settingsWindowRoot(c, tk)
		return
	}
	if u.settingsSavedPending {
		u.settingsSavedPending = false
		feedback.ShowToast(c, feedback.ToastProps{Title: "设置已保存", Type: feedback.ToastSuccess})
	}
	u.handleShortcuts(c)
	// 插件:发布只读快照(服务线程不直接读 App)、外观切换时下发主题,
	// 并把队首提问推给提问表单(内置弹窗已交给插件)。
	if u.Plugins != nil {
		u.Plugins.Publish(u.App)
		u.Plugins.SyncTheme(tk)
		u.Plugins.SyncAsk()
	}
	page := mui.Column(c).Fill()
	if !c.Vibrancy() {
		page.Background(tk.BgLayout)
	}
	page.Children(func() {
		u.titleBar(c)
		if u.onboardActive {
			// 引导页占满主区:此时还没有任何机器人/会话可看,侧栏是空的。
			// 标题栏的齿轮仍能用:常规设置作为独立页替换引导内容，退出后回到引导。
			if u.settingsPageOpen {
				u.settingsPageView(c, tk)
				u.flushNotices(c)
				u.flushBundleToast(c)
				return
			}
			if u.providerPageOpen {
				u.providerPageView(c, tk)
				u.flushNotices(c)
				u.flushBundleToast(c)
				return
			}
			u.onboardingPage(c, tk)
			u.capsDrawer(c)
			u.flushNotices(c)
			u.flushBundleToast(c)
			return
		}
		mui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(mui.Stretch).Children(func() {
			// 常规设置独占标题栏以下的整个版面:对话侧栏暂时隐藏，由标题栏里的
			// 「返回对话」应用配置并退出，而不是盖成模态框；退出后恢复原侧栏状态。
			if u.settingsPageOpen {
				u.settingsPageView(c, tk)
				return
			}
			u.sidebar(c)
			if u.providerPageOpen {
				u.providerPageView(c, tk)
				return
			}
			// 宿主自绘的整页优先于插件页:插件列表不能被别的插件盖掉。
			if u.pluginListPage {
				u.pluginListPageView(c)
				return
			}
			if u.memoryPage {
				u.memoryPageView(c, tk)
				return
			}
			// 团队汇总和记忆/插件列表一样占主区，不盖成弹窗：侧栏仍能切换会话。
			if u.teamOverviewPage {
				u.teamOverviewPageView(c, tk)
				return
			}
			// 整页槽位:有插件占着 page.main 时,主区换它的页;否则是对话。
			// 侧栏一直保留——用户要能随时切机器人/会话,而不是被锁在一页里。
			if u.pluginPage(c) {
				return
			}
			u.chatPanel(c)
			// 宽屏能力栏是真实第三列：由主 Row 分配宽度，对话卡自动收窄。
			if u.capsDocked(c) {
				u.capsDock(c, tk)
			}
		})
		// 普通/较窄窗口能力栏是带遮罩的覆盖侧页，位于普通内容之上、模态对话框
		// 之下；宽屏已作为 Row 第三列停靠，不再重复绘制或铺遮罩。
		if !u.capsDocked(c) && !u.capsOnHostPage() {
			u.capsDrawer(c)
		}
		u.renameDialog(c)
		u.deleteDialog(c)
		u.botDialog(c)
		u.teamDialog(c)
		u.teamRemoveDialog(c)
		u.teamBoardDialog(c)
		u.teamDeleteDialog(c)
		u.contextDialog(c)
		u.botDeleteDialog(c)
		u.skillDialog(c)
		u.skillAuditDialog(c)
		u.settingsLeaveDialog(c)
		u.logsDialog(c)
		u.approvalDialog(c)
		u.flushDeferredDialog(c)
		u.flushNotices(c)
		u.flushBundleToast(c)
		u.subagentDrawer(c)
		// 插件抽屉:与子代理抽屉同一形态(右侧滑出、不铺遮罩)。
		u.pluginDrawer(c)
		// 左侧插件抽屉:所有插件集中在这里,原生导航里不再混入插件入口。
		u.pluginTray(c, tk)
		// 插件自绘弹窗:宿主只提供这层常驻画布,开合与内容都归插件。
		u.pluginSlot(c, plugins.SlotDialogLayer)
		// 图片预览盖在所有弹窗之上:它是对当前内容的一次性查看,不参与弹窗层级。
		u.imagePreview(c, tk)
		// 提示统一交给 Onevra Toasts 绘制;feedback.ShowToast 仍走 MyGo 的
		// 同一队列,因此调用点不用关心外观。
		// 提示在窗口顶部居中浮现（与标题栏同高的轻量浮层）：不压住输入卡底部
		// 的发送区与缓存/上下文状态栏，也不遮挡页签行等高频操作区。
		components.Toasts(c, components.ToastOptions{Placement: components.ToastTop})
	})
}

// resetListIfSwitched 让列表在切换会话后从新的一头开始，不带着上一条对话的滚动位置。
func (u *UI) resetListIfSwitched() {
	if u.activeID == u.App.ActiveID {
		return
	}
	u.activeID = u.App.ActiveID
	u.capsDetail = ""
	u.chatList = mui.ListState{}
	u.scrollAway = false
}

// applyTheme 按偏好的明暗模式切换主题;偏好为空时跟随系统。
func (u *UI) applyTheme(c *mui.Context) {
	// 记下本次 SetTheme 之前由系统给出的明暗；固定皮肤随后会覆盖 c 的
	// 外观，但设置页预览默认/双色包时仍需要真实的系统外观。
	u.systemDark = theme.TokensOf(c).Dark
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
		cfg.Apply(c)
	}
}
