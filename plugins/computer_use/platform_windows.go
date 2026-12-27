//go:build windows

package computeruse

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	procSetCursorPos      = user32.NewProc("SetCursorPos")
	procMouseEvent        = user32.NewProc("mouse_event")
	procSendInput         = user32.NewProc("SendInput")
	procEnumWindows       = user32.NewProc("EnumWindows")
	procIsWindowVisible   = user32.NewProc("IsWindowVisible")
	procIsWindow          = user32.NewProc("IsWindow")
	procGetWindowTextLen  = user32.NewProc("GetWindowTextLengthW")
	procGetWindowText     = user32.NewProc("GetWindowTextW")
	procGetClassName      = user32.NewProc("GetClassNameW")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procGetWindowThreadID = user32.NewProc("GetWindowThreadProcessId")
	procPostMessage       = user32.NewProc("PostMessageW")
	procVkKeyScanW        = user32.NewProc("VkKeyScanW")
	procOpenClipboard     = user32.NewProc("OpenClipboard")
	procCloseClipboard    = user32.NewProc("CloseClipboard")
	procEmptyClipboard    = user32.NewProc("EmptyClipboard")
	procSetClipboardData  = user32.NewProc("SetClipboardData")
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	procGlobalAlloc       = kernel32.NewProc("GlobalAlloc")
	procGlobalLock        = kernel32.NewProc("GlobalLock")
	procGlobalUnlock      = kernel32.NewProc("GlobalUnlock")
	procGlobalFree        = kernel32.NewProc("GlobalFree")
	procRtlMoveMemory     = kernel32.NewProc("RtlMoveMemory")
)

func (e *Engine) mouseMove(params json.RawMessage) (json.RawMessage, error) {
	var in struct{ X, Y int }
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("mouse.move 参数非法: %w", err)
	}
	if err := setCursor(in.X, in.Y); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (e *Engine) mouseClick(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		X      *int   `json:"x"`
		Y      *int   `json:"y"`
		Button string `json:"button"`
		Count  int    `json:"count"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("mouse.click 参数非法: %w", err)
	}
	if (in.X == nil) != (in.Y == nil) {
		return nil, errors.New("mouse.click 需要同时给 x 和 y")
	}
	if in.X != nil {
		if err := setCursor(*in.X, *in.Y); err != nil {
			return nil, err
		}
	}
	if in.Count <= 0 {
		in.Count = 1
	}
	if in.Count > 10 {
		return nil, errors.New("mouse.click count 最大为 10")
	}
	down, up, err := mouseButtonFlags(in.Button)
	if err != nil {
		return nil, err
	}
	for i := 0; i < in.Count; i++ {
		mouseEvent(down)
		time.Sleep(30 * time.Millisecond)
		mouseEvent(up)
		time.Sleep(60 * time.Millisecond)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (e *Engine) mouseScroll(params json.RawMessage) (json.RawMessage, error) {
	var in struct{ Delta int }
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("mouse.scroll 参数非法: %w", err)
	}
	if in.Delta == 0 {
		in.Delta = 120
	}
	mouseEventData(0x0800, in.Delta)
	return json.RawMessage(`{"ok":true}`), nil
}

func (e *Engine) keyboardType(params json.RawMessage) (json.RawMessage, error) {
	var in struct{ Text string }
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("keyboard.type 参数非法: %w", err)
	}
	for _, unit := range utf16.Encode([]rune(in.Text)) {
		if err := sendUnicode(unit); err != nil {
			return nil, err
		}
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (e *Engine) keyboardKey(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("keyboard.key 参数非法: %w", err)
	}
	combo := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(in.Key), " ", ""))
	if combo == "" {
		return nil, errors.New("keyboard.key 需要 key，例如 ctrl+c 或 enter")
	}
	parts := strings.Split(combo, "+")
	key := parts[len(parts)-1]
	mods, err := modifierCodes(parts[:len(parts)-1])
	if err != nil {
		return nil, err
	}
	vk, autoMods, err := keyCode(key)
	if err != nil {
		return nil, err
	}
	mods = append(mods, autoMods...)
	for _, m := range mods {
		keyb(m, 0)
	}
	keyb(vk, 0)
	time.Sleep(20 * time.Millisecond)
	keyb(vk, 2)
	for i := len(mods) - 1; i >= 0; i-- {
		keyb(mods[i], 2)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func setCursor(x, y int) error {
	r, _, err := procSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y)))
	if r == 0 {
		return fmt.Errorf("SetCursorPos 失败: %v", err)
	}
	return nil
}

func mouseButtonFlags(button string) (down, up uintptr, err error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return 0x0002, 0x0004, nil
	case "right":
		return 0x0008, 0x0010, nil
	case "middle":
		return 0x0020, 0x0040, nil
	default:
		return 0, 0, fmt.Errorf("未知鼠标按键 %q（left/right/middle）", button)
	}
}

func mouseEvent(flag uintptr) { procMouseEvent.Call(flag, 0, 0, 0, 0) }

func mouseEventData(flag uintptr, data int) {
	procMouseEvent.Call(flag, 0, 0, uintptr(int32(data)), 0)
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

// input 按 Windows x64 的 INPUT/KEYBDINPUT 布局构造（40 字节）。
type input struct {
	typ uint32
	_   uint32
	ki  keybdInput
	_   [8]byte
}

func sendUnicode(unit uint16) error {
	in := input{typ: 1, ki: keybdInput{wScan: unit, dwFlags: 0x0004}} // KEYEVENTF_UNICODE
	if n, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n == 0 {
		return fmt.Errorf("SendInput unicode 失败: %v", err)
	}
	in.ki.dwFlags |= 0x0002 // KEYEVENTF_KEYUP
	if n, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n == 0 {
		return fmt.Errorf("SendInput unicode up 失败: %v", err)
	}
	return nil
}

func keyb(vk uint16, flag uint32) {
	in := input{typ: 1, ki: keybdInput{wVk: vk, dwFlags: flag}}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func modifierCodes(parts []string) ([]uint16, error) {
	mods := make([]uint16, 0, len(parts))
	for _, p := range parts {
		switch p {
		case "ctrl", "control":
			mods = append(mods, 0x11)
		case "shift":
			mods = append(mods, 0x10)
		case "alt":
			mods = append(mods, 0x12)
		case "win", "meta":
			mods = append(mods, 0x5B)
		case "":
		default:
			return nil, fmt.Errorf("未知修饰键 %q", p)
		}
	}
	return mods, nil
}

func keyCode(key string) (uint16, []uint16, error) {
	names := map[string]uint16{
		"enter": 0x0D, "return": 0x0D, "tab": 0x09, "esc": 0x1B, "escape": 0x1B,
		"backspace": 0x08, "delete": 0x2E, "del": 0x2E, "space": 0x20,
		"up": 0x26, "down": 0x28, "left": 0x25, "right": 0x27,
		"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
		"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75,
		"f7": 0x76, "f8": 0x77, "f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
		"ctrl": 0x11, "control": 0x11, "shift": 0x10, "alt": 0x12, "win": 0x5B,
	}
	if vk, ok := names[key]; ok {
		return vk, nil, nil
	}
	if len([]rune(key)) == 1 {
		r := []rune(key)[0]
		if r >= 'a' && r <= 'z' {
			return uint16(r - 'a' + 'A'), nil, nil
		}
		if r >= '0' && r <= '9' {
			return uint16(r), nil, nil
		}
		r16 := uint16(r)
		v, _, _ := procVkKeyScanW.Call(uintptr(r16))
		if v != 0 && v != 0xffff {
			vk := uint16(v & 0xff)
			var mods []uint16
			if v>>8&1 != 0 {
				mods = append(mods, 0x10)
			}
			return vk, mods, nil
		}
	}
	return 0, nil, fmt.Errorf("不支持的按键 %q（可用 ctrl+c、enter、tab、方向键或单个字符）", key)
}

type winRect struct{ Left, Top, Right, Bottom int32 }

var (
	enumWindowsMu   sync.Mutex
	enumWindowsList []windowInfo
	enumWindowsCB   = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if r, _, _ := procIsWindowVisible.Call(hwnd); r == 0 {
			return 1
		}
		n, _, _ := procGetWindowTextLen.Call(hwnd)
		title := make([]uint16, n+1)
		procGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&title[0])), n+1)
		class := make([]uint16, 256)
		procGetClassName.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), 256)
		var pid uint32
		procGetWindowThreadID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		var r winRect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		t := syscall.UTF16ToString(title)
		c := syscall.UTF16ToString(class)
		if t != "" && r.Right > r.Left && r.Bottom > r.Top {
			enumWindowsList = append(enumWindowsList, windowInfo{HWND: hwnd, Title: t, Class: c, PID: pid,
				X: int(r.Left), Y: int(r.Top), Width: int(r.Right - r.Left), Height: int(r.Bottom - r.Top)})
		}
		return 1
	})
)

func (e *Engine) windowList(_ json.RawMessage) (json.RawMessage, error) {
	enumWindowsMu.Lock()
	enumWindowsList = nil
	procEnumWindows.Call(enumWindowsCB, 0)
	out := append([]windowInfo(nil), enumWindowsList...)
	enumWindowsList = nil
	enumWindowsMu.Unlock()
	return json.Marshal(out)
}

func (e *Engine) windowClick(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		HWND   uintptr `json:"hwnd"`
		X, Y   int
		Button string
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("window.click 参数非法: %w", err)
	}
	if in.HWND == 0 || in.X < 0 || in.Y < 0 {
		return nil, errors.New("window.click 需要有效 hwnd 与非负 x/y")
	}
	down, up, err := mouseButtonFlags(in.Button)
	if err != nil {
		return nil, err
	}
	_ = down
	var vk uintptr
	if strings.ToLower(in.Button) == "right" {
		vk = 0x0204
	} else if strings.ToLower(in.Button) == "middle" {
		vk = 0x0207
	} else {
		vk = 0x0201
	}
	lparam := uintptr(in.Y<<16 | in.X&0xffff)
	procPostMessage.Call(in.HWND, vk, 0, lparam)
	procPostMessage.Call(in.HWND, vk+1, 0, lparam)
	_ = up
	return json.RawMessage(`{"ok":true}`), nil
}

func (e *Engine) windowType(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		HWND uintptr `json:"hwnd"`
		Text string  `json:"text"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("window.type 参数非法: %w", err)
	}
	if in.HWND == 0 {
		return nil, errors.New("window.type 需要 hwnd")
	}
	if r, _, _ := procIsWindow.Call(in.HWND); r == 0 {
		return nil, errors.New("window.type 目标窗口不存在")
	}
	for _, u := range utf16.Encode([]rune(in.Text)) {
		procPostMessage.Call(in.HWND, 0x0102, uintptr(u), 1)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// mouseDown/mouseUp 是交互模式的真实鼠标按下/释放（拖拽两端）。
func (e *Engine) mouseDown(params json.RawMessage) (json.RawMessage, error) {
	return e.mouseButtonEdge(params, true)
}

func (e *Engine) mouseUp(params json.RawMessage) (json.RawMessage, error) {
	return e.mouseButtonEdge(params, false)
}

func (e *Engine) mouseButtonEdge(params json.RawMessage, down bool) (json.RawMessage, error) {
	name := "mouse.up"
	if down {
		name = "mouse.down"
	}
	var in struct {
		X      *int   `json:"x"`
		Y      *int   `json:"y"`
		Button string `json:"button"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("%s 参数非法: %w", name, err)
	}
	if (in.X == nil) != (in.Y == nil) {
		return nil, fmt.Errorf("%s 需要同时给 x 和 y", name)
	}
	if in.X != nil {
		if err := setCursor(*in.X, *in.Y); err != nil {
			return nil, err
		}
	}
	downFlag, upFlag, err := mouseButtonFlags(in.Button)
	if err != nil {
		return nil, err
	}
	if down {
		mouseEvent(downFlag)
	} else {
		mouseEvent(upFlag)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// clipboardSet 把文本写入用户会话剪贴板（CF_UNICODETEXT）。剪贴板是
// Window Station 级资源，私有 Desktop 与用户桌面共享同一份，所以操作
// 界面复制记录走这里；引擎层已限制只有 manual 调用能到这一步。
func (e *Engine) clipboardSet(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("clipboard.set 参数非法: %w", err)
	}
	units := utf16.Encode([]rune(in.Text))
	bytes := uintptr((len(units) + 1) * 2)
	const gmemMoveable = 0x0002
	h, _, errno := procGlobalAlloc.Call(gmemMoveable, bytes)
	if h == 0 {
		return nil, fmt.Errorf("分配剪贴板内存失败: %v", errno)
	}
	ptr, _, errno := procGlobalLock.Call(h)
	if ptr == 0 {
		procGlobalFree.Call(h)
		return nil, fmt.Errorf("锁定剪贴板内存失败: %v", errno)
	}
	buf := append(units, 0)
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&buf[0])), bytes)
	procGlobalUnlock.Call(h)
	if r, _, errno := procOpenClipboard.Call(0); r == 0 {
		procGlobalFree.Call(h)
		return nil, fmt.Errorf("打开剪贴板失败（可能被其他程序占用）: %v", errno)
	}
	defer procCloseClipboard.Call()
	if r, _, errno := procEmptyClipboard.Call(); r == 0 {
		procGlobalFree.Call(h)
		return nil, fmt.Errorf("清空剪贴板失败: %v", errno)
	}
	const cfUnicodeText = 13
	if r, _, errno := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		procGlobalFree.Call(h)
		return nil, fmt.Errorf("写入剪贴板失败: %v", errno)
	}
	// 成功后内存归系统所有，不能再 GlobalFree。
	return json.RawMessage(`{"ok":true}`), nil
}
