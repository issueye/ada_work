//go:build windows

package computeruse

import (
	"encoding/json"
	"fmt"
	"image"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	vWMChar       = 0x0102
	vWMKeyDown    = 0x0100
	vWMKeyUp      = 0x0101
	vWMMouseMove  = 0x0200
	vWMMouseWheel = 0x020A

	vMKLeftButton    = 0x0001
	vMKRightButton   = 0x0002
	vMKMButton       = 0x0010
	vWSDisabled      = 0x08000000
	vWSExTransparent = 0x00000020
)

type vMouseButtonDef struct {
	down, up, dbl, flags uintptr
}

func vMouseButtonDefFor(button string) (vMouseButtonDef, error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return vMouseButtonDef{down: 0x0201, up: 0x0202, dbl: 0x0203, flags: vMKLeftButton}, nil
	case "right":
		return vMouseButtonDef{down: 0x0204, up: 0x0205, dbl: 0x0206, flags: vMKRightButton}, nil
	case "middle":
		return vMouseButtonDef{down: 0x0207, up: 0x0208, dbl: 0x0209, flags: vMKMButton}, nil
	default:
		return vMouseButtonDef{}, fmt.Errorf("未知鼠标按键 %q（left/right/middle）", button)
	}
}

func vMakeLParam(x, y int32) uintptr {
	return uintptr(uint16(x)) | uintptr(uint16(y))<<16
}

// screenToClient 取窗口客户区坐标；失败返回 false，不猜测边框/标题栏宽度。
func screenToClient(hwnd uintptr, x, y int) (int, int, bool) {
	pt := vPoint{X: int32(x), Y: int32(y)}
	if r, _, _ := vScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt))); r == 0 {
		return 0, 0, false
	}
	return int(pt.X), int(pt.Y), true
}

func clientToScreen(hwnd uintptr, x, y int) (int, int, bool) {
	pt := vPoint{X: int32(x), Y: int32(y)}
	if r, _, _ := vClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt))); r == 0 {
		return 0, 0, false
	}
	return int(pt.X), int(pt.Y), true
}

func vIsDescendantOrSelf(root, hwnd uintptr) bool {
	if root == 0 || hwnd == 0 {
		return false
	}
	cur := hwnd
	for i := 0; i < 64 && cur != 0; i++ {
		if cur == root {
			return true
		}
		cur, _, _ = vGetParent.Call(cur)
	}
	return false
}

func vDescendantDepth(root, hwnd uintptr) int {
	cur := hwnd
	for d := 0; d < 64 && cur != 0; d++ {
		if cur == root {
			return d
		}
		cur, _, _ = vGetParent.Call(cur)
	}
	return -1
}

// vInputScore 给可接收文本输入的控件类打分：RichEdit/Edit 最高，WinUI 的
// NotepadTextBox 只是外壳分较低；这样会挑到真正处理 WM_CHAR 的 RichEditD2DPT。
func vInputScore(class string) int {
	c := strings.ToLower(strings.TrimSpace(class))
	switch {
	case c == "edit" || strings.HasPrefix(c, "richedit") || strings.Contains(c, "scintilla"):
		return 100
	case strings.Contains(c, "edit"):
		return 95
	case strings.Contains(c, "renderwidgethost"):
		return 90
	case strings.Contains(c, "textbox") || strings.Contains(c, "textinput") || strings.Contains(c, "memo"):
		return 60
	}
	return 0
}

// hitTestWithinLocked 从指定的顶层窗口出发，在屏幕坐标 (x,y) 处找最深的可见、
// 未禁用、非透明的子控件。非活动 Desktop 没有真实光标路由，这是虚拟点击的命中测试。
func (v *virtualDesktop) hitTestWithinLocked(root uintptr, x, y int) (uintptr, bool) {
	best := root
	bestDepth := 0
	pt := image.Pt(x, y)
	for _, ch := range vChildWindows(root) {
		if !ch.Visible || ch.Rect.Dx() <= 0 || ch.Rect.Dy() <= 0 {
			continue
		}
		if ch.Style&vWSDisabled != 0 || ch.ExStyle&vWSExTransparent != 0 {
			continue
		}
		if !pt.In(ch.Rect) {
			continue
		}
		depth := vDescendantDepth(root, ch.HWND)
		if depth > bestDepth {
			best, bestDepth = ch.HWND, depth
		}
	}
	return best, true
}

// hitTestLocked 从当前私有桌面最上层可见应用窗口开始命中测试。
func (v *virtualDesktop) hitTestLocked(x, y int) (root, target uintptr, ok bool) {
	for _, w := range v.appWindowsLocked() {
		if !image.Pt(x, y).In(w.Rect) {
			continue
		}
		target, _ := v.hitTestWithinLocked(w.HWND, x, y)
		return w.HWND, target, true
	}
	return 0, 0, false
}

// inputTargetForLocked 为文本输入找目标控件：最近一次点中的输入型控件优先，
// 否则在活动窗口子树里挑分数最高的输入控件；都没有时退回窗口本身。
func (v *virtualDesktop) inputTargetForLocked(root, clicked uintptr) uintptr {
	if clicked != 0 && vIsDescendantOrSelf(root, clicked) {
		if info := vInspectWindow(clicked); info.Visible && vInputScore(info.Class) > 0 {
			return clicked
		}
	}
	if root == v.active && v.lastInput != 0 && vIsDescendantOrSelf(root, v.lastInput) {
		if info := vInspectWindow(v.lastInput); info.Visible && vInputScore(info.Class) > 0 {
			return v.lastInput
		}
	}
	best, bestScore := uintptr(0), 0
	for _, ch := range vChildWindows(root) {
		if !ch.Visible || ch.Rect.Dx() <= 0 || ch.Rect.Dy() <= 0 {
			continue
		}
		if score := vInputScore(ch.Class); score > bestScore {
			best, bestScore = ch.HWND, score
		}
	}
	if best != 0 {
		return best
	}
	return root
}

// activeInputTargetLocked 返回当前活动顶层窗口和目标输入控件；没有应用时报错。
func (v *virtualDesktop) activeInputTargetLocked() (uintptr, uintptr, error) {
	if v.desk == 0 {
		return 0, 0, fmt.Errorf("虚拟桌面尚未创建，请先调用 computer_app_launch 在私有桌面启动应用")
	}
	wins := v.appWindowsLocked()
	if len(wins) == 0 {
		return 0, 0, fmt.Errorf("虚拟桌面没有可见应用窗口，请先调用 computer_app_launch")
	}
	root := v.active
	if root == 0 {
		root = wins[0].HWND
	}
	valid := false
	for _, w := range wins {
		if w.HWND == root {
			valid = true
			break
		}
	}
	if !valid {
		root = wins[0].HWND
	}
	v.active = root
	return root, v.inputTargetForLocked(root, 0), nil
}

func vPostMessageChecked(hwnd uintptr, msg uintptr, wParam, lParam uintptr) error {
	r, _, errno := procPostMessage.Call(hwnd, msg, wParam, lParam)
	if r == 0 {
		return fmt.Errorf("PostMessage(0x%04x) 失败: %v", msg, errno)
	}
	return nil
}

func vPostChars(hwnd uintptr, text string) error {
	// Enter 在 Windows 编辑控件里以 WM_CHAR '\r' 到达；把 CRLF/LF 统一成 CR。
	norm := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r")
	for _, unit := range utf16.Encode([]rune(norm)) {
		if err := vPostMessageChecked(hwnd, vWMChar, uintptr(unit), 1); err != nil {
			return err
		}
	}
	return nil
}

func vPostKeyTap(hwnd uintptr, vk uintptr, extended bool) error {
	down, up := uintptr(1), uintptr(0xC0000001)
	if extended {
		down |= 0x01000000
		up |= 0x01000000
	}
	if err := vPostMessageChecked(hwnd, vWMKeyDown, vk, down); err != nil {
		return err
	}
	return vPostMessageChecked(hwnd, vWMKeyUp, vk, up)
}

func vPostMouseClick(hwnd uintptr, def vMouseButtonDef, x, y int32, count int, dbl bool) error {
	lparam := vMakeLParam(x, y)
	for i := 0; i < count; i++ {
		down := def.down
		if dbl && i > 0 {
			down = def.dbl
		}
		if err := vPostMessageChecked(hwnd, down, def.flags, lparam); err != nil {
			return err
		}
		time.Sleep(18 * time.Millisecond)
		if err := vPostMessageChecked(hwnd, def.up, 0, lparam); err != nil {
			return err
		}
		if i+1 < count {
			time.Sleep(30 * time.Millisecond)
		}
	}
	time.Sleep(20 * time.Millisecond)
	return nil
}

func (v *virtualDesktop) mouseMove(params json.RawMessage) (json.RawMessage, error) {
	var in struct{ X, Y int }
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("mouse.move 参数非法: %w", err)
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	v.pointerX, v.pointerY, v.pointerSet = in.X, in.Y, true
	if v.desk != 0 {
		_ = vWithPhysicalPixels(func() error {
			if _, target, ok := v.hitTestLocked(in.X, in.Y); ok {
				if cx, cy, ok := screenToClient(target, in.X, in.Y); ok {
					// 仅投递 WM_MOUSEMOVE（悬停）；点击/滚动由后面的显式操作投递。
					procPostMessage.Call(target, vWMMouseMove, v.dragFlags, vMakeLParam(int32(cx), int32(cy)))
				}
			}
			return nil
		})
	}
	return json.Marshal(map[string]any{"ok": true, "x": in.X, "y": in.Y, "virtual": true})
}

func (v *virtualDesktop) mouseClick(params json.RawMessage) (json.RawMessage, error) {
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
		return nil, fmt.Errorf("mouse.click 需要同时给 x 和 y")
	}
	def, err := vMouseButtonDefFor(in.Button)
	if err != nil {
		return nil, err
	}
	if in.Count <= 0 {
		in.Count = 1
	}
	if in.Count > 10 {
		return nil, fmt.Errorf("mouse.click count 最大为 10")
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	if v.desk == 0 {
		return nil, fmt.Errorf("虚拟桌面尚未创建，请先调用 computer_app_launch 在私有桌面启动应用")
	}
	if in.X != nil {
		v.pointerX, v.pointerY, v.pointerSet = *in.X, *in.Y, true
	}
	if !v.pointerSet {
		return nil, fmt.Errorf("虚拟桌面没有真实光标：mouse.click 需要 x/y，或先调用 mouse.move 设置虚拟指针")
	}
	x, y := v.pointerX, v.pointerY
	var clicked uintptr
	err = vWithPhysicalPixels(func() error {
		root, target, ok := v.hitTestLocked(x, y)
		if !ok {
			return fmt.Errorf("虚拟桌面坐标 (%d,%d) 没有可点击的应用窗口", x, y)
		}
		cx, cy, ok := screenToClient(target, x, y)
		if !ok {
			return fmt.Errorf("无法把屏幕坐标 (%d,%d) 转换到目标窗口客户区", x, y)
		}
		v.active = root
		clicked = target
		if info := vInspectWindow(target); vInputScore(info.Class) > 0 {
			v.lastInput = target
		} else {
			v.lastInput = 0
		}
		return vPostMouseClick(target, def, int32(cx), int32(cy), in.Count, true)
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": true, "x": x, "y": y, "target": fmt.Sprintf("0x%x", clicked)})
}

func (v *virtualDesktop) mouseScroll(params json.RawMessage) (json.RawMessage, error) {
	var in struct{ Delta int }
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("mouse.scroll 参数非法: %w", err)
	}
	if in.Delta == 0 {
		in.Delta = 120
	}
	if in.Delta < -32768 || in.Delta > 32767 {
		return nil, fmt.Errorf("mouse.scroll delta 超出 16 位有符号范围")
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	if v.desk == 0 {
		return nil, fmt.Errorf("虚拟桌面尚未创建，请先调用 computer_app_launch 在私有桌面启动应用")
	}
	if !v.pointerSet {
		return nil, fmt.Errorf("虚拟桌面没有真实光标：mouse.scroll 前先调用 mouse.move 设置虚拟指针")
	}
	x, y := v.pointerX, v.pointerY
	err := vWithPhysicalPixels(func() error {
		_, target, ok := v.hitTestLocked(x, y)
		if !ok {
			return fmt.Errorf("虚拟桌面坐标 (%d,%d) 没有可滚动的应用窗口", x, y)
		}
		typed := uint32(uint16(int16(in.Delta)))
		wParam := uintptr(typed << 16)
		lParam := uintptr(uint16(int32(x))) | uintptr(uint16(int32(y)))<<16
		if err := vPostMessageChecked(target, vWMMouseWheel, wParam, lParam); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (v *virtualDesktop) keyboardType(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("keyboard.type 参数非法: %w", err)
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	err := vWithPhysicalPixels(func() error {
		_, t, err := v.activeInputTargetLocked()
		if err != nil {
			return err
		}
		if info := vInspectWindow(t); vInputScore(info.Class) > 0 {
			v.lastInput = t
		}
		return vPostChars(t, in.Text)
	})
	if err != nil {
		return nil, err
	}
	if len(in.Text) > 0 {
		time.Sleep(30 * time.Millisecond)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (v *virtualDesktop) keyboardKey(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("keyboard.key 参数非法: %w", err)
	}
	raw := strings.TrimSpace(in.Key)
	if raw == "" {
		return nil, fmt.Errorf("keyboard.key 需要 key，例如 enter 或单个字符")
	}
	if strings.Contains(raw, "+") && raw != "+" {
		return nil, fmt.Errorf("虚拟桌面轻量后端不支持带修饰键的组合键 %q：定向窗口消息无法改变目标线程的 Ctrl/Shift/Alt 按键状态；请改用 computer_keyboard_type 输入文本、computer_mouse_click 点击，或用 computer_window_type 定向输入", in.Key)
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	err := vWithPhysicalPixels(func() error {
		_, t, err := v.activeInputTargetLocked()
		if err != nil {
			return err
		}
		if r := []rune(raw); len(r) == 1 {
			return vPostChars(t, string(r[0]))
		}
		switch strings.ToLower(raw) {
		case "enter", "return":
			return vPostChars(t, "\r")
		case "tab":
			return vPostChars(t, "\t")
		case "space":
			return vPostChars(t, " ")
		}
		if vk, extended, ok := vNamedVirtualKey(raw); ok {
			return vPostKeyTap(t, vk, extended)
		}
		return fmt.Errorf("虚拟桌面不支持按键 %q；可输入单个字符，或使用 enter、tab、backspace、delete、esc、方向键、home、end、pageup、pagedown、f1–f12", in.Key)
	})
	if err != nil {
		return nil, err
	}
	time.Sleep(25 * time.Millisecond)
	return json.RawMessage(`{"ok":true}`), nil
}

func vNamedVirtualKey(name string) (uintptr, bool, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	switch key {
	case "backspace":
		return 0x08, false, true
	case "delete", "del":
		return 0x2E, true, true
	case "escape", "esc":
		return 0x1B, false, true
	case "up":
		return 0x26, true, true
	case "down":
		return 0x28, true, true
	case "left":
		return 0x25, true, true
	case "right":
		return 0x27, true, true
	case "home":
		return 0x24, true, true
	case "end":
		return 0x23, true, true
	case "pageup":
		return 0x21, true, true
	case "pagedown":
		return 0x22, true, true
	}
	if strings.HasPrefix(key, "f") {
		var n int
		if _, err := fmt.Sscanf(key, "f%d", &n); err == nil && n >= 1 && n <= 12 {
			return uintptr(0x70 + n - 1), false, true
		}
	}
	return 0, false, false
}

// resolveOwnedWindowLocked 确认 hwnd 属于私有桌面上的可见应用（顶层或其子控件），
// 防止工具被用来向用户真实桌面的窗口发消息。
func (v *virtualDesktop) resolveOwnedWindowLocked(hwnd uintptr) (root uintptr, isTop bool, ok bool) {
	if hwnd == 0 || v.desk == 0 {
		return 0, false, false
	}
	wins := v.appWindowsLocked()
	for _, w := range wins {
		if w.HWND == hwnd {
			return hwnd, true, true
		}
	}
	for _, w := range wins {
		if vIsDescendantOrSelf(w.HWND, hwnd) {
			return w.HWND, false, true
		}
	}
	return 0, false, false
}

func (v *virtualDesktop) windowClick(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		HWND   uintptr `json:"hwnd"`
		X, Y   int
		Button string
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("window.click 参数非法: %w", err)
	}
	if in.HWND == 0 || in.X < 0 || in.Y < 0 {
		return nil, fmt.Errorf("window.click 需要有效 hwnd 与非负 x/y")
	}
	def, err := vMouseButtonDefFor(in.Button)
	if err != nil {
		return nil, err
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	err = vWithPhysicalPixels(func() error {
		root, isTop, ok := v.resolveOwnedWindowLocked(in.HWND)
		if !ok {
			return fmt.Errorf("window.click 目标 hwnd=%#x 不属于当前私有虚拟桌面的可见应用窗口", in.HWND)
		}
		target := in.HWND
		tx, ty := in.X, in.Y
		if isTop {
			sx, sy, ok := clientToScreen(root, in.X, in.Y)
			if !ok {
				return fmt.Errorf("无法转换顶层窗口客户区坐标")
			}
			t, _ := v.hitTestWithinLocked(root, sx, sy)
			cx, cy, ok := screenToClient(t, sx, sy)
			if !ok {
				return fmt.Errorf("无法转换目标控件客户区坐标")
			}
			target, tx, ty = t, cx, cy
		}
		v.active = root
		if info := vInspectWindow(target); vInputScore(info.Class) > 0 {
			v.lastInput = target
		} else {
			v.lastInput = 0
		}
		return vPostMouseClick(target, def, int32(tx), int32(ty), 1, false)
	})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (v *virtualDesktop) windowType(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		HWND uintptr `json:"hwnd"`
		Text string  `json:"text"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("window.type 参数非法: %w", err)
	}
	if in.HWND == 0 {
		return nil, fmt.Errorf("window.type 需要 hwnd")
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	err := vWithPhysicalPixels(func() error {
		root, isTop, ok := v.resolveOwnedWindowLocked(in.HWND)
		if !ok {
			return fmt.Errorf("window.type 目标 hwnd=%#x 不属于当前私有虚拟桌面的可见应用窗口", in.HWND)
		}
		target := in.HWND
		if isTop {
			target = v.inputTargetForLocked(root, 0)
		}
		v.active = root
		if info := vInspectWindow(target); vInputScore(info.Class) > 0 {
			v.lastInput = target
		}
		return vPostChars(target, in.Text)
	})
	if err != nil {
		return nil, err
	}
	if len(in.Text) > 0 {
		time.Sleep(30 * time.Millisecond)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// mouseDown/mouseUp 是拖拽的两端：down 在命中控件上投递按键按下并记住
// MK_* 标志，期间 mouse.move 带标志投递移动，up 在当前指针处投递释放。
// 定向消息没有真实鼠标捕获，跨窗口拖拽取决于目标应用自己处理消息。
func (v *virtualDesktop) mouseDown(params json.RawMessage) (json.RawMessage, error) {
	return v.mouseButtonEdge(params, true)
}

func (v *virtualDesktop) mouseUp(params json.RawMessage) (json.RawMessage, error) {
	return v.mouseButtonEdge(params, false)
}

func (v *virtualDesktop) mouseButtonEdge(params json.RawMessage, down bool) (json.RawMessage, error) {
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
	def, err := vMouseButtonDefFor(in.Button)
	if err != nil {
		return nil, err
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	if v.desk == 0 {
		return nil, fmt.Errorf("虚拟桌面尚未创建，请先调用 computer_app_launch 在私有桌面启动应用")
	}
	if in.X != nil {
		v.pointerX, v.pointerY, v.pointerSet = *in.X, *in.Y, true
	}
	if !v.pointerSet {
		return nil, fmt.Errorf("虚拟桌面没有真实光标：%s 需要 x/y，或先调用 mouse.move 设置虚拟指针", name)
	}
	x, y := v.pointerX, v.pointerY
	err = vWithPhysicalPixels(func() error {
		root, target, ok := v.hitTestLocked(x, y)
		if !ok {
			return fmt.Errorf("虚拟桌面坐标 (%d,%d) 没有可操作的应用窗口", x, y)
		}
		cx, cy, ok := screenToClient(target, x, y)
		if !ok {
			return fmt.Errorf("无法把屏幕坐标 (%d,%d) 转换到目标窗口客户区", x, y)
		}
		if down {
			v.active = root
			if info := vInspectWindow(target); vInputScore(info.Class) > 0 {
				v.lastInput = target
			}
			if err := vPostMessageChecked(target, def.down, def.flags, vMakeLParam(int32(cx), int32(cy))); err != nil {
				return err
			}
			v.dragFlags = def.flags
			return nil
		}
		v.dragFlags = 0
		return vPostMessageChecked(target, def.up, 0, vMakeLParam(int32(cx), int32(cy)))
	})
	if err != nil {
		if !down {
			v.dragFlags = 0
		}
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": true, "x": x, "y": y})
}
