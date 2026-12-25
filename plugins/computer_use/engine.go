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
	Time       string `json:"time"`
	Method     string `json:"method"`
	Input      string `json:"input,omitempty"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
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
		{"computer.keyboard.type", "输入文本", `{"text":"hello"}`},
		{"computer.keyboard.key", "按键/组合键", `{"key":"ctrl+c"}`},
		{"computer.uia.list", "通过 Windows UI Automation 读取无障碍元素树", `{"maxElements":80}`},
		{"computer.window.list", "列出可见顶层窗口", `{}`},
		{"computer.window.click", "后台窗口点击（PostMessage，不移动用户光标）", `{"hwnd":1234,"x":40,"y":20,"button":"left"}`},
		{"computer.window.type", "后台窗口输入文本（PostMessage WM_CHAR）", `{"hwnd":1234,"text":"hello"}`},
		{"computer.script.run", "按步骤运行脚本并记录", `{"name":"demo","steps":[{"method":"mouse.move","params":{"x":10,"y":10}}]}`},
		{"computer.script.list", "列出脚本", `{}`},
		{"computer.history.list", "列出操作记录", `{"limit":100}`},
		{"computer.history.clear", "清空操作记录", `{}`},
		{"computer.desktop.status", "查看桌面后端模式、私有 Desktop 名称、应用窗口与虚拟指针", `{}`},
		{"computer.desktop.reset", "终止私有 Desktop 中全部应用并清空会话状态（复用桌面对象，不影响用户桌面）", `{}`},
		{"computer.app.launch", "在私有虚拟桌面中启动 GUI 应用并等待窗口出现", `{"path":"notepad.exe","args":[],"waitMs":4000,"maximize":false}`},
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
		case "computer.desktop.status":
			return e.virtual.status(params)
		case "computer.desktop.reset":
			return e.virtual.reset(params)
		case "computer.app.launch":
			return e.virtual.appLaunch(params)
		}
	}
	switch method {
	case "computer.desktop.status":
		return json.Marshal(desktopStatus{Mode: "interactive", Backend: "user-desktop", Apps: []virtualAppInfo{}})
	case "computer.preview":
		return nil, fmt.Errorf("computer_use: computer.preview 仅用于私有虚拟桌面；交互模式不会自动截取用户真实屏幕")
	case "computer.desktop.reset":
		return nil, fmt.Errorf("computer_use: 当前是交互桌面模式，没有私有 Desktop 可重置")
	case "computer.app.launch":
		return nil, fmt.Errorf("computer_use: 当前是交互桌面模式；请以 --desktop virtual 或 ADA_COMPUTER_DESKTOP=virtual 启动 computer_use 后再在私有桌面启动应用")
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
	out, err := e.dispatch(ctx, method, params)
	// 操作界面每秒轮询状态/预览与列表；这些观察类方法若也写入环形历史，会很快把
	// 真正的鼠标/键盘/启动操作挤出最近 300 条，因此只执行不记账。
	if isObservationMethod(method) {
		return out, err
	}
	entry := HistoryEntry{Time: time.Now().Format("2006-01-02 15:04:05"), Method: strings.TrimPrefix(method, "computer."),
		Input: summarizeInput(method, params), OK: err == nil, DurationMs: time.Since(start).Milliseconds()}
	if err != nil {
		entry.Error = err.Error()
	}
	e.mu.Lock()
	e.history = append(e.history, entry)
	if len(e.history) > 300 {
		e.history = append([]HistoryEntry(nil), e.history[len(e.history)-300:]...)
	}
	e.mu.Unlock()
	return out, err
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
