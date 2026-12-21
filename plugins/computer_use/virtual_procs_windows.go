//go:build windows

package computeruse

import (
	"image"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// 虚拟桌面后端新增的 Win32 入口。经典的用户桌面入口仍在 platform_windows.go，
// 这里只服务私有 Desktop：桌面/窗口枚举、子窗口命中、DPI 上下文与 GDI 抓取。
var (
	vCreateDesktopW        = user32.NewProc("CreateDesktopW")
	vCloseDesktop          = user32.NewProc("CloseDesktop")
	vEnumDesktopWindows    = user32.NewProc("EnumDesktopWindows")
	vEnumChildWindows      = user32.NewProc("EnumChildWindows")
	vGetParent             = user32.NewProc("GetParent")
	vGetWindowLongW        = user32.NewProc("GetWindowLongW")
	vIsIconic              = user32.NewProc("IsIconic")
	vScreenToClient        = user32.NewProc("ScreenToClient")
	vClientToScreen        = user32.NewProc("ClientToScreen")
	vShowWindow            = user32.NewProc("ShowWindow")
	vSetThreadDpiAwareness = user32.NewProc("SetThreadDpiAwarenessContext")
	vPrintWindow           = user32.NewProc("PrintWindow")
	vKernel32              = syscall.NewLazyDLL("kernel32.dll")
	vRtlMoveMemory         = vKernel32.NewProc("RtlMoveMemory")
	vGdi32                 = syscall.NewLazyDLL("gdi32.dll")
	vCreateCompatibleDC    = vGdi32.NewProc("CreateCompatibleDC")
	vCreateDIBSection      = vGdi32.NewProc("CreateDIBSection")
	vSelectObject          = vGdi32.NewProc("SelectObject")
	vDeleteObject          = vGdi32.NewProc("DeleteObject")
	vDeleteDC              = vGdi32.NewProc("DeleteDC")
)

const (
	vDesktopAllAccess = 0x000F01FF
	vPerMonitorV2     = ^uintptr(3)

	vGWLStyle   = ^uintptr(15) // -16
	vGWLExStyle = ^uintptr(19) // -20

	vWSExToolWindow = 0x00000080

	vPrintWindowRenderFullContent = 0x00000002

	vSWMaximize = 3
)

type vPoint struct{ X, Y int32 }

// vWindow 是私有 Desktop 上一个顶层/子窗口的即时快照。
type vWindow struct {
	HWND    uintptr
	PID     uint32
	TID     uint32
	Title   string
	Class   string
	Rect    image.Rectangle
	Parent  uintptr
	Style   uint32
	ExStyle uint32
	Visible bool
	Iconic  bool
}

// vInspectWindow 读取窗口的标题、类名、矩形、PID/TID 与样式。调用方需持有 DPI
// 感知的 OS 线程；结果全部是物理像素坐标，和显示器清单、工具参数一致。
func vInspectWindow(hwnd uintptr) vWindow {
	n, _, _ := procGetWindowTextLen.Call(hwnd)
	if n > 4095 {
		n = 4095
	}
	title := make([]uint16, n+1)
	if n > 0 {
		procGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&title[0])), n+1)
	}
	classBuf := make([]uint16, 256)
	procGetClassName.Call(hwnd, uintptr(unsafe.Pointer(&classBuf[0])), 256)
	var r winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	var pid uint32
	tidRaw, _, _ := procGetWindowThreadID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	parent, _, _ := vGetParent.Call(hwnd)
	style, _, _ := vGetWindowLongW.Call(hwnd, vGWLStyle)
	exStyle, _, _ := vGetWindowLongW.Call(hwnd, vGWLExStyle)
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	iconic, _, _ := vIsIconic.Call(hwnd)
	return vWindow{
		HWND: hwnd, PID: pid, TID: uint32(tidRaw),
		Title: syscall.UTF16ToString(title[:n]), Class: syscall.UTF16ToString(classBuf),
		Rect:   image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)),
		Parent: parent, Style: uint32(style), ExStyle: uint32(exStyle),
		Visible: visible != 0, Iconic: iconic != 0,
	}
}

var (
	vEnumMu   sync.Mutex
	vEnumList []vWindow
	vEnumCB   = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		vEnumList = append(vEnumList, vInspectWindow(hwnd))
		return 1
	})

	vChildMu   sync.Mutex
	vChildList []vWindow
	vChildCB   = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		vChildList = append(vChildList, vInspectWindow(hwnd))
		return 1
	})
)

// vDesktopTopWindows 枚举指定 Desktop 的顶层窗口，顺序为系统给出的 Z 序（上层在前）。
func vDesktopTopWindows(desk uintptr) []vWindow {
	vEnumMu.Lock()
	defer vEnumMu.Unlock()
	vEnumList = vEnumList[:0]
	r, _, _ := vEnumDesktopWindows.Call(desk, vEnumCB, 0)
	if r == 0 {
		vEnumList = vEnumList[:0]
		return nil
	}
	out := make([]vWindow, len(vEnumList))
	copy(out, vEnumList)
	vEnumList = vEnumList[:0]
	return out
}

// vChildWindows 枚举一个父窗口的全部后代（EnumChildWindows 含孙辈，按系统顺序）。
func vChildWindows(parent uintptr) []vWindow {
	vChildMu.Lock()
	defer vChildMu.Unlock()
	vChildList = vChildList[:0]
	vEnumChildWindows.Call(parent, vChildCB, 0)
	out := make([]vWindow, len(vChildList))
	copy(out, vChildList)
	vChildList = vChildList[:0]
	return out
}

// vWithPhysicalPixels 在按显示器 DPI 感知的 OS 线程上执行 fn，使 GetWindowRect、
// PrintWindow 与显示器清单使用同一套物理像素坐标。只影响当前线程。
func vWithPhysicalPixels(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := vSetThreadDpiAwareness.Find(); err == nil {
		if prev, _, _ := vSetThreadDpiAwareness.Call(vPerMonitorV2); prev != 0 {
			defer vSetThreadDpiAwareness.Call(prev)
		}
	}
	return fn()
}
