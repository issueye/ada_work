//go:build windows

package computeruse

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"ada_chat/computer_use/internal/screen"
)

// virtualDesktop 是轻量虚拟桌面后端：在当前的 Window Station 里创建私有
// Desktop 对象，把 computer.app.launch 启动的 GUI 进程放进带
// KILL_ON_JOB_CLOSE 的 Job Object，并只枚举/操作该 Desktop 上的应用窗口。
//
// 不调用 SwitchDesktop：用户真实桌面始终留在前台。因此不能用 SendInput /
// SetCursorPos / mouse_event / keybd_event，它们只会落到用户的输入桌面上；
// 所有输入都走 UIA、定向窗口消息或 PrintWindow。
type virtualDesktop struct {
	opMu   sync.Mutex
	screen screen.Screen

	desk   uintptr
	job    windows.Handle
	name   string
	seq    int
	apps   []virtualAppInfo
	active uintptr
	// lastInput 是最近一次鼠标命中的输入型子控件；WM_CHAR 定向发到它，
	// 避免像顶层窗口 PostMessage 那样被 WinUI 外壳吞掉。
	lastInput  uintptr
	pointerX   int
	pointerY   int
	pointerSet bool
	// dragFlags 是 mouse.down 按住期间的 MK_* 标志，mouse.move 投递
	// WM_MOUSEMOVE 时带上它，目标控件才把移动看成拖拽而不是悬停。
	dragFlags uintptr
	// previewFrames 用原子计数供 status 读取，不与 opMu 锁顺序耦合。
	previewFrames atomic.Uint64
}

func newVirtualBackend(screen screen.Screen) virtualBackend {
	return &virtualDesktop{screen: screen}
}

// ignoredWindowClasses 是系统/输入法在私有桌面上创建的辅助窗口，不是用户应用；
// 它们没有标题、常常 1×1 或整屏透明，混进来会挡住命中测试或截图。
var ignoredWindowClasses = map[string]bool{
	"IME":                             true,
	"MSCTFIME UI":                     true,
	"GDI+ Hook Window Class":          true,
	"CicLoaderWndClass":               true,
	"CiceroUIWndFrame":                true,
	"Touch Tooltip Window":            true,
	"UAC Input Indicator":             true,
	"UAC_InputIndicatorOverlayWnd":    true,
	"Tooltip":                         true,
	"tooltips_class32":                true,
	"Progman":                         true,
	"WorkerW":                         true,
	"Shell_TrayWnd":                   true,
	"Shell_SecondaryTrayWnd":          true,
	"Windows.UI.Core.CoreWindow":      true,
	"ApplicationFrameInputSinkWindow": true,
}

// isAppWindow 判断窗口是否属于私有桌面上可供自动化操作的真实应用窗口。
func isAppWindow(w vWindow) bool {
	if !w.Visible || w.Iconic {
		return false
	}
	if w.Rect.Dx() <= 1 || w.Rect.Dy() <= 1 {
		return false
	}
	if w.ExStyle&vWSExToolWindow != 0 {
		return false
	}
	if ignoredWindowClasses[w.Class] {
		return false
	}
	return true
}

// appWindowsLocked 返回私有 Desktop 上的可见应用窗口，保持系统 Z 序（上层在前）。
func (v *virtualDesktop) appWindowsLocked() []vWindow {
	out := make([]vWindow, 0)
	if v.desk == 0 {
		return out
	}
	for _, w := range vDesktopTopWindows(v.desk) {
		if isAppWindow(w) {
			out = append(out, w)
		}
	}
	return out
}

func (v *virtualDesktop) windowInfosLocked() []windowInfo {
	wins := v.appWindowsLocked()
	out := make([]windowInfo, 0, len(wins))
	for _, w := range wins {
		out = append(out, windowInfo{HWND: w.HWND, Title: w.Title, Class: w.Class, PID: w.PID,
			X: w.Rect.Min.X, Y: w.Rect.Min.Y, Width: w.Rect.Dx(), Height: w.Rect.Dy()})
	}
	return out
}

// createJobLocked 创建一个带 KILL_ON_JOB_CLOSE 的 Job Object。reset 后换新 Job，
// 同一个 Desktop 对象可复用，避免 Windows 销毁桌面后立刻重建的异步清理抖动。
func (v *virtualDesktop) createJobLocked() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("创建虚拟桌面 Job Object 失败: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return fmt.Errorf("设置虚拟桌面 Job Object 失败: %w", err)
	}
	v.job = job
	return nil
}

func (v *virtualDesktop) closeJobLocked() {
	if v.job != 0 {
		_ = windows.TerminateJobObject(v.job, 0)
		_ = windows.CloseHandle(v.job)
		v.job = 0
	}
}

// ensureDesktopLocked 按需创建私有 Desktop 与 Job Object；同一 worker 生命周期内
// 复用同一个 Desktop，直到进程退出。调用方需持有 opMu。
func (v *virtualDesktop) ensureDesktopLocked() error {
	if v.desk != 0 {
		if v.job == 0 {
			return v.createJobLocked()
		}
		return nil
	}
	if err := v.createJobLocked(); err != nil {
		return err
	}
	// Windows 在 desktop 堆回收/会话切换瞬间可能让 CreateDesktopW 短暂失败并返回
	// 误导性的错误码（观察到 ERROR_REVISION_MISMATCH / ERROR_NOACCESS）；每次换
	// 唯一名称并有界重试，不能把一次瞬时失败当成整个虚拟桌面后端不可用。
	var desk uintptr
	var lastErr error
	name := ""
	const createAttempts = 140
	for attempt := 0; attempt < createAttempts; attempt++ {
		v.seq++
		name = fmt.Sprintf("AdaVirtual-%d-%d-%d", os.Getpid(), v.seq, time.Now().UnixNano()%100000)
		namePtr, err := windows.UTF16PtrFromString(name)
		if err != nil {
			v.closeJobLocked()
			return fmt.Errorf("生成私有桌面名称失败: %w", err)
		}
		var errno error
		desk, _, errno = vCreateDesktopW.Call(uintptr(unsafe.Pointer(namePtr)), 0, 0, 0, vDesktopAllAccess)
		// namePtr 是 Go 内存里的 UTF-16 缓冲区，而 LazyProc.Call 只接收 uintptr；
		// 显式 KeepAlive 确保名称内存在系统调用返回前一直存活。
		runtime.KeepAlive(namePtr)
		if desk != 0 {
			break
		}
		lastErr = errno
		// CloseDesktop 之后、尤其系统繁忙时 Windows 异步回收桌面堆可能变慢；
		// 线性退避、上限 200ms，累计约 26 秒，跨过上一个 worker 退出后的清理窗口。
		delay := 10 * (attempt + 1)
		if delay > 200 {
			delay = 200
		}
		time.Sleep(time.Duration(delay) * time.Millisecond)
	}
	if desk == 0 {
		v.closeJobLocked()
		return fmt.Errorf("CreateDesktopW(%s) 重试 %d 次仍失败: %v", name, createAttempts, lastErr)
	}
	v.desk, v.name = desk, name
	return nil
}

// clearSessionLocked 清空应用记录、活动窗口和虚拟指针；Desktop 对象本身可保留。
func (v *virtualDesktop) clearSessionLocked() {
	v.name = ""
	v.apps = nil
	v.active = 0
	v.lastInput = 0
	v.pointerSet = false
	v.pointerX, v.pointerY = 0, 0
	v.dragFlags = 0
}

// closeResourcesLocked 终止 Job 中全部进程并关闭 Desktop 对象；只在 worker 正常
// 退出时调用（reset 复用 Desktop）。进程被强杀时 Windows 关闭 Job 句柄也会触发同样清理。
func (v *virtualDesktop) closeResourcesLocked() {
	v.closeJobLocked()
	if v.desk != 0 {
		for i := 0; i < 80; i++ {
			if r, _, _ := vCloseDesktop.Call(v.desk); r != 0 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		v.desk = 0
	}
	v.clearSessionLocked()
}

func (v *virtualDesktop) Close() {
	if v == nil {
		return
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	v.closeResourcesLocked()
}

func vProcessAlive(pid uint32) bool {
	if pid == 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

// vExitCode 在进程已退出时返回退出码；仍在运行时 ok=false。
func vExitCode(handle windows.Handle) (uint32, bool) {
	event, err := windows.WaitForSingleObject(handle, 0)
	if err != nil || event != windows.WAIT_OBJECT_0 {
		return 0, false
	}
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return 0, false
	}
	return code, true
}

// statusLocked 读取私有桌面的当前状态；没有显式 launch 时不会创建 Desktop。
func (v *virtualDesktop) statusLocked(ok bool) (json.RawMessage, error) {
	var st desktopStatus
	err := vWithPhysicalPixels(func() error {
		infos := v.windowInfosLocked()
		apps := make([]virtualAppInfo, 0, len(v.apps))
		for _, a := range v.apps {
			a.Running = vProcessAlive(a.PID) || (a.LauncherPID != 0 && vProcessAlive(a.LauncherPID))
			for _, w := range v.appWindowsLocked() {
				if w.PID == a.PID {
					a.HWND, a.Title, a.Class = w.HWND, w.Title, w.Class
					break
				}
			}
			apps = append(apps, a)
		}
		st = desktopStatus{
			OK: ok, Mode: "virtual", Backend: "private-desktop", Isolated: true,
			Created: v.desk != 0, DesktopName: v.name, Apps: apps, Windows: infos,
			PreviewFrames: v.previewFrames.Load(),
		}
		if v.active != 0 {
			st.ActiveHWND = v.active
		}
		if v.pointerSet {
			st.Pointer = &virtualPointerInfo{X: v.pointerX, Y: v.pointerY}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(st)
}

func (v *virtualDesktop) status(json.RawMessage) (json.RawMessage, error) {
	v.opMu.Lock()
	defer v.opMu.Unlock()
	return v.statusLocked(false)
}

func (v *virtualDesktop) reset(json.RawMessage) (json.RawMessage, error) {
	v.opMu.Lock()
	defer v.opMu.Unlock()
	v.closeJobLocked()
	v.apps = nil
	v.active = 0
	v.lastInput = 0
	v.pointerSet = false
	v.pointerX, v.pointerY = 0, 0
	v.dragFlags = 0
	if v.desk != 0 {
		if err := v.createJobLocked(); err != nil {
			return nil, fmt.Errorf("重建虚拟桌面作业失败: %w", err)
		}
	}
	return v.statusLocked(true)
}

type launchRequest struct {
	Path     string   `json:"path"`
	Args     []string `json:"args"`
	Cwd      string   `json:"cwd"`
	WaitMs   *int     `json:"waitMs"`
	Maximize bool     `json:"maximize"`
}

func (v *virtualDesktop) appLaunch(params json.RawMessage) (json.RawMessage, error) {
	var in launchRequest
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("app.launch 参数非法: %w", err)
		}
	}
	path := strings.TrimSpace(os.ExpandEnv(strings.TrimSpace(in.Path)))
	if path == "" {
		return nil, fmt.Errorf("app.launch 需要 path（GUI 可执行文件路径或 PATH 中的名称）")
	}
	if len(in.Args) > 256 {
		return nil, fmt.Errorf("app.launch args 最多 256 项")
	}
	resolved, err := exec.LookPath(path)
	if err != nil {
		return nil, fmt.Errorf("找不到可执行文件 %q: %w", path, err)
	}
	if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	if st, err := os.Stat(resolved); err != nil || st.IsDir() {
		return nil, fmt.Errorf("app.launch 目标不是可执行文件: %s", resolved)
	}
	cwd := strings.TrimSpace(os.ExpandEnv(strings.TrimSpace(in.Cwd)))
	if cwd != "" {
		if abs, err := filepath.Abs(cwd); err == nil {
			cwd = abs
		}
		st, err := os.Stat(cwd)
		if err != nil || !st.IsDir() {
			return nil, fmt.Errorf("app.launch cwd 不是现有目录: %s", cwd)
		}
	}
	waitMs := 4000
	if in.WaitMs != nil {
		waitMs = *in.WaitMs
	}
	if waitMs < 0 || waitMs > 30000 {
		return nil, fmt.Errorf("app.launch waitMs 必须在 0–30000 之间")
	}

	v.opMu.Lock()
	defer v.opMu.Unlock()
	// CreateDesktopW 必须在默认 DPI 线程上下文创建；PerMonitorV2 线程上下文中
	// CreateDesktopW 会以 ERROR_REVISION_MISMATCH 失败，所以先建桌面再进 DPI 上下文。
	if err := v.ensureDesktopLocked(); err != nil {
		return nil, fmt.Errorf("准备虚拟桌面失败: %w", err)
	}
	var res launchResult
	err = vWithPhysicalPixels(func() error {
		var launchErr error
		res, launchErr = v.launchLocked(resolved, in.Args, cwd, waitMs, in.Maximize)
		return launchErr
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// launchLocked 在私有桌面上以挂起方式创建进程，先加入 Job 再恢复线程，保证进程
// 及其后续子进程都在隔离作业内；随后有界等待第一个新的可见应用窗口。
func (v *virtualDesktop) launchLocked(app string, args []string, cwd string, waitMs int, maximize bool) (launchResult, error) {
	if err := v.ensureDesktopLocked(); err != nil {
		return launchResult{}, fmt.Errorf("准备虚拟桌面失败: %w", err)
	}
	argv := make([]string, 0, len(args)+1)
	argv = append(argv, app)
	argv = append(argv, args...)
	commandLine := windows.ComposeCommandLine(argv)
	cmdUTF16, err := windows.UTF16FromString(commandLine)
	if err != nil {
		return launchResult{}, fmt.Errorf("app.launch 命令行非法: %w", err)
	}
	if len(cmdUTF16) > 32767 {
		return launchResult{}, fmt.Errorf("app.launch 命令行超过 Windows 32767 字符上限")
	}
	appPtr, err := windows.UTF16PtrFromString(app)
	if err != nil {
		return launchResult{}, err
	}
	deskPtr, err := windows.UTF16PtrFromString(v.name)
	if err != nil {
		return launchResult{}, err
	}
	var cwdPtr *uint16
	if cwd != "" {
		if cwdPtr, err = windows.UTF16PtrFromString(cwd); err != nil {
			return launchResult{}, err
		}
	}
	before := map[uintptr]bool{}
	for _, w := range v.appWindowsLocked() {
		before[w.HWND] = true
	}
	si := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Desktop: deskPtr}
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW)
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(appPtr, &cmdUTF16[0], nil, nil, false, flags, nil, cwdPtr, &si, &pi); err != nil {
		return launchResult{}, fmt.Errorf("在私有桌面启动 %s 失败: %w", app, err)
	}
	if err := windows.AssignProcessToJobObject(v.job, pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		return launchResult{}, fmt.Errorf("应用加入虚拟桌面作业失败: %w", err)
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		return launchResult{}, fmt.Errorf("恢复应用主线程失败: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)
	pi.Thread = 0
	defer windows.CloseHandle(pi.Process)

	started := time.Now()
	deadline := started.Add(time.Duration(waitMs) * time.Millisecond)
	var found *vWindow
	for {
		for _, w := range v.appWindowsLocked() {
			if !before[w.HWND] {
				copyW := w
				found = &copyW
				break
			}
		}
		if found != nil {
			// 给外壳一点时间补齐标题/尺寸并完成首绘，再用同一 HWND 刷新快照。
			time.Sleep(150 * time.Millisecond)
			for _, w := range v.appWindowsLocked() {
				if w.HWND == found.HWND {
					found = &w
					break
				}
			}
			break
		}
		if code, exited := vExitCode(pi.Process); exited {
			if code != 0 {
				return launchResult{}, fmt.Errorf("应用启动后退出（exit code %d），未在私有桌面出现可见窗口", code)
			}
			// 应用执行别名（例如 Win11 记事本）会由存根进程转交给真实进程：
			// 退出码 0 不代表失败，继续等到超时前是否出现新窗口。
		}
		if waitMs == 0 || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	waited := time.Since(started).Milliseconds()
	exitedCode, exited := vExitCode(pi.Process)
	if found == nil {
		if exited && exitedCode != 0 {
			return launchResult{}, fmt.Errorf("应用启动后退出（exit code %d），未在私有桌面出现可见窗口", exitedCode)
		}
		res := launchResult{OK: true, PID: pi.ProcessId, LauncherPID: 0, DesktopName: v.name,
			WindowReady: false, WaitedMs: waited}
		appInfo := virtualAppInfo{PID: pi.ProcessId, Path: app, Args: append([]string(nil), args...), Cwd: cwd,
			StartedAt: started.Format(time.RFC3339), Running: true}
		if exited {
			res.Exited, res.ExitCode = true, exitedCode
			res.Message = fmt.Sprintf("进程已启动但已退出（exit code %d），未出现可见窗口", exitedCode)
			appInfo.Running = false
		} else if waitMs == 0 {
			res.Message = "进程已启动；waitMs=0 未等待窗口，可稍后用 computer_window_list / computer_desktop_status 查看"
		} else {
			res.Message = fmt.Sprintf("进程已启动，但 %dms 内未出现可见窗口；可稍后查看窗口列表，或确认应用是否有 GUI", waitMs)
		}
		v.apps = append(v.apps, appInfo)
		return res, nil
	}

	if maximize {
		vShowWindow.Call(found.HWND, vSWMaximize)
		time.Sleep(60 * time.Millisecond)
		for _, w := range v.appWindowsLocked() {
			if w.HWND == found.HWND {
				found = &w
				break
			}
		}
	}
	v.active = found.HWND
	v.lastInput = 0
	actualPID := found.PID
	launcherPID := uint32(0)
	if actualPID != pi.ProcessId {
		launcherPID = pi.ProcessId
	}
	appInfo := virtualAppInfo{PID: actualPID, LauncherPID: launcherPID, Path: app,
		Args: append([]string(nil), args...), Cwd: cwd, StartedAt: started.Format(time.RFC3339),
		HWND: found.HWND, Title: found.Title, Class: found.Class, Running: true}
	v.apps = append(v.apps, appInfo)
	return launchResult{OK: true, PID: actualPID, LauncherPID: launcherPID, HWND: found.HWND,
		Title: found.Title, Class: found.Class, DesktopName: v.name, WindowReady: true, WaitedMs: waited}, nil
}

func (v *virtualDesktop) displays(json.RawMessage) (json.RawMessage, error) {
	mons, err := v.screen.Monitors(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]DisplayInfo, 0, len(mons))
	for _, m := range mons {
		out = append(out, displayInfo(m))
	}
	return json.Marshal(out)
}

// windowList 只列出私有 Desktop 上的可见应用窗口，不返回用户桌面的窗口。
func (v *virtualDesktop) windowList(json.RawMessage) (json.RawMessage, error) {
	v.opMu.Lock()
	defer v.opMu.Unlock()
	var out []windowInfo
	err := vWithPhysicalPixels(func() error {
		out = v.windowInfosLocked()
		if out == nil {
			out = []windowInfo{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// windowFocus 把定向输入目标切到指定私有桌面窗口。私有 Desktop 不在前台，
// 没有真实焦点可抢；这里只改活动窗口记录，后续 keyboard/window 操作与
// 预览聚焦都跟随它。
func (v *virtualDesktop) windowFocus(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		HWND uintptr `json:"hwnd"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("window.focus 参数非法: %w", err)
	}
	if in.HWND == 0 {
		return nil, fmt.Errorf("window.focus 需要 hwnd")
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	var title string
	err := vWithPhysicalPixels(func() error {
		for _, w := range v.appWindowsLocked() {
			if w.HWND == in.HWND {
				title = w.Title
				return nil
			}
		}
		return fmt.Errorf("window.focus 目标 hwnd=%#x 不属于当前私有虚拟桌面的可见应用窗口", in.HWND)
	})
	if err != nil {
		return nil, err
	}
	v.active = in.HWND
	v.lastInput = 0
	return json.Marshal(map[string]any{"ok": true, "activeHwnd": in.HWND, "title": title})
}

// windowClose 向私有桌面窗口投递 WM_CLOSE，让应用自己走关闭流程（可能弹
// 保存确认，那个对话框也只出现在私有桌面里）。不强杀进程，强杀走 app.stop。
func (v *virtualDesktop) windowClose(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		HWND uintptr `json:"hwnd"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("window.close 参数非法: %w", err)
	}
	if in.HWND == 0 {
		return nil, fmt.Errorf("window.close 需要 hwnd")
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	err := vWithPhysicalPixels(func() error {
		for _, w := range v.appWindowsLocked() {
			if w.HWND == in.HWND {
				return vPostMessageChecked(in.HWND, 0x0010, 0, 0) // WM_CLOSE
			}
		}
		return fmt.Errorf("window.close 目标 hwnd=%#x 不属于当前私有虚拟桌面的可见应用窗口", in.HWND)
	})
	if err != nil {
		return nil, err
	}
	if v.active == in.HWND {
		v.active = 0
		v.lastInput = 0
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// appStop 终止一个已登记应用。只接受 app.launch 登记过的 pid（或其启动器
// pid），不给任意进程终止开后门；应用与启动器都终止，避免存根转交后残留。
func (v *virtualDesktop) appStop(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		PID uint32 `json:"pid"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("app.stop 参数非法: %w", err)
	}
	if in.PID == 0 {
		return nil, fmt.Errorf("app.stop 需要 pid")
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	var target *virtualAppInfo
	for i := range v.apps {
		if v.apps[i].PID == in.PID || (v.apps[i].LauncherPID != 0 && v.apps[i].LauncherPID == in.PID) {
			target = &v.apps[i]
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("app.stop pid=%d 不是私有桌面中由 app.launch 启动的应用", in.PID)
	}
	stopped := []uint32{}
	for _, pid := range []uint32{target.PID, target.LauncherPID} {
		if pid == 0 || !vProcessAlive(pid) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
		if err != nil {
			return nil, fmt.Errorf("打开应用进程 pid=%d 失败: %w", pid, err)
		}
		err = windows.TerminateProcess(h, 0)
		_ = windows.CloseHandle(h)
		if err != nil {
			return nil, fmt.Errorf("终止应用进程 pid=%d 失败: %w", pid, err)
		}
		stopped = append(stopped, pid)
	}
	if target.HWND != 0 && v.active == target.HWND {
		v.active = 0
		v.lastInput = 0
	}
	return json.Marshal(map[string]any{"ok": true, "pid": target.PID, "stopped": stopped})
}
