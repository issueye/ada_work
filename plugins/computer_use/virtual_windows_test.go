//go:build windows

package computeruse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	fxRegisterClassExW = user32.NewProc("RegisterClassExW")
	fxCreateWindowExW  = user32.NewProc("CreateWindowExW")
	fxDefWindowProcW   = user32.NewProc("DefWindowProcW")
	fxGetMessageW      = user32.NewProc("GetMessageW")
	fxTranslateMessage = user32.NewProc("TranslateMessage")
	fxDispatchMessageW = user32.NewProc("DispatchMessageW")
	fxPostQuitMessage  = user32.NewProc("PostQuitMessage")
	fxSetWindowTextW   = user32.NewProc("SetWindowTextW")
	fxSetFocus         = user32.NewProc("SetFocus")
	fxLoadCursorW      = user32.NewProc("LoadCursorW")
	fxSendMessageW     = user32.NewProc("SendMessageW")
	fxGetCursorPos     = user32.NewProc("GetCursorPos")
	fxGetForegroundWnd = user32.NewProc("GetForegroundWindow")
	fxGetModuleHandleW = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

type fxWndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type fxMSG struct {
	HWND    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

type fxPoint struct{ X, Y int32 }

var fxCounter int

func fxLog(format string, args ...any) {
	path := os.Getenv("ADA_VDESK_FIXTURE_LOG")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, format+"\n", args...)
}

var fxWndProc = syscall.NewCallback(func(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case 0x0111: // WM_COMMAND
		id := int(wParam & 0xffff)
		code := int((wParam >> 16) & 0xffff)
		if id == 201 && code == 0 { // BN_CLICKED
			fxCounter++
			title := fmt.Sprintf("Ada 虚拟桌面夹具 clicks=%d", fxCounter)
			p, _ := syscall.UTF16PtrFromString(title)
			fxSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
			fxLog("button clicked counter=%d", fxCounter)
			return 0
		}
	case 0x0002: // WM_DESTROY
		fxPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := fxDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
})

// TestVirtualFixtureProcess 是子进程模式：被虚拟桌面后端启动后，在私有 Desktop
// 上创建一个标准 Win32 父窗口 + 多行 Edit + Button，然后在本线程跑消息循环。
// 普通 `go test` 中环境变量未设置，只做 Skip，不创建任何窗口。
func TestVirtualFixtureProcess(t *testing.T) {
	if os.Getenv("ADA_VDESK_FIXTURE") != "1" {
		t.Skip("仅在虚拟桌面集成测试的子进程中运行")
	}
	runtime.LockOSThread()
	hInst, _, _ := fxGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("AdaVDeskFixtureWnd")
	wc := fxWndClassEx{}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.Style = 0x0003 // CS_VREDRAW | CS_HREDRAW
	wc.LpfnWndProc = fxWndProc
	wc.HInstance = uintptr(hInst)
	wc.HCursor, _, _ = fxLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc.HbrBackground = 6                            // COLOR_WINDOW + 1
	wc.LpszClassName = className
	if atom, _, errno := fxRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		fxLog("RegisterClassExW failed: %v", errno)
		t.Fatalf("RegisterClassExW failed: %v", errno)
	}
	title, _ := syscall.UTF16PtrFromString("Ada 虚拟桌面夹具 clicks=0")
	top, _, errno := fxCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		uintptr(0x00CF0000|0x10000000), 120, 120, 640, 520, 0, 0, uintptr(hInst), 0)
	if top == 0 {
		fxLog("CreateWindowExW parent failed: %v", errno)
		t.Fatalf("CreateWindowExW parent failed: %v", errno)
	}
	editClass, _ := syscall.UTF16PtrFromString("EDIT")
	empty, _ := syscall.UTF16PtrFromString("")
	editStyle := uintptr(0x40000000 | 0x10000000 | 0x00800000 | 0x00200000 | 0x0004 | 0x0040 | 0x1000)
	edit, _, errno := fxCreateWindowExW.Call(0x00000200, uintptr(unsafe.Pointer(editClass)), uintptr(unsafe.Pointer(empty)),
		editStyle, 20, 20, 580, 370, top, 101, uintptr(hInst), 0)
	if edit == 0 {
		fxLog("CreateWindowExW edit failed: %v", errno)
		t.Fatalf("CreateWindowExW edit failed: %v", errno)
	}
	buttonClass, _ := syscall.UTF16PtrFromString("BUTTON")
	buttonText, _ := syscall.UTF16PtrFromString("点击计数 +1")
	buttonStyle := uintptr(0x40000000 | 0x10000000 | 0x00010000)
	button, _, errno := fxCreateWindowExW.Call(0, uintptr(unsafe.Pointer(buttonClass)), uintptr(unsafe.Pointer(buttonText)),
		buttonStyle, 20, 420, 180, 36, top, 201, uintptr(hInst), 0)
	if button == 0 {
		fxLog("CreateWindowExW button failed: %v", errno)
		t.Fatalf("CreateWindowExW button failed: %v", errno)
	}
	fxSetFocus.Call(edit)
	fxLog("ready top=%#x edit=%#x button=%#x", top, edit, button)
	var msg fxMSG
	for {
		r, _, _ := fxGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			fxLog("GetMessage ended r=%d", int32(r))
			return
		}
		fxTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		fxDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func TestVirtualBackendAvoidsRealInputAPIs(t *testing.T) {
	files, err := filepath.Glob("virtual_*_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 4 {
		t.Fatalf("应找到虚拟后端源文件，实际 %v", files)
	}
	forbidden := []string{"SendInput", "SetCursorPos", "mouse_event", "keybd_event", "SwitchDesktop",
		"sendUnicode(", "mouseEvent(", "mouseEventData(", "setCursorPos("}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for i, line := range strings.Split(string(raw), "\n") {
			code := line
			if at := strings.Index(code, "//"); at >= 0 {
				code = code[:at]
			}
			for _, token := range forbidden {
				if strings.Contains(code, token) {
					t.Fatalf("%s:%d 虚拟后端不得使用真实桌面输入 API %q: %s", name, i+1, token, strings.TrimSpace(line))
				}
			}
		}
	}
	if checked < 4 {
		t.Fatalf("只检查了 %d 个生产文件", checked)
	}
}

func TestDesktopModeResolution(t *testing.T) {
	if _, err := NewEngineWithMode("virtual"); err != nil {
		t.Fatalf("virtual 模式应可创建: %v", err)
	}
	inter, err := NewEngineWithMode("interactive")
	if err != nil || inter.virtual != nil {
		t.Fatalf("interactive 模式不应装虚拟后端: err=%v", err)
	}
	if _, err := NewEngineWithMode("bogus"); err == nil {
		t.Fatal("未知模式应报错")
	}
}

func fxCursor(t *testing.T) fxPoint {
	t.Helper()
	// 在线程局部 DPI 上下文下读物理坐标：goroutine 可能被调度到不同的 OS 线程，
	// 不同 DPI 感知会给出不同虚拟化坐标，不能当成真实光标移动。
	ch := make(chan fxPoint, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := vSetThreadDpiAwareness.Find(); err == nil {
			if prev, _, _ := vSetThreadDpiAwareness.Call(vPerMonitorV2); prev != 0 {
				defer vSetThreadDpiAwareness.Call(prev)
			}
		}
		var p fxPoint
		if r, _, errno := fxGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); r == 0 {
			t.Errorf("GetCursorPos: %v", errno)
		}
		ch <- p
	}()
	return <-ch
}

func fxForeground() uintptr {
	h, _, _ := fxGetForegroundWnd.Call()
	return h
}

func fxSend(hwnd uintptr, msg, wParam, lParam uintptr) uintptr {
	r, _, _ := fxSendMessageW.Call(hwnd, msg, wParam, lParam)
	return r
}

func fxControlText(hwnd uintptr) string {
	n := int(fxSend(hwnd, 0x000E, 0, 0)) // WM_GETTEXTLENGTH
	if n < 0 {
		n = 0
	}
	buf := make([]uint16, n+1)
	fxSend(hwnd, 0x000D, uintptr(n+1), uintptr(unsafe.Pointer(&buf[0]))) // WM_GETTEXT
	return syscall.UTF16ToString(buf[:n])
}

func fxWindowTitle(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLen.Call(hwnd)
	buf := make([]uint16, int(n)+1)
	procGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf[:n])
}

func fxPoll(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待超时：%s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func fxCannot(t *testing.T, e *Engine, method string, params any) error {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Handle(context.Background(), method, raw)
	return err
}

func fxMust(t *testing.T, e *Engine, method string, params any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.Handle(context.Background(), method, raw)
	if err != nil {
		t.Fatalf("%s 失败: %v", method, err)
	}
	return out
}

func fxReadFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// TestVirtualPrivateDesktopEndToEnd 在真实 Windows 私有 Desktop 上做端到端验证：
// 启动独立 Win32 夹具进程，截图、UIA、键入、按键、鼠标移动/点击/滚动、后台窗口
// 定向输入、Job 终止与 reset 后复用；真实桌面光标/前台只做诊断采样（外部用户或系统
// 可能同时活动），不调用真实输入 API 由 TestVirtualBackendAvoidsRealInputAPIs 静态守卫。
func TestVirtualPrivateDesktopEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "fixture.log")
	t.Setenv("ADA_VDESK_FIXTURE", "1")
	t.Setenv("ADA_VDESK_FIXTURE_LOG", logPath)

	cursorBefore := fxCursor(t)
	foregroundBefore := fxForeground()
	// 用户/系统可能同时在真实桌面移动鼠标或切换窗口（本机实测外部抖动可达数十像素，
	// 线程 DPI 上下文取整也可能造成 1px 差）。因此运行时只记录诊断，不把外部变化
	// 误判成后端抢输入；隔离的硬断言是 TestVirtualBackendAvoidsRealInputAPIs 的静态守卫。
	fxObserveRealDesktop := func(stage string) {
		if got := fxCursor(t); got != cursorBefore {
			t.Logf("[诊断] %s 期间真实光标 %v → %v（可能来自外部用户/系统或 DPI 取整；虚拟后端无真实输入 API）", stage, cursorBefore, got)
		}
		if got := fxForeground(); got != foregroundBefore {
			t.Logf("[诊断] %s 期间真实前台窗口 %#x → %#x（可能来自外部切换）", stage, foregroundBefore, got)
		}
	}
	e, err := NewEngineWithMode("virtual")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)

	rawLaunch, err := json.Marshal(map[string]any{
		"path": exe, "args": []string{"-test.run=^TestVirtualFixtureProcess$", "-test.count=1"}, "waitMs": 8000,
	})
	if err != nil {
		t.Fatal(err)
	}
	launchRaw, err := e.Handle(context.Background(), "computer.app.launch", rawLaunch)
	if err != nil {
		t.Fatalf("启动夹具失败: %v\n夹具日志：%s", err, fxReadFile(logPath))
	}
	var launched launchResult
	if err := json.Unmarshal(launchRaw, &launched); err != nil {
		t.Fatalf("launch 响应非法: %s err=%v", launchRaw, err)
	}
	if !launched.OK || !launched.WindowReady || launched.HWND == 0 || launched.PID == 0 {
		t.Fatalf("夹具窗口未就绪: %+v\n夹具日志：%s", launched, fxReadFile(logPath))
	}
	if !strings.HasPrefix(launched.DesktopName, "AdaVirtual-") {
		t.Fatalf("私有桌面名称异常: %q", launched.DesktopName)
	}
	if !strings.Contains(launched.Title, "Ada 虚拟桌面夹具") {
		t.Fatalf("启动返回的标题不含夹具名: %+v 日志=%s", launched, fxReadFile(logPath))
	}
	top := launched.HWND
	var edit, button uintptr
	for _, ch := range vChildWindows(top) {
		switch ch.Class {
		case "Edit":
			edit = ch.HWND
		case "Button":
			button = ch.HWND
		}
	}
	if edit == 0 || button == 0 {
		t.Fatalf("找不到夹具子控件 edit=%#x button=%#x 日志=%s", edit, button, fxReadFile(logPath))
	}
	fxObserveRealDesktop("启动私有桌面应用")

	// 状态、窗口清单与显示器。
	var st desktopStatus
	if err := json.Unmarshal(fxMust(t, e, "computer.desktop.status", map[string]any{}), &st); err != nil {
		t.Fatal(err)
	}
	if st.Mode != "virtual" || st.Backend != "private-desktop" || !st.Isolated || !st.Created || st.OK {
		t.Fatalf("status 字段异常: %+v", st)
	}
	if st.DesktopName != launched.DesktopName || st.ActiveHWND != top || len(st.Apps) != 1 || !st.Apps[0].Running {
		t.Fatalf("status 应用/活动窗口异常: %+v", st)
	}
	var topInfo windowInfo
	for _, w := range st.Windows {
		if w.HWND == top {
			topInfo = w
		}
	}
	if topInfo.HWND == 0 || topInfo.Class != "AdaVDeskFixtureWnd" || topInfo.PID != launched.PID {
		t.Fatalf("status 窗口清单缺少夹具: %+v", st.Windows)
	}
	winsRaw := fxMust(t, e, "computer.window.list", map[string]any{})
	var listed []windowInfo
	if err := json.Unmarshal(winsRaw, &listed); err != nil {
		t.Fatal(err)
	}
	seenTop := false
	for _, w := range listed {
		if w.HWND == top {
			seenTop = true
		}
		if foregroundBefore != 0 && w.HWND == foregroundBefore {
			t.Fatalf("虚拟 window.list 泄露了用户真实桌面的窗口 %#x", w.HWND)
		}
	}
	if !seenTop {
		t.Fatalf("window.list 不含夹具窗口: %s", winsRaw)
	}
	dispRaw := fxMust(t, e, "computer.displays", map[string]any{})
	var mons []DisplayInfo
	if err := json.Unmarshal(dispRaw, &mons); err != nil || len(mons) == 0 {
		t.Fatalf("displays 非法: %s err=%v", dispRaw, err)
	}

	// 截图：整屏合成应包含白色 Edit 区域与深色画布背景；再验证 maxEdge 缩放。
	shotRaw := fxMust(t, e, "computer.screenshot", map[string]any{"monitor": "primary", "maxEdge": 4096, "format": "png"})
	var shot ScreenshotResult
	if err := json.Unmarshal(shotRaw, &shot); err != nil {
		t.Fatal(err)
	}
	if shot.Backend != "virtual" || shot.CapturedWindows < 1 || shot.MimeType != "image/png" || shot.ImageBase64 == "" {
		t.Fatalf("虚拟截图元数据异常: backend=%q captured=%d mime=%q", shot.Backend, shot.CapturedWindows, shot.MimeType)
	}
	pngBytes, err := base64.StdEncoding.DecodeString(shot.ImageBase64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("虚拟截图不是有效 PNG: %v", err)
	}
	if img.Bounds().Dx() != shot.SourceWidth || img.Bounds().Dy() != shot.SourceHeight {
		t.Fatalf("4096 上限下不应缩放: image=%v source=%dx%d", img.Bounds(), shot.SourceWidth, shot.SourceHeight)
	}
	// 屏幕左上角属于合成画布背景；夹具窗口客户区中心应是 Edit 的白底。
	br, bgc, bb, _ := img.At(0, 0).RGBA()
	if r, g, b := br>>8, bgc>>8, bb>>8; r != 28 || g != 31 || b != 36 {
		t.Fatalf("虚拟画布背景像素异常: (%d,%d,%d)", r, g, b)
	}
	cx := topInfo.X - shot.Monitor.X + topInfo.Width/2
	cy := topInfo.Y - shot.Monitor.Y + topInfo.Height/2
	if cx < 0 || cy < 0 || cx >= img.Bounds().Dx() || cy >= img.Bounds().Dy() {
		t.Fatalf("夹具窗口不在主屏范围: top=%+v monitor=%+v image=%v", topInfo, shot.Monitor, img.Bounds())
	}
	cr, cg, cb, _ := img.At(cx, cy).RGBA()
	if r, g, b := cr>>8, cg>>8, cb>>8; r < 200 || g < 200 || b < 200 {
		t.Fatalf("夹具 Edit 中心像素应为浅色，实际 (%d,%d,%d) 位置 %v", r, g, b, [2]int{cx, cy})
	}
	scaledRaw := fxMust(t, e, "computer.screenshot", map[string]any{"monitor": "primary", "maxEdge": 640, "format": "png"})
	var scaled ScreenshotResult
	if err := json.Unmarshal(scaledRaw, &scaled); err != nil {
		t.Fatal(err)
	}
	if scaled.ImageWidth > 640 || scaled.ImageHeight > 640 || scaled.ImageWidth <= 0 || scaled.Backend != "virtual" {
		t.Fatalf("maxEdge=640 缩放结果异常: %+v", scaled)
	}
	if scaled.Scale <= 0 || scaled.Scale > 1 {
		t.Fatalf("缩放比例异常: %v", scaled.Scale)
	}

	// 私有桌面内的 UIA：PowerShell 助手必须启动在私有 Desktop 上才能看到夹具。
	uiaRaw := fxMust(t, e, "computer.uia.list", map[string]any{"maxElements": 60})
	var uia struct {
		Elements []struct {
			Name  string `json:"name"`
			Type  string `json:"type"`
			Class string `json:"className"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(uiaRaw, &uia); err != nil {
		t.Fatalf("UIA 响应非法: %v raw=%s", err, uiaRaw[:minInt(len(uiaRaw), 400)])
	}
	foundUIA := false
	for _, el := range uia.Elements {
		if strings.Contains(el.Name, "Ada 虚拟桌面夹具") || el.Class == "AdaVDeskFixtureWnd" {
			foundUIA = true
		}
	}
	if !foundUIA {
		t.Fatalf("私有桌面 UIA 未看到夹具窗口: %s", uiaRaw[:minInt(len(uiaRaw), 1200)])
	}

	// 键盘文本定向到 Edit 子控件（不是顶层外壳）；先不点击，验证控件推断。
	fxMust(t, e, "computer.keyboard.type", map[string]any{"text": "hello 世界"})
	fxPoll(t, "Edit 收到第一段文本", 2*time.Second, func() bool { return fxControlText(edit) == "hello 世界" })
	if err := fxCannot(t, e, "computer.keyboard.key", map[string]any{"key": "ctrl+a"}); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("带修饰键的组合键应明确报不支持，而不是假成功: %v", err)
	}
	fxMust(t, e, "computer.keyboard.key", map[string]any{"key": "enter"})
	fxPoll(t, "Enter 产生换行", 2*time.Second, func() bool {
		text := fxControlText(edit)
		return text == "hello 世界\r\n" || text == "hello 世界\r"
	})
	fxMust(t, e, "computer.keyboard.type", map[string]any{"text": "第二行"})
	fxPoll(t, "Edit 收到第二行", 2*time.Second, func() bool {
		text := fxControlText(edit)
		return strings.HasSuffix(text, "\r\n第二行") || strings.HasSuffix(text, "\r第二行")
	})
	fxObserveRealDesktop("键盘输入")

	// 鼠标：只移动虚拟指针并投递定向消息；点击命中 Button 触发计数。
	buttonRect := imageRectOf(t, button)
	bx := (buttonRect.Min.X + buttonRect.Max.X) / 2
	by := (buttonRect.Min.Y + buttonRect.Max.Y) / 2
	fxMust(t, e, "computer.mouse.move", map[string]any{"x": bx, "y": by})
	fxObserveRealDesktop("mouse.move")
	var moved desktopStatus
	_ = json.Unmarshal(fxMust(t, e, "computer.desktop.status", map[string]any{}), &moved)
	if moved.Pointer == nil || moved.Pointer.X != bx || moved.Pointer.Y != by {
		t.Fatalf("虚拟指针未更新: %+v", moved.Pointer)
	}
	clickRaw := fxMust(t, e, "computer.mouse.click", map[string]any{"button": "left"})
	if !strings.Contains(string(clickRaw), `"ok":true`) {
		t.Fatalf("mouse.click 回执非法: %s", clickRaw)
	}
	fxPoll(t, "Button 收到虚拟点击", 2*time.Second, func() bool {
		return strings.Contains(fxWindowTitle(top), "clicks=1")
	})
	fxObserveRealDesktop("mouse.click")
	// 点击非输入控件后，键入仍应落到 Edit（不把 WM_CHAR 错发给 Button）。
	fxMust(t, e, "computer.keyboard.type", map[string]any{"text": " 续写"})
	fxPoll(t, "点击按钮后继续键入 Edit", 2*time.Second, func() bool {
		return strings.HasSuffix(fxControlText(edit), "第二行 续写")
	})

	// window.type 用顶层 HWND 路由到输入控件；也接受明确的子控件 HWND。
	fxMust(t, e, "computer.window.type", map[string]any{"hwnd": top, "text": " via-window"})
	fxPoll(t, "window.type 顶层路由", 2*time.Second, func() bool {
		return strings.HasSuffix(fxControlText(edit), "续写 via-window")
	})
	fxMust(t, e, "computer.window.type", map[string]any{"hwnd": edit, "text": " child"})
	fxPoll(t, "window.type 子控件直投", 2*time.Second, func() bool {
		return strings.HasSuffix(fxControlText(edit), "via-window child")
	})
	// window.click 的 x/y 是顶层客户区坐标；后端换算成屏幕坐标并命中 Button。
	originX, originY, ok := clientToScreen(top, 0, 0)
	if !ok {
		t.Fatal("ClientToScreen 顶层失败")
	}
	fxMust(t, e, "computer.window.click", map[string]any{"hwnd": top, "x": bx - originX, "y": by - originY, "button": "left"})
	fxPoll(t, "window.click 顶层客户区坐标命中 Button", 2*time.Second, func() bool {
		return strings.Contains(fxWindowTitle(top), "clicks=2")
	})
	if err := fxCannot(t, e, "computer.window.click", map[string]any{"hwnd": uintptr(0x7ffffffe), "x": 1, "y": 1}); err == nil || !strings.Contains(err.Error(), "不属于") {
		t.Fatalf("非私有桌面 hwnd 必须被拒绝: %v", err)
	}
	// 滚轮定向到虚拟指针下的 Edit。
	editRect := imageRectOf(t, edit)
	ex := (editRect.Min.X + editRect.Max.X) / 2
	ey := (editRect.Min.Y + editRect.Max.Y) / 2
	fxMust(t, e, "computer.mouse.move", map[string]any{"x": ex, "y": ey})
	fxMust(t, e, "computer.mouse.scroll", map[string]any{"delta": -120})
	fxObserveRealDesktop("mouse.scroll 及全部输入")
	if strings.TrimSpace(fxControlText(edit)) == "" {
		t.Fatal("经过全部输入后 Edit 不应为空")
	}
	// 拖拽两端：down 在 Edit 上按下、move、up 释放，均定向投递。
	fxMust(t, e, "computer.mouse.down", map[string]any{"x": ex, "y": ey, "button": "left"})
	fxMust(t, e, "computer.mouse.move", map[string]any{"x": ex + 10, "y": ey})
	fxMust(t, e, "computer.mouse.up", map[string]any{"x": ex + 10, "y": ey, "button": "left"})
	// 窗口切换：focus 只改活动窗口记录；foreign hwnd 拒绝。
	fxMust(t, e, "computer.window.focus", map[string]any{"hwnd": top})
	if err := fxCannot(t, e, "computer.window.focus", map[string]any{"hwnd": uintptr(0x7ffffffe)}); err == nil {
		t.Fatal("window.focus 非私有桌面 hwnd 必须被拒绝")
	}
	// 手动接管：开启后机器人写操作被拒，manual 调用照常，退出后恢复。
	fxMust(t, e, "computer.takeover.set", map[string]any{"on": true, "manual": true})
	var stTake desktopStatus
	_ = json.Unmarshal(fxMust(t, e, "computer.desktop.status", map[string]any{}), &stTake)
	if !stTake.Takeover {
		t.Fatalf("接管后 status 应带 takeover:true: %+v", stTake)
	}
	if err := fxCannot(t, e, "computer.mouse.click", map[string]any{"x": ex, "y": ey}); err == nil || !strings.Contains(err.Error(), "手动接管中") {
		t.Fatalf("接管期间机器人点击应被拒绝: %v", err)
	}
	fxMust(t, e, "computer.mouse.click", map[string]any{"x": ex, "y": ey, "manual": true})
	fxMust(t, e, "computer.takeover.set", map[string]any{"on": false, "manual": true})

	// 不存在的应用应在启动阶段报错，而不是悄悄启动到用户桌面。
	if err := fxCannot(t, e, "computer.app.launch", map[string]any{"path": `Z:\ada-no-such-app\missing.exe`, "waitMs": 0}); err == nil {
		t.Fatal("不存在的 path 应报错")
	}

	// reset 终止 Job 中全部进程并清空虚拟状态；复用同一个 Desktop 对象，
	// 用户真实桌面不受影响，随后可立即再次 launch。
	resetRaw := fxMust(t, e, "computer.desktop.reset", map[string]any{})
	var reset desktopStatus
	if err := json.Unmarshal(resetRaw, &reset); err != nil {
		t.Fatal(err)
	}
	if !reset.OK || !reset.Created || reset.DesktopName != launched.DesktopName || len(reset.Apps) != 0 || reset.ActiveHWND != 0 || reset.Pointer != nil || len(reset.Windows) != 0 {
		t.Fatalf("reset 后状态异常: %+v", reset)
	}
	fxPoll(t, "夹具窗口随 Job 终止消失", 3*time.Second, func() bool {
		alive, _, _ := procIsWindow.Call(top)
		return alive == 0
	})
	fxPoll(t, "夹具进程随 Job 终止退出", 3*time.Second, func() bool { return !vProcessAlive(launched.PID) })
	fxObserveRealDesktop("desktop.reset")
	// reset 幂等，并可在同一 worker 的同一 Desktop 上重新启动应用。
	_ = fxMust(t, e, "computer.desktop.reset", map[string]any{})
	rawSecond, _ := json.Marshal(map[string]any{"path": exe, "args": []string{"-test.run=^TestVirtualFixtureProcess$", "-test.count=1"}, "waitMs": 8000})
	secondRaw, err := e.Handle(context.Background(), "computer.app.launch", rawSecond)
	if err != nil {
		t.Fatalf("reset 后重新启动夹具失败: %v\n夹具日志：%s", err, fxReadFile(logPath))
	}
	var second launchResult
	if err := json.Unmarshal(secondRaw, &second); err != nil {
		t.Fatal(err)
	}
	if !second.OK || !second.WindowReady || second.DesktopName != launched.DesktopName || second.HWND == 0 || second.PID == 0 {
		t.Fatalf("reset 后应复用私有 Desktop 并得到新窗口: first=%q second=%+v", launched.DesktopName, second)
	}
	// 新会话只有新夹具，旧窗口/指针/活动控件不残留。
	var st2 desktopStatus
	_ = json.Unmarshal(fxMust(t, e, "computer.desktop.status", map[string]any{}), &st2)
	if len(st2.Apps) != 1 || st2.ActiveHWND != second.HWND || st2.Pointer != nil {
		t.Fatalf("reset 后重新 launch 的状态有残留: %+v", st2)
	}
	// 关闭窗口走 WM_CLOSE，停止应用只接受已登记 pid。
	fxMust(t, e, "computer.window.close", map[string]any{"hwnd": second.HWND})
	fxPoll(t, "window.close 后夹具窗口消失", 3*time.Second, func() bool {
		alive, _, _ := procIsWindow.Call(second.HWND)
		return alive == 0
	})
	if err := fxCannot(t, e, "computer.app.stop", map[string]any{"pid": uint32(0x7ffffffe)}); err == nil {
		t.Fatal("app.stop 未登记 pid 必须被拒绝")
	}
	fxMust(t, e, "computer.app.stop", map[string]any{"pid": second.PID})
	fxPoll(t, "app.stop 后夹具进程退出", 3*time.Second, func() bool { return !vProcessAlive(second.PID) })
	if _, err := e.Handle(context.Background(), "computer.desktop.reset", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
}

func imageRectOf(t *testing.T, hwnd uintptr) image.Rectangle {
	t.Helper()
	var rect image.Rectangle
	err := vWithPhysicalPixels(func() error {
		rect = vInspectWindow(hwnd).Rect
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return rect
}
