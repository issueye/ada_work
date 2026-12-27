// Package computeruse 是独立进程 computer_use 的桌面自动化引擎：
// 截图、鼠标、键盘、Windows 无障碍树、后台窗口消息与脚本录制。
package computeruse

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ada_chat/computer_use/internal/screen"
)

type DisplayInfo struct {
	Index   int     `json:"index"`
	Primary bool    `json:"primary"`
	X       int     `json:"x"`
	Y       int     `json:"y"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Scale   float64 `json:"scale"`
}

type ScreenshotResult struct {
	Monitor      DisplayInfo `json:"monitor"`
	SourceWidth  int         `json:"sourceWidth"`
	SourceHeight int         `json:"sourceHeight"`
	Scale        float64     `json:"scale"`
	ImageWidth   int         `json:"imageWidth"`
	ImageHeight  int         `json:"imageHeight"`
	MimeType     string      `json:"mimeType"`
	ImageBase64  string      `json:"imageBase64"`
	// Backend 与 CapturedWindows 只由虚拟桌面后端填写，交互桌面保持缺省。
	Backend         string `json:"backend,omitempty"`
	CapturedWindows int    `json:"capturedWindows,omitempty"`
}

type HistoryEntry struct {
	Time   string `json:"time"`
	Method string `json:"method"`
	Input  string `json:"input,omitempty"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	// Source 区分机器人工具调用与操作界面手动接管（manual）；旧记录缺省为空。
	Source     string `json:"source,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

type ScriptStep struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type Script struct {
	Name  string       `json:"name"`
	At    string       `json:"at"`
	Steps []ScriptStep `json:"steps"`
	OK    bool         `json:"ok"`
	Error string       `json:"error,omitempty"`
}

// Engine 持有屏幕抓取器与进程内操作记录；操作记录不落盘。
type Engine struct {
	screen screen.Screen
	// virtual 非 nil 时所有桌面操作都路由到私有 Desktop 后端；interactive 模式为 nil。
	virtual virtualBackend

	mu      sync.Mutex
	history []HistoryEntry
	scripts []Script
	// takeover 是手动接管锁：开启后机器人写操作被拒绝，只有带 manual:true
	// 的操作界面调用能通过；用原子量避免与 history 的 mu 形成锁顺序耦合。
	takeover atomic.Bool
}

func NewEngine() *Engine {
	return &Engine{screen: screen.New()}
}

// NewEngineWithMode 按桌面后端创建引擎。空串/interactive 保持原真实桌面行为；
// virtual 使用私有 Desktop 对象。worker 入口默认 virtual，直接调 NewEngine 的
// 单元测试默认 interactive，二者互不影响。
func NewEngineWithMode(mode string) (*Engine, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "interactive", "real":
		return NewEngine(), nil
	case "virtual":
		screen := screen.New()
		return &Engine{screen: screen, virtual: newVirtualBackend(screen)}, nil
	default:
		return nil, fmt.Errorf("computer_use: 未知桌面模式 %q（可选 interactive 或 virtual）", mode)
	}
}

// Close 释放虚拟桌面的 Job Object 与 Desktop 对象；交互模式无操作。
func (e *Engine) Close() {
	if e != nil && e.virtual != nil {
		e.virtual.Close()
	}
}

// Methods 是 hello.methods 公布的接口清单；名称同时就是 host.computer.* 的
// method 部分（wire 方法名不能含下划线）。
func Methods() []procMethod {
	return []procMethod{
		{"computer.displays", "列出显示器", `{}`},
		{"computer.screenshot", "截屏（返回 base64 图片）", `{"monitor":"active","region":{"x":0,"y":0,"width":800,"height":600},"maxEdge":1568,"format":"png"}`},
		{"computer.preview", "操作界面实时预览：仅私有虚拟桌面，返回无损合成图（界面默认 PNG/maxEdge 2560）；不写入操作历史", `{"monitor":"primary","region":{"x":0,"y":0,"width":800,"height":600},"maxEdge":2560,"format":"png"}`},
		{"computer.mouse.move", "移动鼠标", `{"x":100,"y":100}`},
		{"computer.mouse.click", "点击鼠标", `{"x":100,"y":100,"button":"left","count":1}`},
		{"computer.mouse.scroll", "滚轮", `{"delta":120}`},
		{"computer.mouse.down", "按下鼠标键（拖拽起点，配 mouse.up 释放）", `{"x":100,"y":100,"button":"left"}`},
		{"computer.mouse.up", "释放鼠标键（拖拽终点）", `{"x":200,"y":100,"button":"left"}`},
		{"computer.keyboard.type", "输入文本", `{"text":"hello"}`},
		{"computer.keyboard.key", "按键/组合键", `{"key":"ctrl+c"}`},
		{"computer.uia.list", "通过 Windows UI Automation 读取无障碍元素树", `{"maxElements":80}`},
		{"computer.window.list", "列出可见顶层窗口", `{}`},
		{"computer.window.click", "后台窗口点击（PostMessage，不移动用户光标）", `{"hwnd":1234,"x":40,"y":20,"button":"left"}`},
		{"computer.window.type", "后台窗口输入文本（PostMessage WM_CHAR）", `{"hwnd":1234,"text":"hello"}`},
		{"computer.window.focus", "切换私有桌面活动窗口（只改定向输入目标，不抢用户焦点）", `{"hwnd":1234}`},
		{"computer.window.close", "关闭私有桌面窗口（PostMessage WM_CLOSE）", `{"hwnd":1234}`},
		{"computer.script.run", "按步骤运行脚本并记录", `{"name":"demo","steps":[{"method":"mouse.move","params":{"x":10,"y":10}}]}`},
		{"computer.script.list", "列出脚本", `{}`},
		{"computer.history.list", "列出操作记录", `{"limit":100}`},
		{"computer.history.clear", "清空操作记录", `{}`},
		{"computer.desktop.status", "查看桌面后端模式、私有 Desktop 名称、应用窗口与虚拟指针", `{}`},
		{"computer.desktop.reset", "终止私有 Desktop 中全部应用并清空会话状态（复用桌面对象，不影响用户桌面）", `{}`},
		{"computer.app.launch", "在私有虚拟桌面中启动 GUI 应用并等待窗口出现", `{"path":"notepad.exe","args":[],"waitMs":4000,"maximize":false}`},
		{"computer.app.stop", "停止私有桌面中由 app.launch 启动的应用（按 pid，只接受已登记应用）", `{"pid":1234}`},
		{"computer.takeover.set", "手动接管开关：开启后拒绝机器人写操作，仅操作界面 manual 调用可通过（须带 manual:true）", `{"on":true,"manual":true}`},
		{"computer.clipboard.set", "把操作记录文本写入系统剪贴板（仅操作界面，须带 manual:true）", `{"text":"...","manual":true}`},
	}
}

// procMethod 是 procplugin.MethodInfo 的结构镜像，避免把 RPC 类型带进引擎 API。
type procMethod struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Input string `json:"input,omitempty"`
}

// dispatch 按方法名分发。ctx 是单请求上下文：截图/显示器枚举/script.run
// 真正尊重取消；其余为短操作（鼠标/键盘/列表），只在入口检查已取消，
// 执行中不感知——取消后它们仍会跑完，结果被宿主丢弃。虚拟桌面后端同理
// 暂不感知 ctx（内部操作自带等待上限）。
func (e *Engine) dispatch(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 接管开关与剪贴板是引擎级方法，不进虚拟后端：接管锁要拦在所有后端之前，
	// 剪贴板属于用户会话（Window Station 级），与私有 Desktop 无关。
	switch method {
	case "computer.takeover.set":
		return e.takeoverSet(params)
	case "computer.clipboard.set":
		if !paramsManual(params) {
			return nil, fmt.Errorf("computer_use: clipboard.set 只供操作界面复制记录使用，须带 manual:true；机器人工具与脚本不能写用户剪贴板")
		}
		return e.clipboardSet(params)
	case "computer.desktop.status":
		raw, err := e.desktopStatus(ctx, params)
		if err != nil {
			return nil, err
		}
		return e.withTakeover(raw)
	}
	// 私有桌面后端复用同一套 computer.* 方法名；模型工具不因模式改变而分叉。
	if e.virtual != nil {
		switch method {
		case "computer.displays":
			return e.virtual.displays(params)
		case "computer.screenshot":
			return e.virtual.screenshot(params)
		case "computer.preview":
			return e.virtual.preview(params)
		case "computer.mouse.move":
			return e.virtual.mouseMove(params)
		case "computer.mouse.click":
			return e.virtual.mouseClick(params)
		case "computer.mouse.scroll":
			return e.virtual.mouseScroll(params)
		case "computer.mouse.down":
			return e.virtual.mouseDown(params)
		case "computer.mouse.up":
			return e.virtual.mouseUp(params)
		case "computer.keyboard.type":
			return e.virtual.keyboardType(params)
		case "computer.keyboard.key":
			return e.virtual.keyboardKey(params)
		case "computer.uia.list":
			return e.virtual.uiaList(params)
		case "computer.window.list":
			return e.virtual.windowList(params)
		case "computer.window.click":
			return e.virtual.windowClick(params)
		case "computer.window.type":
			return e.virtual.windowType(params)
		case "computer.window.focus":
			return e.virtual.windowFocus(params)
		case "computer.window.close":
			return e.virtual.windowClose(params)
		case "computer.app.stop":
			return e.virtual.appStop(params)
		case "computer.desktop.reset":
			return e.virtual.reset(params)
		case "computer.app.launch":
			return e.virtual.appLaunch(params)
		}
	}
	switch method {
	case "computer.preview":
		return nil, fmt.Errorf("computer_use: computer.preview 仅用于私有虚拟桌面；交互模式不会自动截取用户真实屏幕")
	case "computer.desktop.reset":
		return nil, fmt.Errorf("computer_use: 当前是交互桌面模式，没有私有 Desktop 可重置")
	case "computer.app.launch":
		return nil, fmt.Errorf("computer_use: 当前是交互桌面模式；请以 --desktop virtual 或 ADA_COMPUTER_DESKTOP=virtual 启动 computer_use 后再在私有桌面启动应用")
	case "computer.window.focus", "computer.window.close", "computer.app.stop":
		return nil, fmt.Errorf("computer_use: %s 只用于私有虚拟桌面；交互模式不切换/关闭用户真实桌面窗口", strings.TrimPrefix(method, "computer."))
	case "computer.displays":
		return e.displays(ctx, params)
	case "computer.screenshot":
		return e.screenshot(ctx, params)
	case "computer.mouse.move":
		return e.mouseMove(params)
	case "computer.mouse.click":
		return e.mouseClick(params)
	case "computer.mouse.scroll":
		return e.mouseScroll(params)
	case "computer.mouse.down":
		return e.mouseDown(params)
	case "computer.mouse.up":
		return e.mouseUp(params)
	case "computer.keyboard.type":
		return e.keyboardType(params)
	case "computer.keyboard.key":
		return e.keyboardKey(params)
	case "computer.uia.list":
		return e.uiaList(params)
	case "computer.window.list":
		return e.windowList(params)
	case "computer.window.click":
		return e.windowClick(params)
	case "computer.window.type":
		return e.windowType(params)
	case "computer.script.run":
		return e.scriptRun(ctx, params)
	case "computer.script.list":
		return e.scriptList()
	case "computer.history.list":
		return e.historyList(params)
	case "computer.history.clear":
		e.mu.Lock()
		e.history = nil
		e.mu.Unlock()
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return nil, fmt.Errorf("computer_use: 未知方法 %q(脚本步骤用端点名,如 displays、mouse.move、window.type,不带 computer_ 前缀或下划线)", method)
	}
}

// Handle 统一执行并记录一次操作，返回原始 JSON。ctx 取消语义见 dispatch。
func (e *Engine) Handle(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	start := time.Now()
	// 手动接管互斥：接管期间机器人写操作直接拒绝并记入操作记录（界面能看到
	// 被拒的尝试），只读观察与带 manual:true 的操作界面调用照常通过。
	// script.run 整体算机器人操作：步骤不带 manual，逐个放行会绕过接管。
	if e.takeover.Load() && isRobotWriteMethod(method) && !paramsManual(params) {
		err := fmt.Errorf("手动接管中：机器人操作 %s 已被拒绝；请在操作界面退出接管后再让机器人操作", strings.TrimPrefix(method, "computer."))
		e.recordHistory(method, params, err, start)
		return nil, err
	}
	out, err := e.dispatch(ctx, method, params)
	// 操作界面每秒轮询状态/预览与列表；这些观察类方法若也写入环形历史，会很快把
	// 真正的鼠标/键盘/启动操作挤出最近 300 条，因此只执行不记账。
	if isObservationMethod(method) {
		return out, err
	}
	e.recordHistory(method, params, err, start)
	return out, err
}

// recordHistory 把一次操作写进环形记录（最近 300 条）。
func (e *Engine) recordHistory(method string, params json.RawMessage, err error, start time.Time) {
	entry := HistoryEntry{Time: time.Now().Format("2006-01-02 15:04:05"), Method: strings.TrimPrefix(method, "computer."),
		Input: summarizeInput(method, params), OK: err == nil, DurationMs: time.Since(start).Milliseconds()}
	if paramsManual(params) {
		entry.Source = "manual"
	}
	if err != nil {
		entry.Error = err.Error()
	}
	e.mu.Lock()
	e.history = append(e.history, entry)
	if len(e.history) > 300 {
		e.history = append([]HistoryEntry(nil), e.history[len(e.history)-300:]...)
	}
	e.mu.Unlock()
}

// paramsManual 判断调用是否来自操作界面手动操作。机器人工具（plugin.ts）
// 不写 manual，脚本步骤里的 takeover/clipboard 又被 scriptRun 单独拒绝，
// 所以 manual 标记只能由操作界面产生。
func paramsManual(params json.RawMessage) bool {
	if len(params) == 0 {
		return false
	}
	var p struct {
		Manual bool `json:"manual"`
	}
	return json.Unmarshal(params, &p) == nil && p.Manual
}

// isRobotWriteMethod 是接管期间要拦的写操作集合；截图/UIA/窗口列表等只读
// 观察不拦，机器人仍能看见画面、等接管结束。
func isRobotWriteMethod(method string) bool {
	switch method {
	case "computer.mouse.move", "computer.mouse.click", "computer.mouse.scroll",
		"computer.mouse.down", "computer.mouse.up",
		"computer.keyboard.type", "computer.keyboard.key",
		"computer.window.click", "computer.window.type",
		"computer.window.focus", "computer.window.close",
		"computer.app.launch", "computer.app.stop",
		"computer.desktop.reset", "computer.script.run":
		return true
	}
	return false
}

// takeoverSet 开关手动接管。只接受操作界面（manual:true）且只在虚拟桌面
// 模式可用：交互模式操作的是用户真实桌面，接管语义不成立，明示拒绝。
func (e *Engine) takeoverSet(params json.RawMessage) (json.RawMessage, error) {
	if !paramsManual(params) {
		return nil, fmt.Errorf("computer_use: takeover.set 只供操作界面使用，须带 manual:true；机器人不能自行开关接管")
	}
	var in struct {
		On bool `json:"on"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("takeover.set 参数非法: %w", err)
	}
	if in.On && e.virtual == nil {
		return nil, fmt.Errorf("computer_use: 当前是交互桌面模式，没有私有桌面可接管；手动接管只用于 virtual 私有桌面")
	}
	e.takeover.Store(in.On)
	return json.Marshal(map[string]any{"ok": true, "takeover": in.On})
}

// desktopStatus 按后端取状态（虚拟后端或交互模式的固定形态），接管标记由
// withTakeover 统一补上，两个后端都不需要知道接管锁。
func (e *Engine) desktopStatus(_ context.Context, params json.RawMessage) (json.RawMessage, error) {
	if e.virtual != nil {
		return e.virtual.status(params)
	}
	return json.Marshal(desktopStatus{Mode: "interactive", Backend: "user-desktop", Apps: []virtualAppInfo{}})
}

func (e *Engine) withTakeover(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw, nil
	}
	if e.takeover.Load() {
		m["takeover"] = json.RawMessage("true")
	} else {
		delete(m, "takeover")
	}
	return json.Marshal(m)
}

func isObservationMethod(method string) bool {
	switch method {
	case "computer.history.list", "computer.script.list", "computer.desktop.status", "computer.displays", "computer.preview":
		return true
	}
	return false
}

func summarizeInput(method string, params json.RawMessage) string {
	if len(params) == 0 || string(params) == "null" {
		return ""
	}
	if method == "computer.keyboard.type" || method == "computer.window.type" {
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(params, &p) == nil {
			// 只留前 20 字预览供操作记录人话化展示，长文本不整段进记录。
			runes := []rune(p.Text)
			preview := p.Text
			if len(runes) > 20 {
				preview = string(runes[:20]) + "…"
			}
			raw, _ := json.Marshal(map[string]any{"text": preview, "chars": len(runes)})
			return string(raw)
		}
	}
	if method == "computer.clipboard.set" {
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(params, &p) == nil {
			return fmt.Sprintf("text(%d chars)", len([]rune(p.Text)))
		}
	}
	s := string(params)
	if len(s) > 220 {
		s = s[:220] + "…"
	}
	return s
}

func (e *Engine) displays(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	mons, err := e.screen.Monitors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DisplayInfo, 0, len(mons))
	for _, m := range mons {
		out = append(out, displayInfo(m))
	}
	return json.Marshal(out)
}

func displayInfo(m screen.Monitor) DisplayInfo {
	return DisplayInfo{Index: m.Index, Primary: m.Primary, X: m.Bounds.Min.X, Y: m.Bounds.Min.Y,
		Width: m.Bounds.Dx(), Height: m.Bounds.Dy(), Scale: m.Scale}
}

func (e *Engine) screenshot(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Monitor json.RawMessage `json:"monitor"`
		Region  *screen.Region  `json:"region"`
		MaxEdge int             `json:"maxEdge"`
		Format  string          `json:"format"`
	}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("screenshot 参数非法: %w", err)
		}
	}
	req := screen.Request{Monitor: screen.MonitorActive, Region: in.Region, MaxEdge: in.MaxEdge, Format: in.Format}
	if len(in.Monitor) > 0 && string(in.Monitor) != "null" {
		var idx int
		if json.Unmarshal(in.Monitor, &idx) == nil {
			req.Monitor = idx
		} else {
			var which string
			if err := json.Unmarshal(in.Monitor, &which); err != nil {
				return nil, fmt.Errorf("monitor 只能是 active、primary 或索引")
			}
			switch strings.ToLower(strings.TrimSpace(which)) {
			case "", "active":
				req.Monitor = screen.MonitorActive
			case "primary":
				mons, err := e.screen.Monitors(ctx)
				if err != nil {
					return nil, err
				}
				found := -1
				for _, m := range mons {
					if m.Primary {
						found = m.Index
						break
					}
				}
				if found < 0 {
					return nil, fmt.Errorf("没有主显示器")
				}
				req.Monitor = found
			default:
				if _, err := fmt.Sscanf(which, "%d", &idx); err != nil {
					return nil, fmt.Errorf("monitor 只能是 active、primary 或索引")
				}
				req.Monitor = idx
			}
		}
	}
	cap, err := e.screen.Capture(ctx, req)
	if err != nil {
		return nil, err
	}
	return json.Marshal(ScreenshotResult{Monitor: displayInfo(cap.Monitor), SourceWidth: cap.SourceWidth,
		SourceHeight: cap.SourceHeight, Scale: cap.Scale, ImageWidth: cap.Image.Width, ImageHeight: cap.Image.Height,
		MimeType: cap.Image.MimeType, ImageBase64: base64.StdEncoding.EncodeToString(cap.Image.Data)})
}

func (e *Engine) scriptRun(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Name  string       `json:"name"`
		Steps []ScriptStep `json:"steps"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("script.run 参数非法: %w", err)
	}
	if len(in.Steps) == 0 || len(in.Steps) > 100 {
		return nil, fmt.Errorf("script.run 需要 1–100 个 steps")
	}
	script := Script{Name: in.Name, At: time.Now().Format("2006-01-02 15:04:05"), Steps: in.Steps, OK: true}
	for _, step := range in.Steps {
		if err := ctx.Err(); err != nil {
			// 取消后不再执行后续步骤（已执行的步骤不回滚）。
			script.OK = false
			script.Error = err.Error()
			break
		}
		method := strings.TrimSpace(step.Method)
		if method != "" && !strings.HasPrefix(method, "computer.") {
			method = "computer." + method
		}
		if method == "computer.script.run" {
			script.OK = false
			script.Error = "script.run 不能递归调用自身"
			break
		}
		if method == "computer.takeover.set" || method == "computer.clipboard.set" {
			script.OK = false
			script.Error = strings.TrimPrefix(method, "computer.") + " 只供操作界面使用，不能出现在脚本里"
			break
		}
		if _, err := e.Handle(ctx, method, step.Params); err != nil {
			script.OK = false
			script.Error = fmt.Sprintf("%s: %v", method, err)
			break
		}
	}
	e.mu.Lock()
	e.scripts = append([]Script{script}, e.scripts...)
	if len(e.scripts) > 100 {
		e.scripts = e.scripts[:100]
	}
	e.mu.Unlock()
	return json.Marshal(script)
}

func (e *Engine) scriptList() (json.RawMessage, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return json.Marshal(append([]Script(nil), e.scripts...))
}

func (e *Engine) historyList(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal(params, &in)
	if in.Limit <= 0 || in.Limit > 300 {
		in.Limit = 100
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := append([]HistoryEntry(nil), e.history...)
	if len(out) > in.Limit {
		out = out[len(out)-in.Limit:]
	}
	return json.Marshal(out)
}
