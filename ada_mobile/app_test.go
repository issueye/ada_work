package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"

	"ada_mobile/internal/ada"
)

// fakeTransport 模拟 ada agent；字段访问都加锁，因为 prompt 在后台 goroutine 里跑。
type fakeTransport struct {
	mu          sync.Mutex
	done        chan struct{}
	closeOnce   sync.Once
	onUpdate    func(control.Update)
	handlers    map[string]ada.Handler
	sessions    []control.SessionInfo
	bots        []control.ClientBotInfo
	loads       map[string]control.LoadReply
	loadFn      func(ctx context.Context, id string) (control.LoadReply, error)
	promptFn    func(ctx context.Context, sessionID, text string) (control.TurnResult, error)
	cancelFn    func(ctx context.Context, sessionID string) (bool, error)
	createFn    func(ctx context.Context, botID int, title, execMode string) (control.SessionInfo, error)
	createMode  string
	overview    *control.OverviewReply
	overviewErr error
	overviewFn  func(ctx context.Context, botID int) (control.OverviewReply, error)
	listFn      func(ctx context.Context) ([]control.SessionInfo, error)
	promptSeen  []string
	cancelSeen  []string
	createSeq   int
	createBot   int
}

func newFakeTransport(sessions ...control.SessionInfo) *fakeTransport {
	for i := range sessions {
		if sessions[i].BotID == 0 {
			sessions[i].BotID = 1
		}
	}
	return &fakeTransport{
		done:     make(chan struct{}),
		handlers: map[string]ada.Handler{},
		sessions: sessions,
		bots:     []control.ClientBotInfo{{ID: 1, Name: "A哒助手", Description: "测试机器人"}},
		loads:    map[string]control.LoadReply{},
	}
}

func (f *fakeTransport) ListBots(context.Context) ([]control.ClientBotInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]control.ClientBotInfo, len(f.bots))
	copy(out, f.bots)
	return out, nil
}

func (f *fakeTransport) ListSessions(ctx context.Context) ([]control.SessionInfo, error) {
	f.mu.Lock()
	fn := f.listFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]control.SessionInfo, len(f.sessions))
	copy(out, f.sessions)
	return out, nil
}

func (f *fakeTransport) CreateSessionMode(ctx context.Context, botID int, title, _, execMode string) (control.SessionInfo, error) {
	f.mu.Lock()
	fn := f.createFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, botID, title, execMode)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createBot = botID
	f.createMode = execMode
	f.createSeq++
	info := control.SessionInfo{ID: fmt.Sprintf("s-new-%d", f.createSeq), Title: title, UpdatedAt: time.Now(), BotID: botID, Kind: "side", ExecMode: execMode}
	f.sessions = append([]control.SessionInfo{info}, f.sessions...)
	return info, nil
}

func (f *fakeTransport) Overview(ctx context.Context, botID int) (control.OverviewReply, error) {
	f.mu.Lock()
	fn := f.overviewFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, botID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.overviewErr != nil {
		return control.OverviewReply{}, f.overviewErr
	}
	if f.overview != nil {
		return *f.overview, nil
	}
	return control.OverviewReply{BotID: botID}, nil
}

func (f *fakeTransport) LoadSession(ctx context.Context, id string, cwd ...string) (control.LoadReply, error) {
	f.mu.Lock()
	fn := f.loadFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loads[id], nil
}

func (f *fakeTransport) Prompt(ctx context.Context, sessionID, text string, images ...control.PromptImage) (control.TurnResult, error) {
	f.mu.Lock()
	f.promptSeen = append(f.promptSeen, sessionID+"|"+text)
	fn := f.promptFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, sessionID, text)
	}
	return control.TurnResult{Text: "收到"}, nil
}

func (f *fakeTransport) Cancel(ctx context.Context, sessionID string) (bool, error) {
	f.mu.Lock()
	f.cancelSeen = append(f.cancelSeen, sessionID)
	fn := f.cancelFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, sessionID)
	}
	return true, nil
}

func (f *fakeTransport) Handle(method string, h ada.Handler) {
	f.mu.Lock()
	f.handlers[method] = h
	f.mu.Unlock()
}

func (f *fakeTransport) Done() <-chan struct{} { return f.done }

func (f *fakeTransport) Close() error {
	f.closeOnce.Do(func() { close(f.done) })
	return nil
}

// drop 模拟网络中断：关闭 Done 但保留连接对象，触发客户端自动重连。
func (f *fakeTransport) drop() { f.closeOnce.Do(func() { close(f.done) }) }

func (f *fakeTransport) pushUpdate(u control.Update) {
	f.mu.Lock()
	fn := f.onUpdate
	f.mu.Unlock()
	if fn != nil {
		fn(u)
	}
}

func (f *fakeTransport) handler(method string) ada.Handler {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.handlers[method]
}

func (f *fakeTransport) delta(text string) {
	f.deltaOn("s1", text)
}

func (f *fakeTransport) deltaOn(sessionID, text string) {
	raw, _ := json.Marshal(map[string]string{"text": text})
	f.pushUpdate(control.Update{SessionID: sessionID, Kind: control.UpdateAssistantDelta, Data: raw})
}

// testHello 是带工具/插件明细的握手结果，供连接后的「能力」页与统计使用。
func testHello() control.HelloReply {
	return control.HelloReply{
		Server: "A哒客户端",
		Caps: control.ServerCaps{
			Tools:   []string{"read_file", "image_read"},
			Plugins: []string{"img-helper", "text-helper"},
			ToolDetails: []control.CapTool{
				{Name: "read_file", Summary: "读取工作区文件内容", ReadOnly: true, Source: "text-helper"},
				{Name: "image_read", Summary: "读取图片并以图片块返回给模型", ReadOnly: true, Source: "img-helper"},
			},
			PluginDetails: []control.CapPlugin{
				{ID: "img-helper", Name: "img-helper", Version: "0.1.0", Kind: "tool", Description: "图片读取与处理", Trust: "builtin", Tools: []string{"image_info", "image_read", "image_edit"}},
				{ID: "text-helper", Name: "text-helper", Version: "0.1.0", Kind: "tool", Description: "文件读写与搜索", Trust: "builtin", Tools: []string{"read_file"}},
			},
		},
	}
}

func newTestApp(t *testing.T, fake *fakeTransport) *app {
	t.Helper()
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		fake.mu.Lock()
		fake.onUpdate = onUpdate
		fake.mu.Unlock()
		return fake, testHello(), nil
	}
	t.Cleanup(func() {
		// 测试无窗口时草稿防抖定时器会内联执行 saveConfig；清理掉定时器避免串到下一个测试触发 -race。
		if a.draftSaveTimer != nil {
			a.draftSaveTimer.Stop()
		}
	})
	return a
}

func writePNG(f *os.File, img image.Image) error { return png.Encode(f, img) }

func shotUI(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ADA_MOBILE_SHOT_DIR")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := writePNG(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func focusField(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	for _, ai := range tt.AccessAll() {
		if ai.Role == ui.RoleTextField && (ai.Name == name || ai.Placeholder == name) {
			tt.ClickAt(ai.Bounds.Center())
			return
		}
	}
	t.Fatalf("找不到输入框 %q: %+v", name, tt.AccessAll())
}

func waitUntil(t *testing.T, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(8 * time.Millisecond)
	}
	t.Fatalf("等待 %s 超时; texts=%v", what, tt.Texts())
}

func waitTextUI(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	waitUntil(t, tt, want, func() bool { return tt.HasText(want) })
}

// hasTextContaining 检查界面文本里是否有包含某片段的项（用于合并成一行的用量/提示）。
func hasTextContaining(tt *ui.Tester, part string) bool {
	for _, text := range tt.Texts() {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

func waitTextContaining(t *testing.T, tt *ui.Tester, part string) {
	t.Helper()
	waitUntil(t, tt, "包含 "+part, func() bool { return hasTextContaining(tt, part) })
}

// TestMobileConnectBrowseAndSend 覆盖：首页 → 设置填令牌并连接 → 会话列表与搜索 →
// 打开历史会话（回放 user/assistant 事件）→ 返回 → 新建旁聊 → 输入发送 → 流式回复。
func TestMobileConnectBrowseAndSend(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "旧对话", UpdatedAt: time.Now()})
	fake.loads["s1"] = control.LoadReply{Session: control.SessionInfo{ID: "s1", Title: "旧对话"}, Updates: []control.Update{
		{SessionID: "s1", Kind: session.TypeUserMessage, Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"以前的提问"}]}`)},
		{SessionID: "s1", Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"message":{"role":"assistant","content":[{"kind":"text","text":"以前的回答"}]}}`)},
	}}
	fake.promptFn = func(_ context.Context, sessionID, text string) (control.TurnResult, error) {
		fake.deltaOn(sessionID, "收到啦："+text)
		return control.TurnResult{Text: "收到啦：" + text}, nil
	}

	a := newTestApp(t, fake)
	var gotAddr, gotToken string
	inner := a.factory
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		gotAddr, gotToken = cfg.Addr, cfg.Token
		return inner(cfg, onUpdate)
	}

	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	for _, want := range []string{"A哒", "连接状态", "未连接", "连接", "设置", "尚未连接"} {
		waitTextUI(t, tt, want)
	}
	shotUI(t, tt, "mobile-home-disconnected.png")

	// 「我的」页：输入访问令牌并保存连接。
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开我的失败: %v", err)
	}
	waitTextUI(t, tt, "我的")
	waitTextUI(t, tt, "服务器地址")
	waitTextUI(t, tt, "电脑端连接指引")
	focusField(t, tt, "访问令牌")
	tt.Type("s3cret")
	tt.Frame()
	shotUI(t, tt, "mobile-settings.png")
	if err := tt.Click("保存并连接"); err != nil {
		t.Fatalf("保存并连接失败: %v", err)
	}
	waitUntil(t, tt, "已连接", func() bool {
		return gotToken == "s3cret" && tt.HasText("已连接")
	})
	if gotAddr != ada.DefaultAddr {
		t.Fatalf("应使用默认地址 %q, 实际 %q", ada.DefaultAddr, gotAddr)
	}
	waitTextUI(t, tt, "A哒客户端 · 2 个工具 · 2 个插件")
	waitTextUI(t, tt, "旧对话")
	waitTextUI(t, tt, "客户端 · 1 个机器人 · 1 个会话")
	waitTextUI(t, tt, "A哒助手")
	shotUI(t, tt, "mobile-home-connected.png")

	// 搜索：有关键词时过滤，没匹配时给出空态。
	focusField(t, tt, "搜索会话")
	tt.Type("旧")
	tt.Frame()
	waitTextUI(t, tt, "旧对话")
	a.search.Set("不存在的关键词")
	tt.Frame()
	waitTextUI(t, tt, "没有匹配的会话")
	a.search.Set("")
	tt.Frame()

	// 打开历史会话：历史事件转成消息。
	if err := tt.Click("打开会话 旧对话"); err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	waitTextUI(t, tt, "以前的提问")
	waitTextUI(t, tt, "以前的回答")
	shotUI(t, tt, "mobile-chat-history.png")

	// 返回并新建旁聊，输入并发送。
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("返回会话列表失败: %v", err)
	}
	waitTextUI(t, tt, "连接状态")
	if err := tt.Click("和 A哒助手 新建会话（选模式）"); err != nil {
		t.Fatalf("打开选模式面板失败: %v", err)
	}
	// 创建前明示定性固定（批 F），点模式才创建。
	waitTextUI(t, tt, "模式在创建时定性，之后固定；想换模式需新建会话。")
	if err := tt.Click("机器人模式 · 先回复，再后台执行，最后汇报"); err != nil {
		t.Fatalf("选机器人模式新建失败: %v", err)
	}
	fake.mu.Lock()
	if fake.createMode != "robot" {
		t.Fatalf("新建应带 execMode=robot，实际 %q", fake.createMode)
	}
	fake.mu.Unlock()
	waitTextUI(t, tt, "新对话")
	waitTextUI(t, tt, "开始对话")
	tt.Frame()
	for _, chip := range []string{"总结当前项目", "列出工作目录", "你能做什么？"} {
		if _, ok := tt.Find(chip); ok {
			t.Fatalf("快捷对话已移除，不应再显示 %q", chip)
		}
	}
	focusField(t, tt, "消息输入")
	tt.Type("你好 A哒")
	tt.Frame()
	shotUI(t, tt, "mobile-chat-typing.png")
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	waitTextUI(t, tt, "你好 A哒")
	waitTextUI(t, tt, "收到啦：你好 A哒")
	waitUntil(t, tt, "发送按钮恢复", func() bool {
		_, ok := tt.Find("发送")
		return ok
	})
	shotUI(t, tt, "mobile-chat-send.png")

	fake.mu.Lock()
	seen := append([]string(nil), fake.promptSeen...)
	fake.mu.Unlock()
	if len(seen) != 1 || !strings.HasPrefix(seen[0], "s-new-1|你好 A哒") {
		t.Fatalf("发送记录不符: %v", seen)
	}
	raw, err := os.ReadFile(a.configFile)
	if err != nil || !strings.Contains(string(raw), `"token": "s3cret"`) {
		t.Fatalf("连接后应保存配置: %v %s", err, raw)
	}
}

// TestMobileManualInputAndCopy 覆盖手动输入发送（不显示快捷指令），以及回复复制按钮。
func TestMobileManualInputAndCopy(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "手动对话", UpdatedAt: time.Now()})
	fake.promptFn = func(_ context.Context, sessionID, text string) (control.TurnResult, error) {
		fake.deltaOn(sessionID, "好的："+text)
		return control.TurnResult{Text: "好的：" + text}, nil
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "手动对话")
	if err := tt.Click("打开会话 手动对话"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "开始对话")
	tt.Frame()
	for _, label := range []string{"快捷指令 列出工作目录", "列出工作目录", "总结当前项目"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("不应再渲染快捷对话入口 %q", label)
		}
	}
	focusField(t, tt, "消息输入")
	tt.Type("列出工作目录")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "好的：列出工作目录")
	// 复制按钮：点完显示「已复制」。
	if err := tt.Click("复制回复"); err != nil {
		t.Fatalf("点击复制失败: %v", err)
	}
	waitTextUI(t, tt, "已复制")
}

// TestMobileFailedSendRetry 覆盖发送失败后的错误提示与「重试」。
func TestMobileFailedSendRetry(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "重试对话", UpdatedAt: time.Now()})
	var calls int
	var mu sync.Mutex
	fake.promptFn = func(_ context.Context, sessionID, text string) (control.TurnResult, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return control.TurnResult{}, fmt.Errorf("agent 繁忙")
		}
		fake.deltaOn(sessionID, "第二次成功")
		return control.TurnResult{Text: "第二次成功"}, nil
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "重试对话")
	if err := tt.Click("打开会话 重试对话"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "开始对话")
	focusField(t, tt, "消息输入")
	tt.Type("帮我看看")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitTextContaining(t, tt, "发送失败")
	waitTextUI(t, tt, "重试")
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("点击重试失败: %v", err)
	}
	waitTextUI(t, tt, "第二次成功")
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Fatalf("应发送 2 次 prompt，实际 %d", calls)
	}
}

// TestMobilePermissionPrompt 覆盖 agent 在 prompt 中途发 session.permission：
// 四个选项都渲染，「始终允许」回传正确 optionId。
func TestMobilePermissionPrompt(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "工具对话", UpdatedAt: time.Now()})
	decisionCh := make(chan control.PermissionDecision, 1)
	fake.promptFn = func(ctx context.Context, sessionID, text string) (control.TurnResult, error) {
		fake.deltaOn(sessionID, "正在准备执行…")
		h := fake.handler(control.MethodSessionPermission)
		if h == nil {
			t.Error("没有注册 session.permission 处理器")
			return control.TurnResult{}, fmt.Errorf("缺少权限处理器")
		}
		raw, _ := json.Marshal(control.PermissionRequest{
			SessionID: sessionID, Tool: "run_shell", Title: "run_shell: ls", Detail: "需要执行命令",
			Options: []control.PermissionOption{
				{ID: control.OptionAllowOnce, Label: "允许一次", Kind: control.OptionAllowOnce},
				{ID: control.OptionAllowAlways, Label: "始终允许", Kind: control.OptionAllowAlways},
				{ID: control.OptionRejectOnce, Label: "拒绝一次", Kind: control.OptionRejectOnce},
				{ID: control.OptionRejectAlways, Label: "始终拒绝", Kind: control.OptionRejectAlways},
			},
		})
		out, err := h(ctx, raw)
		if err != nil {
			return control.TurnResult{}, err
		}
		if dec, ok := out.(control.PermissionDecision); ok {
			decisionCh <- dec
		}
		fake.deltaOn(sessionID, "已允许执行。")
		return control.TurnResult{Text: "已允许执行。"}, nil
	}

	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "工具对话")
	if err := tt.Click("打开会话 工具对话"); err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	waitTextUI(t, tt, "开始对话")
	focusField(t, tt, "消息输入")
	tt.Type("列一下目录")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "正在准备执行…")
	waitTextUI(t, tt, "需要审批")
	waitTextUI(t, tt, "run_shell: ls")
	for _, label := range []string{"允许一次", "始终允许", "拒绝一次", "始终拒绝"} {
		waitTextUI(t, tt, label)
	}
	shotUI(t, tt, "mobile-permission.png")
	if err := tt.Click("始终允许"); err != nil {
		t.Fatalf("点击始终允许失败: %v", err)
	}
	waitTextUI(t, tt, "已允许执行。")
	select {
	case dec := <-decisionCh:
		if dec.OptionID != control.OptionAllowAlways || dec.Cancelled {
			t.Fatalf("决策不符: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("agent 没有收到权限决策")
	}
	waitUntil(t, tt, "确认卡消失", func() bool { return !tt.HasText("需要审批") })
	shotUI(t, tt, "mobile-chat-done.png")
}

// TestMobileStopGeneration 覆盖生成中点「停止」：发 session.cancel，本轮结束后按钮恢复。
func TestMobileStopGeneration(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "长任务", UpdatedAt: time.Now()})
	release := make(chan struct{})
	stopped := make(chan struct{}, 1)
	fake.promptFn = func(ctx context.Context, sessionID, text string) (control.TurnResult, error) {
		fake.deltaOn(sessionID, "部分输出")
		<-release
		if len(stopped) > 0 {
			// 真实 agent-control 对用户取消返回 StopReason "cancelled"。
			return control.TurnResult{ID: "turn-cancelled", StopReason: "cancelled"}, nil
		}
		return control.TurnResult{Text: "部分输出"}, nil
	}
	fake.cancelFn = func(context.Context, string) (bool, error) {
		// 先标记取消再放行 prompt，保证 promptFn 返回时能看到取消。
		select {
		case stopped <- struct{}{}:
		default:
		}
		select {
		case <-release:
		default:
			close(release)
		}
		return true, nil
	}

	a := newTestApp(t, fake)
	notes := newNoteRecorder()
	a.notifier = notes
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "长任务")
	if err := tt.Click("打开会话 长任务"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "开始对话")
	focusField(t, tt, "消息输入")
	tt.Type("跑个长命令")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "部分输出")
	waitTextUI(t, tt, "停止")
	settleUI(tt)
	stopBtn, ok := tt.AccessByRole(ui.RoleButton, "停止")
	if !ok {
		t.Fatal("生成中停止按钮缺少可访问角色")
	}
	if got := pixelRGB(tt.Image(), int(stopBtn.Bounds.X+7), int(stopBtn.Bounds.Y+stopBtn.Bounds.H/2)); got != "#B42318" {
		t.Fatalf("停止按钮应为实色警示红 #B42318，实际 %s", got)
	}
	shotUI(t, tt, "mobile-chat-stop.png")
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("点击停止失败: %v", err)
	}
	waitUntil(t, tt, "停止后恢复发送", func() bool {
		_, stop := tt.Find("停止")
		_, send := tt.Find("发送")
		return !stop && send
	})
	fake.mu.Lock()
	cancelSeen := append([]string(nil), fake.cancelSeen...)
	fake.mu.Unlock()
	if len(cancelSeen) != 1 || cancelSeen[0] != "s1" {
		t.Fatalf("应发送 session.cancel: %v", cancelSeen)
	}
	// 用户主动停止（StopReason cancelled）不算成功完成，不能发「回复完成」提示。
	assertNoNotice(t, tt, notes.ch)
}

// TestMobileAutoReconnect 覆盖意外断线后自动重连：无需手动点击即可恢复会话列表。
func TestMobileAutoReconnect(t *testing.T) {
	oldDelay := reconnectDelay
	reconnectDelay = func(int) time.Duration { return 10 * time.Millisecond }
	defer func() { reconnectDelay = oldDelay }()

	first := newFakeTransport(control.SessionInfo{ID: "s1", Title: "断线前的会话", UpdatedAt: time.Now()})
	second := newFakeTransport(control.SessionInfo{ID: "s2", Title: "重连后的会话", UpdatedAt: time.Now()})

	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	var mu sync.Mutex
	dials := 0
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		mu.Lock()
		dials++
		n := dials
		mu.Unlock()
		tr := first
		if n > 1 {
			tr = second
		}
		tr.mu.Lock()
		tr.onUpdate = onUpdate
		tr.mu.Unlock()
		return tr, testHello(), nil
	}

	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "断线前的会话")

	// 模拟服务端断开；客户端应自动重连并换成新会话列表。
	first.drop()
	waitUntil(t, tt, "自动重连恢复", func() bool {
		return tt.HasText("已连接") && tt.HasText("重连后的会话")
	})
	mu.Lock()
	d := dials
	mu.Unlock()
	if d != 2 {
		t.Fatalf("应拨号 2 次（首次 + 自动重连），实际 %d", d)
	}
}

// TestMobileHistoryReplay 守住历史回放：用户消息、合并连续助手文本、
// 工具调用与结果、计划步骤都能从 session.load 的历史事件还原。
func TestMobileHistoryReplay(t *testing.T) {
	st := newChatState("s1", "t")
	st.applyHistory([]control.Update{
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"问"}]}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"message":{"content":[{"kind":"text","text":"答"}]}}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"message":{"content":[{"kind":"text","text":"补充"}]}}`)},
		{Kind: session.TypeToolCall, Data: json.RawMessage(`{"id":"t1","name":"read_file","args":{"path":"a.go"}}`)},
		{Kind: session.TypeToolResult, Data: json.RawMessage(`{"call":{"id":"t1","name":"read_file","args":{"path":"a.go"}},"result":{"status":"ok","content":[{"kind":"text","text":"file body"}]}}`)},
		{Kind: "plugin:plan/updated", Data: json.RawMessage(`{"title":"修复","steps":[{"content":"定位","status":"completed"},{"content":"修复","status":"in_progress"}]}`)},
	})
	msgs := st.messages.Peek()
	if len(msgs) != 2 {
		t.Fatalf("历史消息数应为 2，实际 %d", len(msgs))
	}
	if msgs[0].text.Peek() != "问" {
		t.Fatalf("用户消息不符: %q", msgs[0].text.Peek())
	}
	if msgs[1].text.Peek() != "答补充" {
		t.Fatalf("连续助手文本应合并: %q", msgs[1].text.Peek())
	}
	tools := msgs[1].tools.Peek()
	if len(tools) != 1 || tools[0].name != "read_file" || tools[0].status.Peek() != "ok" || tools[0].result.Peek() != "file body" {
		t.Fatalf("历史工具还原不符: %+v", tools)
	}
	steps := msgs[1].planSteps.Peek()
	if len(steps) != 2 || steps[0].content != "定位" || steps[0].status.Peek() != "completed" {
		t.Fatalf("历史计划还原不符: %+v", steps)
	}
}
