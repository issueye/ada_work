//go:build windows

package computerwin32

import (
	"fmt"
	"image"
	"runtime"
	"sort"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shcore   = windows.NewLazySystemDLL("shcore.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procEnumDisplayMonitors   = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW       = user32.NewProc("GetMonitorInfoW")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procSetThreadDpiAwareness = user32.NewProc("SetThreadDpiAwarenessContext")
	procGetDC                 = user32.NewProc("GetDC")
	procReleaseDC             = user32.NewProc("ReleaseDC")
	procGetDpiForMonitor      = shcore.NewProc("GetDpiForMonitor")
	procCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC              = gdi32.NewProc("DeleteDC")
	procCreateDIBSection      = gdi32.NewProc("CreateDIBSection")
	procSelectObject          = gdi32.NewProc("SelectObject")
	procDeleteObject          = gdi32.NewProc("DeleteObject")
	procBitBlt                = gdi32.NewProc("BitBlt")
	procMoveMemory            = kernel32.NewProc("RtlMoveMemory")
	// procGetSystemMetrics 只给冒烟测试做对照:进程默认坐标下看到的屏幕尺寸。
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
)

const (
	srccopy      = 0x00CC0020
	captureblt   = 0x40000000 // 把分层窗口也抓进来(否则透明/无边框窗口在截图里缺失)
	dibRGBColors = 0
	biRGB        = 0

	smCXScreen         = 0
	smCYScreen         = 1
	mdtEffective       = 0
	monitorPrimaryFlag = 1

	// perMonitorAwareV2 是 DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2((HANDLE)-4)
	// 的指针值表示。
	perMonitorAwareV2 = ^uintptr(3)
)

type winRect struct{ Left, Top, Right, Bottom int32 }

type winPoint struct{ X, Y int32 }

type monitorInfoExW struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
	SzDevice  [32]uint16
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

// nativePlatform 把 platform 接到 Win32。
func nativePlatform() platform {
	return platform{
		monitors: func() ([]seamcomputer.Monitor, error) {
			var mons []seamcomputer.Monitor
			err := withPhysicalPixels(func() error {
				var err error
				mons, err = listMonitors()
				return err
			})
			return mons, err
		},
		cursorMonitor: func(mons []seamcomputer.Monitor) (int, bool) {
			var idx int
			var ok bool
			_ = withPhysicalPixels(func() error {
				idx, ok = cursorMonitor(mons)
				return nil
			})
			return idx, ok
		},
		grab: func(rect image.Rectangle) (*image.RGBA, error) {
			var img *image.RGBA
			err := withPhysicalPixels(func() error {
				var err error
				img, err = grab(rect)
				return err
			})
			return img, err
		},
	}
}

// withPhysicalPixels 在「按显示器 DPI 感知」的 OS 线程上执行 fn。
//
// ada 进程是控制台程序,默认不带 DPI 感知:系统会把屏幕坐标虚拟化成逻辑像素,
// 高缩放比下 BitBlt 得到的是被系统缩小过的模糊画面。把当前线程临时标成
// per-monitor v2 感知后,枚举显示器与抓屏都按物理像素进行;只动这一条线程,
// 不改变整个进程的 DPI 感知,也就不会影响同进程里宿主自己的窗口。
func withPhysicalPixels(fn func() error) error {
	// 线程 DPI 感知是按 OS 线程记的:fn 里的调用必须落在同一条线程上。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if procSetThreadDpiAwareness.Find() == nil {
		if prev, _, _ := procSetThreadDpiAwareness.Call(perMonitorAwareV2); prev != 0 {
			defer procSetThreadDpiAwareness.Call(prev)
		}
	}
	return fn()
}

var (
	enumOnce sync.Once
	enumCB   uintptr
	// enumMu 串行化枚举:回调只能读到包级变量,不能让两次并发枚举互相写对方的结果。
	enumMu  sync.Mutex
	enumOut *[]seamcomputer.Monitor
)

func initEnumCB() {
	enumOnce.Do(func() {
		// 回调 thunk 一经注册就不能回收(系统可能一直持有它),所以只建一次、全程复用。
		enumCB = syscall.NewCallback(func(hMon, _ uintptr, _ *winRect, _ uintptr) uintptr {
			out := enumOut
			if out == nil {
				return 1
			}
			var mi monitorInfoExW
			mi.CbSize = uint32(unsafe.Sizeof(mi))
			if r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r == 0 {
				return 1
			}
			scale := 1.0
			if procGetDpiForMonitor.Find() == nil {
				var dpiX, dpiY uint32
				r, _, _ := procGetDpiForMonitor.Call(hMon, mdtEffective,
					uintptr(unsafe.Pointer(&dpiX)), uintptr(unsafe.Pointer(&dpiY)))
				if r == 0 && dpiX > 0 {
					scale = float64(dpiX) / 96
				}
			}
			*out = append(*out, seamcomputer.Monitor{
				Index:   len(*out),
				Primary: mi.DwFlags&monitorPrimaryFlag != 0,
				Bounds: image.Rect(int(mi.RcMonitor.Left), int(mi.RcMonitor.Top),
					int(mi.RcMonitor.Right), int(mi.RcMonitor.Bottom)),
				Scale: scale,
			})
			return 1
		})
	})
}

// listMonitors 枚举当前连接的显示器。调用方负责先进入物理像素坐标(见 withPhysicalPixels)。
func listMonitors() ([]seamcomputer.Monitor, error) {
	initEnumCB()
	var mons []seamcomputer.Monitor
	enumMu.Lock()
	enumOut = &mons
	r, _, errno := procEnumDisplayMonitors.Call(0, 0, enumCB, 0)
	enumOut = nil
	enumMu.Unlock()
	if r == 0 {
		return nil, winErr("EnumDisplayMonitors", errno)
	}
	// 枚举顺序由系统决定、不保证稳定;按左上角排序让索引在两次调用之间一致,
	// 模型先 computer_displays 再 computer_screenshot 时拿到的才是同一块屏。
	sort.Slice(mons, func(i, j int) bool {
		if mons[i].Bounds.Min.X != mons[j].Bounds.Min.X {
			return mons[i].Bounds.Min.X < mons[j].Bounds.Min.X
		}
		return mons[i].Bounds.Min.Y < mons[j].Bounds.Min.Y
	})
	for i := range mons {
		mons[i].Index = i
	}
	return mons, nil
}

// cursorMonitor 返回鼠标所在显示器的索引。
func cursorMonitor(mons []seamcomputer.Monitor) (int, bool) {
	var pt winPoint
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return 0, false
	}
	for i := range mons {
		b := mons[i].Bounds
		if pt.X >= int32(b.Min.X) && pt.X < int32(b.Max.X) && pt.Y >= int32(b.Min.Y) && pt.Y < int32(b.Max.Y) {
			return i, true
		}
	}
	return 0, false
}

// grab 用 GDI 抓取虚拟桌面上的一个矩形。调用方负责先进入物理像素坐标。
func grab(rect image.Rectangle) (*image.RGBA, error) {
	w, h := rect.Dx(), rect.Dy()
	if w <= 0 || h <= 0 {
		return nil, seamcomputer.Invalid(fmt.Sprintf("抓取矩形无效: %v", rect))
	}

	hdcScreen, _, errno := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, winErr("GetDC", errno)
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, errno := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, winErr("CreateCompatibleDC", errno)
	}
	defer procDeleteDC.Call(hdcMem)

	var bi bitmapInfo
	bi.BmiHeader = bitmapInfoHeader{
		BiSize:     uint32(unsafe.Sizeof(bi.BmiHeader)),
		BiWidth:    int32(w),
		BiHeight:   -int32(h), // 负高度 = 自上而下存放,行序与 image.RGBA 一致
		BiPlanes:   1,
		BiBitCount: 32,
	}
	var bits uintptr
	hBmp, _, errno := procCreateDIBSection.Call(hdcMem, uintptr(unsafe.Pointer(&bi)), dibRGBColors,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBmp == 0 || bits == 0 {
		return nil, winErr("CreateDIBSection", errno)
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBmp)
	defer procSelectObject.Call(hdcMem, oldObj)

	srcX, srcY := uintptr(int32(rect.Min.X)), uintptr(int32(rect.Min.Y))
	if r, _, _ := procBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, srcX, srcY, srccopy|captureblt); r == 0 {
		// CAPTUREBLT 在个别驱动或远程会话下会失败:退回不带它的抓取,
		// 分层窗口可能缺失,但比整次截图失败好。
		if r2, _, errno := procBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, srcX, srcY, srccopy); r2 == 0 {
			return nil, winErr("BitBlt", errno)
		}
	}

	// 先把 DIB 整块拷进 Go 内存再逐像素换序:DIB 由系统分配,不对它做 unsafe.Slice,
	// 后面的循环只碰 Go 自己的切片。
	raw := make([]byte, w*h*4)
	procMoveMemory.Call(uintptr(unsafe.Pointer(&raw[0])), bits, uintptr(len(raw)))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(raw); i += 4 {
		dst.Pix[i+0] = raw[i+2] // R
		dst.Pix[i+1] = raw[i+1] // G
		dst.Pix[i+2] = raw[i+0] // B
		dst.Pix[i+3] = 255      // A:屏幕画面没有透明度
	}
	return dst, nil
}

// winErr 把 Win32 调用失败包成 EUNAVAILABLE;errno 原样带在错误链里。
func winErr(op string, errno error) error {
	return seamerr.Wrap(seamerr.ErrUnavailable, ProviderName, op+" 失败", errno)
}
