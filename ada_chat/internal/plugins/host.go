// Package plugins 是 ada_chat 的插件宿主:把 ada_t 的组件包(插件)嵌进
// 这个窗口的侧栏、输入框、会话头部、设置页签与 MCP 管理弹窗。
//
// 边界:
//   - 插件只声明「槽位 + 组件」,位置/尺寸/主题由本包与 ui 决定;
//   - 插件只能调用 plugin.json 里声明过的 host.* 服务(默认拒绝);
//   - 插件事件名带 plugin.<id>. 前缀,多个插件不会串;
//   - 插件与宿主同进程,安全靠编译期受限表达式 + 能力白名单,不是进程隔离。
package plugins

import (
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

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/backend/embed"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
)

// 宿主注册给插件的槽位。
var slots = []string{
	plugin.SlotSidebarItem,
	plugin.SlotComposerAction,
	plugin.SlotChatHeader,
	plugin.SlotSettingsTab,
	plugin.SlotCommand,
	SlotComposerAboveLeft,
	SlotComposerAboveCenter,
	SlotComposerAboveRight,
	SlotComposerAboveRow,
}

// SlotDialogLayer 是插件自绘模态弹窗的常驻槽位:宿主每帧画一次,
// 组件自己用 <Modal> 开合;没打开时它只是一段零尺寸内容。
// 与 settings.tab 等内联槽位不同,这里的组件画在窗口 overlay 层上。
const SlotDialogLayer = "dialog.layer"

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

// BotMenuEntry 是宿主从插件槽位里读出的一条机器人菜单项。
type BotMenuEntry struct {
	PluginID  string
	Component string
	Label     string
	Order     int
}

// BotInfo 是暴露给插件的机器人摘要。
type BotInfo struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	State     int    `json:"state"`
	Workspace string `json:"workspace"`
	Model     string `json:"model"`
}

// InsertContextInput 是 host.context.insert 的参数：SessionID 为 0 表示当前会话。
// Text 是插进这一轮的正文，Source 是「上下文注入 · source」行显示的来源标签。
type InsertContextInput struct {
	SessionID int    `json:"sessionId"`
	Text      string `json:"text"`
	Source    string `json:"source"`
}

// SessionInfo 是暴露给插件的会话摘要。
type SessionInfo struct {
	ID      int    `json:"id"`
	Title   string `json:"title"`
	Preview string `json:"preview"`
	Unread  int    `json:"unread"`
	BotID   int    `json:"botId"`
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
	// Ask 是队首待答提问;nil 表示没有待答提问。
	Ask *AskForm
	// TodoKey 只用于宿主自己的变化检测,不暴露给插件。
	TodoKey string
	// UsageKey 同上:插件只读 Usage,键留在宿主。
	UsageKey string
}

// Host 持有 ada_t 应用、embed 后端与插件生命周期。
type Host struct {
	app      *app.App
	dispatch func(func())
	embed    *embed.Backend
	adat     *adat.App

	snap atomic.Pointer[Snapshot]

	mu      sync.Mutex
	themeID string
	askID   string
	stopped bool
}

// New 创建插件宿主(尚不装载插件)。dispatch 是宿主用来把改动送回 UI 线程的函数。
func New(a *app.App, dispatch func(func())) (*Host, error) {
	pkg, err := adat.CompileSource("Host.aui", "<template><Column><Text>host</Text></Column></template>")
	if err != nil {
		return nil, fmt.Errorf("编译宿主占位组件: %w", err)
	}
	b := embed.New(embed.Options{OnTree: func() {
		// 插件树更新(含弹窗开合)在 JS loop 上;送回 UI 线程请求重绘,
		// 否则宿主不重画,插件画出来的 Modal 要等下一次输入才可见。
		if dispatch != nil {
			dispatch(func() {})
		}
	}})
	aa, err := adat.NewApp(pkg, adat.AppOptions{
		Backend:     b,
		SlotMode:    true,
		PluginTrust: pluginTrust(),
		// 初始主题必须在 runtime 启动前注入:组件 setup 会捕获 ctx.theme(),
		// 晚到的 SetTheme 只能等下一次渲染,首帧会拿到空令牌(背景/边框失效)。
		Theme: defaultTokens(),
		Logf:  func(f string, args ...any) { log.Printf("[plugin] "+f, args...) },
	})
	if err != nil {
		return nil, fmt.Errorf("创建插件运行时: %w", err)
	}
	h := &Host{app: a, dispatch: dispatch, embed: b, adat: aa}
	allSlots := append(append([]string(nil), slots...), SlotTodoPanel, SlotComposerStats, SlotDialogLayer, SlotBotMenu)
	for _, s := range allSlots {
		if err := aa.RegisterSlot(s); err != nil {
			_ = aa.Stop()
			return nil, fmt.Errorf("注册槽位 %s: %w", s, err)
		}
	}
	h.exposeServices()
	if err := h.loadBuiltinTodo(); err != nil {
		_ = aa.Stop()
		return nil, fmt.Errorf("任务面板插件不可用: %w", err)
	}
	if err := h.loadBuiltinTask(); err != nil {
		_ = aa.Stop()
		return nil, fmt.Errorf("工作区任务插件不可用: %w", err)
	}
	if err := h.loadBuiltinUsage(); err != nil {
		_ = aa.Stop()
		return nil, fmt.Errorf("用量插件不可用: %w", err)
	}
	if err := h.loadBuiltinMCP(); err != nil {
		_ = aa.Stop()
		return nil, fmt.Errorf("MCP 管理插件不可用: %w", err)
	}
	if err := h.loadBuiltinAsk(); err != nil {
		_ = aa.Stop()
		return nil, fmt.Errorf("提问表单插件不可用: %w", err)
	}
	aa.OnPluginEvent(h.onPluginEvent)
	return h, nil
}

// Start 启动 JS 世界(embed.Run 阻塞到 Stop)。
func (h *Host) Start() { go func() { _ = h.adat.Run() }() }

// Stop 停止 JS 世界并回收插件。
func (h *Host) Stop() {
	h.mu.Lock()
	stopped := h.stopped
	h.stopped = true
	h.mu.Unlock()
	if stopped {
		return
	}
	_ = h.adat.Stop()
}

// pluginTrust 从 ADA_CHAT_PLUGIN_KEYS 读取 keyring:{ "keyId": {"public": "<base64>"} }。
// 有 keyring 即要求签名与预编译产物(fail-closed);本地开发不配置即可。
func pluginTrust() adat.PluginTrust {
	path := strings.TrimSpace(os.Getenv("ADA_CHAT_PLUGIN_KEYS"))
	if path == "" {
		return adat.PluginTrust{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("[plugin] 读取 keyring 失败: %v", err)
		return adat.PluginTrust{RequireSignature: true, RequirePrebuilt: true}
	}
	var doc map[string]struct {
		Public string `json:"public"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		log.Printf("[plugin] keyring 解析失败: %v", err)
		return adat.PluginTrust{RequireSignature: true, RequirePrebuilt: true}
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
		return adat.PluginTrust{RequireSignature: true, RequirePrebuilt: true}
	}
	t := adat.PluginTrust{Keys: keys, RequireSignature: true, RequirePrebuilt: true}
	if os.Getenv("ADA_CHAT_REQUIRE_SIGNATURE") == "0" {
		t.RequireSignature = false
	}
	return t
}

// LoadRoots 扫描若干目录:每个含 plugin.json 的子目录是一个插件;
// 根目录自身含 plugin.json 时也作为一个插件。
// 返回装载成功的插件 id 与每个失败项的错误(宿主不因单个插件失败而退出)。
func (h *Host) LoadRoots(roots ...string) ([]string, []error) {
	var loaded []string
	var errs []error
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, plugin.ManifestName)); err == nil {
			if ok, err := hasUI(root); err != nil {
				errs = append(errs, err)
			} else if !ok {
				log.Printf("[plugin] 跳过非 UI 插件 %s", root)
			} else if id, err := h.LoadDir(root); err != nil {
				errs = append(errs, err)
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
			if ok, err := hasUI(dir); err != nil {
				errs = append(errs, err)
				continue
			} else if !ok {
				log.Printf("[plugin] 跳过非 UI 插件 %s", dir)
				continue
			}
			if id, err := h.LoadDir(dir); err != nil {
				errs = append(errs, err)
			} else {
				loaded = append(loaded, id)
			}
		}
	}
	sort.Strings(loaded)
	return loaded, errs
}

// hasUI 判断一个插件目录是否声明了 ui 段(纯 UI 插件 kind=ui 也算)。
// 不调用 plugin.Load:agent 的清单(没有 ui 段)对 ada_t 是不合法的,
// 这里只需要分类,真正的解析留给 LoadDir。
func hasUI(dir string) (bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, plugin.ManifestName))
	if err != nil {
		return false, fmt.Errorf("读取插件清单 %s: %w", dir, err)
	}
	var head map[string]json.RawMessage
	if err := json.Unmarshal(b, &head); err != nil {
		return false, fmt.Errorf("插件清单 %s 不是合法 JSON: %w", dir, err)
	}
	if _, ok := head["ui"]; ok {
		return true, nil
	}
	if _, ok := head["kind"]; ok {
		return false, nil
	}
	// 没有 kind 的旧清单:entry 是组件名,按 UI 插件处理。
	return true, nil
}

// LoadDir 编译并装载一个插件目录。
func (h *Host) LoadDir(dir string) (string, error) {
	pkg, man, err := adat.CompilePlugin(dir)
	if err != nil {
		return "", fmt.Errorf("编译插件 %s: %w", dir, err)
	}
	if err := h.checkCapabilities(man); err != nil {
		return "", err
	}
	info, err := h.adat.LoadPlugin(pkg, man)
	if err != nil {
		return "", fmt.Errorf("装载插件 %s: %w", dir, err)
	}
	log.Printf("插件已装载: %s v%s(%d 个槽位贡献)", info.ID, info.Version, len(info.Slots))
	return info.ID, nil
}

// checkCapabilities 拒绝声明了宿主未暴露服务的插件(拼错能力名的常见来源)。
// 通配能力交给运行时逐次判定,这里不展开。
func (h *Host) checkCapabilities(m *plugin.Manifest) error {
	exposed := map[string]bool{}
	for _, c := range h.adat.HostCapabilities() {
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

// Unload 卸载一个插件(UI 下一帧起不再画它的槽位)。
func (h *Host) Unload(id string) error { return h.adat.UnloadPlugin(id) }

// Plugins 返回已装载插件摘要。
func (h *Host) Plugins() []adat.PluginInfo { return h.adat.Plugins() }

// OpenMCP 通知内置 MCP 插件打开它自己的管理弹窗。
// 弹窗内容与开合都归插件;宿主只剩「入口」这件事。
func (h *Host) OpenMCP() error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	return h.adat.EmitTo(mcpPluginID, "open", nil)
}

// —— 绘制与主题 ——

// Has 报告某槽位是否有插件内容。
func (h *Host) Has(slot string) bool {
	return h != nil && len(h.adat.SlotViews(slot)) > 0
}

// Draw 把某槽位的全部插件视图画进宿主当前的 ui.Context。
// 只在 mygo 主线程调用。
func (h *Host) Draw(c *ui.Context, slot string) {
	if h == nil {
		return
	}
	for _, v := range h.adat.SlotViews(slot) {
		h.embed.Draw(c, v.ID)
		// 插件 ctx.toast 的提示由宿主展示
		for _, msg := range h.embed.DrainToasts(v.ID) {
			feedback.ShowToast(c, feedback.ToastProps{Title: msg, Type: feedback.ToastInfo})
		}
	}
}

// SyncTheme 在主题(明暗)变化时把宿主 token 下发给插件。
// 异步执行,避免 UI 线程等待 JS loop(插件服务可能正等 UI 线程)。
func (h *Host) SyncTheme(tk *theme.Tokens) {
	key := "light"
	if tk.Dark {
		key = "dark"
	}
	h.mu.Lock()
	changed := h.themeID != key
	h.themeID = key
	h.mu.Unlock()
	if !changed {
		return
	}
	tokens := tokensOf(tk)
	go func() {
		if err := h.adat.SetTheme(tokens); err != nil {
			log.Printf("[plugin] 下发主题失败: %v", err)
		}
	}()
}

// Publish 在 UI 线程把当前 App 状态发布成快照(服务只读快照),
// 并在当前会话/任务计划变化时向插件广播事件。
func (h *Host) Publish(a *app.App) {
	s := &Snapshot{Prefs: PrefsInfo{
		Name: a.Prefs.Name, EnterToSend: a.Prefs.EnterToSend,
		Provider: a.Prefs.Provider, Model: a.Prefs.Model, Endpoint: a.Prefs.Endpoint,
	}}
	for _, b := range a.Bots {
		s.Bots = append(s.Bots, BotInfo{ID: b.ID, Name: b.Name, State: int(b.State), Workspace: b.Workspace, Model: b.Model})
	}
	for _, se := range a.Sessions {
		s.Sessions = append(s.Sessions, SessionInfo{ID: se.ID, Title: se.Title, Preview: se.Preview, Unread: se.Unread, BotID: se.BotID})
	}
	if cur := a.Current(); cur != nil {
		s.ActiveID = cur.ID
		s.ActiveTitle = cur.Title
		s.Messages = len(cur.Messages)
		s.Todo = todoInfoOf(cur)
		s.TodoKey = todoKeyOf(cur)
		s.Usage = usageInfoOf(a, cur)
		s.UsageKey = usageKeyOf(a, cur)
	}
	// 队首待答提问交给表单插件;插件只读快照,回答仍走 app.AnswerQuestion。
	if len(a.Questions) > 0 {
		s.Ask = askFormOf(a.Questions[0])
	}
	old := h.snap.Swap(s)
	if old == nil {
		// 首帧也要发一次 session:依赖当前会话的插件(如 MCP 管理)
		// 在装载时读到的是空快照,靠这次事件补上工作区。
		h.emitAll("session", map[string]any{"id": s.ActiveID, "title": s.ActiveTitle})
		if s.TodoKey != "" {
			h.emitAll("todo", s.Todo)
		}
		if s.UsageKey != "" {
			h.emitAll("usage", s.Usage)
		}
		return
	}
	if old.ActiveID != s.ActiveID {
		h.emitAll("session", map[string]any{"id": s.ActiveID, "title": s.ActiveTitle})
	}
	// 计划更新只在内容真的变化时推:每帧都推会让插件白白重渲染。
	if old.TodoKey != s.TodoKey {
		h.emitAll("todo", s.Todo)
	}
	if old.UsageKey != s.UsageKey {
		h.emitAll("usage", s.Usage)
	}
}

// emitAll 把事件广播给所有已装载插件(插件只收到自己命名空间的事件)。
func (h *Host) emitAll(event string, payload any) {
	for _, info := range h.adat.Plugins() {
		_ = h.adat.EmitTo(info.ID, event, payload)
	}
}

// BotMenuEntries 返回插件贡献的机器人右键菜单项,按 order/id 排序。
// 宿主在画机器人的 overlay.ContextMenu 时把它们追加到内置项之后。
func (h *Host) BotMenuEntries() []BotMenuEntry {
	if h == nil {
		return nil
	}
	views := h.adat.SlotViews(SlotBotMenu)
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
	return h.adat.EmitTo(entry.PluginID, EventBotMenu, map[string]any{
		"bot": bot, "component": entry.Component,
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
	_ = h.adat.ExposeHost("host", "bots.list", func() []BotInfo { return h.snapshot().Bots })
	_ = h.adat.ExposeHost("host", "sessions.list", func() []SessionInfo { return h.snapshot().Sessions })
	_ = h.adat.ExposeHost("host", "sessions.current", func() SessionInfo {
		s := h.snapshot()
		for _, se := range s.Sessions {
			if se.ID == s.ActiveID {
				return se
			}
		}
		return SessionInfo{}
	})
	_ = h.adat.ExposeHost("host", "chat.append", func(text string) (bool, error) {
		text = strings.TrimSpace(text)
		if text == "" {
			return false, fmt.Errorf("消息不能为空")
		}
		var ok bool
		h.onUI(func() { ok = h.app.AppendExternal(text, app.RoleAssistant) })
		if !ok {
			return false, fmt.Errorf("当前没有可用的会话")
		}
		return true, nil
	})
	_ = h.adat.ExposeHost("host", "settings.get", func() PrefsInfo { return h.snapshot().Prefs })
	// 插入上下文的口子：插件和宿主走同一个入口，聊天里统一显示成上下文注入行。
	_ = h.adat.ExposeHost("host", "context.insert", h.insertContext)
	_ = h.adat.ExposeHost("host", "todo.get", func() TodoInfo { return h.snapshot().Todo })
	_ = h.adat.ExposeHost("host", "task.get", func(botID int) (TaskInfo, error) { return h.taskInfo(botID) })
	_ = h.adat.ExposeHost("host", "usage.get", func() UsageInfo { return h.snapshot().Usage })
	_ = h.adat.ExposeHost("host", "mcp.get", func() MCPInfo { return h.mcpInfo() })
	_ = h.adat.ExposeHost("host", "mcp.save", func(servers []MCPServerInfo) (MCPInfo, error) {
		return h.saveMCP(servers)
	})
	_ = h.adat.ExposeHost("host", "mcp.test", func(s MCPServerInfo) MCPProbeResult {
		return h.testMCP(s)
	})
	h.exposeAsk()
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
	h.onUI(func() {
		id := in.SessionID
		if id == 0 {
			id = h.app.ActiveID
		}
		err = h.app.InsertContext(id, text, source)
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

// onUI 把 fn 送到 UI 线程并等待完成(超时只记日志,不阻塞 JS loop 太久)。
// UI 线程从不反向等待 JS loop(主题走异步),因此不会互相死锁。
func (h *Host) onUI(fn func()) {
	if h.dispatch == nil {
		fn()
		return
	}
	done := make(chan struct{}, 1)
	h.dispatch(func() {
		fn()
		done <- struct{}{}
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		log.Printf("[plugin] UI 线程 2s 未执行插件请求")
	}
}

// onPluginEvent 处理插件 ctx.emitHost 发来的事件(独立 goroutine)。
func (h *Host) onPluginEvent(pluginID, event string, payload any) {
	switch event {
	case "command":
		log.Printf("[plugin:%s] command %v", pluginID, payload)
	default:
		log.Printf("[plugin:%s] event %s %v", pluginID, event, payload)
	}
}

// —— 主题 token 映射 ——

// defaultTokens 是 runtime 启动前的初始主题:直接用亮色 Lobe 令牌，
// 保证组件 setup 时捕获到的 theme 与随后 SyncTheme 下发的键集合一致。
func defaultTokens() map[string]any {
	return tokensOf(theme.Light())
}

func tokensOf(tk *theme.Tokens) map[string]any {
	return map[string]any{
		"dark":        tk.Dark,
		"bg":          hexOf(tk.BgLayout),
		"panel":       hexOf(tk.BgContainer),
		"elevated":    hexOf(tk.BgElevated),
		"fg":          hexOf(tk.Text),
		"muted":       hexOf(tk.TextSecondary),
		"tertiary":    hexOf(tk.TextTertiary),
		"accent":      hexOf(tk.Primary),
		"accentHover": hexOf(tk.PrimaryHover),
		// accentBg 是选中项/选中行的浅色底(与 ada_chat 原生列表一致)。
		"accentBg": hexOf(tk.PrimaryBg),
		"border":   hexOf(tk.Border),
		"radius":   float64(tk.BorderRadiusSM),
	}
}

func hexOf(c ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}
