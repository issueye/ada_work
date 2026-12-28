package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	kit "github.com/Cyenoch/mygoui/uiarc"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_mobile/internal/ada"
	"ada_mobile/internal/tts"
)

// appVersion 是移动端版本号，展示在「我的」页与关于区。
const appVersion = "0.5.4"

// screen 是移动端的页面：三个底部 Tab + 全屏聊天页。
type screen int

const (
	screenHome screen = iota // 底部 Tab 0：对话
	screenCaps               // 底部 Tab 1：能力
	screenMe                 // 底部 Tab 2：我的
	screenChat               // 全屏：聊天
)

const (
	statusDisconnected = iota
	statusConnecting
	statusConnected
)

const (
	// maxReconnectAttempts 只限制局域网直连；中继模式持续退避重试，直到连上或用户手动断开。
	maxReconnectAttempts = 3
	// startCommand 是「我的」页展示的桌面端局域网连接指引；点击可复制。
	startCommand = "桌面端打开「RPC 连接」插件 → 局域网直连 → 填监听地址与访问令牌 → 勾选机器人 → 开启 RPC 连接"
)

// 连接模式：局域网直连 ada rpc -listen，或经中继 ada relay 配对。
const (
	modeLAN = iota
	modeRelay
)

const (
	modeNameLAN   = "lan"
	modeNameRelay = "relay"
)

// connectConfig 是一次连接所需的目标信息，由「我的」页配置生成。
type connectConfig struct {
	Mode      string
	Addr      string
	RelayAddr string
	Room      string
	Token     string
}

// reconnectDelay 是第 attempt 次自动重连前的等待；测试里可以改小。
var reconnectDelay = func(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 6 {
		attempt = 6
	}
	return time.Duration(1<<attempt) * time.Second
}

// relayReconnectCap 是中继无限重连的等待上限：前几次指数退避，之后固定每 30 秒重试。
var relayReconnectCap = 30 * time.Second

// transport 是 App 对 RPC 客户端的最小依赖；测试用 fake 替换，生产走 internal/ada。
type transport interface {
	ListBots(ctx context.Context) ([]control.ClientBotInfo, error)
	ListSessions(ctx context.Context) ([]control.SessionInfo, error)
	CreateSessionMode(ctx context.Context, botID int, title, cwd, execMode string) (control.SessionInfo, error)
	Overview(ctx context.Context, botID int) (control.OverviewReply, error)
	LoadSession(ctx context.Context, id string, cwd ...string) (control.LoadReply, error)
	Prompt(ctx context.Context, sessionID, text string, images ...control.PromptImage) (control.TurnResult, error)
	Cancel(ctx context.Context, sessionID string) (bool, error)
	Handle(method string, h ada.Handler)
	Done() <-chan struct{}
	Close() error
}

type dialFactory func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error)

// backgroundResident 是移动端后台常驻能力；生产由 internal/resident 注入，
// 测试用内存替身验证连接、断开、回前台时申请/释放是否正确。
type backgroundResident interface {
	Enable()
	Disable()
}

// dialReal 按模式建立连接（局域网直连或中继配对），完成 hello 握手后返回可用传输。
func dialReal(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var (
		c   *ada.Client
		err error
	)
	if cfg.Mode == modeNameRelay {
		c, err = ada.DialRelay(ctx, cfg.RelayAddr, cfg.Room, cfg.Token, onUpdate)
	} else {
		c, err = ada.Dial(ctx, cfg.Addr, cfg.Token, onUpdate)
	}
	if err != nil {
		return nil, control.HelloReply{}, err
	}
	rep, err := c.Hello(ctx)
	if err != nil {
		_ = c.Close()
		return nil, control.HelloReply{}, err
	}
	return c, rep, nil
}

// app 是移动端全部状态。信号在 UI 线程读写；网络回调通过 postRun 回到 UI 线程。
type app struct {
	appearance *kit.Appearance

	screen     *ui.Signal[int]
	mode       *ui.Signal[int]
	addr       *ui.Signal[string]
	relayAddr  *ui.Signal[string]
	room       *ui.Signal[string]
	token      *ui.Signal[string]
	status     *ui.Signal[int]
	statusText *ui.Signal[string]
	errText    *ui.Signal[string]
	serverInfo *ui.Signal[string]

	caps            *ui.Signal[*capsInfo]
	capsTab         *ui.Signal[int]
	capToolSearch   *ui.Signal[string]
	capPluginSearch *ui.Signal[string]

	sessions *ui.Signal[[]control.SessionInfo]
	filtered *ui.Memo[[]control.SessionInfo]
	// clientBots 是当前已连接客户端上报的机器人；sessions 按 SessionInfo.BotID 归属。
	clientBots *ui.Signal[[]control.ClientBotInfo]
	// collapsedBots 记录首页里被收起的机器人 id；搜索时强制展开。
	collapsedBots *ui.Signal[map[int]bool]
	search        *ui.Signal[string]
	activeSession *ui.Signal[string]
	currentChat   *ui.Signal[*chatState]
	chats         map[string]*chatState // 只在 UI 线程访问

	permissions *ui.Signal[[]*permissionPrompt]
	asks        *ui.Signal[[]*askPrompt]
	// clock 是秒级时钟信号：有待审批/待回答时每秒跳动，驱动卡片倒计时重绘。
	clock *ui.Signal[int64]
	// appActive 表示应用是否在前台；后台到达的待审批要发系统通知。
	appActive *ui.Signal[bool]
	// confirmAction 是等待页面内联确认的破坏性操作（切换/断开/保存重连）；
	// 用内联条代替弹窗，遵守弹窗深度 ≤1。
	confirmAction *ui.Signal[confirmRequest]

	preview       *ui.Signal[*toolImage]
	previewOpen   *ui.Signal[bool]
	previewScale  *ui.Signal[float32] // 图片预览缩放倍数 [1,4]
	previewOffset *ui.Signal[ui.Point]
	previewSaving *ui.Signal[bool]
	copiedCmd     *ui.Signal[bool]

	// P2 状态：房间号打码显示、首次引导与隐藏入口提示是否已看过。
	roomRevealed *ui.Signal[map[string]bool]
	guideSeen    *ui.Signal[bool]
	hintSeen     *ui.Signal[bool]

	// P1 状态：外观三态、进行中态（新建/刷新/保存）、会话长按菜单、
	// 未读点、离线队列、分页上限与轻量 toast 记录。
	themeMode      *ui.Signal[int]
	creatingBot    *ui.Signal[int] // 正在新建会话的机器人 id，0 表示无
	createPanelBot *ui.Signal[int] // 展开「选模式新建」内联面板的机器人 id，0 表示收起（批 F）
	overviewBot    *ui.Signal[int] // 展开只读总览面板的机器人 id，0 表示收起（批 F）
	overview       *ui.Signal[*control.OverviewReply]
	overviewBusy   *ui.Signal[bool]
	overviewErr    *ui.Signal[string]
	overviewStale  *ui.Signal[bool] // 面板里是上次总览、正在刷新或刷新失败(评审低 13)
	overviewGen    int              // 总览拉取世代:迟到回包不串面板、不误清 busy
	refreshing     *ui.Signal[bool]
	saving         *ui.Signal[bool]
	sessionMenu    *ui.Signal[string] // 长按菜单展开的会话 id，空表示关闭
	unread         *ui.Signal[map[string]bool]
	outbox         *ui.Signal[[]queuedMessage]
	sessionLimits  *ui.Signal[map[int]int]
	capToolLimit   *ui.Signal[int]
	capPluginLimit *ui.Signal[int]
	lastToast      *ui.Signal[string]
	uiCtx          *ui.Context
	refreshBusy    bool // 刷新在飞行中（防重复，含下拉刷新）
	refreshToast   bool // 本次刷新完成后是否 toast（手动刷新才提示）
	outboxSending  bool // 离线队列正在发一条，等它返回再发下一条

	notifier messageNotifier
	resident backgroundResident
	// dictation 是语音输入服务（main 注入 voice.New()，测试注入假实现）；
	// nil 或平台不可用时 composer 不展示麦克风入口。dictating 是听写中
	// 信号，dictationBase/Chat/Gen 记录本次听写的基线草稿与归属会话，
	// Gen 作废发送/离开后迟到的识别结果。只在 UI 线程访问。
	dictation     dictationService
	dictating     *ui.Signal[bool]
	dictationBase string
	dictationChat *chatState
	dictationGen  int
	// ttsSvc 是报告语音输出（main 注入 tts.New()，测试注入假实现）；
	// nil 或平台不可用时朗读入口隐藏。在线引擎设置按引擎各存一份 profile，
	// 切换引擎不丢各自已填的 Key 与音色。speechMode/Msg/GuideReason 与
	// speechQueue/Idx/Gen/Text/Chat 是朗读状态，只在 UI 线程访问。
	ttsSvc            ttsService
	speechMode        *ui.Signal[speechMode]
	speechMsg         *ui.Signal[*chatMessage]
	speechGuideReason *ui.Signal[string]
	ttsProvider       *ui.Signal[string]
	ttsKey            *ui.Signal[string]
	ttsBaseURL        *ui.Signal[string]
	ttsVoice          *ui.Signal[string]
	ttsModelName      *ui.Signal[string]
	ttsSecretID       *ui.Signal[string]
	ttsSecretKey      *ui.Signal[string]
	ttsRegion         *ui.Signal[string]
	ttsProfilesMu     sync.Mutex
	ttsProfiles       map[string]tts.Config
	speechCfg         tts.Config
	speechQueue       []string
	speechIdx         int
	speechSkipped     int
	speechGen         int
	speechText        string
	speechChat        *chatState
	// residentOn 表示当前连接策略需要后台常驻（中继重试期间保持，手动断开释放）。
	residentOn *ui.Signal[bool]

	// 客户端与分组目录（本地保存的连接配置）。drawerOpen 是左侧抽屉的开关。
	drawerOpen *ui.Signal[bool]
	bots       *ui.Signal[[]botProfile]
	activeBot  *ui.Signal[string]
	directory  *ui.Memo[[]dirRow]

	// 客户端编辑器（抽屉内原地切换的表单视图，非弹窗）；editingBot 为空表示新增。
	// botDeleteArmed 是表单底部内联展开的删除危险区开关，同样不是弹窗。
	botEditorOpen  *ui.Signal[bool]
	botDeleteArmed *ui.Signal[bool]
	botName        *ui.Signal[string]
	botMode        *ui.Signal[int]
	botAddr        *ui.Signal[string]
	botRelayAddr   *ui.Signal[string]
	botRoom        *ui.Signal[string]
	botToken       *ui.Signal[string]
	botGroup       *ui.Signal[string]
	botErr         *ui.Signal[string]
	editingBot     string

	configFile  string
	pendingAuto bool

	// drafts 是落盘的会话草稿，键为 draftKey(客户端id, 会话id)；只在 UI 线程访问。
	drafts         map[string]string
	draftSaveTimer *time.Timer
	clockOnce      sync.Once

	postMu sync.RWMutex
	post   func(func())

	mu           sync.Mutex
	tr           transport
	factory      dialFactory
	manualClosed bool
	// connectSeq 让切换客户端/手动断开能作废仍在飞行中的旧拨号结果。
	connectSeq int
}

func newApp() *app {
	a := &app{
		// 品牌主色由 brandProvider 的 LOGO 取色主题注入；UIArc 的 Accent 槽位只保留中性骨架。
		appearance:      kit.NewAppearance(false, kit.Neutral),
		screen:          ui.NewSignal(int(screenHome)),
		mode:            ui.NewSignal(modeLAN),
		addr:            ui.NewSignal(ada.DefaultAddr),
		relayAddr:       ui.NewSignal(""),
		room:            ui.NewSignal(""),
		token:           ui.NewSignal(""),
		status:          ui.NewSignal(statusDisconnected),
		statusText:      ui.NewSignal("未连接"),
		errText:         ui.NewSignal(""),
		serverInfo:      ui.NewSignal(""),
		caps:            ui.NewSignal[*capsInfo](nil),
		capsTab:         ui.NewSignal(0),
		capToolSearch:   ui.NewSignal(""),
		capPluginSearch: ui.NewSignal(""),
		sessions:        ui.NewSignalFunc[[]control.SessionInfo](nil, nil),
		clientBots:      ui.NewSignalFunc[[]control.ClientBotInfo](nil, nil),
		collapsedBots:   ui.NewSignalFunc(map[int]bool{}, nil),
		search:          ui.NewSignal(""),
		activeSession:   ui.NewSignal(""),
		currentChat:     ui.NewSignal[*chatState](nil),
		chats:           map[string]*chatState{},
		permissions:     ui.NewSignalFunc[[]*permissionPrompt](nil, nil),
		asks:            ui.NewSignalFunc[[]*askPrompt](nil, nil),
		clock:           ui.NewSignal(time.Now().Unix()),
		appActive:       ui.NewSignal(true),
		confirmAction:   ui.NewSignal(confirmRequest{}),
		drafts:          map[string]string{},
		preview:         ui.NewSignal[*toolImage](nil),
		previewOpen:     ui.NewSignal(false),
		previewScale:    ui.NewSignal[float32](previewMinScale),
		previewOffset:   ui.NewSignal(ui.Point{}),
		previewSaving:   ui.NewSignal(false),
		roomRevealed:    ui.NewSignalFunc(map[string]bool{}, nil),
		// 默认视为已看过：只有 loadConfig 确认是首次打开（无保存配置）
		// 时才放出引导/提示，老用户升级不被打扰，测试也不受影响。
		guideSeen:         ui.NewSignal(true),
		hintSeen:          ui.NewSignal(true),
		copiedCmd:         ui.NewSignal(false),
		themeMode:         ui.NewSignal(themeSystem),
		creatingBot:       ui.NewSignal(0),
		createPanelBot:    ui.NewSignal(0),
		overviewBot:       ui.NewSignal(0),
		overview:          ui.NewSignal[*control.OverviewReply](nil),
		overviewBusy:      ui.NewSignal(false),
		overviewErr:       ui.NewSignal(""),
		overviewStale:     ui.NewSignal(false),
		refreshing:        ui.NewSignal(false),
		saving:            ui.NewSignal(false),
		sessionMenu:       ui.NewSignal(""),
		unread:            ui.NewSignalFunc(map[string]bool{}, nil),
		outbox:            ui.NewSignalFunc[[]queuedMessage](nil, nil),
		sessionLimits:     ui.NewSignalFunc(map[int]int{}, nil),
		capToolLimit:      ui.NewSignal(capsPageSize),
		capPluginLimit:    ui.NewSignal(capsPageSize),
		lastToast:         ui.NewSignal(""),
		residentOn:        ui.NewSignal(false),
		dictating:         ui.NewSignal(false),
		speechMode:        ui.NewSignal(speechIdle),
		speechMsg:         ui.NewSignal[*chatMessage](nil),
		speechGuideReason: ui.NewSignal(""),
		ttsProvider:       ui.NewSignal(tts.DefaultTTSProvider),
		ttsKey:            ui.NewSignal(""),
		ttsBaseURL:        ui.NewSignal(""),
		ttsVoice:          ui.NewSignal(""),
		ttsModelName:      ui.NewSignal(""),
		ttsSecretID:       ui.NewSignal(""),
		ttsSecretKey:      ui.NewSignal(""),
		ttsRegion:         ui.NewSignal("ap-guangzhou"),
		ttsProfiles:       map[string]tts.Config{},
		drawerOpen:        ui.NewSignal(false),
		bots:              ui.NewSignalFunc[[]botProfile]([]botProfile{defaultBotProfile()}, nil),
		activeBot:         ui.NewSignal(defaultBotID),
		botEditorOpen:     ui.NewSignal(false),
		botDeleteArmed:    ui.NewSignal(false),
		botName:           ui.NewSignal(""),
		botMode:           ui.NewSignal(modeLAN),
		botAddr:           ui.NewSignal(""),
		botRelayAddr:      ui.NewSignal(""),
		botRoom:           ui.NewSignal(""),
		botToken:          ui.NewSignal(""),
		botGroup:          ui.NewSignal(""),
		botErr:            ui.NewSignal(""),
	}
	// filtered 是「会话列表 + 搜索关键词」的派生结果；Home 用 For 订阅它。
	// 关键词同时匹配会话标题/id 与所属机器人名：搜机器人名能看到它名下
	// 全部会话，不必先记住会话标题。
	a.filtered = ui.NewMemoFunc(func() []control.SessionInfo {
		list := a.sessions.Get()
		q := strings.ToLower(strings.TrimSpace(a.search.Get()))
		if q == "" {
			return list
		}
		botNames := map[int]string{}
		for _, b := range a.clientBots.Get() {
			botNames[b.ID] = strings.ToLower(strings.TrimSpace(b.Name))
		}
		out := make([]control.SessionInfo, 0, len(list))
		for _, s := range list {
			if strings.Contains(strings.ToLower(s.Title), q) || strings.Contains(strings.ToLower(s.ID), q) ||
				strings.Contains(botNames[s.BotID], q) {
				out = append(out, s)
			}
		}
		return out
	}, nil)
	// directory 是「客户端列表」派生出的抽屉展示行（分组分组标题 + 客户端行）。
	a.directory = ui.NewMemoFunc(func() []dirRow {
		return buildDirRows(a.bots.Get())
	}, nil)
	return a
}

func (a *app) setPost(fn func(func())) {
	a.postMu.Lock()
	a.post = fn
	a.postMu.Unlock()
}

// postRun 把 fn 投递到 UI 线程；测试/未建窗口时直接执行。
func (a *app) postRun(fn func()) {
	a.postMu.RLock()
	p := a.post
	a.postMu.RUnlock()
	if p != nil {
		p(fn)
		return
	}
	fn()
}

// enableResident 申请后台常驻；Android 每次回前台都重新下发 start，刷新被系统回收的前台服务。
func (a *app) enableResident() {
	if a == nil || a.resident == nil {
		return
	}
	a.resident.Enable()
	if !a.residentOn.Peek() {
		a.residentOn.Set(true)
	}
}

// disableResident 释放后台常驻，仅在手动断开或有限的局域网重试耗尽后调用。
func (a *app) disableResident() {
	if a == nil || a.resident == nil {
		return
	}
	a.resident.Disable()
	if a.residentOn.Peek() {
		a.residentOn.Set(false)
	}
}

// onForeground 在应用回到前台时调用；系统可能回收过后台服务，因此需要重新申请。
func (a *app) onForeground() {
	a.appActive.Set(true)
	// 回到前台正看着聊天页，该会话的未读点即视为已读。
	if a.screen.Peek() == int(screenChat) {
		if st := a.currentChat.Peek(); st != nil {
			a.setUnread(st.sessionID, false)
		}
	}
	if a.residentOn.Peek() {
		a.enableResident()
	}
}

// onBackground 在应用退到后台时调用；此后到达的待审批/提问改走系统通知提醒。
func (a *app) onBackground() {
	a.appActive.Set(false)
	// 退后台立即停听写，不在后台占麦克风；已识别的 partial 留在草稿里。
	a.stopDictation()
	// 退后台前把草稿落盘，进程被系统回收也不丢。
	a.flushDrafts()
}

// startClock 启动秒级时钟（只启动一次）：仅在有待审批/待回答时更新信号，
// 驱动倒计时文案重绘；无待处理事项时不产生无谓重绘。
func (a *app) startClock() {
	a.clockOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for range ticker.C {
				// 无窗口运行器时不在后台 ticker 线程读 UI 信号，避免测试间串扰。
				a.postMu.RLock()
				hasRunner := a.post != nil
				a.postMu.RUnlock()
				if !hasRunner {
					continue
				}
				a.postRun(func() {
					if len(a.permissions.Peek())+len(a.asks.Peek()) > 0 {
						a.clock.Set(time.Now().Unix())
					}
				})
			}
		}()
	})
}

// overlayDepth 是当前打开的覆盖层数量。设计原则：任意流程弹窗深度 ≤1。
// 客户端编辑与删除确认已改为抽屉内原地视图/内联展开，不再算覆盖层；
// 只剩抽屉与图片预览两个覆盖层，且打开其一必须关闭另一个。
func (a *app) overlayDepth() int {
	n := 0
	if a.drawerOpen.Peek() {
		n++
	}
	if a.previewOpen.Peek() {
		n++
	}
	return n
}

// ---- 配置 ----

type mobileConfig struct {
	Mode      string       `json:"mode,omitempty"` // lan（默认）/ relay
	Addr      string       `json:"addr"`
	RelayAddr string       `json:"relayAddr,omitempty"`
	Room      string       `json:"room,omitempty"`
	Token     string       `json:"token,omitempty"`
	Dark      bool         `json:"dark,omitempty"`  // 旧字段：实际是否深色，供旧版本读取
	Theme     string       `json:"theme,omitempty"` // system/light/dark 外观三态
	Bots      []botProfile `json:"bots,omitempty"`
	ActiveBot string       `json:"activeBot,omitempty"`
	// Drafts 是各会话未发送草稿，键为 draftKey(客户端id, 会话id)。
	Drafts map[string]string `json:"drafts,omitempty"`
	// Unread 是未读会话键集合（draftKey 形式）；Outbox 是离线待发送队列。
	Unread []string        `json:"unread,omitempty"`
	Outbox []queuedMessage `json:"outbox,omitempty"`
	// GuideSeen/HintSeen 是首次引导与隐藏入口提示是否已看过；指针区分
	// 旧配置没有该字段（老用户视为已看过）与新配置明确记为未看过。
	GuideSeen *bool `json:"guideSeen,omitempty"`
	HintSeen  *bool `json:"hintSeen,omitempty"`
	// TTSProfiles 按引擎保存在线朗读设置（键为 edge/deepseek/stepfun/tencent/openai）。
	TTSProfiles map[string]tts.Config `json:"ttsProfiles,omitempty"`
	TTSProvider string                `json:"ttsProvider,omitempty"`
}

func (a *app) configPath() string {
	if a.configFile != "" {
		return a.configFile
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "mobile.json")
}

// loadConfig 读取本机保存的连接配置；返回是否已有保存配置（用于启动自动连接）。
func (a *app) loadConfig() bool {
	path := a.configPath()
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		// 没有保存配置 = 首次打开：放出一步式引导与隐藏入口提示。
		a.guideSeen.Set(false)
		a.hintSeen.Set(false)
		return false
	}
	var cfg mobileConfig
	if json.Unmarshal(raw, &cfg) != nil {
		a.guideSeen.Set(false)
		a.hintSeen.Set(false)
		return false
	}
	a.loadTTSProfiles(cfg.TTSProfiles, cfg.TTSProvider)
	// 旧配置没有引导字段：已在用的人不打扰（引导按是否已有完整连接
	// 配置判定，隐藏入口提示直接视为已看过）。
	if cfg.GuideSeen != nil {
		a.guideSeen.Set(*cfg.GuideSeen)
	}
	if cfg.HintSeen != nil {
		a.hintSeen.Set(*cfg.HintSeen)
	}
	// 外观三态：有 theme 字段按它恢复；旧配置只有 dark 布尔，
	// 保持原有浅/深选择不被新默认「跟随系统」悄悄改变。
	if mode, ok := parseThemeMode(cfg.Theme); ok {
		a.themeMode.Set(mode)
		if mode == themeDark {
			a.appearance.Dark.Set(true)
		} else if mode == themeLight {
			a.appearance.Dark.Set(false)
		}
	} else if cfg.Dark {
		a.themeMode.Set(themeDark)
		a.appearance.Dark.Set(true)
	} else {
		a.themeMode.Set(themeLight)
		a.appearance.Dark.Set(false)
	}
	unread := map[string]bool{}
	for _, k := range cfg.Unread {
		if strings.TrimSpace(k) != "" {
			unread[k] = true
		}
	}
	a.unread.Set(unread)
	outbox := make([]queuedMessage, 0, len(cfg.Outbox))
	for _, q := range cfg.Outbox {
		if q.ID != "" && q.SessionID != "" && strings.TrimSpace(q.Text) != "" {
			outbox = append(outbox, q)
		}
	}
	a.outbox.Set(outbox)
	a.drafts = map[string]string{}
	for k, v := range cfg.Drafts {
		if strings.TrimSpace(v) != "" {
			a.drafts[k] = v
		}
	}
	// 新配置带客户端目录；旧配置只有单条连接，迁移成一个默认客户端。
	if len(cfg.Bots) > 0 {
		if cfg.GuideSeen == nil {
			a.guideSeen.Set(true)
		}
		list := normalizeProfiles(cfg.Bots)
		a.bots.Set(list)
		active := strings.TrimSpace(cfg.ActiveBot)
		if _, ok := findProfileIn(list, active); !ok {
			active = list[0].ID
		}
		a.activeBot.Set(active)
		p, _ := findProfileIn(list, active)
		a.applyProfile(p)
		return profileComplete(p)
	}
	p := defaultBotProfile()
	if cfg.GuideSeen == nil {
		// 旧单连接配置：填过地址/房间说明已走过连接流程，不再引导。
		a.guideSeen.Set(strings.TrimSpace(cfg.Addr) != "" || strings.TrimSpace(cfg.Room) != "")
	}
	p.Mode = profileModeName(cfg.Mode)
	p.Addr = strings.TrimSpace(cfg.Addr)
	p.RelayAddr = strings.TrimSpace(cfg.RelayAddr)
	p.Room = strings.TrimSpace(cfg.Room)
	p.Token = cfg.Token
	list := []botProfile{p}
	a.bots.Set(list)
	a.activeBot.Set(p.ID)
	a.applyProfile(p)
	return profileComplete(p)
}

func (a *app) saveConfig() {
	path := a.configPath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	// 把当前表单里的连接字段写回当前客户端，再整体保存（同时保留旧字段便于旧版本读取）。
	a.syncActiveFields()
	mode := modeNameLAN
	if a.mode.Peek() == modeRelay {
		mode = modeNameRelay
	}
	guideSeen, hintSeen := a.guideSeen.Peek(), a.hintSeen.Peek()
	cfg := mobileConfig{
		TTSProfiles: a.snapshotTTSProfiles(),
		TTSProvider: a.ttsProvider.Peek(),
		GuideSeen:   &guideSeen,
		HintSeen:    &hintSeen,
		Mode:        mode,
		Addr:        strings.TrimSpace(a.addr.Peek()),
		RelayAddr:   strings.TrimSpace(a.relayAddr.Peek()),
		Room:        strings.TrimSpace(a.room.Peek()),
		Token:       a.token.Peek(),
		Dark:        a.appearance.Dark.Peek(),
		Theme:       themeModeName(a.themeMode.Peek()),
		Bots:        append([]botProfile(nil), a.bots.Peek()...),
		ActiveBot:   a.activeBot.Peek(),
	}
	for k, v := range a.unread.Peek() {
		if v {
			cfg.Unread = append(cfg.Unread, k)
		}
	}
	sort.Strings(cfg.Unread)
	if len(a.outbox.Peek()) > 0 {
		cfg.Outbox = append([]queuedMessage(nil), a.outbox.Peek()...)
	}
	if len(a.drafts) > 0 {
		cfg.Drafts = make(map[string]string, len(a.drafts))
		for k, v := range a.drafts {
			cfg.Drafts[k] = v
		}
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, append(raw, '\n'), 0o600)
}

// ---- 草稿持久化 ----

// draftKey 把草稿按客户端隔离：不同客户端可能出现相同会话 id。
func draftKey(botID, sessionID string) string { return botID + "/" + sessionID }

// persistDraft 把某会话当前草稿记入落盘表并防抖写文件（输入时每键触发，
// 500ms 内合并成一次写）。空草稿从表里删除，发送后不会复活。
func (a *app) persistDraft(st *chatState) {
	if st == nil {
		return
	}
	a.recordDraft(st)
	if a.draftSaveTimer != nil {
		a.draftSaveTimer.Stop()
	}
	// 仅在已挂载窗口运行器（有 post 可回到 UI 线程）时走后台防抖保存；
	// 测试/无窗口内联环境由 flushDrafts 显式落盘，避免定时器在测试结束后跨测试并发读写状态。
	a.postMu.RLock()
	hasRunner := a.post != nil
	a.postMu.RUnlock()
	if !hasRunner {
		return
	}
	a.draftSaveTimer = time.AfterFunc(500*time.Millisecond, func() {
		a.postRun(a.saveConfig)
	})
}

func (a *app) recordDraft(st *chatState) {
	key := draftKey(a.activeBot.Peek(), st.sessionID)
	if strings.TrimSpace(st.draft.Peek()) == "" {
		delete(a.drafts, key)
		return
	}
	a.drafts[key] = st.draft.Peek()
}

// flushDrafts 立即把全部缓存会话的草稿落盘。切换/删除客户端前必须在
// activeBot 变化之前调用，否则草稿会被记到新客户端名下。
func (a *app) flushDrafts() {
	for _, st := range a.chats {
		a.recordDraft(st)
	}
	if a.draftSaveTimer != nil {
		a.draftSaveTimer.Stop()
	}
	a.saveConfig()
}

// draftCount 是当前有未发送草稿的会话数（内联确认的触发条件之一）。
func (a *app) draftCount() int {
	n := 0
	for _, st := range a.chats {
		if strings.TrimSpace(st.draft.Peek()) != "" {
			n++
		}
	}
	return n
}

// ---- 破坏性操作的内联确认 ----

// confirmKind 是需要内联确认的操作类型。
type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmSwitchBot
	confirmDisconnect
	confirmSaveActiveBot // 编辑当前客户端保存后重连
	confirmSaveConnect   // 「我的」页保存并连接（会先断开）
)

// confirmRequest 是一次等待内联确认的操作；botID 仅切换客户端时用。
type confirmRequest struct {
	kind  confirmKind
	botID string
}

// needsInlineConfirm 表示当前有会被断开/切换影响的事项：待审批、待回答
// 提问或未发送草稿。没有时所有操作保持一键直达，不打扰。
func (a *app) needsInlineConfirm() bool {
	return a.pendingCount() > 0 || a.draftCount() > 0
}

// confirmText 说明确认后会发生什么：待审批会被取消，草稿已保存可恢复。
func (a *app) confirmText(req confirmRequest) string {
	var parts []string
	if n := a.pendingCount(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d 项待确认会被取消", n))
	}
	if n := a.draftCount(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d 个会话的草稿已保存，回来可继续", n))
	}
	detail := strings.Join(parts, "；")
	switch req.kind {
	case confirmSwitchBot:
		return "切换到「" + a.botNameByID(req.botID, "该客户端") + "」？" + detail + "。"
	case confirmDisconnect:
		return "断开当前连接？" + detail + "。"
	case confirmSaveActiveBot:
		return "保存后将断开并按新配置重连。" + detail + "。"
	case confirmSaveConnect:
		return "保存并重新连接？" + detail + "。"
	}
	return detail
}

func confirmButtonLabel(kind confirmKind) string {
	switch kind {
	case confirmSwitchBot:
		return "继续切换"
	case confirmDisconnect:
		return "确认断开"
	case confirmSaveActiveBot:
		return "保存并重连"
	case confirmSaveConnect:
		return "保存并连接"
	}
	return "确认"
}

// cancelPendingAction 收起内联确认条，不执行操作。
func (a *app) cancelPendingAction() { a.confirmAction.Set(confirmRequest{}) }

// confirmPendingAction 执行内联确认条上的操作。
func (a *app) confirmPendingAction() {
	req := a.confirmAction.Peek()
	a.confirmAction.Set(confirmRequest{})
	switch req.kind {
	case confirmSwitchBot:
		a.forceSwitchBot(req.botID)
	case confirmDisconnect:
		a.disconnect()
	case confirmSaveActiveBot:
		a.doSaveBotDraft()
	case confirmSaveConnect:
		a.doSaveAndConnect()
	}
}

// requestDisconnect 是界面上的断开入口：有待处理事项时先内联确认。
func (a *app) requestDisconnect() {
	if a.needsInlineConfirm() {
		a.confirmAction.Set(confirmRequest{kind: confirmDisconnect})
		return
	}
	a.disconnect()
}

// ---- 连接 ----

func (a *app) connect() { a.connectInternal(0) }

// connectInternal 连接 agent；attempt > 0 表示第 attempt 次自动重连。
func (a *app) connectInternal(attempt int) {
	if a.status.Peek() == statusConnecting || a.status.Peek() == statusConnected {
		return
	}
	cfg := connectConfig{
		Mode:      modeNameLAN,
		Addr:      strings.TrimSpace(a.addr.Peek()),
		RelayAddr: strings.TrimSpace(a.relayAddr.Peek()),
		Room:      strings.TrimSpace(a.room.Peek()),
		Token:     a.token.Peek(),
	}
	if a.mode.Peek() == modeRelay {
		cfg.Mode = modeNameRelay
		switch {
		case cfg.RelayAddr == "":
			a.errText.Set("请先在「我的」里填写中继地址")
			a.screen.Set(int(screenMe))
			return
		case cfg.Room == "":
			a.errText.Set("请先在「我的」里填写房间号")
			a.screen.Set(int(screenMe))
			return
		}
	} else if cfg.Addr == "" {
		a.errText.Set("请先在「我的」里填写服务器地址")
		a.screen.Set(int(screenMe))
		return
	}
	factory := a.factory
	if factory == nil {
		factory = dialReal
	}
	// 中继要持续保持房间在线：从首次拨号起就持有后台常驻，断线/房间暂无电脑端时也不释放。
	if cfg.Mode == modeNameRelay {
		a.enableResident()
	}
	a.mu.Lock()
	a.manualClosed = false
	a.connectSeq++
	seq := a.connectSeq
	a.mu.Unlock()
	a.status.Set(statusConnecting)
	if attempt > 0 {
		if cfg.Mode == modeNameRelay {
			a.statusText.Set(fmt.Sprintf("中继自动重连中（第 %d 次）…", attempt))
		} else {
			a.statusText.Set(fmt.Sprintf("自动重连中（%d/%d）…", attempt, maxReconnectAttempts))
		}
	} else {
		a.statusText.Set("正在连接…")
	}
	a.errText.Set("")
	go func() {
		tr, hello, err := factory(cfg, func(u control.Update) {
			a.postRun(func() {
				a.mu.Lock()
				stale := a.connectSeq != seq
				a.mu.Unlock()
				if stale {
					return
				}
				a.onUpdate(u)
			})
		})
		a.postRun(func() {
			a.mu.Lock()
			stale := a.connectSeq != seq
			a.mu.Unlock()
			if stale {
				if tr != nil {
					_ = tr.Close()
				}
				return
			}
			if err != nil {
				a.status.Set(statusDisconnected)
				a.statusText.Set("未连接")
				if cfg.Mode == modeNameRelay {
					detail := ada.ErrorText(err)
					if attempt == 0 {
						a.errText.Set("中继连接失败: " + detail + "；将自动重试")
						a.enableResident()
						a.scheduleReconnect(1)
					} else {
						a.errText.Set(fmt.Sprintf("中继自动重连失败（第 %d 次）: %s；稍后继续重试", attempt, detail))
						a.scheduleReconnect(attempt + 1)
					}
					return
				}
				if attempt > 0 {
					a.errText.Set(fmt.Sprintf("自动重连失败（%d/%d）: %s", attempt, maxReconnectAttempts, ada.ErrorText(err)))
					if attempt < maxReconnectAttempts {
						a.scheduleReconnect(attempt + 1)
					} else {
						a.disableResident()
					}
				} else {
					a.errText.Set("连接失败: " + ada.ErrorText(err))
				}
				return
			}
			tr.Handle(control.MethodSessionPermission, a.handlePermission)
			tr.Handle(client.MethodAsk, a.handleAsk)
			go func() {
				<-tr.Done()
				a.postRun(func() { a.onTransportClosed(tr) })
			}()
			a.mu.Lock()
			a.tr = tr
			a.mu.Unlock()
			a.status.Set(statusConnected)
			a.statusText.Set("已连接")
			a.errText.Set("")
			a.applyHello(hello)
			// 已成功连上，首次引导使命完成，不再出现。
			a.guideSeen.Set(true)
			a.saveConfig()
			a.refreshSessions()
			a.resyncChats(tr)
			a.enableResident()
			// 连上后自动发送离线队列（按序，一条一轮）。
			a.flushOutbox()
		})
	}()
}

// manualClosedLocked 读取手动断开标志（供断线收尾判断是否需要再调度重连）。
func (a *app) manualClosedLocked() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.manualClosed
}

// resyncChats 在连接（重连）成功后，把断线期间丢过实时帧的缓存会话重新拉一遍历史。
// 中继在手机离线时直接丢弃电脑端下行帧，仅靠实时推送会漏工具结果/正文甚至 turn/end；
// 重新 LoadSession 后 applyHistory 会按服务端真实进度恢复「运行中」或「已完成」。
func (a *app) resyncChats(tr transport) {
	cur := a.currentChat.Peek()
	for _, st := range a.chats {
		if st == cur || st.streaming.Peek() || st.hasInterrupted() {
			a.loadChatHistory(tr, st)
		}
	}
}

// interruptChats 在连接断开时收尾所有仍处在生成态的会话：桌面端驱动的
// 轮次在断线后再也不会收到 turn/end，这里把它们标成已中断并清除 streaming，
// 否则重新打开该会话仍会停在「正在回复…」/「思考中…」。
func (a *app) interruptChats() {
	for _, st := range a.chats {
		st.interruptIncomplete()
	}
}

func (a *app) disconnect() {
	a.confirmAction.Set(confirmRequest{})
	a.mu.Lock()
	tr := a.tr
	a.tr = nil
	a.manualClosed = true
	a.connectSeq++
	a.mu.Unlock()
	if tr != nil {
		_ = tr.Close()
	}
	a.status.Set(statusDisconnected)
	a.statusText.Set("未连接")
	a.serverInfo.Set("")
	a.caps.Set(nil)
	a.sessions.Set(nil)
	a.clientBots.Set(nil)
	a.search.Set("")
	a.errText.Set("")
	a.cancelAllPermissions()
	a.cancelAllAsks()
	a.interruptChats()
	a.outboxSending = false
	a.disableResident()
}

// currentTransport 返回当前可用传输。
func (a *app) currentTransport() transport {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tr
}

// onTransportClosed 是传输意外断开（服务端退出/网络中断）的统一收尾：清状态并自动重连。
func (a *app) onTransportClosed(tr transport) {
	a.mu.Lock()
	same := a.tr == tr
	if same {
		a.tr = nil
	}
	manual := a.manualClosed
	a.mu.Unlock()
	if !same {
		return // 主动断开/重连替换掉的旧连接
	}
	a.status.Set(statusDisconnected)
	a.statusText.Set("未连接")
	a.serverInfo.Set("")
	a.caps.Set(nil)
	a.cancelAllPermissions()
	a.cancelAllAsks()
	a.interruptChats()
	a.outboxSending = false
	if manual {
		return
	}
	if a.mode.Peek() == modeRelay {
		a.errText.Set("中继连接已断开，正在自动重连…")
	} else {
		a.errText.Set("连接已断开，正在自动重连…")
	}
	a.scheduleReconnect(1)
}

// scheduleReconnect 在延迟后尝试第 attempt 次自动重连；手动断开/已连上时取消。
func (a *app) scheduleReconnect(attempt int) {
	relayMode := a.mode.Peek() == modeRelay
	if !relayMode && attempt > maxReconnectAttempts {
		a.errText.Set("连接已断开，请检查网络后手动重连")
		a.disableResident()
		return
	}
	delay := reconnectDelay(attempt)
	if relayMode && delay > relayReconnectCap {
		delay = relayReconnectCap
	}
	time.AfterFunc(delay, func() {
		a.postRun(func() {
			a.mu.Lock()
			manual, has := a.manualClosed, a.tr != nil
			a.mu.Unlock()
			if manual || has || a.status.Peek() != statusDisconnected {
				return
			}
			a.connectInternal(attempt)
		})
	})
}

// saveAndConnect 是「我的」页入口：已连接且有待处理事项时先内联确认，
// 因为它会先断开当前连接。
func (a *app) saveAndConnect() {
	if a.saving.Peek() {
		return
	}
	active := a.status.Peek() == statusConnected || a.status.Peek() == statusConnecting
	if active && a.needsInlineConfirm() {
		a.confirmAction.Set(confirmRequest{kind: confirmSaveConnect})
		return
	}
	a.doSaveAndConnect()
}

// doSaveAndConnect 保存配置并（重）连接。saving 进行中态防重复点击，
// 经 postRun 延到下一帧执行，让「保存中…」至少渲染一帧再切换页面。
func (a *app) doSaveAndConnect() {
	if a.saving.Peek() {
		return
	}
	a.saving.Set(true)
	a.postRun(func() {
		a.saveConfig()
		if a.status.Peek() == statusConnected || a.status.Peek() == statusConnecting {
			a.disconnect()
		}
		a.saving.Set(false)
		a.screen.Set(int(screenHome))
		a.toast("配置已保存")
		a.connect()
	})
}

// botCollapsed 表示首页里该机器人的会话列表是否收起；搜索关键词非空时强制展开，
// 免得收起状态下搜到了会话却看不见。
func (a *app) botCollapsed(botID int) bool {
	if strings.TrimSpace(a.search.Get()) != "" {
		return false
	}
	return a.collapsedBots.Get()[botID]
}

// toggleBotSessions 收起或展开某个机器人的会话列表。map 每次写入新副本，
// 让响应式信号能感知变化。
func (a *app) toggleBotSessions(botID int) {
	cur := a.collapsedBots.Get()
	next := make(map[int]bool, len(cur)+1)
	for id, collapsed := range cur {
		next[id] = collapsed
	}
	if next[botID] {
		delete(next, botID)
	} else {
		next[botID] = true
	}
	a.collapsedBots.Set(next)
}

// ---- 会话 ----

func sessionWhen(s control.SessionInfo) time.Time {
	if !s.UpdatedAt.IsZero() {
		return s.UpdatedAt
	}
	return s.CreatedAt
}

func formatWhen(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	loc := t.Local()
	now := time.Now()
	if loc.Year() == now.Year() && loc.YearDay() == now.YearDay() {
		return loc.Format("15:04")
	}
	if loc.Year() == now.Year() {
		return loc.Format("1月2日")
	}
	return loc.Format("2006-1-2")
}

// refreshSessionsManual 是用户手动刷新（按钮/下拉）：完成后给轻量 toast。
func (a *app) refreshSessionsManual() {
	a.refreshToast = true
	a.refreshSessions()
}

// refreshSessions 拉取机器人与会话目录。进行中重复调用直接合并（防重复点击，
// 下拉刷新与按钮共用 refreshing 信号）；手动刷新完成时 toast 提示。
func (a *app) refreshSessions() {
	tr := a.currentTransport()
	if tr == nil {
		a.refreshing.Set(false)
		a.refreshToast = false
		return
	}
	if a.refreshBusy {
		return
	}
	a.refreshBusy = true
	a.refreshing.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		bots, botErr := tr.ListBots(ctx)
		list, err := tr.ListSessions(ctx)
		a.postRun(func() {
			a.refreshBusy = false
			a.refreshing.Set(false)
			toast := a.refreshToast
			a.refreshToast = false
			if a.currentTransport() != tr {
				return
			}
			if botErr != nil {
				a.errText.Set("读取客户端机器人失败: " + ada.ErrorText(botErr))
				return
			}
			if err != nil {
				a.errText.Set("读取会话失败: " + ada.ErrorText(err))
				return
			}
			a.clientBots.Set(bots)
			if len(bots) == 1 {
				for i := range list {
					if list[i].BotID == 0 {
						list[i].BotID = bots[0].ID
					}
				}
			}
			sort.SliceStable(list, sessionLess(list))
			a.sessions.Set(list)
			if toast {
				a.toast("已刷新会话列表")
			}
		})
	}()
}

// sessionLess 是会话目录排序:同机器人主会话永远在旁聊前,其余按更新倒序。
func sessionLess(list []control.SessionInfo) func(i, j int) bool {
	return func(i, j int) bool {
		if list[i].BotID == list[j].BotID {
			mi, mj := list[i].Kind == "main", list[j].Kind == "main"
			if mi != mj {
				return mi
			}
		}
		return sessionWhen(list[i]).After(sessionWhen(list[j]))
	}
}

// upsertSessionInfo 把桌面端 session/created 通知的会话插入/更新目录，
// 按更新时间倒序与 refreshSessions 的排序保持一致；已在目录里只更新元数据。
func (a *app) upsertSessionInfo(info control.SessionInfo) {
	if info.ID == "" {
		return
	}
	list := append([]control.SessionInfo(nil), a.sessions.Peek()...)
	found := false
	for i := range list {
		if list[i].ID == info.ID {
			if info.Title != "" {
				list[i].Title = info.Title
			}
			if !info.UpdatedAt.IsZero() {
				list[i].UpdatedAt = info.UpdatedAt
			}
			if info.BotID != 0 {
				list[i].BotID = info.BotID
			}
			if info.Kind != "" {
				list[i].Kind = info.Kind
			}
			if info.ExecMode != "" {
				list[i].ExecMode = info.ExecMode
			}
			found = true
			break
		}
	}
	if !found {
		list = append(list, info)
	}
	sort.SliceStable(list, sessionLess(list))
	a.sessions.Set(list)
}

// execModeLabel 是对话模式的中文名（批 F 选模式面板与新建 toast 共用）。
func execModeLabel(mode string) string {
	switch control.NormalizeExecMode(mode) {
	case control.ExecModeRobot:
		return "机器人模式"
	case control.ExecModeAgent:
		return "AGENT 模式"
	}
	return ""
}

// createKindLabel 明示这次新建落成什么会话：机器人还没有主会话时
// 新建即主会话，否则旁聊（与桌面 assignNewSessionKind 同口径，
// 移动端按已下发的目录 kind 判断；目录过期时以创建回包为准）。
func (a *app) createKindLabel(botID int) string {
	for _, item := range a.sessions.Peek() {
		if item.BotID == botID && item.Kind == "main" {
			return "新建旁聊"
		}
	}
	return "新建主会话"
}

// toggleCreatePanel 展开/收起某机器人的选模式新建面板（页内展开，
// 不弹窗）；创建前明示定性固定，用户点模式即创建。
func (a *app) toggleCreatePanel(botID int) {
	if a.createPanelBot.Peek() == botID {
		a.createPanelBot.Set(0)
		return
	}
	a.createPanelBot.Set(botID)
}

// toggleOverview 展开/收起某机器人的只读总览面板（批 F）：展开时
// 拉一次 client.overview（收件箱/恢复/记忆只读投影）；只读口径
// 由桌面 Note 明示，手机不标记已读、不改记忆、不发起恢复。
func (a *app) toggleOverview(botID int) {
	if a.overviewBot.Peek() == botID {
		a.overviewBot.Set(0)
		a.overviewGen++ // 作废在飞行的拉取,迟到回包不复活面板状态
		a.overviewBusy.Set(false)
		return
	}
	a.overviewBot.Set(botID)
	a.createPanelBot.Set(0)
	// 已有同机器人上次总览时先明示陈旧再刷新,不冒充最新。
	if ov := a.overview.Peek(); ov != nil && ov.BotID == botID {
		a.overviewStale.Set(true)
	} else {
		a.overviewStale.Set(false)
	}
	tr := a.currentTransport()
	if tr == nil {
		// 断连切机器人:作废在飞行的旧拉取并清 busy,否则旧
		// 回包被世代/机器人校验挡掉后没人清 spinner,永久转圈
		// (赵云复核残余批5)。
		a.overviewGen++
		a.overviewBusy.Set(false)
		a.overviewErr.Set("尚未连接 ada")
		return
	}
	a.overviewGen++
	gen := a.overviewGen
	a.overviewBusy.Set(true)
	a.overviewErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		rep, err := tr.Overview(ctx, botID)
		a.postRun(func() {
			// 只有最新一次拉取能清 busy/落结果:切机器人后旧回包
			// 迟到不误清新拉取的 busy,也不串面板(评审低 13)。
			if gen != a.overviewGen || a.overviewBot.Peek() != botID {
				return
			}
			a.overviewBusy.Set(false)
			if err != nil {
				a.overviewErr.Set("总览加载失败: " + ada.ErrorText(err) +
					"（桌面需更新到带只读总览的版本）")
				if ov := a.overview.Peek(); ov != nil && ov.BotID == botID {
					a.overviewStale.Set(true)
				}
				return
			}
			cp := rep
			a.overview.Set(&cp)
			a.overviewStale.Set(false)
		})
	}()
}

// newSession 在客户端下指定的机器人里按选定模式新建会话（批 F：
// mode 创建即定性固定）；会话 id 已由客户端带上机器人前缀。
// 进行中防重复点击：同一时刻只建一个，按钮显示 spinner。
func (a *app) newSession(botID int, mode string) {
	if a.creatingBot.Peek() != 0 {
		return
	}
	tr := a.currentTransport()
	if tr == nil {
		a.errText.Set("尚未连接 ada")
		return
	}
	if botID <= 0 {
		a.errText.Set("请选择一个机器人")
		return
	}
	a.errText.Set("")
	a.creatingBot.Set(botID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		info, err := tr.CreateSessionMode(ctx, botID, "新对话", "", mode)
		a.postRun(func() {
			a.creatingBot.Set(0)
			if err != nil {
				a.errText.Set("新建会话失败: " + ada.ErrorText(err))
				return
			}
			if info.BotID == 0 {
				info.BotID = botID
			}
			list := append([]control.SessionInfo{info}, a.sessions.Peek()...)
			a.sessions.Set(list)
			st := a.ensureChat(info.ID, info.Title)
			a.openChat(st)
			kindLabel := "旁聊"
			if info.Kind == "main" {
				kindLabel = "主会话"
			}
			toast := "已新建" + kindLabel
			if label := execModeLabel(info.ExecMode); label != "" {
				toast += "（" + label + "，已定性固定）"
			}
			a.toast(toast)
		})
	}()
}

func (a *app) ensureChat(id, title string) *chatState {
	if st, ok := a.chats[id]; ok {
		if title != "" {
			st.title.Set(title)
		}
		if name := a.botTitleFor(id, control.SessionInfo{ID: id}); name != "" {
			st.botName.Set(name)
		}
		return st
	}
	st := newChatState(id, title)
	st.botName.Set(a.botTitleFor(id, control.SessionInfo{ID: id}))
	// 恢复落盘草稿：重启/切换客户端回来后未发送内容还在。
	if d := a.drafts[draftKey(a.activeBot.Peek(), id)]; d != "" {
		st.draft.Set(d)
	}
	a.chats[id] = st
	return st
}

// botTitleFor 按会话 id 或回包里的 SessionInfo 找出所属机器人名；找不到返回空串。
func (a *app) botTitleFor(id string, info control.SessionInfo) string {
	botID := info.BotID
	if botID == 0 {
		for _, item := range a.sessions.Peek() {
			if item.ID == id {
				botID = item.BotID
				break
			}
		}
	}
	if botID == 0 {
		return ""
	}
	for _, b := range a.clientBots.Peek() {
		if b.ID == botID {
			if name := strings.TrimSpace(b.Name); name != "" {
				return name
			}
			return "未命名机器人"
		}
	}
	return ""
}

func (a *app) openChat(st *chatState) {
	// 离开正在听写的会话先停听写，迟到结果不串到新会话草稿。
	if a.dictationChat != st {
		a.stopDictation()
	}
	// 离开正在朗读的会话自动停止朗读。
	if a.speechChat != st {
		a.stopSpeech()
	}
	a.activeSession.Set(st.sessionID)
	a.currentChat.Set(st)
	a.screen.Set(int(screenChat))
	a.sessionMenu.Set("")
	// 打开会话即已读，清掉未读点；离线队列气泡补回展示。
	a.setUnread(st.sessionID, false)
	a.restoreQueuedBubbles(st)
}

// openSession 打开会话：先展示本地缓存避免白屏，随后每次都从服务端同步最新历史。
// 只缓存不刷新会导致再次进入时停在旧内容、只能看到进入后的最新增量。
func (a *app) openSession(id string) {
	info := control.SessionInfo{ID: id}
	for _, s := range a.sessions.Peek() {
		if s.ID == id {
			info = s
			break
		}
	}
	st := a.ensureChat(id, info.Title)
	a.openChat(st)
	if tr := a.currentTransport(); tr != nil {
		a.loadChatHistory(tr, st)
	}
}

// loadChatHistory 拉取会话最新历史并重建消息。加载期间到达的实时事件缓存在 pendingLive，
// 快照应用后按序回放，既不丢实时帧也不把进入前/加载期的消息漏掉。手机本地有 Prompt
// 在跑（promptInFlight）时不拉快照覆盖本地流式状态。
func (a *app) loadChatHistory(tr transport, st *chatState) {
	if st == nil || st.promptInFlight {
		return
	}
	st.loadGen++
	gen := st.loadGen
	st.loading.Set(true)
	st.err.Set("")
	id := st.sessionID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		rep, err := tr.LoadSession(ctx, id)
		a.postRun(func() {
			if st.loadGen != gen {
				return // 已有更新的加载接管
			}
			pending := st.pendingLive
			st.pendingLive = nil
			st.loading.Set(false)
			if a.currentTransport() != tr {
				// 连接已被更新的连接替换：只回放暂存的实时帧，不套旧连接快照。
				for _, u := range pending {
					a.applyLiveToChat(st, u, false)
				}
				return
			}
			if err != nil || st.promptInFlight || (len(rep.Updates) == 0 && len(st.messages.Peek()) > 0) {
				// 已缓存的消息不能被空快照清空；本地轮次在跑时也不覆盖。
				for _, u := range pending {
					a.applyLiveToChat(st, u, false)
				}
				if err != nil && len(st.messages.Peek()) == 0 {
					st.err.Set("加载历史失败: " + ada.ErrorText(err))
				} else if err != nil {
					// 已有缓存内容时刷新失败只轻提示，不用错误条盖住
					// 正在看的历史；内容保留，下次进入会再拉。
					a.toast("历史刷新失败，已保留本地内容")
				}
				return
			}
			if rep.Session.Title != "" {
				st.title.Set(rep.Session.Title)
			}
			if name := a.botTitleFor(id, rep.Session); name != "" {
				st.botName.Set(name)
			}
			st.applyHistory(rep.Updates, rep.Reports)
			a.restoreQueuedBubbles(st)
			st.err.Set("")
			for _, u := range pending {
				a.applyLiveToChat(st, u, false)
			}
		})
	}()
}

// sessionBusy 表示该会话正在流式回复，用于首页「生成中」标记。
func (a *app) sessionBusy(id string) bool {
	if st, ok := a.chats[id]; ok {
		return st.streaming.Get()
	}
	return false
}

// pendingCount 是待确认的权限请求与待回答的提问总数。
func (a *app) pendingCount() int {
	return len(a.permissions.Get()) + len(a.asks.Get())
}

// permissionsFor / asksFor 只返回属于指定会话的请求，避免在会话 B 的页面里误批准会话 A 的操作。
func (a *app) permissionsFor(sessionID string) []*permissionPrompt {
	var out []*permissionPrompt
	for _, p := range a.permissions.Get() {
		if p.req.SessionID == sessionID {
			out = append(out, p)
		}
	}
	return out
}

func (a *app) asksFor(sessionID string) []*askPrompt {
	var out []*askPrompt
	for _, p := range a.asks.Get() {
		if p.sessionID == sessionID {
			out = append(out, p)
		}
	}
	return out
}

func (a *app) pendingCountFor(sessionID string) int {
	return len(a.permissionsFor(sessionID)) + len(a.asksFor(sessionID))
}

// otherPendingCount 统计不属于当前聊天页的待处理项，用于跨会话提醒而非就地展示按钮。
func (a *app) otherPendingCount(sessionID string) int {
	return a.pendingCount() - a.pendingCountFor(sessionID)
}

func (a *app) openOtherPending(sessionID string) {
	for _, p := range a.permissions.Peek() {
		if p.req.SessionID != sessionID {
			a.openSession(p.req.SessionID)
			return
		}
	}
	for _, p := range a.asks.Peek() {
		if p.sessionID != sessionID {
			a.openSession(p.sessionID)
			return
		}
	}
}

// pendingSession 返回第一条待处理的会话 id，用于首页提示卡跳转。
func (a *app) pendingSession() string {
	if list := a.permissions.Get(); len(list) > 0 {
		return list[0].req.SessionID
	}
	if list := a.asks.Get(); len(list) > 0 {
		return list[0].sessionID
	}
	return ""
}

// openPending 跳到有待处理事项的会话（已在当前会话则直接切回聊天页）。
func (a *app) openPending() {
	sid := a.pendingSession()
	if sid == "" {
		return
	}
	if cur := a.currentChat.Peek(); cur != nil && cur.sessionID == sid {
		a.screen.Set(int(screenChat))
		return
	}
	a.openSession(sid)
}

// endpointText 是首页/我的页展示的连接目标摘要。
func (a *app) endpointText() string {
	if a.mode.Get() == modeRelay {
		relay := strings.TrimSpace(a.relayAddr.Get())
		room := strings.TrimSpace(a.room.Get())
		switch {
		case relay == "" && room == "":
			return "中继 · 尚未配置"
		case room == "":
			return "中继 · " + relay
		case relay == "":
			return "中继 · 房间 " + maskedRoom(room, a.roomRevealedFor(a.activeBot.Peek()))
		default:
			return "中继 · " + relay + " · 房间 " + maskedRoom(room, a.roomRevealedFor(a.activeBot.Peek()))
		}
	}
	return "局域网 · " + strings.TrimSpace(a.addr.Get())
}

func (a *app) applyHello(hello control.HelloReply) {
	server := strings.TrimSpace(hello.Server)
	if server == "" {
		server = "ada"
	}
	tools := buildCapTools(hello.Caps)
	plugins := buildCapPlugins(hello.Caps)
	a.serverInfo.Set(fmt.Sprintf("%s · %d 个工具 · %d 个插件", server, len(tools), len(plugins)))
	a.caps.Set(&capsInfo{Tools: tools, Plugins: plugins, Server: server})
}
