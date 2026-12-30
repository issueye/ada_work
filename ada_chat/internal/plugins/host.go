// Package plugins 是 ada_chat 的插件宿主:把 ada_tsx 前端插件(format 3
// 产物或真 TSX 源码,批4 起唯一装载路径)嵌进这个窗口的侧栏、输入框、
// 会话头部、设置页签与 MCP 管理整页。旧 ada_t 模板标记源码/旧清单/
// format 2 产物明示拒绝,需按 ada_tsx 重写并重新打包签名,不留过渡路径。
//
// 边界:
//   - 插件只声明「槽位 + 组件」,位置/尺寸/主题由本包与 ui 决定;
//   - 插件只能调用 plugin.json 里声明过的 host.* 服务(默认拒绝);
//   - 插件事件名带 plugin.<id>. 前缀,多个插件不会串;
//   - 插件与宿主同进程,安全靠 ada_tsx 安全面 + 能力白名单,不是进程隔离。
package plugins

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ada_chat/internal/theme"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

// registeredSlots 是宿主注册给插件的全部槽位(可枚举清单):
// 注册循环与文档覆盖率门禁(docs_coverage_test.go)共用这一份,
// 新增槽位只加这里并同步技能 ui-plugin.md §1 全集表。
var registeredSlots = []string{
	plugin.SlotSidebarItem,
	plugin.SlotComposerAction,
	plugin.SlotChatHeader,
	SlotChatOverlayTopRight,
	plugin.SlotSettingsTab,
	plugin.SlotCommand,
	SlotComposerAboveLeft,
	SlotComposerAboveCenter,
	SlotComposerAboveRight,
	SlotComposerAboveRow,
	SlotDialogLayer,
	SlotBotMenu,
	SlotPageMain,
	SlotDrawerRight,
	plugin.SlotPanelRight,
	plugin.SlotWindowMain,
	SlotWindowPet,
	plugin.SlotMessageRenderer,
}

// SlotDialogLayer 是插件自绘模态弹窗的常驻槽位:宿主每帧画一次,
// 组件自己用 <Modal> 开合;没打开时它只是一段零尺寸内容。
// 与 settings.tab 等内联槽位不同,这里的组件画在窗口 overlay 层上。
const SlotDialogLayer = "dialog.layer"

// SlotPageMain 是「整页」槽位:插件接管窗口右侧的主内容区(对话区),
// 侧栏保留,用户可以继续切机器人/会话。同一时刻只允许一个插件占着它。
//
// 与 dialog.layer 的分工:模态弹窗是「盖住一切、必须处理完才能走」;
// 整页是「换一块主区域、随时可以返回对话」。所以宿主在页顶画一条自己的返回栏——
// 插件忘了做退出入口时,用户也不会被困住。
const SlotPageMain = "page.main"

// SlotDrawerRight 是「右侧抽屉」槽位:从右侧滑出、不铺遮罩、不抢主对话的输入,
// 与宿主自己的子代理抽屉同一形态。适合「一边看主对话一边浏览」的场景
// (日志、文件树、任务详情)。同一时刻只允许一个插件占着它。
const SlotDrawerRight = "drawer.right"

// SlotWindowMain 是「独立窗口」槽位：宿主为声明的插件创建原生窗口，窗口中只
// 画这个插件自己的窗口组件；同一插件再次进入时聚焦已有窗口。与 page.main
// 的不同是它不占主窗口，适合终端这类需要和对话并排看的工具。
const SlotWindowMain = "window.main"

// SlotChatOverlayTopRight 是对话消息区右上角的浮动插槽：插件卡不占布局、
// 不挤动消息与输入框，适合任务进度这类需要一直看见但不该混进能力栏的小卡。
// 宿主浮列宽 360(窄窗收窄),任务/回顾/第三方 ambient 卡同列按 order
// 绘制;唯一例外是宠物主窗卡随轮次详情状态卡段展示。
const SlotChatOverlayTopRight = "chat.overlay.top_right"

// 插件请求宿主切页/开抽屉的事件名。插件用 ctx.emitHost(name) 发出,
// 宿主只认发件人自己的槽位——A 插件不能替 B 插件开抽屉。
const (
	EventPageOpen    = "page.open"
	EventPageClose   = "page.close"
	EventDrawerOpen  = "drawer.open"
	EventDrawerClose = "drawer.close"
)

// SlotBotMenu 是机器人右键菜单的扩展点位:插件在 ui.slots 里用
// { slot: "bot.menu", component, title } 贡献一条菜单项。宿主只拿 title 画菜单,
// 选中后通过 EmitTo(plugin, "bot.menu", { bot, component }) 通知插件;
// 菜单项对应的组件通常只做占位(真正弹窗放在 dialog.layer)。
const SlotBotMenu = "bot.menu"

// 输入框上方浮动区:左/中/右三段 + 整行 row;插件在 ui.slots 里声明。
// 宿主在输入卡片上方画一行:左端/居中/右端各一个槽位,row 独占一行。
const (
	SlotComposerAboveLeft   = "composer.above.left"
	SlotComposerAboveCenter = "composer.above.center"
	SlotComposerAboveRight  = "composer.above.right"
	SlotComposerAboveRow    = "composer.above.row"
)

// EventBotMenu 是宿主 → 插件的「机器人右键菜单被选中」事件。
const EventBotMenu = "bot.menu"

// EventCommand 是宿主 → 插件的「输入区指令被选中」事件（批 2
// 接线 command 槽位）：插件在 ui.slots 里用
// { slot: "command", component, title, description?, order? }
// 声明一条输入区指令，宿主在「+」指令面板里与内置指令统一画
// 菜单（标题/说明/排序），选中后 EmitTo(plugin, "command",
// { component, session }) 回调插件，形态与 bot.menu 一致；
// 组件本身不渲染（占位），真正界面放 dialog.layer/page.main。
// 此前 command 槽位只注册不渲染、emit 只落日志，是半成品静默
// 无效果；本批接线后声明即生效，不再留死槽位。
const EventCommand = "command"

// SlotCommand 是输入区指令槽位名（标准槽位 command）。
const SlotCommand = plugin.SlotCommand

// EventBusMessage 是宿主 → 插件的「订阅有新消息」通知。JSON 只带订阅 id 与
// 队列深度，正文由插件调用 host.bus.poll 取走：同一条消息只有一条投递路径。
const EventBusMessage = "bus.event"

// BotMenuEntry 是宿主从插件槽位里读出的一条机器人菜单项。
type BotMenuEntry struct {
	PluginID  string
	Component string
	Label     string
	Order     int
}

// BotInfo 是暴露给插件的机器人摘要。
type BotInfo struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	State int    `json:"state"`
	// Workspace 是用户填的项目目录;Resolved 是进程实际拿到的 cwd
	// (项目目录为空时按机器人家目录解析)。插件要读「agent 看得见的文件」时必须用 Resolved,
	// 否则会对着一个空的项目目录找 workflows/ 之类的数据。
	Workspace string `json:"workspace"`
	Resolved  string `json:"resolved"`
	Model     string `json:"model"`
	// DefaultExecMode 是机器人默认对话模式(robot/agent,批 1 模式
	// 投影);空串=按会话类型默认(主会话 robot、旁聊 agent)。它不是
	// 某条会话的实际模式,判断具体会话用 SessionInfo.ExecMode。
	DefaultExecMode string `json:"defaultExecMode"`
}

// BotTemplateInfo 是暴露给插件的机器人模板摘要。
//
// 只给「能判断该用哪个模板」的字段:key/名字/说明/权限。提示词正文不给——
// 模型只要挑 key,bot_add 会自己把它展开,把长文本塞进上下文没有收益。
type BotTemplateInfo struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Permission  string `json:"permission,omitempty"`
	Model       string `json:"model,omitempty"`
}

// botTemplates 把 App 的模板折成摘要列表。
func (h *Host) botTemplates() []BotTemplateInfo {
	if h == nil || h.app == nil {
		return nil
	}
	list := h.app.BotTemplates()
	out := make([]BotTemplateInfo, 0, len(list))
	for _, t := range list {
		out = append(out, BotTemplateInfo{
			Key: t.Key, Name: t.Name, Description: t.Description,
			Permission: t.Permission, Model: t.Model,
		})
	}
	return out
}

// InsertContextInput 是 host.context.insert 的参数：SessionID 为 0 表示当前会话。
// Text 是插进这一轮的正文，Source 是「上下文注入 · source」行显示的来源标签。
type InsertContextInput struct {
	SessionID int    `json:"sessionId"`
	Text      string `json:"text"`
	Source    string `json:"source"`
}

// BusPublishInput 是 UI 插件发布总线消息的入参；pluginId 用于审计，
// 只能发布 topic/* 公共主题（ACL 在 app.BusPublishPlugin 里判定）。
type BusPublishInput struct {
	PluginID string            `json:"pluginId"`
	Topic    string            `json:"topic"`
	Text     string            `json:"text"`
	Attrs    map[string]string `json:"attrs,omitempty"`
}

// BusSubscribeInput 是 host.bus.subscribe 的入参；pluginId 决定订阅归属，
// 也是插件卸载时回收订阅的依据。expiresSec 为 0 表示不限期。
type BusSubscribeInput struct {
	PluginID   string            `json:"pluginId"`
	Topic      string            `json:"topic"`
	Where      map[string]string `json:"where,omitempty"`
	ExpiresSec int               `json:"expiresSec,omitempty"`
}

// BusUnsubscribeInput 是 host.bus.unsubscribe 的入参。
type BusUnsubscribeInput struct {
	PluginID       string `json:"pluginId"`
	SubscriptionID string `json:"subscriptionId"`
}

// BusPollInput 是 host.bus.poll 的入参；subscriptionId 为空时合并该插件的全部订阅。
type BusPollInput struct {
	PluginID       string `json:"pluginId"`
	SubscriptionID string `json:"subscriptionId,omitempty"`
	Limit          int    `json:"limit,omitempty"`
}

// InboxRecordInput 是 host.inbox.record 的入参：插件把自己的
// 里程碑报进后台任务收件箱。pluginId 固定写插件自己的 id
// （宿主核对已装载，冒充未装载插件会被拒）；kind 只报本地
// kind，宿主命名空间化为 plugin:<id>/<kind>；key 是去重键
// （缺省不去重）。归属当前会话的机器人，作者面不给 botId/
// sessionId——不能跨机器人投递。校验/去重/合并/静默口径见
// app.RecordPluginInbox 与技能 ui-plugin.md。
type InboxRecordInput struct {
	PluginID string `json:"pluginId"`
	Kind     string `json:"kind"`
	Key      string `json:"key,omitempty"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
}

// ReportSectionInput 是 host.report.section 的入参:插件在
// turn-end 前给本轮机器人汇报贡献一段内容。pluginId 固定写
// 插件自己的 id(宿主核对已装载);归属当前会话生成中的机器
// 人轮次,作者面不给 sessionId/turn。形状里只有内容字段,
// 判定字段(契约核对/验证/改动等)无处可写。限长/保留标题/
// 同标题更新口径见 app.RecordPluginReportSection 与技能
// ui-plugin.md §3.3。
type ReportSectionInput struct {
	PluginID string   `json:"pluginId"`
	Title    string   `json:"title"`
	Lines    []string `json:"lines"`
}

// PreambleRegisterInput 是 host.preamble.register 的入参:声明
// 一段桌面 preamble 插件段(段名/顺序带 context|tail/适用模式
// robot|agent|both)。顺序带只许落在内置契约/判定段之后。
type PreambleRegisterInput struct {
	PluginID string `json:"pluginId"`
	Name     string `json:"name"`
	Band     string `json:"band"`
	Modes    string `json:"modes"`
	Order    int    `json:"order,omitempty"`
}

// PreambleSetInput 是 host.preamble.set 的入参:预提交已注册段
// 的文本。sessionId=0 表示全部会话,>0 只对该会话;text 为空
// 是撤回。宿主在每轮 beginTurn 拼 preamble 时取用(同步回调
// 插件会与 UI 线程死锁,理由见 app/plugin_contrib.go)。
type PreambleSetInput struct {
	PluginID  string `json:"pluginId"`
	Name      string `json:"name"`
	SessionID int    `json:"sessionId,omitempty"`
	Text      string `json:"text"`
}

// contribHostServices 是批 3 贡献面 host.* 服务全集:注册循环
// 与文档覆盖率门禁(docs_coverage_test.go)共用这一份,新增
// 贡献服务只加这里并同步技能 ui-plugin.md。
var contribHostServices = []string{
	"host.report.section",
	"host.preamble.register",
	"host.preamble.set",
}

// SessionInfo 是暴露给插件的会话摘要。
type SessionInfo struct {
	ID      int    `json:"id"`
	Title   string `json:"title"`
	Preview string `json:"preview"`
	Unread  int    `json:"unread"`
	BotID   int    `json:"botId"`
	// ExecMode/Kind/Brief 是模式感知只读投影(批 1):有效对话模式
	// (robot/agent,恒非空)、会话类型(main/side/task)、最近一轮
	// 任务契约投影(AGENT/无契约时缺省)。插件按模式分流只读这里,
	// 不解析 preamble 文案。口径见技能 ui-plugin.md §3.1。
	ExecMode string         `json:"execMode"`
	Kind     string         `json:"kind"`
	Brief    *app.BriefInfo `json:"brief,omitempty"`
}

// PrefsInfo 是暴露给插件的设置(脱敏:不含 API Key)。
type PrefsInfo struct {
	Name        string `json:"name"`
	EnterToSend bool   `json:"enterToSend"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Endpoint    string `json:"endpoint"`
}

// Snapshot 是每帧从 UI 线程发布给插件的只读快照;服务只读它,避免跨线程读 App。
type Snapshot struct {
	Bots        []BotInfo
	Sessions    []SessionInfo
	ActiveID    int
	ActiveTitle string
	Messages    int
	Prefs       PrefsInfo
	Todo        TodoInfo
	Usage       UsageInfo
	// Review 是对话右上角回顾浮窗的只读快照。
	Review ReviewStatusInfo
	// Ask 是队首待答提问;nil 表示没有待答提问。
	Ask *AskForm
	// A2UI 是队首待操作界面;nil 表示没有待操作界面。
	A2UI *A2UIPending
	// TodoKey 只用于宿主自己的变化检测,不暴露给插件。
	TodoKey string
	// UsageKey 同上:插件只读 Usage,键留在宿主。
	UsageKey string
	// ReviewKey 只用于宿主自己的变化检测,不暴露给插件。
	ReviewKey string
	// SessionKey 是当前会话模式投影的变化检测键,不暴露给插件:
	// 同一会话新一轮契约生成时 session 事件也要重推,插件才拿得到
	// 新 brief(只看 ActiveID 变化会漏)。
	SessionKey string
}

// PluginInfo 是已装载插件摘要(宿主与界面共用;批4 自 ada_t 迁入,
// 旧运行时删除后摘要形状由宿主自己维护)。
type PluginInfo struct {
	ID           string
	Name         string
	Description  string
	Version      string
	Entry        string
	Components   []string
	Capabilities []string
	Slots        []plugin.Contribution
	// Trust 是信任等级;Signed 表示安装期/ keyring 验签通过。
	Trust  string
	Signed bool
}

// SlotView 是一个已挂载的插件槽位视图。
type SlotView struct {
	ID        string
	Slot      string
	Plugin    string
	Component string
	Width     int
	Height    int
	Order     int
	Title     string
	// Description 是清单 slots[].description 的透出(command 指令
	// 面板的说明行);宿主画菜单类贡献时读它,插件不自绘行。
	Description string
}

// callerPluginIDKey 是 host 服务分发身份的 context 键:caller 由
// dispatch 层按组件所属插件绑定,插件代码写不了(批4 自 ada_t 迁入)。
type callerPluginIDKey struct{}

// CallerPluginID 返回 ctx 里分发层绑定的调用方插件 id;无绑定返回空串。
func CallerPluginID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(callerPluginIDKey{}).(string)
	return id
}

// WithCallerPluginID 把调用方插件 id 绑进 ctx(dispatch 层专用)。
func WithCallerPluginID(ctx context.Context, pluginID string) context.Context {
	return context.WithValue(ctx, callerPluginIDKey{}, pluginID)
}

// pluginTrustPolicy 是宿主信任策略:安装索引优先;无索引且配了
// keyring 时要求 format 3 预编译产物 + 信封验签;都没有是开发模式。
type pluginTrustPolicy struct {
	RequireSignature bool
	RequirePrebuilt  bool
	Keys             map[string]ed25519.PublicKey
	Index            map[string]plugin.TrustRecord
}

// Host 持有 ada_tsx 插件注册表与插件生命周期。
type Host struct {
	app      *app.App
	dispatch func(func())
	// theme 是当前主题令牌(初始下发与新装载插件用;SyncTheme 更新)。
	themeMu sync.Mutex
	theme   map[string]any

	snap atomic.Pointer[Snapshot]

	mu      sync.Mutex
	themeID string
	askID   string
	a2uiID  string
	stopped bool

	// pageOwner/drawerOwner 是当前占用 page.main / drawer.right 的插件 id。
	//
	// 用 atomic 而不是 mu:UI 线程每帧都要读它,不能和插件线程抢同一把锁。
	// 空串表示没人占用(主区回到对话)。
	pageOwner   atomic.Pointer[string]
	drawerOwner atomic.Pointer[string]
	// onPageOpen 是整页被占用成功后的宿主回调(UI 线程执行):
	// UI 据此关宿主整页标记,不让宿主页盖住插件页(批5)。
	onPageOpen func()

	// loaded 记录每个磁盘插件的来源目录:id → dir。
	//
	// 运行期「重新启用」要再装载一次,而 Plugins() 的摘要里没有目录。
	// 登记进 builtinIDs 的内置插件不在这里(它们走 loadBuiltin);从内置根自动发现的
	// 可选纯 UI 插件与安装根插件一样记录来源,因此支持运行期停用后重新启用。
	loaded map[string]string

	// builtinRootPath/builtinErrs 是启动装载内置插件的根与逐 id
	// 失败原因,供 BuiltinHealth 在关于页明示(不再只进日志)。
	builtinRootPath string
	builtinErrs     map[string]string

	// roots 是 LoadRoots 用过的搜索根;rootsProvider 非空时
	// Rescan 现算搜索根(新机器人的私有层要进来)。rescanMu
	// 串行化重扫,通知风暴不交叉拆装同一插件。
	roots         []string
	rootsProvider func() []string
	rescanMu      sync.Mutex

	// term 是桌面侧 PTY 控制台的会话后端：测试/嵌入用进程内管理器，桌面
	// 入口通过 UseTerminalProcess 换成独立 ada_pty 进程的 RPC 客户端。
	term terminalBackend

	// procList/procStop 由桌面入口注入，汇总 ada_chat 管理的所有进程（自身、
	// 工作区 agent、ada_pty 服务与 PTY shell）；测试不注入时为未配置。
	procList func() []ProcessInfo
	procStop func(id string) error

	// computer 是独立 computer_use 进程的 RPC 客户端；UseComputerProcess
	// 按 hello.methods 动态暴露 host.computer.*。
	computer *computerClient
	// computerExposed 记录已 ExposeHost 的 computer.* 方法,补暴露时去重。
	computerExposed map[string]bool

	// index 是独立 ada_index 进程的当前代(见 index.go):exe/参数变化
	// 整代更换。indexOpened 是本代已 index.open 的 root 集(open-once),
	// indexOpening 合并并发首查的打开;indexStatusCache 供进程详情行。
	indexMu               sync.Mutex
	indexExe              string
	index                 *indexClient
	indexOpened           map[string]bool
	indexOpening          map[string]chan struct{}
	indexStatusCache      indexStatus
	indexStatusAt         time.Time
	indexStatusRefreshing bool

	// rpcLink 由桌面入口注入（bot.Supervisor 的真实实现），负责 -listen / -relay
	// 子进程；测试可换成替身。插件只经 host.rpclink.* 访问，不直接起进程。
	rpcLink RPCLinkBackend

	// ada_tsx 宿主桥(tsx_host.go):插件注册表、host 服务 dispatch
	// 注册表与信任策略(安装索引结论/keyring)。
	tsxMu       sync.Mutex
	tsxPlugins  map[string]*tsxPlugin
	tsxServices map[string]hostService
	trust       pluginTrustPolicy
	// modalGate 是宿主弹窗协调器的插件侧入口(SetModalGate
	// 注入):插件 Modal/AlertDialog 与宿主弹窗同一队列单开
	// 排队(UI v2 批3 S1-3);nil 时插件弹窗直接打开。
	modalGate func(priority int, grant func()) (cancel, release func())

	// showMain/ setPetPanel 由桌面入口注入，供桌面宠物窗口的 host.window.* 服务
	// 还原主窗口与切换面板尺寸；测试/嵌入不注入时服务返回明确错误。
	showMain    func()
	setPetPanel func(open bool) bool
	syncPet     func()
}

// New 创建插件宿主(尚不装载插件)。dispatch 是宿主用来把改动送回 UI 线程的函数。
// roots 是插件搜索根:只有它们里面的 index.json 会被当成安装期验签结论;
// 不传表示开发模式(不读索引,按 keyring 策略自证)。
func New(a *app.App, dispatch func(func()), roots ...string) (*Host, error) {
	h := &Host{app: a, dispatch: dispatch, loaded: map[string]string{},
		tsxPlugins: map[string]*tsxPlugin{}, tsxServices: map[string]hostService{},
		theme: defaultTokens(), trust: pluginTrust(roots...)}
	h.term = newTerminalManager(func(ev TerminalEvent) {
		_ = h.emitTo(terminalPluginID, terminalEvent, ev)
	})
	// 任一会话的一轮结束（成功/失败/停止）都推给宠物，不只推它正在读的那条会话。
	// 推送走插件事件而非轮询：宠物面板关闭时也能更新气泡的最近回复。
	a.SetChatResultHook(func(info app.ChatResultInfo) {
		_ = h.emitTo(PetPluginID, "chat.result", info)
	})
	// UI 插件订阅的实时通知：只发订阅 id 与队列深度，正文由插件 poll 取走，
	// 插件没装载/已卸载时 EmitTo 会报错，消息仍留在队列里等下次订阅。
	a.SetBusUIHook(func(pluginID, subID string, queue int) {
		_ = h.emitTo(pluginID, EventBusMessage, map[string]any{
			"subscriptionId": subID, "queue": queue,
		})
	})
	h.exposeServices()
	// 内置 UI 插件从磁盘装载(与后端插件同一份目录,不再 go:embed)。
	// 单个面板失败只记日志:它们随发行包发布、是体验增强,不该让窗口起不来。
	for _, err := range h.loadBuiltins() {
		log.Printf("[plugin] 内置插件装载失败: %v", err)
	}
	return h, nil
}

// Stop 回收全部插件与宿主资源。
func (h *Host) Stop() {
	h.mu.Lock()
	stopped := h.stopped
	h.stopped = true
	h.mu.Unlock()
	if stopped {
		return
	}
	// 插件订阅属于运行时：JS 世界停掉后没人再 poll，队列留着只会占内存。
	if h.app != nil {
		h.app.SetBusUIHook(nil)
		h.app.BusRemoveAllPluginSubs()
	}
	if h.term != nil {
		h.term.CloseAll()
	}
	if h.computer != nil {
		h.computer.Close()
	}
	h.StopIndexProcess()
	if h.rpcLink != nil {
		h.rpcLink.RPCLinkClose()
	}
	h.stopTSX()
}

// pluginTrust 构造信任策略:**安装索引优先**。
//
// index.json 由 ada install(ada_go/platform/install)写出,条目里的 trust 与 signed
// 是安装期验签的结论;桌面直接采信,不再读 keyring 自己推 rank——
// 桌面本来也没有发布者公钥,无法重验同一个结论。
//
// 没有索引的根(开发模式)退化为原规则:ADA_CHAT_PLUGIN_KEYS 指向 keyring 才要求
// 签名与预编译产物,否则全部放行;两条路径都会打日志说明当前信任来源。
func pluginTrust(roots ...string) pluginTrustPolicy {
	records := map[string]plugin.TrustRecord{}
	indexed := false
	for _, root := range roots {
		recs, found, err := plugin.ReadInstallIndex(root)
		if err != nil {
			log.Printf("[plugin] %v(该根下的插件按未经验签索引处理)", err)
			continue
		}
		if !found {
			continue
		}
		indexed = true
		for id, rec := range recs {
			// 多个根同时有同一 id 时先到先得:搜索顺序就是优先级(与 LoadRoots 一致)。
			if _, dup := records[id]; !dup {
				records[id] = rec
			}
		}
	}
	if indexed {
		log.Printf("[plugin] 按安装索引信任 %d 个插件(不再读 keyring)", len(records))
		return pluginTrustPolicy{Index: records}
	}
	log.Printf("[plugin] 没有安装索引 index.json(开发模式),插件未经安装期验签")
	path := strings.TrimSpace(os.Getenv("ADA_CHAT_PLUGIN_KEYS"))
	if path == "" {
		return pluginTrustPolicy{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("[plugin] 读取 keyring 失败: %v", err)
		return pluginTrustPolicy{RequireSignature: true, RequirePrebuilt: true}
	}
	var doc map[string]struct {
		Public string `json:"public"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		log.Printf("[plugin] keyring 解析失败: %v", err)
		return pluginTrustPolicy{RequireSignature: true, RequirePrebuilt: true}
	}
	keys := map[string]ed25519.PublicKey{}
	for id, k := range doc {
		b, err := base64.StdEncoding.DecodeString(k.Public)
		if err != nil || len(b) != ed25519.PublicKeySize {
			log.Printf("[plugin] keyring 里的 %q 公钥非法,已忽略", id)
			continue
		}
		keys[id] = ed25519.PublicKey(b)
	}
	if len(keys) == 0 {
		log.Printf("[plugin] keyring 为空,拒绝装载插件")
		return pluginTrustPolicy{RequireSignature: true, RequirePrebuilt: true}
	}
	t := pluginTrustPolicy{Keys: keys, RequireSignature: true, RequirePrebuilt: true}
	if os.Getenv("ADA_CHAT_REQUIRE_SIGNATURE") == "0" {
		t.RequireSignature = false
	}
	return t
}

// LoadRoots 扫描若干目录:每个含 plugin.json 的子目录是一个插件;
// 根目录自身含 plugin.json 时也作为一个插件。
// 返回装载成功的插件 id 与每个失败项的错误(宿主不因单个插件失败而退出)。
//
// 是否装载只看清单里的 ui 段(ada_chat 是界面宿主):清单只解析一次,
// 同一个 *plugin.Manifest 既用于分类也用于编译,不再用 map[string]json.RawMessage
// 二次猜测(ADR 0027 §4)。
func (h *Host) LoadRoots(roots ...string) ([]string, []error) {
	h.rememberRoots(roots)
	var loaded []string
	var errs []error
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, plugin.ManifestName)); err == nil {
			id, err := h.loadRootPlugin(root)
			if err != nil {
				errs = append(errs, err)
			} else if id == "" {
				log.Printf("[plugin] 跳过非 UI 插件 %s", root)
			} else {
				loaded = append(loaded, id)
			}
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			if !os.IsNotExist(err) {
				errs = append(errs, fmt.Errorf("读取插件目录 %s: %w", root, err))
			}
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			dir := filepath.Join(root, e.Name())
			if _, err := os.Stat(filepath.Join(dir, plugin.ManifestName)); err != nil {
				continue
			}
			id, err := h.loadRootPlugin(dir)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if id == "" {
				log.Printf("[plugin] 跳过非 UI 插件 %s", dir)
				continue
			}
			loaded = append(loaded, id)
		}
	}
	sort.Strings(loaded)
	return loaded, errs
}

// hasUI 报告清单是否声明了界面:kind=ui、带 ui 段,或旧清单归一后合成的 ui 段。
// 这里只看解析结果,不再自己扫 JSON——分类与编译必须看同一份解释(ADR 0027 §4)。
func hasUI(m *plugin.Manifest) bool { return m != nil && m.UI != nil }

// loadRootPlugin 解析插件清单并判断有没有界面;没有 ui 段就返回空 id,
// 由调用方记一条「跳过」日志。只有界面插件才进入编译与装载。
func (h *Host) loadRootPlugin(dir string) (string, error) {
	m, err := plugin.Load(dir)
	if err != nil {
		return "", fmt.Errorf("读取插件清单 %s: %w", dir, err)
	}
	if !hasUI(m) {
		return "", nil
	}
	// 发布包把内置插件放在 <pkg>/plugins,而它同时也在搜索根里;
	// 已装载的插件直接跳过,重复装载只会得到「已装载」错误,把日志刷满。
	if h.pluginLoaded(m.ID) {
		log.Printf("[plugin] 跳过已装载的插件目录: %s", dir)
		return m.ID, nil
	}
	return h.loadManifest(dir, m)
}

// LoadDir 编译并装载一个插件目录。
func (h *Host) LoadDir(dir string) (string, error) {
	m, err := plugin.Load(dir)
	if err != nil {
		return "", fmt.Errorf("读取插件清单 %s: %w", dir, err)
	}
	return h.loadManifest(dir, m)
}

// loadManifest 编译并装载一个已经解析过清单的插件目录。
//
// 清单只读一次的好处不只是省 IO:分类与编译看的是同一份解释,
// 不会出现「按 map 猜是 UI 插件、按 struct 解析却失败」的错位。
func (h *Host) loadManifest(dir string, m *plugin.Manifest) (string, error) {
	// 用户在插件列表里停用的:不装载,也不报错——那是他的选择,不是故障。
	// 记下来源目录,运行期「启用」时还要用它再装一次。
	if h.app != nil && !h.app.PluginEnabled(m.ID) {
		h.mu.Lock()
		h.loaded[m.ID] = dir
		h.mu.Unlock()
		log.Printf("插件已跳过(用户停用): %s", m.ID)
		return "", nil
	}
	// consent 挡板:待同意/已拒绝的外部插件不挂载面板。激活
	// 通知可被 agent 自己伪造,记录才是门禁依据;启动重扫与
	// 手动刷新同口径,不能靠重启桌面绕过同意。内置插件不查
	// (随发行包,没有 consent 记录)。
	if h.app != nil && !IsBuiltinUI(m.ID) {
		if blocked, reason := h.app.PluginConsentBlocked(m.ID, dir); blocked {
			h.mu.Lock()
			h.loaded[m.ID] = dir
			h.mu.Unlock()
			log.Printf("插件已跳过(consent 未同意): %s", m.ID)
			return "", fmt.Errorf("%w: %s", errConsentBlocked, reason)
		}
	}
	// 唯一装载路径:ada_tsx(format 3 产物或真 TSX 源码);
	// legacy 形态在 loadTSXPlugin 里明示拒绝。
	return h.loadTSXPlugin(dir, m)
}

// PluginDir 返回某个磁盘插件的来源目录;第二个返回值报告是否来自磁盘。
//
// 插件列表页用它判断「这个插件能不能在运行期启停」:内置插件不从磁盘装载,
// 停用只能靠清单/配置,运行期 Unload 会连重装所需的目录都没有。
func (h *Host) PluginDir(id string) (string, bool) {
	if h == nil {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	dir, ok := h.loaded[id]
	return dir, ok
}

// checkCapabilities 拒绝声明了宿主未暴露服务的插件(拼错能力名的常见来源)。
// 通配能力交给运行时逐次判定,这里不展开。
func (h *Host) checkCapabilities(m *plugin.Manifest) error {
	exposed := map[string]bool{}
	for _, c := range h.hostCapabilityNames() {
		exposed[c] = true
	}
	for _, c := range m.UICapabilities() {
		if strings.Contains(c, "*") {
			continue
		}
		if !exposed[c] {
			return fmt.Errorf("插件 %s 声明了宿主未暴露的服务能力 %q", m.ID, c)
		}
	}
	return nil
}

// Unload 卸载一个插件(UI 下一帧起不再画它的槽位)，并回收它的总线订阅。
// 它正占着整页/抽屉时一并收回占用:停用/卸载动态移除,不留
// 一个指向已卸载插件的空白页。
func (h *Host) Unload(id string) error {
	// 停用/卸载去向:正占整页/抽屉时先发 close 让插件收尾
	// (停轮询/清状态),再清 owner,不留空白页也不挡别人进入。
	if ownerOf(&h.pageOwner) == id {
		h.ClosePage()
	}
	if ownerOf(&h.drawerOwner) == id {
		h.CloseDrawer()
	}
	if h.app != nil {
		h.app.BusRemovePlugin(id)
		// preamble 段桌面来源登记随卸载回收,不残留注入(同 id
		// 的 agent 来源登记不误杀);已归集汇报段保留到收尾。
		h.app.RemoveUIPreambleContributions(id)
	}
	if id == terminalPluginID && h.term != nil {
		h.term.CloseAll()
	}
	if h.unloadTSX(id) {
		return nil
	}
	return fmt.Errorf("插件 %s 未装载", id)
}

// Plugins 返回已装载插件摘要。
func (h *Host) Plugins() []PluginInfo {
	var out []PluginInfo
	h.tsxMu.Lock()
	for _, tp := range h.tsxPlugins {
		out = append(out, tp.info())
	}
	h.tsxMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// SetEnabled 在运行期启用/停用一个**已装载命中**的桌面插件。
//
// 停用走 Unload(下一帧起不再画它的槽位),启用走重新装载——两者都需要
// 插件目录,所以按 id 在装载时记下的来源里找(见 loaded 表)。内置 UI 插件
// 也登记目录:重新启用时走 loadBuiltinDir,保留 builtin 信任来源。
//
// 调用方必须先写 app.SetPluginEnabled 再调这里:装载路径会再查一次
// 「用户是否停用它」(loadManifest / loadBuiltinDir),所以只调 SetEnabled
// 而不改配置会被跳过。
// 界面侧的 togglePlugin 就是按这个顺序做的。
//
// 机器人插件不在这里:它们的装配在 agent 进程启动时定死,改配置只影响
// 下一次启动(见 app.SetPluginEnabled 的说明)。
func (h *Host) SetEnabled(id string, enabled bool) error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("插件 id 不能为空")
	}
	h.mu.Lock()
	dir, known := h.loaded[id]
	h.mu.Unlock()
	if !known {
		return fmt.Errorf("插件 %s 不来自磁盘(内置或未装载),无法在运行期启停", id)
	}
	if enabled {
		if IsBuiltinUI(id) {
			return h.loadBuiltinDir(dir, id)
		}
		if _, err := h.LoadDir(dir); err != nil {
			return err
		}
		return nil
	}
	return h.Unload(id)
}

// IsBuiltinUI 报告 id 是否是随宿主发布的内置 UI 插件(builtinIDs)。
// 插件列表页的等级判定用它区分「内置」与「磁盘安装的桌面插件」。
func IsBuiltinUI(id string) bool {
	for _, builtin := range builtinIDs {
		if builtin == id {
			return true
		}
	}
	return false
}

// EventOpen 是宿主 → 插件的「打开你自己」事件:用户在插件面板里点了它的图标。
//
// page.main / drawer.right 的插件由宿主直接开槽位;每次从托盘进入还会收到这个
// 事件,已挂载的组件据此刷新数据或重连（例如 drawer.right 的 PTY 控制台）。
// 面板自绘在 dialog.layer 上的插件(没有 page/drawer)也靠它收指令。
const EventOpen = "open"

// EventWindowClose 是宿主 → window.main 插件的「独立原生窗口已关闭」通知。
// 独立窗口组件在宿主装载时就已 setup 并保持挂载，关闭窗口不会自动 unmount；
// 需要按窗口显隐启停的界面（例如 computer_use 的实时预览轮询）据此收尾，
// 避免窗口关掉后仍在后台持续截取虚拟桌面。
const EventWindowClose = "window.close"

// EventWindowResize 是宿主 → window.main 插件的「独立窗口内容尺寸变化」
// 通知，payload 为 {width, height}（DIP）。插件界面本身拿不到窗口尺寸，
// 需要按尺寸布局的组件（如 PTY 控制台按等宽字宽估算列行并调 pty.resize）
// 靠它跟随窗口；只在尺寸真正变化时发，不逐帧广播。
const EventWindowResize = "window.resize"

// Open 给插件发一次 open 事件,让它打开自己的面板。
func (h *Host) Open(id string) error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("插件 id 不能为空")
	}
	return h.emitTo(id, EventOpen, nil)
}

// NotifyWindowClosed 通知 window.main 插件它的独立窗口已关闭。只发给指定
// 插件自己的命名空间，其它插件收不到。
func (h *Host) NotifyWindowClosed(owner string) {
	if h == nil {
		return
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return
	}
	_ = h.emitTo(owner, EventWindowClose, nil)
}

// NotifyWindowSize 把独立插件窗口的当前内容尺寸发给窗口所属插件。
// 去重由调用方（窗口视图）负责，这里只做转发；尺寸非法时不发。
func (h *Host) NotifyWindowSize(owner string, width, height float32) {
	if h == nil {
		return
	}
	owner = strings.TrimSpace(owner)
	if owner == "" || width <= 0 || height <= 0 {
		return
	}
	_ = h.emitTo(owner, EventWindowResize, map[string]any{
		"width": float64(width), "height": float64(height),
	})
}

// OpenMCP 让内置 MCP 客户端占据主区整页(page.main)。
// 内容由插件的 page.main 组件绘制,宿主只负责页头与返回栏。
func (h *Host) OpenMCP() error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	if !h.OpenPage(mcpPluginID) {
		return fmt.Errorf("MCP 页面已被其它插件占用")
	}
	return nil
}

// —— 绘制与主题 ——

// Has 报告某槽位是否有插件内容。
func (h *Host) Has(slot string) bool {
	return h != nil && len(h.slotViews(slot)) > 0
}

// slotViews 返回指定槽位当前应绘制的插件视图，过滤用户停用的单槽位。
// 过滤放在宿主读取层，所以 DrawRetained/DrawOwnedRetained/Has/WindowTitle/BotMenuEntries
// 以及各页面/抽屉入口都会一致生效；插件本身仍装载，其他槽位照常工作。
func (h *Host) slotViews(slot string) []SlotView {
	if h == nil {
		return nil
	}
	views := h.tsxSlotViews(slot)
	sort.Slice(views, func(i, j int) bool {
		if views[i].Order != views[j].Order {
			return views[i].Order < views[j].Order
		}
		return views[i].ID < views[j].ID
	})
	if h.app == nil || len(views) == 0 {
		return views
	}
	out := make([]SlotView, 0, len(views))
	for _, v := range views {
		if h.app.PluginSlotEnabled(v.Plugin, v.Slot) {
			out = append(out, v)
		}
	}
	return out
}

// WindowTitle 返回 window.main 插件独立窗口的标题；优先用它贡献的 title，
// 没有时退回插件显示名，再退回 plugin id。
func (h *Host) WindowTitle(pluginID string) string {
	if h == nil {
		return pluginID
	}
	for _, v := range h.slotViews(plugin.SlotWindowMain) {
		if v.Plugin == pluginID && strings.TrimSpace(v.Title) != "" {
			return v.Title
		}
	}
	for _, p := range h.Plugins() {
		if p.ID == pluginID && strings.TrimSpace(p.Name) != "" {
			return p.Name
		}
	}
	return pluginID
}

// slotDrawViews 是槽位绘制共用的视图过滤:整页/抽屉
// 槽位同一时刻只有 owner 占着,只画 owner 的视图,避免打开 A 时
// 把 B 的整页也叠在主区里。
func (h *Host) slotDrawViews(slot string) []SlotView {
	views := h.slotViews(slot)
	if slot != SlotPageMain && slot != SlotDrawerRight {
		return views
	}
	// page/drawer 各认自己的 owner:此前共用 pageOwner,page
	// 没人占时全部 drawer 插件堆进一个抽屉,page 被 A 占时
	// B 的抽屉正文又被抽空。无人占用时不画任何视图。
	owner := ownerOf(&h.pageOwner)
	if slot == SlotDrawerRight {
		owner = ownerOf(&h.drawerOwner)
	}
	if owner == "" {
		return nil
	}
	out := make([]SlotView, 0, len(views))
	for _, v := range views {
		if v.Plugin == owner {
			out = append(out, v)
		}
	}
	return out
}

// DrawRetained 把某槽位的插件视图直接挂进 retained 子树。
// 只在视图构建期调用一次;槽位成员变化靠宿主页 DynamicOn 键
// (SlotViewIDs)重建。
func (h *Host) DrawRetained(slot string) {
	if h == nil {
		return
	}
	h.drawTSXSlot(slot, h.slotDrawViews(slot))
	if slot == SlotDialogLayer {
		for _, d := range h.placeholderDraws() {
			d.draw()
		}
	}
}

// placeholderDraws 返回 command/bot.menu 占位组件的挂载函数:这两类
// 贡献宿主只画菜单、组件本身不渲染(作者契约 return null),但组件
// 里的 onEvent("plugin.<id>.command"/"bot.menu") 注册必须有挂载点
// ——旧 ada_t setup 在装载期就跑,ada_tsx 组件不挂载不执行。借
// dialog.layer 常驻层挂载它们(零尺寸),回调才真的到达插件。
func (h *Host) placeholderDraws() []tsxSlotDraw {
	var draws []tsxSlotDraw
	for _, slot := range []string{SlotCommand, SlotBotMenu} {
		draws = append(draws, h.tsxSlotDraws(slot, h.slotViews(slot))...)
	}
	return draws
}

// SlotViewIDs 返回槽位当前视图 id 串,供 retained 页 DynamicOn
// 键感知槽位成员增删(插件启停/槽位开关)。
func (h *Host) SlotViewIDs(slot string) string {
	if h == nil {
		return ""
	}
	ids := make([]string, 0, 4)
	for _, v := range h.slotDrawViews(slot) {
		ids = append(ids, v.ID)
	}
	return strings.Join(ids, "\x00")
}

// AllSlotViewIDs 返回全部注册槽位的视图 id 串,供宿主帧同步
// 成员信号(任一槽位成员增删都重建槽位子树)。
func (h *Host) AllSlotViewIDs() string {
	if h == nil {
		return ""
	}
	var parts []string
	for _, slot := range registeredSlots {
		parts = append(parts, slot+"="+h.SlotViewIDs(slot))
	}
	return strings.Join(parts, "\x00")
}

// SlotPluginIDs 返回槽位当前视图的插件 id 清单(按绘制序,
// 去重),供宿主按插件分段摆放(槽常量与兼容不动)。
func (h *Host) SlotPluginIDs(slot string) []string {
	if h == nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, v := range h.slotDrawViews(slot) {
		if v.Plugin != "" && !seen[v.Plugin] {
			seen[v.Plugin] = true
			ids = append(ids, v.Plugin)
		}
	}
	return ids
}

// DrawRetainedExcept 画槽位里除指定插件外的全部视图
// (retained 子树内调用),与 DrawOwnedRetained 配对分段。
func (h *Host) DrawRetainedExcept(slot string, except ...string) bool {
	if h == nil {
		return false
	}
	drew := false
	for _, d := range h.tsxSlotDraws(slot, h.slotViews(slot)) {
		skip := false
		for _, ex := range except {
			if strings.Contains(d.id, ":"+ex+":") {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		d.draw()
		drew = true
	}
	return drew
}

// DrawOwnedRetained 只画指定插件在槽位里的视图(retained 子树内
// 调用),供独立窗口使用(同一个 window.main 槽位可以由多个插件
// 贡献,每个窗口只显示自己的 owner)。返回是否画了视图。
func (h *Host) DrawOwnedRetained(slot, owner string) bool {
	if h == nil {
		return false
	}
	drew := false
	for _, d := range h.tsxSlotDraws(slot, h.slotViews(slot)) {
		// 独立窗口只画 owner 自己的视图:视图 id 含插件 id 段。
		if !strings.Contains(d.id, ":"+owner+":") {
			continue
		}
		d.draw()
		drew = true
	}
	return drew
}

// SyncTheme 在主题(明暗或主色调)变化时把宿主 token 下发给插件。
// 异步执行,避免 UI 线程等待 JS loop(插件服务可能正等 UI 线程)。
func (h *Host) SyncTheme(tk *theme.Tokens) {
	mode := "light"
	if tk.Dark {
		mode = "dark"
	}
	// 主色调与皮肤都是主题的一部分:只按明暗去重的话,用户换主色/皮肤后
	// 插件不会收到新 accent 或新表面配色。
	key := mode + ":" + design.AccentOf(tk) + ":" + design.SkinOf(tk)
	h.mu.Lock()
	changed := h.themeID != key
	h.themeID = key
	h.mu.Unlock()
	if !changed {
		return
	}
	tokens := tokensOf(tk)
	h.themeMu.Lock()
	h.theme = tokens
	h.themeMu.Unlock()
	h.syncTSXTheme(tokens)
}

// Publish 在 UI 线程把当前 App 状态发布成快照(服务只读快照),
// 并在当前会话/任务计划变化时向插件广播事件。
func (h *Host) Publish(a *app.App) {
	s := &Snapshot{Prefs: PrefsInfo{
		Name: a.Prefs.Name, EnterToSend: a.Prefs.EnterToSend,
		Provider: a.Prefs.Provider, Model: a.Prefs.Model, Endpoint: a.Prefs.Endpoint,
	}}
	for _, b := range a.Bots {
		s.Bots = append(s.Bots, BotInfo{ID: b.ID, Name: b.Name, State: int(b.State),
			Workspace: b.Workspace, Resolved: a.EffectiveWorkspace(b), Model: b.Model,
			DefaultExecMode: app.NormalizeExecMode(b.DefaultExecMode)})
	}
	for _, se := range a.Sessions {
		p := a.SessionModeProjection(se)
		s.Sessions = append(s.Sessions, SessionInfo{ID: se.ID, Title: se.Title, Preview: se.Preview, Unread: se.Unread, BotID: se.BotID,
			ExecMode: p.ExecMode, Kind: p.Kind, Brief: p.Brief})
	}
	if cur := a.Current(); cur != nil {
		s.ActiveID = cur.ID
		s.ActiveTitle = cur.Title
		s.Messages = len(cur.Messages)
		s.Todo = todoInfoOf(cur)
		s.TodoKey = todoKeyOf(cur)
		s.Usage = usageInfoOf(a, cur)
		s.UsageKey = usageKeyOf(a, cur)
		s.Review = reviewStatusOf(a, cur)
		s.ReviewKey = reviewStatusKey(s.Review)
	}
	// SessionKey 依赖 ActiveID,必须在当前会话填好之后折算。
	s.SessionKey = sessionProjectionKey(s)
	// 队首待答提问交给表单插件;插件只读快照,回答仍走 app.AnswerQuestion。
	if len(a.Questions) > 0 {
		s.Ask = askFormOf(a.Questions[0])
	}
	if len(a.A2UISurfaces) > 0 {
		s.A2UI = a2uiPendingOf(a.A2UISurfaces[0])
	}
	old := h.snap.Swap(s)
	if old == nil {
		// 首帧也要发一次 session:依赖当前会话的插件(如 MCP 管理)
		// 在装载时读到的是空快照,靠这次事件补上工作区。
		h.emitAll("session", sessionEventPayload(s))
		if s.TodoKey != "" {
			h.emitAll("todo", s.Todo)
		}
		if s.UsageKey != "" {
			h.emitAll("usage", s.Usage)
		}
		h.emitAll("review", s.Review)
		return
	}
	if old.ActiveID != s.ActiveID || old.SessionKey != s.SessionKey {
		h.emitAll("session", sessionEventPayload(s))
	}
	// 计划更新只在内容真的变化时推:每帧都推会让插件白白重渲染。
	if old.TodoKey != s.TodoKey {
		h.emitAll("todo", s.Todo)
	}
	if old.UsageKey != s.UsageKey {
		h.emitAll("usage", s.Usage)
	}
	if old.ReviewKey != s.ReviewKey {
		h.emitAll("review", s.Review)
	}
}

// activeSessionInfo 取快照里当前会话的摘要;无当前会话返回零值。
func activeSessionInfo(s *Snapshot) SessionInfo {
	for _, se := range s.Sessions {
		if se.ID == s.ActiveID {
			return se
		}
	}
	return SessionInfo{}
}

// sessionEventPayload 是 session 事件载荷:身份 + 模式投影(批 1),
// brief 无契约时不带键(缺省不伪造)。
func sessionEventPayload(s *Snapshot) map[string]any {
	se := activeSessionInfo(s)
	payload := map[string]any{"id": s.ActiveID, "title": s.ActiveTitle}
	if se.ExecMode != "" {
		payload["execMode"] = se.ExecMode
	}
	if se.Kind != "" {
		payload["kind"] = se.Kind
	}
	if se.Brief != nil {
		payload["brief"] = se.Brief
	}
	return payload
}

// sessionProjectionKey 折算当前会话模式投影的变化键:模式/类型/契约
// 全字段(分类/目标/条目 id+类别+文本/边界/需拍板)变化都算变化,
// session 事件据此重推——只改边界或条目类别也不能漏推过期投影。
func sessionProjectionKey(s *Snapshot) string {
	se := activeSessionInfo(s)
	key := se.ExecMode + "|" + se.Kind
	if se.Brief != nil {
		key += "|" + se.Brief.Kind + "|" + se.Brief.Goal
		for _, it := range se.Brief.Deliverables {
			key += "|D" + it.ID + "|" + it.Kind + "|" + it.Text + "|" + it.SupersededBy
		}
		for _, it := range se.Brief.Acceptance {
			key += "|A" + it.ID + "|" + it.Kind + "|" + it.Text + "|" + it.SupersededBy
		}
		for _, a := range se.Brief.Amendments {
			key += "|M" + a.ID + "|" + a.Supersedes + "|" + a.Text + "|" + a.Rejected
		}
		for _, b := range se.Brief.Boundaries {
			key += "|B" + b
		}
		for _, d := range se.Brief.Decisions {
			key += "|P" + d
		}
	}
	return key
}

// emitAll 把事件广播给所有已装载插件(插件只收到自己命名空间的事件)。
func (h *Host) emitAll(event string, payload any) {
	for _, info := range h.Plugins() {
		_ = h.emitTo(info.ID, event, payload)
	}
}

// BotMenuEntries 返回插件贡献的机器人右键菜单项,按 order/id 排序。
// 宿主在画机器人的 overlay.ContextMenu 时把它们追加到内置项之后。
func (h *Host) BotMenuEntries() []BotMenuEntry {
	if h == nil {
		return nil
	}
	views := h.slotViews(SlotBotMenu)
	out := make([]BotMenuEntry, 0, len(views))
	for _, v := range views {
		label := strings.TrimSpace(v.Title)
		if label == "" {
			label = v.Component
		}
		out = append(out, BotMenuEntry{
			PluginID: v.Plugin, Component: v.Component, Label: label, Order: v.Order,
		})
	}
	return out
}

// ActivateBotMenu 把选中的菜单项交给插件;插件用 ctx.on("bot.menu", fn) 接收。
func (h *Host) ActivateBotMenu(entry BotMenuEntry, bot BotInfo) error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	return h.emitTo(entry.PluginID, EventBotMenu, map[string]any{
		"bot": bot, "component": entry.Component,
	})
}

// CommandEntry 是宿主从 command 槽位读出的一条插件输入区指令。
type CommandEntry struct {
	PluginID  string
	Component string
	Label     string
	Desc      string
	Order     int
}

// CommandEntries 返回插件贡献的输入区指令，按 order/id 排序
// （SlotViews 已排序）。宿主指令面板把它们追加在内置指令之后
// 统一画；单槽位停用的插件指令不出现（slotViews 已过滤）。
func (h *Host) CommandEntries() []CommandEntry {
	if h == nil {
		return nil
	}
	views := h.slotViews(SlotCommand)
	out := make([]CommandEntry, 0, len(views))
	for _, v := range views {
		label := strings.TrimSpace(v.Title)
		if label == "" {
			label = v.Component
		}
		out = append(out, CommandEntry{
			PluginID: v.Plugin, Component: v.Component, Label: label,
			Desc: strings.TrimSpace(v.Description), Order: v.Order,
		})
	}
	return out
}

// ActivateCommand 把选中的指令交给插件；插件用
// ctx.on("command", fn) 接收，载荷 {component, session}，
// session 是当前会话摘要（含 execMode/kind/brief 模式投影，
// 无当前会话时 id=0）。插件未装载/已卸载时 EmitTo 报错，
// 调用方必须明示给用户，不静默吞掉。
func (h *Host) ActivateCommand(entry CommandEntry) error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	return h.emitTo(entry.PluginID, EventCommand, map[string]any{
		"component": entry.Component,
		"session":   activeSessionInfo(h.snapshot()),
	})
}

func (h *Host) snapshot() *Snapshot {
	if s := h.snap.Load(); s != nil {
		return s
	}
	return &Snapshot{}
}

// —— 宿主服务(插件按 capabilities 声明后调用) ——

func (h *Host) exposeServices() {
	_ = h.exposeHost("host", "bots.list", func() []BotInfo { return h.snapshot().Bots })
	// bots.templates 让 bot-helper 在 bot_add 之前先看有没有模板可用。
	// 只读摘要:不暴露模板之外的机器人资料(instruction 可能很长,这里给摘要)。
	_ = h.exposeHost("host", "bots.templates", func() []BotTemplateInfo { return h.botTemplates() })
	_ = h.exposeHost("host", "sessions.list", func() []SessionInfo { return h.snapshot().Sessions })
	_ = h.exposeHost("host", "sessions.current", func() SessionInfo {
		s := h.snapshot()
		for _, se := range s.Sessions {
			if se.ID == s.ActiveID {
				return se
			}
		}
		return SessionInfo{}
	})
	_ = h.exposeHost("host", "chat.append", func(text string) (bool, error) {
		text = strings.TrimSpace(text)
		if text == "" {
			return false, fmt.Errorf("消息不能为空")
		}
		var ok bool
		if !h.onUI(func() { ok = h.app.AppendExternal(text, app.RoleAssistant) }) {
			return false, fmt.Errorf("宿主忙，消息未追加")
		}
		if !ok {
			return false, fmt.Errorf("当前没有可用的会话")
		}
		return true, nil
	})
	_ = h.exposeHost("host", "settings.get", func() PrefsInfo { return h.snapshot().Prefs })
	h.exposeChat()
	h.exposeWindow()
	h.exposePet()
	// 消息总线：诊断快照 + UI 插件自己的发布/订阅/轮询。插件订阅只读，
	// 消息进订阅队列，由 host.bus.poll 取走。
	_ = h.exposeHost("host", "bus.list", func() app.BusPanelInfo {
		var out app.BusPanelInfo
		h.onUI(func() { out = h.app.BusPanelInfo() })
		return out
	})
	// 带 pluginId 的服务一律经分发身份绑定:wrapper 取 caller,
	// payload 自报 id 只作核对(不一致拒绝、缺省以 caller 为准)。
	_ = h.exposeHost("host", "bus.publish", func(ctx context.Context, in BusPublishInput) (app.BusPublishView, error) {
		return h.busPublish(CallerPluginID(ctx), in)
	})
	_ = h.exposeHost("host", "bus.subscribe", func(ctx context.Context, in BusSubscribeInput) (app.BusSubscribeView, error) {
		return h.busSubscribe(CallerPluginID(ctx), in)
	})
	_ = h.exposeHost("host", "bus.unsubscribe", func(ctx context.Context, in BusUnsubscribeInput) (bool, error) {
		return h.busUnsubscribe(CallerPluginID(ctx), in)
	})
	_ = h.exposeHost("host", "bus.poll", func(ctx context.Context, in BusPollInput) (app.BusUIDrain, error) {
		return h.busPoll(CallerPluginID(ctx), in)
	})
	// 插入上下文的口子：插件和宿主走同一个入口，聊天里统一显示成上下文注入行。
	_ = h.exposeHost("host", "context.insert", h.insertContext)
	// 里程碑进收件箱：插件只供内容，去重/合并/静默/上限留宿主。
	_ = h.exposeHost("host", "inbox.record", func(ctx context.Context, in InboxRecordInput) (app.PluginInboxResult, error) {
		return h.inboxRecord(CallerPluginID(ctx), in)
	})
	// 汇报段+preamble 段贡献(批 3):插件只供内容,归集/限长/
	// 顺序带/判定字段留宿主。服务名全集见 contribHostServices。
	_ = h.exposeHost("host", "report.section", func(ctx context.Context, in ReportSectionInput) (app.PluginReportResult, error) {
		return h.reportSection(CallerPluginID(ctx), in)
	})
	_ = h.exposeHost("host", "preamble.register", func(ctx context.Context, in PreambleRegisterInput) (bool, error) {
		return h.preambleRegister(CallerPluginID(ctx), in)
	})
	_ = h.exposeHost("host", "preamble.set", func(ctx context.Context, in PreambleSetInput) (bool, error) {
		return h.preambleSet(CallerPluginID(ctx), in)
	})
	_ = h.exposeHost("host", "todo.get", func() TodoInfo { return h.snapshot().Todo })
	_ = h.exposeHost("host", "usage.get", func() UsageInfo { return h.snapshot().Usage })
	_ = h.exposeHost("host", "review.get", func() ReviewStatusInfo { return h.snapshot().Review })
	_ = h.exposeHost("host", "mcp.get", func() MCPInfo { return h.mcpInfo() })
	_ = h.exposeHost("host", "mcp.save", func(servers []MCPServerInfo) (MCPInfo, error) {
		return h.saveMCP(servers)
	})
	_ = h.exposeHost("host", "mcp.test", func(s MCPServerInfo) MCPProbeResult {
		return h.testMCP(s)
	})
	h.exposeAsk()
	h.exposeA2UI()
	h.exposeSchedule()
	// 类似 MCP tools/list：接口不是写死在 ada_chat。engine 的 hello.methods
	// 给出接口清单，这里逐条映射成 host.<方法名>（如 host.pty.open）。
	for _, method := range h.TerminalMethods() {
		name := method.Name
		_ = h.exposeHost("host", name, func(args json.RawMessage) (json.RawMessage, error) {
			return h.terminalInvoke(name, args)
		})
	}
	// 接口发现入口，供调试/UI 读取当前进程公布的方法清单。
	_ = h.exposeHost("host", "pty.methods", h.TerminalMethods)
	// 复制输出到系统剪贴板是桌面宿主能力（ada_pty 进程不碰剪贴板），
	// 单独登记在同一 host.pty.* 能力面下，见 terminal.go 的 ptyCopy。
	_ = h.exposeHost("host", "pty.copy", h.ptyCopy)
	_ = h.exposeHost("host", "processes.list", h.processesList)
	_ = h.exposeHost("host", "processes.stop", h.processesStop)
	// 索引面板数据通道(host.indexPanel.*,实现见 index_panel.go)。
	h.exposeIndexPanel()
	_ = h.exposeHost("host", "rpclink.get", h.rpcLinkGet)
	_ = h.exposeHost("host", "rpclink.start", h.rpcLinkStart)
	_ = h.exposeHost("host", "rpclink.stop", h.rpcLinkStop)
}

// bindCaller 核对带 pluginId 的宿主服务调用身份:caller 是分发层
// 按组件所属插件绑定的调用方(插件代码写不了),payload 自报 id
// 只是声明——非空且与 caller 不一致即拒绝(已装载的 A 不能冒充
// 同样已装载的 B),缺省以 caller 为准。caller 为空(宿主组件/
// 无分发身份)或 caller 已卸载同样拒绝,不退回自报口径。
func (h *Host) bindCaller(caller, payloadID, method string) (string, error) {
	caller = strings.TrimSpace(caller)
	if caller == "" {
		return "", fmt.Errorf("%s: 无法确认调用方插件身份（分发未绑定 caller），拒绝按自报 pluginId 执行", method)
	}
	if payloadID = strings.TrimSpace(payloadID); payloadID != "" && payloadID != caller {
		return "", fmt.Errorf("%s: pluginId %q 与调用方插件 %q 不一致，不能以别的插件名义调用（pluginId 写自己的 id 或省略）", method, payloadID, caller)
	}
	if !h.pluginLoaded(caller) {
		return "", fmt.Errorf("%s: 调用方插件 %s 未装载（可能已卸载），不能以它的名义调用", method, caller)
	}
	return caller, nil
}

// stillLoaded 在 UI 线程执行前复核调用方仍装载:卸载与排队
// 中的调用竞态时,已回收的登记/订阅不能被迟到闭包复活。
func (h *Host) stillLoaded(pluginID, method string) error {
	if !h.pluginLoaded(pluginID) {
		return fmt.Errorf("%s: 调用方插件 %s 已卸载，未执行", method, pluginID)
	}
	return nil
}

// busPublish 是 host.bus.publish 的实现：UI 插件只能发布 topic/* 公共主题。
func (h *Host) busPublish(caller string, in BusPublishInput) (app.BusPublishView, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "bus.publish")
	if err != nil {
		return app.BusPublishView{}, err
	}
	var out app.BusPublishView
	if !h.onUI(func() {
		if err = h.stillLoaded(pluginID, "bus.publish"); err != nil {
			return
		}
		out, err = h.app.BusPublishPlugin(pluginID, in.Topic, in.Text, in.Attrs)
	}) {
		return app.BusPublishView{}, fmt.Errorf("宿主忙，发布未执行")
	}
	return out, err
}

// busSubscribe 是 host.bus.subscribe 的实现：订阅归调用方插件所有，不落盘。
func (h *Host) busSubscribe(caller string, in BusSubscribeInput) (app.BusSubscribeView, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "bus.subscribe")
	if err != nil {
		return app.BusSubscribeView{}, err
	}
	var expires time.Duration
	if in.ExpiresSec > 0 {
		expires = time.Duration(in.ExpiresSec) * time.Second
	}
	var out app.BusSubscribeView
	if !h.onUI(func() {
		if err = h.stillLoaded(pluginID, "bus.subscribe"); err != nil {
			return
		}
		out, err = h.app.BusSubscribePlugin(pluginID, in.Topic, in.Where, expires)
	}) {
		return app.BusSubscribeView{}, fmt.Errorf("宿主忙，订阅未执行")
	}
	return out, err
}

// busUnsubscribe 是 host.bus.unsubscribe 的实现。
func (h *Host) busUnsubscribe(caller string, in BusUnsubscribeInput) (bool, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "bus.unsubscribe")
	if err != nil {
		return false, err
	}
	var ok bool
	if !h.onUI(func() {
		if err = h.stillLoaded(pluginID, "bus.unsubscribe"); err != nil {
			return
		}
		ok, err = h.app.BusUnsubscribePlugin(pluginID, in.SubscriptionID)
	}) {
		return false, fmt.Errorf("宿主忙，取消订阅未执行")
	}
	return ok, err
}

// busPoll 是 host.bus.poll 的实现：取走订阅队列，返回给插件渲染。
func (h *Host) busPoll(caller string, in BusPollInput) (app.BusUIDrain, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "bus.poll")
	if err != nil {
		return app.BusUIDrain{Messages: []app.BusUIMessage{}}, err
	}
	var out app.BusUIDrain
	if !h.onUI(func() {
		if err = h.stillLoaded(pluginID, "bus.poll"); err != nil {
			return
		}
		out, err = h.app.BusDrainPlugin(pluginID, in.SubscriptionID, in.Limit)
	}) {
		return app.BusUIDrain{Messages: []app.BusUIMessage{}}, fmt.Errorf("宿主忙，读取总线队列未执行")
	}
	return out, err
}

// insertContext 是 host.context.insert 的实现：插件把一段上下文插进会话，
// 由 App.InsertContext 统一落成「上下文注入」过程行。SessionID 为 0 时用当前会话。
func (h *Host) insertContext(in InsertContextInput) (bool, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return false, fmt.Errorf("上下文不能为空")
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "插件"
	}
	var err error
	if !h.onUI(func() {
		id := in.SessionID
		if id == 0 {
			id = h.app.ActiveID
		}
		err = h.app.InsertContext(id, text, source)
	}) {
		return false, fmt.Errorf("宿主忙，上下文未插入")
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// inboxRecord 是 host.inbox.record 的实现：身份以分发 caller 为
// 准(bindCaller),归属当前会话的机器人。
func (h *Host) inboxRecord(caller string, in InboxRecordInput) (app.PluginInboxResult, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "inbox.record")
	if err != nil {
		return app.PluginInboxResult{}, err
	}
	var out app.PluginInboxResult
	if !h.onUI(func() {
		if err = h.stillLoaded(pluginID, "inbox.record"); err != nil {
			return
		}
		sessionID := 0
		if cur := h.app.Current(); cur != nil {
			sessionID = cur.ID
		}
		out, err = h.app.RecordPluginInbox(app.PluginInboxInput{
			PluginID: pluginID, Kind: in.Kind, Key: in.Key,
			Title: in.Title, Detail: in.Detail, SessionID: sessionID,
		})
	}) {
		return app.PluginInboxResult{}, fmt.Errorf("宿主忙，里程碑未记录")
	}
	return out, err
}

// reportSection 是 host.report.section 的实现:归属当前会话
// 生成中的机器人轮次,校验/归集/限长在 app 层。
func (h *Host) reportSection(caller string, in ReportSectionInput) (app.PluginReportResult, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "report.section")
	if err != nil {
		return app.PluginReportResult{}, err
	}
	var out app.PluginReportResult
	if !h.onUI(func() {
		if err = h.stillLoaded(pluginID, "report.section"); err != nil {
			return
		}
		sessionID := 0
		if cur := h.app.Current(); cur != nil {
			sessionID = cur.ID
		}
		out, err = h.app.RecordPluginReportSection(app.PluginReportInput{
			PluginID: pluginID, Title: in.Title, Lines: in.Lines, SessionID: sessionID,
		})
	}) {
		return app.PluginReportResult{}, fmt.Errorf("宿主忙，汇报段未记录")
	}
	return out, err
}

// preambleRegister 是 host.preamble.register 的实现:登记段声明
// (桌面来源,卸载/停用时回收)。
func (h *Host) preambleRegister(caller string, in PreambleRegisterInput) (bool, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "preamble.register")
	if err != nil {
		return false, err
	}
	var op error
	if !h.onUI(func() {
		if op = h.stillLoaded(pluginID, "preamble.register"); op != nil {
			return
		}
		op = h.app.RegisterPluginPreambleSection(app.PluginPreambleDecl{
			PluginID: pluginID, Name: in.Name, Band: in.Band, Modes: in.Modes, Order: in.Order,
		})
	}) {
		return false, fmt.Errorf("宿主忙，preamble 段未注册")
	}
	return op == nil, op
}

// preambleSet 是 host.preamble.set 的实现:预提交段文本。
// sessionId>0 时会话必须存在且归属当前会话的机器人(UI 插件没有
// 自己的机器人绑定,只能给当前机器人名下的会话预提交,不能跨
// 机器人往别的会话塞注入);无当前会话时只许 sessionId=0 全局段。
func (h *Host) preambleSet(caller string, in PreambleSetInput) (bool, error) {
	pluginID, err := h.bindCaller(caller, in.PluginID, "preamble.set")
	if err != nil {
		return false, err
	}
	var op error
	if !h.onUI(func() {
		if op = h.stillLoaded(pluginID, "preamble.set"); op != nil {
			return
		}
		if in.SessionID != 0 {
			cur := h.app.Current()
			if cur == nil {
				op = fmt.Errorf("preamble.set: 当前没有可用会话，sessionId=%d 无归属可核对（全局段用 sessionId=0）", in.SessionID)
				return
			}
			op = h.app.SetPluginPreambleTextForBot(pluginID, in.Name, in.SessionID, cur.BotID, in.Text)
			return
		}
		op = h.app.SetPluginPreambleText(pluginID, in.Name, 0, in.Text)
	}) {
		return false, fmt.Errorf("宿主忙，preamble 文本未提交")
	}
	return op == nil, op
}

// onUI 把一段访问 App 的操作排到 UI 线程并等它执行完;返回 false
// 表示等了 2 秒还没轮到(界面线程被阻塞),调用方应报「宿主忙」。
// 超时即取消:排队闭包被 UI 线程迟到执行时先查取消标记,不再
// 执行 fn——否则调用方已报「未执行」,副作用却迟到落地(串轮/
// 竞态写捕获变量)。竞态口径:fn 已开始执行时超时返回 false,
// fn 仍会跑完(无法中途打断 UI 线程),调用方不得假设副作用
// 绝对没发生;但 fn 未开始就绝不开始。
func (h *Host) onUI(fn func()) bool {
	return h.onUIWithin(fn, 2*time.Second)
}

func (h *Host) onUIWithin(fn func(), timeout time.Duration) bool {
	if h.dispatch == nil {
		fn()
		return true
	}
	var canceled atomic.Bool
	done := make(chan struct{}, 1)
	h.dispatch(func() {
		if canceled.Load() {
			return
		}
		fn()
		done <- struct{}{}
	})
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		canceled.Store(true)
		log.Printf("[plugin] UI 线程 %s 未执行插件请求，已取消排队操作", timeout)
		return false
	}
}

// onPluginEvent 处理插件 ctx.emitHost 发来的事件(独立 goroutine)。
func (h *Host) onPluginEvent(pluginID, event string, payload any) {
	switch event {
	case EventPageOpen, EventPageClose, EventDrawerOpen, EventDrawerClose:
		// 插件自发 open 只认真声明了该槽位且当前可绘制者:
		// 未声明/已停用槽位/未装载者不得成为 owner 造空白页
		// 或占用残留。宿主入口 OpenPage/OpenDrawer 由宿主
		// enterPlugin 先核对贡献,不走此门。
		if event == EventPageOpen && !h.SlotOwnerPresent(SlotPageMain, pluginID) {
			log.Printf("[plugin:%s] 请求打开整页被拒:未声明或已停用该槽位", pluginID)
			return
		}
		if event == EventDrawerOpen && !h.SlotOwnerPresent(SlotDrawerRight, pluginID) {
			log.Printf("[plugin:%s] 请求打开抽屉被拒:未声明或已停用该槽位", pluginID)
			return
		}
		// 只认发件人自己的槽位:A 插件不能替 B 插件开抽屉。
		// 同一个插件重复 open 是幂等的(插件常常在挂载时就请求一次)。
		h.setSlotOwner(event, pluginID)
	case EventCommand:
		// command 是宿主 → 插件的指令回调（ctx.on("command")），
		// 不是插件 → 宿主的 emitHost 事件。此前这里只落日志，
		// 插件以为发出了指令却什么都不发生；现在明示拒绝口径。
		log.Printf("[plugin:%s] emitHost(\"command\") 不受支持:指令在 plugin.json ui.slots 声明 {slot:\"command\",component,title},选中后宿主回调 ctx.on(\"command\")", pluginID)
	default:
		log.Printf("[plugin:%s] event %s %v", pluginID, event, payload)
	}
}

// SetOnPageOpen 注册整页占用成功回调(UI 线程执行,见
// setSlotOwner);传 nil 清除。
func (h *Host) SetOnPageOpen(fn func()) {
	if h != nil {
		h.onPageOpen = fn
	}
}

// OpenPage 让某个插件占住整页(page.main)。
//
// 两个来源共用它:插件自己 emitHost("page.open"),或宿主从菜单/命令里
// 主动打开某插件的页(宿主知道插件 id,不需要插件先自报)。
// 返回 false 表示被别的插件占着,没抢。
func (h *Host) OpenPage(pluginID string) bool {
	if !h.setSlotOwner(EventPageOpen, pluginID) {
		return false
	}
	// 每次从入口打开都给插件一次 open 提示(整页组件只在首次挂载时跑 setup,
	// 重新进入时需要借此刷新磁盘上的清单/配置)。
	_ = h.emitTo(pluginID, EventOpen, nil)
	return true
}

// OpenDrawer 让某个插件占住右侧抽屉(drawer.right);语义同 OpenPage。
func (h *Host) OpenDrawer(pluginID string) bool {
	if !h.setSlotOwner(EventDrawerOpen, pluginID) {
		return false
	}
	// 抽屉组件只在首次绘制时 setup;关掉再点托盘时组件还活着，需要一次 open
	// 才能重新连接资源（PTY 在关抽屉时已结束）。
	_ = h.emitTo(pluginID, EventOpen, nil)
	return true
}

// setSlotOwner 处理插件对 page/drawer 的占用请求,并请求一帧重绘。
//
// 冲突语义:已被别的插件占用时**拒绝**并记日志,不做抢占——抢占会让用户
// 正在看的页在无提示的情况下被换掉。要换必须由当前占用者先 close。
// 返回值表示这次请求是否生效。
func (h *Host) setSlotOwner(event, pluginID string) bool {
	if pluginID == "" {
		return false
	}
	var (
		slot  *atomic.Pointer[string]
		label string
		open  bool
	)
	switch event {
	case EventPageOpen, EventPageClose:
		slot, label, open = &h.pageOwner, "整页", event == EventPageOpen
	case EventDrawerOpen, EventDrawerClose:
		slot, label, open = &h.drawerOwner, "抽屉", event == EventDrawerOpen
	default:
		return false
	}
	cur := ownerOf(slot)
	if open {
		if cur != "" && cur != pluginID {
			log.Printf("[plugin:%s] 请求打开%s被拒:已被 %s 占用", pluginID, label, cur)
			return false
		}
		slot.Store(&pluginID)
	} else {
		// 关别人的槽位无效:只有占用者能关自己。
		if cur != "" && cur != pluginID {
			return false
		}
		slot.Store(nil)
	}
	log.Printf("[plugin:%s] %s %s", pluginID, label, map[bool]string{true: "打开", false: "关闭"}[open])
	notify := func() {
		// 整页占用成功先关宿主整页(批5),再重绘:layout 的
		// 取舍在 Root 里做,宿主页优先级更高会盖住插件页。
		if event == EventPageOpen && h.onPageOpen != nil {
			h.onPageOpen()
		}
	}
	if h.dispatch != nil {
		h.dispatch(notify)
	} else {
		notify()
	}
	return true
}

// ownerOf 读一个所有权指针;nil 表示空闲。
func ownerOf(p *atomic.Pointer[string]) string {
	if v := p.Load(); v != nil {
		return *v
	}
	return ""
}

// PageOwner 返回当前占用整页的插件 id;空串表示主区显示对话。
//
// 只在 UI 线程调用(每帧一次),不要阻塞。
func (h *Host) PageOwner() string {
	if h == nil {
		return ""
	}
	return ownerOf(&h.pageOwner)
}

// DrawerOwner 返回当前占用右侧抽屉的插件 id;空串表示没有抽屉。
func (h *Host) DrawerOwner() string {
	if h == nil {
		return ""
	}
	return ownerOf(&h.drawerOwner)
}

// SlotOwnerPresent 报告某插件当前在槽位里是否有可绘制视图
// (已装载、声明了该槽位、且单槽位未被用户停用)。
func (h *Host) SlotOwnerPresent(slot, pluginID string) bool {
	if h == nil || pluginID == "" {
		return false
	}
	for _, v := range h.slotViews(slot) {
		if v.Plugin == pluginID {
			return true
		}
	}
	return false
}

// ReconcileSlotOwners 自愈 owner 残留:owner 的视图已消失
// (单槽位停用/卸载竞态)时收回占用并发 close,避免空白整页/
// 空抽屉与「已被占用却看不到占用者」。UI 每帧路由前调用,
// 无残留时只是两次视图查询。
func (h *Host) ReconcileSlotOwners() {
	if h == nil {
		return
	}
	if owner := h.PageOwner(); owner != "" && !h.SlotOwnerPresent(SlotPageMain, owner) {
		h.ClosePage()
	}
	if owner := h.DrawerOwner(); owner != "" && !h.SlotOwnerPresent(SlotDrawerRight, owner) {
		h.CloseDrawer()
	}
}

// ClosePage 让宿主主动收回整页(用户点返回栏时调用),不等插件自己 close。
//
// 插件的状态里可能还认为自己是打开的,所以同时给它发一次 page.close 事件
// 让它自己收尾(清内部 state、停止轮询)。
func (h *Host) ClosePage() {
	owner := h.PageOwner()
	if owner == "" {
		return
	}
	h.pageOwner.Store(nil)
	_ = h.emitTo(owner, EventPageClose, nil)
	if h.dispatch != nil {
		h.dispatch(func() {})
	}
}

// CloseDrawer 让宿主主动收回抽屉(用户点关闭按钮或按 Esc 时调用)。
func (h *Host) CloseDrawer() {
	owner := h.DrawerOwner()
	if owner == "" {
		return
	}
	h.drawerOwner.Store(nil)
	_ = h.emitTo(owner, EventDrawerClose, nil)
	if h.dispatch != nil {
		h.dispatch(func() {})
	}
}

// —— 主题 token 映射 ——

// defaultTokens 是 runtime 启动前的初始主题:直接用亮色应用令牌,
// 保证组件 setup 时捕获到的 theme 与随后 SyncTheme 下发的键集合一致。
func defaultTokens() map[string]any {
	return tokensOf(theme.Light())
}

// tokensOf 统一走 design 的扁平令牌表:UI 与插件只维护一份键集合。
// 从已应用的令牌反查主色调与明暗,保证插件拿到与宿主同一套语义色/间距/字号。
func tokensOf(tk *theme.Tokens) map[string]any {
	return design.FlatTokensOf(tk)
}
