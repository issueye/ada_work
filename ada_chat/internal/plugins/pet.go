package plugins

// 宠物形象共享设置：主窗口宠物（chat.overlay.top_right）与桌面宠物
// （window.pet）是两个组件实例，通过 host.pet.get / host.pet.set 读写同一份
// App.Prefs.PetStyle，切换后异步广播 pet.style 让两边立即同步换形象。
//
// 边界：只接受 App 侧白名单里的形象 id；写入 Prefs 由 App.SetPetStyle 负责校验
// 与落盘；广播走 goroutine，避免在插件 JS 调用栈内同步重入运行时。

import (
	"fmt"

	"ada_chat/internal/app"
)

// PetStyleInput 是 host.pet.set 的入参。
type PetStyleInput struct {
	Style string `json:"style"`
}

func (h *Host) exposePet() {
	_ = h.adat.ExposeHost("host", "pet.get", h.petGet)
	_ = h.adat.ExposeHost("host", "pet.set", h.petSet)
}

func (h *Host) petGet() (string, error) {
	if h.app == nil {
		return app.DefaultPetStyle, fmt.Errorf("宿主应用不可用")
	}
	out := app.DefaultPetStyle
	if !h.onUI(func() { out = h.app.CurrentPetStyle() }) {
		return app.DefaultPetStyle, fmt.Errorf("宿主忙，未能读取宠物形象")
	}
	return out, nil
}

func (h *Host) petSet(in PetStyleInput) (string, error) {
	if h.app == nil {
		return "", fmt.Errorf("宿主应用不可用")
	}
	var (
		out string
		err error
	)
	if !h.onUI(func() {
		err = h.app.SetPetStyle(in.Style)
		if err == nil {
			out = h.app.CurrentPetStyle()
		}
	}) {
		return "", fmt.Errorf("宿主忙，未能切换宠物形象")
	}
	if err != nil {
		return "", err
	}
	// 插件两个组件各自监听 pet.style：从非 JS 调用栈广播，避免同步重入。
	go func() {
		_ = h.adat.EmitTo(PetPluginID, "pet.style", map[string]any{"style": out})
	}()
	return out, nil
}
