package plugins

// 桌面宠物窗口相关的宿主约定：插件以 window.pet 槽位提供桌面宠物组件，
// 桌面入口在应用启动后把它画进独立透明原生窗口。
//
// host.window.* 只暴露两个最小能力：
//   - window.showMain：点击「主窗」还原并聚焦主窗口（桌面入口决定具体行为）；
//   - window.setPetPanel：告诉宿主切换宠物窗口的收起/展开尺寸。
//
// 回调由桌面入口经 SetMainWindowHooks 注入；无桌面窗口的测试宿主不注入时
// 服务返回明确错误，而不是静默成功。

import "fmt"

// SlotWindowPet 是桌面宠物独立透明窗口的槽位：宿主创建窗口后只画该插件在
// 此槽位的组件；组件在窗口内负责宠物形象、气泡与精简对话面板。
const SlotWindowPet = "window.pet"

// PetPluginID 是提供桌面宠物的内置插件 id。
const PetPluginID = "pet-buddy"

// PetPanelInput 是 host.window.setPetPanel 的入参。
type PetPanelInput struct {
	Open bool `json:"open"`
}

// SetMainWindowHooks 由桌面入口注入主窗还原与面板尺寸切换回调。
func (h *Host) SetMainWindowHooks(showMain func(), setPetPanel func(open bool) bool) {
	if h == nil {
		return
	}
	h.showMain = showMain
	h.setPetPanel = setPetPanel
}

// SetPetWindowSync 由桌面入口注入：按当前是否还启用 window.pet 槽位，
// 立即显示或隐藏桌面宠物窗口。插件整体启停或单槽位停用后 UI 调
// SyncPetWindow，避免停用后留下一个透明/空内容窗口。
func (h *Host) SetPetWindowSync(fn func()) {
	if h == nil {
		return
	}
	h.syncPet = fn
}

// SyncPetWindow 请求桌面入口重新核对 window.pet 槽位的显示状态。
func (h *Host) SyncPetWindow() {
	if h != nil && h.syncPet != nil {
		h.syncPet()
	}
}

func (h *Host) exposeWindow() {
	_ = h.adat.ExposeHost("host", "window.showMain", h.windowShowMain)
	_ = h.adat.ExposeHost("host", "window.setPetPanel", h.windowSetPetPanel)
}

func (h *Host) windowShowMain() (bool, error) {
	if h.showMain == nil {
		return false, fmt.Errorf("主窗口控制不可用")
	}
	ok := false
	if !h.onUI(func() {
		h.showMain()
		ok = true
	}) {
		return false, fmt.Errorf("宿主忙，未能切回主窗口")
	}
	return ok, nil
}

func (h *Host) windowSetPetPanel(in PetPanelInput) (bool, error) {
	if h.setPetPanel == nil {
		return false, fmt.Errorf("桌面宠物窗口不可用")
	}
	ok := false
	if !h.onUI(func() {
		ok = h.setPetPanel(in.Open)
	}) {
		return false, fmt.Errorf("宿主忙，未能调整宠物窗口")
	}
	return ok, nil
}
