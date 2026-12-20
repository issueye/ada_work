package plugins

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/bus"
	"ada_chat/internal/design"
)

// TestTokensOfIncludesDesignKeys 守住宿主 → .aui 的令牌契约:
// 语义色与间距/字号/圆角键必须两套明暗都有,否则插件绑定会拿到空色。
func TestTokensOfIncludesDesignKeys(t *testing.T) {
	keys := []string{
		"accentBg", "accentText",
		"error", "errorText", "errorBg",
		"success", "successText", "successBg",
		"warning", "warningText", "warningBg",
		"info", "infoText", "infoBg",
		"spaceXS", "spaceSM", "spaceMD", "spaceLG", "spaceXL", "space2XL",
		"fontCaption", "fontLabel", "fontBody", "fontTitle", "fontHeading",
		"radius", "radiusSM", "radiusMD", "radiusLG",
	}
	for _, tk := range []*theme.Tokens{theme.Light(), theme.Dark()} {
		got := tokensOf(tk)
		for _, k := range keys {
			if _, ok := got[k]; !ok {
				t.Fatalf("dark=%v 缺少令牌 %q", tk.Dark, k)
			}
		}
	}
}

// TestTokensOfFollowsChosenAccent 守住主色调同步:宿主把靛蓝主题交给插件时,
// 扁平令牌表的 accent/accentBg 必须来自靛蓝而不是默认墨黑。
func TestTokensOfFollowsChosenAccent(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tk := design.ConfigFor("blue").Tokens(dark)
		got := tokensOf(tk)
		want := fmt.Sprintf("#%02x%02x%02x", tk.Primary.R, tk.Primary.G, tk.Primary.B)
		if got["accent"] != want {
			t.Fatalf("dark=%v accent = %v, want %v", dark, got["accent"], want)
		}
		wantFg := fmt.Sprintf("#%02x%02x%02x", tk.PrimaryForeground.R, tk.PrimaryForeground.G, tk.PrimaryForeground.B)
		if got["accentBg"] == "" || got["accentText"] != wantFg {
			t.Fatalf("dark=%v accentBg/accentText 未随主色下发: %v", dark, got)
		}
	}
}

// TestSyncThemeKeyIncludesAppliedSkin 守住插件主题去重键：皮肤切换必须
// 改变键并下发新令牌，而不只是按明暗/原生 accent 判断；扁平表里的 accent
// 保持包的原始填充色，面板/文字/语义色来自该皮肤主题。
func TestSyncThemeKeyIncludesAppliedSkin(t *testing.T) {
	h, err := New(&app.App{}, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主失败: %v", err)
	}
	t.Cleanup(h.Stop)
	h.Start()
	for _, tc := range []struct {
		accent, skin string
		dark         bool
		want         string
	}{
		{"terracotta", "sakura", false, "light:skin:sakura:sakura"},
		{"terracotta", "phosphor", true, "dark:skin:phosphor:phosphor"},
		{"blue", "onevra", false, "light:blue:onevra"},
	} {
		tk := design.ConfigForSkin(tc.accent, tc.skin).Tokens(tc.dark)
		h.SyncTheme(tk)
		h.mu.Lock()
		got := h.themeID
		h.mu.Unlock()
		if got != tc.want {
			t.Fatalf("SyncTheme(%q,dark=%v) 去重键=%q want %q", tc.skin, tc.dark, got, tc.want)
		}
		flat := tokensOf(tk)
		wantAccent := fmt.Sprintf("#%02x%02x%02x", tk.Primary.R, tk.Primary.G, tk.Primary.B)
		if flat["accent"] != wantAccent || flat["panel"] != fmt.Sprintf("#%02x%02x%02x", tk.BgContainer.R, tk.BgContainer.G, tk.BgContainer.B) {
			t.Fatalf("SyncTheme(%q) 扁平令牌未带对应皮肤: accent=%v panel=%v", tc.skin, flat["accent"], flat["panel"])
		}
	}
}

func writeManifest(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHasUI(t *testing.T) {
	cases := map[string]struct {
		manifest string
		want     bool
	}{
		"新清单 ui 段":  {`{"id":"ui","version":"0.1.0","kind":"ui","caps":["ui"],"ui":{"apiVersion":1,"entry":"E"}}`, true},
		"旧清单无 kind": {`{"id":"old","version":"0.1.0","entry":"E","slots":[]}`, true},
		"agent 清单":  {`{"id":"tool","version":"0.1.0","kind":"ts","entry":"plugin.ts","inject":{"required":["tools"]}}`, false},
	}
	for name, c := range cases {
		dir := t.TempDir()
		writeManifest(t, dir, c.manifest)
		m, err := plugin.Load(dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := hasUI(m); got != c.want {
			t.Fatalf("%s: hasUI = %v, want %v", name, got, c.want)
		}
	}
}

// 安装索引优先:index.json 里的 trust/signed 是安装期验签结论,桌面直接用。
// 内置 UI 插件与外部插件走同一条清单解析路径:plugin.json 里字段写错(未知字段、
// 缺 caps ui、槽位非法)在启动时就会失败,而不是靠 Go 字面量绕过校验(ADR 0027 §4)。
//
// 它们现在**从磁盘装载**(不 go:embed):清单与 .aui 只有一份,在 ada_go/plugins/ 下。
// 找不到那份目录时跳过——仓库外的单模块检出没有它,不该让测试假装通过。
func TestBuiltinManifests(t *testing.T) {
	root := builtinRoot()
	if root == "" {
		t.Skip("找不到内置插件根(ada_go/plugins);单模块检出时跳过")
	}
	for _, id := range builtinIDs {
		dir, ok := builtinDir(root, id)
		if !ok {
			t.Fatalf("%s 的目录不存在(根=%s)", id, root)
		}
		m, err := plugin.Load(dir)
		if err != nil {
			t.Fatalf("%s 的清单解析失败: %v", id, err)
		}
		if m.ID != id {
			t.Fatalf("%s: 清单 id=%q 与目录名不一致", id, m.ID)
		}
		// 能配对的插件是 kind=ts/go + ui 段;整块都是界面的用 kind:"ui"。
		// caps 与 ui 段正交(ADR 0027 §8):这里只要求 ui 段存在,不再要求 caps 含 ui。
		if m.UI == nil {
			t.Fatalf("%s 应带 ui 段: kind=%q", id, m.Kind)
		}
		uiDir := filepath.Join(dir, m.UIDir())
		// 两种合法形态:
		//   - 源码仓库:有 <entry>.aui,桌面现场编译;
		//   - 发布包:源码被剥离,只有预编译产物 ui.manifest.json,桌面 ParseBuilt。
		// 判据与 compilePluginDir 一致(有产物就预编译),所以测试也只要求
		// 「两者有其一」,而不是写死源码存在——否则同一个包在两种形态下必有一个红。
		_, srcErr := os.Stat(filepath.Join(uiDir, m.UIEntry()+".aui"))
		_, builtErr := os.Stat(filepath.Join(uiDir, "ui.manifest.json"))
		if srcErr != nil && builtErr != nil {
			t.Fatalf("%s 既没有组件源码 %s.aui,也没有预编译产物 ui.manifest.json(目录 %s)",
				id, m.UIEntry(), uiDir)
		}
	}
}

func TestPluginTrustFromIndex(t *testing.T) {
	t.Setenv("ADA_CHAT_PLUGIN_KEYS", "")
	root := t.TempDir()
	body := `{"entries":[{"id":"ui-demo","version":"0.1.0","trust":"official","signed":true,` +
		`"digest":"sha256:` + strings.Repeat("a", 64) + `"}]}`
	if err := os.WriteFile(filepath.Join(root, "index.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := pluginTrust(root)
	if tr.RequireSignature || len(tr.Keys) != 0 {
		t.Fatalf("有安装索引时不该再要求 keyring 验签: %+v", tr)
	}
	rec, ok := tr.Index["ui-demo"]
	if !ok || rec.Trust != "official" || !rec.Signed {
		t.Fatalf("索引结论未生效: %+v", tr.Index)
	}

	// 没有索引的根是开发模式:不要求签名,也不产生 trust 记录。
	dev := pluginTrust(t.TempDir())
	if dev.RequireSignature || len(dev.Index) != 0 {
		t.Fatalf("无索引时应退化为开发模式: %+v", dev)
	}
}

func TestPluginTrustFromKeyring(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]map[string]string{"k1": {"public": base64.StdEncoding.EncodeToString(pub), "trust": "official"}}
	raw, _ := json.Marshal(doc)
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADA_CHAT_PLUGIN_KEYS", path)
	t.Setenv("ADA_CHAT_REQUIRE_SIGNATURE", "")

	tr := pluginTrust()
	if !tr.RequireSignature || !tr.RequirePrebuilt {
		t.Fatalf("有 keyring 时应要求签名与预编译: %+v", tr)
	}
	if len(tr.Keys) != 1 {
		t.Fatalf("keyring 未解析: %+v", tr.Keys)
	}
}

func TestPluginTrustMalformedKeyringFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADA_CHAT_PLUGIN_KEYS", path)
	tr := pluginTrust()
	if !tr.RequireSignature || len(tr.Keys) != 0 {
		t.Fatalf("坏 keyring 应 fail-closed: %+v", tr)
	}
}

func TestPluginTrustDisabled(t *testing.T) {
	t.Setenv("ADA_CHAT_PLUGIN_KEYS", "")
	if tr := pluginTrust(); tr.RequireSignature || len(tr.Keys) != 0 {
		t.Fatalf("未配置 keyring 时不应要求签名: %+v", tr)
	}
}

// pluginCtxEngine 是只实现「插入上下文」的最小引擎,用来验证 host.context.insert
// 真的把正文送到了 agent 侧。
type pluginCtxEngine struct {
	sessionID int
	text      string
}

func (e *pluginCtxEngine) Start(*app.Bot) error                    { return nil }
func (e *pluginCtxEngine) Stop(int) error                          { return nil }
func (e *pluginCtxEngine) Send(*app.Bot, int, string, int) error   { return nil }
func (e *pluginCtxEngine) Cancel(int, int) error                   { return nil }
func (e *pluginCtxEngine) Approve(int, string, bool, string) error { return nil }
func (e *pluginCtxEngine) Close() error                            { return nil }
func (e *pluginCtxEngine) InjectContext(id int, text string) error {
	e.sessionID, e.text = id, text
	return nil
}

// TestHostBusList 守住总线面板的宿主服务：能力已暴露，快照含订阅与最近消息。
func TestHostBusList(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "A", Workspace: t.TempDir(), State: app.BotRunning},
			{ID: 2, Name: "B", Workspace: t.TempDir(), State: app.BotRunning},
		},
		Sessions: []*app.Session{{ID: 1, BotID: 1}},
	}
	if _, err := a.BusSubscribe(1, 1, "topic/x", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := a.BusPublish(2, 2, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()

	caps := map[string]bool{}
	for _, c := range h.adat.HostCapabilities() {
		caps[c] = true
	}
	for _, want := range []string{"host.bus.list", "host.bus.publish", "host.bus.subscribe", "host.bus.unsubscribe", "host.bus.poll"} {
		if !caps[want] {
			t.Fatalf("%s 未暴露: %v", want, h.adat.HostCapabilities())
		}
	}
	info := a.BusPanelInfo()
	if !info.Available || len(info.Subscriptions) == 0 || len(info.Recent) == 0 {
		t.Fatalf("总线面板快照不符: %+v", info)
	}
	if info.Summary.Queue != 1 {
		t.Fatalf("队列计数不符: %+v", info.Summary)
	}
}

// TestHostBusPluginSubscribe 守住 host.bus.subscribe/poll/unsubscribe 的实现：
// 订阅归属插件、消息入队、poll 取到正文、卸载/停机回收。
func TestHostBusPluginSubscribe(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "A", Workspace: t.TempDir(), State: app.BotRunning}},
		Sessions: []*app.Session{{ID: 1, BotID: 1}},
	}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}

	sub, err := h.busSubscribe(BusSubscribeInput{PluginID: "bus-panel", Topic: "topic/#"})
	if err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if sub.Topic != "topic/#" || sub.Mode != string(bus.ModePull) {
		t.Fatalf("订阅返回不符: %+v", sub)
	}
	// 控制命名空间对 UI 插件开放（只读诊断），非法过滤器仍拒绝。
	if _, err := h.busSubscribe(BusSubscribeInput{PluginID: "bus-panel", Topic: "sys/bus/#"}); err != nil {
		t.Fatalf("sys/bus/# 应可订阅: %v", err)
	}
	if _, err := h.busSubscribe(BusSubscribeInput{PluginID: "bus-panel", Topic: "sys//x"}); err == nil {
		t.Fatalf("非法过滤器应拒绝")
	}

	if _, err := a.BusPublish(1, 1, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	out, err := h.busPoll(BusPollInput{PluginID: "bus-panel", SubscriptionID: sub.ID, Limit: 5})
	if err != nil || len(out.Messages) != 1 || out.Messages[0].Text != "事件" {
		t.Fatalf("poll 结果不符: %+v err=%v", out, err)
	}
	if ok, err := h.busUnsubscribe(BusUnsubscribeInput{PluginID: "bus-panel", SubscriptionID: sub.ID}); err != nil || !ok {
		t.Fatalf("取消订阅失败: %v %v", ok, err)
	}

	// 再订阅一条，停机时随运行时一起回收。
	if _, err := h.busSubscribe(BusSubscribeInput{PluginID: "bus-panel", Topic: "topic/+/x"}); err != nil {
		t.Fatalf("重新订阅失败: %v", err)
	}
	h.Stop()
	if n := a.BusRemoveAllPluginSubs(); n != 0 {
		t.Fatalf("停机后仍有插件订阅: %d", n)
	}
}

// TestLoadRootsSkipsLoadedBuiltin 守住发布包布局:内置插件目录同时出现在搜索根里时,
// 已装载的插件应被跳过,而不是报一串「已装载」错误。
func TestLoadRootsSkipsLoadedBuiltin(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()
	a := &app.App{}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()

	uiRoot := filepath.Join(builtinRoot(), "ui")
	if !isDir(uiRoot) {
		t.Skipf("找不到内置 UI 插件目录: %s", uiRoot)
	}
	ids, errs := h.LoadRoots(uiRoot)
	if len(errs) != 0 {
		t.Fatalf("重复目录不应产生装载错误: %v", errs)
	}
	if len(ids) == 0 {
		t.Fatalf("重复目录里的插件应被识别为已装载: %v", ids)
	}
	for _, id := range ids {
		if !slices.Contains(builtinIDs, id) {
			t.Fatalf("返回了非内置插件 id: %s", id)
		}
	}
}

// TestHostContextInsert 守住插件插入上下文的唯一入口：服务已暴露、正文进 agent、
// 聊天里留下一条带来源与正文的「上下文注入」记录。
func TestHostContextInsert(t *testing.T) {
	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{{ID: 1, Name: "bot", Workspace: t.TempDir()}}
	s := &app.Session{ID: 1, BotID: 1, Messages: []*app.Message{
		{ID: 1, Role: app.RoleUser, Text: "开始"},
		{ID: 2, Role: app.RoleAssistant, Streaming: true},
	}}
	a.Sessions = []*app.Session{s}
	eng := &pluginCtxEngine{}
	a.Engine = eng

	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()

	exposed := false
	for _, c := range h.adat.HostCapabilities() {
		if c == "host.context.insert" {
			exposed = true
		}
	}
	if !exposed {
		t.Fatalf("host.context.insert 未暴露: %v", h.adat.HostCapabilities())
	}

	// sessionId 为 0 表示当前会话。
	ok, err := h.insertContext(InsertContextInput{Text: "插件读到的补充", Source: "插件测试"})
	if err != nil || !ok {
		t.Fatalf("插入上下文失败: ok=%v err=%v", ok, err)
	}
	if eng.sessionID != 1 || eng.text != "插件读到的补充" {
		t.Fatalf("正文没有送到 agent: %+v", eng)
	}
	part := s.Messages[1].Parts[0]
	if part.Kind != app.PartContext || part.Text != "插件测试" ||
		part.Detail != "插件读到的补充" || part.Open {
		t.Fatalf("上下文记录不正确（应默认收起）: %+v", part)
	}

	if _, err := h.insertContext(InsertContextInput{Text: "   "}); err == nil {
		t.Fatal("空上下文应拒绝")
	}
	if _, err := h.insertContext(InsertContextInput{SessionID: 99, Text: "x"}); err == nil {
		t.Fatal("未知会话应拒绝")
	}
}

// 内置用量插件随宿主启动装载,并把当前会话的用量发布进快照。
func TestBuiltinUsagePlugin(t *testing.T) {
	a := &app.App{ActiveID: 1}
	a.Prefs.Providers = []app.Provider{{
		Models: []app.ModelSpec{{ID: "m", ContextWindow: 1000000}},
	}}
	a.Sessions = []*app.Session{{ID: 1, Title: "t", Usage: &app.Usage{
		InputTokens: 16384, OutputTokens: 128, CacheRead: 60,
		ContextUsed: 16384, ContextWindow: 8192, Model: "m",
	}}}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	found := false
	for _, p := range h.Plugins() {
		if p.ID == usagePluginID {
			found = true
		}
	}
	if !found {
		t.Fatalf("内置用量插件未装载: %+v", h.Plugins())
	}
	h.Publish(a)
	snap := h.snapshot()
	if !snap.Usage.Active || snap.Usage.InputTokens != 16384 || snap.Usage.CacheRead != 60 {
		t.Fatalf("用量快照不正确: %+v", snap.Usage)
	}
	if snap.Usage.ContextWindow != 1000000 {
		t.Fatalf("上限应优先用设置里的 1,000,000: %+v", snap.Usage)
	}
	if snap.UsageKey == "" {
		t.Fatal("UsageKey 应非空,供变化检测使用")
	}
}

// 内置 MCP 管理插件随宿主装载;配置落在当前机器人工作区的 .ada/mcp.json。
func TestBuiltinMCPPlugin(t *testing.T) {
	dir := t.TempDir()
	restore := app.SetStatePath(filepath.Join(dir, "state.json"))
	defer restore()
	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{{ID: 1, Name: "bot", Workspace: dir}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1}}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	found := false
	for _, p := range h.Plugins() {
		if p.ID == mcpPluginID {
			found = true
		}
	}
	if !found {
		t.Fatalf("MCP 管理插件未装载: %+v", h.Plugins())
	}
	if !h.Has(SlotPageMain) {
		t.Fatal("MCP 客户端应贡献在 page.main 整页槽位")
	}
	h.Publish(a)
	info := h.mcpInfo()
	if !info.Available || info.Path != a.BotMCPFile(1) {
		t.Fatalf("MCP 配置路径不正确: %+v", info)
	}
	updated, err := h.saveMCP([]MCPServerInfo{{Name: "filesystem", Command: "npx",
		Args: []string{"-y", "@modelcontextprotocol/server-filesystem", "."}}})
	if err != nil {
		t.Fatalf("保存 MCP 配置失败: %v", err)
	}
	if len(updated.Servers) != 1 || updated.Servers[0].Name != "filesystem" {
		t.Fatalf("保存后的配置不正确: %+v", updated)
	}
	raw, err := os.ReadFile(updated.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(raw) {
		t.Fatalf("MCP 配置不是合法 JSON: %s", raw)
	}
	if _, err := h.saveMCP([]MCPServerInfo{{Name: "bad name", Command: "x"}}); err == nil {
		t.Fatal("非法服务器名应被拒绝")
	}
}

// 内置任务面板插件随宿主启动装载,并把当前会话的任务发布进快照。
func TestBuiltinTodoPlugin(t *testing.T) {
	a := &app.App{ActiveID: 1}
	a.Sessions = []*app.Session{{ID: 1, Title: "t", Todo: &app.Todo{
		Title: "发布", Steps: []app.TodoStep{
			{Content: "写代码", Status: "completed"},
			{Content: "跑测试", Status: "in_progress"},
		},
	}}}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	found := false
	for _, p := range h.Plugins() {
		if p.ID == todoPluginID {
			found = true
		}
	}
	if !found {
		t.Fatalf("内置任务面板未装载: %+v", h.Plugins())
	}
	h.Publish(a)
	snap := h.snapshot()
	if snap.Todo.SessionID != 1 || snap.Todo.Done != 1 || snap.Todo.Total != 2 || len(snap.Todo.Steps) != 2 {
		t.Fatalf("任务快照不正确: %+v", snap.Todo)
	}
	if snap.TodoKey == "" {
		t.Fatal("TodoKey 应非空,供变化检测使用")
	}

	// 插件视图确实绘制出任务标题与步骤(embed 后端快照 → 宿主 Context 重放)。
	views := h.adat.SlotViews(SlotChatOverlayTopRight)
	var todoView string
	for _, v := range views {
		if v.Plugin == todoPluginID {
			todoView = v.ID
		}
	}
	if todoView == "" {
		t.Fatalf("任务面板应作为 chat.overlay.top_right 的浮卡出现: %+v", views)
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.embed.Tree(todoView) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	tt := mui.NewTester(func(c *mui.Context) { h.embed.Draw(c, todoView) }, 300, 400)
	for i := 0; i < 100; i++ {
		tt.Frame()
		if _, ok := tt.Find("任务"); ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("任务面板未绘制出标题: %v", tt.Texts())
}

// 内置工作区任务插件:bot.menu 点位贡献「查看 task 列表」,
// 数据从机器人工作区 .ada/tasks.json 读取,弹窗在 dialog.layer。
func TestBuiltinTaskPlugin(t *testing.T) {
	dir := t.TempDir()
	restore := app.SetStatePath(filepath.Join(dir, "state.json"))
	defer restore()
	a := &app.App{ActiveID: 1}
	tasks := `[{"id":2,"title":"跑测试","priority":5,"status":"open"},{"id":1,"title":"写代码","priority":3,"status":"done"}]`
	if err := os.MkdirAll(a.BotDataDir(1), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.BotTasksFile(1), []byte(tasks), 0o600); err != nil {
		t.Fatal(err)
	}
	a.Bots = []*app.Bot{{ID: 1, Name: "bot", Workspace: dir}}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	found := false
	for _, p := range h.Plugins() {
		if p.ID == taskPluginID {
			found = true
		}
	}
	if !found {
		t.Fatalf("内置工作区任务插件未装载: %+v", h.Plugins())
	}
	h.Publish(a)
	info, err := h.taskInfo(1)
	if err != nil {
		t.Fatalf("读取任务: %v", err)
	}
	if !info.Available || len(info.Items) != 2 || info.Items[0].ID != 1 || info.Items[1].ID != 2 {
		t.Fatalf("任务快照不正确(应按 id 排序): %+v", info)
	}
	entries := h.BotMenuEntries()
	if len(entries) != 1 {
		t.Fatalf("bot.menu 菜单项 = %+v, want 1", entries)
	}
	if entries[0].PluginID != taskPluginID || entries[0].Label != "查看 task 列表" {
		t.Fatalf("菜单项不正确: %+v", entries[0])
	}
	if err := h.ActivateBotMenu(entries[0], BotInfo{ID: 1, Name: "bot", Workspace: dir}); err != nil {
		t.Fatalf("激活菜单: %v", err)
	}

	// 弹窗确实由插件绘制出来,且任务标题来自 host.task.get。
	var taskView string
	for _, v := range h.adat.SlotViews(SlotDialogLayer) {
		if v.Plugin == taskPluginID {
			taskView = v.ID
		}
	}
	if taskView == "" {
		t.Fatalf("任务插件未在 dialog.layer 挂载视图")
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.embed.Tree(taskView) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	tt := mui.NewTester(func(c *mui.Context) { h.embed.Draw(c, taskView) }, 560, 400)
	for i := 0; i < 100; i++ {
		tt.Frame()
		if _, ok := tt.Find("工作区任务"); ok {
			if _, ok := tt.Find("跑测试"); ok {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("任务弹窗未绘制出标题/任务: %v", tt.Texts())
}
