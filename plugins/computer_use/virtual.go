package computeruse

import "encoding/json"

// windowInfo 是 computer.window.list 的顶层窗口描述，交互与虚拟后端共用。
type windowInfo struct {
	HWND   uintptr `json:"hwnd"`
	Title  string  `json:"title"`
	Class  string  `json:"class"`
	PID    uint32  `json:"pid"`
	X      int     `json:"x"`
	Y      int     `json:"y"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
}

type virtualPointerInfo struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// virtualAppInfo 是私有 Desktop 中由 computer.app.launch 启动的应用快照。
type virtualAppInfo struct {
	PID         uint32   `json:"pid"`
	LauncherPID uint32   `json:"launcherPid,omitempty"`
	Path        string   `json:"path,omitempty"`
	Args        []string `json:"args,omitempty"`
	Cwd         string   `json:"cwd,omitempty"`
	StartedAt   string   `json:"startedAt,omitempty"`
	HWND        uintptr  `json:"hwnd,omitempty"`
	Title       string   `json:"title,omitempty"`
	Class       string   `json:"class,omitempty"`
	Running     bool     `json:"running"`
}

// desktopStatus 是 computer.desktop.status 的响应；reset 成功时带 ok:true。
type desktopStatus struct {
	OK          bool                `json:"ok,omitempty"`
	Mode        string              `json:"mode"`
	Backend     string              `json:"backend"`
	Isolated    bool                `json:"isolated"`
	Created     bool                `json:"created"`
	DesktopName string              `json:"desktopName,omitempty"`
	ActiveHWND  uintptr             `json:"activeHwnd,omitempty"`
	Pointer     *virtualPointerInfo `json:"pointer,omitempty"`
	Apps        []virtualAppInfo    `json:"apps"`
	Windows     []windowInfo        `json:"windows,omitempty"`
	// PreviewFrames 是操作界面 computer.preview 已成功返回的帧数（仅诊断/测试用）。
	PreviewFrames uint64 `json:"previewFrames,omitempty"`
	// Takeover 是手动接管锁状态，由 Engine 在 desktop.status 响应上补齐。
	Takeover bool `json:"takeover,omitempty"`
}

// launchResult 是 computer.app.launch 的响应。
type launchResult struct {
	OK          bool    `json:"ok"`
	PID         uint32  `json:"pid"`
	LauncherPID uint32  `json:"launcherPid,omitempty"`
	HWND        uintptr `json:"hwnd,omitempty"`
	Title       string  `json:"title,omitempty"`
	Class       string  `json:"class,omitempty"`
	DesktopName string  `json:"desktopName,omitempty"`
	WindowReady bool    `json:"windowReady"`
	Exited      bool    `json:"exited,omitempty"`
	ExitCode    uint32  `json:"exitCode,omitempty"`
	WaitedMs    int64   `json:"waitedMs"`
	Message     string  `json:"message,omitempty"`
}

// virtualBackend 是 computer_use 的可切换桌面后端：interactive 直接用用户真实
// 桌面；virtual 在 Windows 上创建私有 Desktop 对象，只操作该桌面里的应用。
// 工具层的方法名不变，由 Engine 按启动模式路由，模型不需要学习另一套接口。
type virtualBackend interface {
	displays(json.RawMessage) (json.RawMessage, error)
	screenshot(json.RawMessage) (json.RawMessage, error)
	preview(json.RawMessage) (json.RawMessage, error)
	mouseMove(json.RawMessage) (json.RawMessage, error)
	mouseClick(json.RawMessage) (json.RawMessage, error)
	mouseScroll(json.RawMessage) (json.RawMessage, error)
	mouseDown(json.RawMessage) (json.RawMessage, error)
	mouseUp(json.RawMessage) (json.RawMessage, error)
	keyboardType(json.RawMessage) (json.RawMessage, error)
	keyboardKey(json.RawMessage) (json.RawMessage, error)
	uiaList(json.RawMessage) (json.RawMessage, error)
	windowList(json.RawMessage) (json.RawMessage, error)
	windowClick(json.RawMessage) (json.RawMessage, error)
	windowType(json.RawMessage) (json.RawMessage, error)
	windowFocus(json.RawMessage) (json.RawMessage, error)
	windowClose(json.RawMessage) (json.RawMessage, error)
	appLaunch(json.RawMessage) (json.RawMessage, error)
	appStop(json.RawMessage) (json.RawMessage, error)
	status(json.RawMessage) (json.RawMessage, error)
	reset(json.RawMessage) (json.RawMessage, error)
	Close()
}
