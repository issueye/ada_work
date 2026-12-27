//go:build !windows

package computeruse

import (
	"encoding/json"

	"ada_chat/computer_use/internal/screen"
)

// virtualUnavailable 让非 Windows 平台仍能编译并公布同一份 hello.methods；
// 所有虚拟桌面调用都返回明确的“仅支持 Windows”错误。
type virtualUnavailable struct{}

func newVirtualBackend(_ screen.Screen) virtualBackend { return &virtualUnavailable{} }

func (v *virtualUnavailable) displays(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) screenshot(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) preview(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) mouseMove(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) mouseClick(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) mouseScroll(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) mouseDown(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) mouseUp(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) keyboardType(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) keyboardKey(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) uiaList(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) windowList(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) windowClick(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) windowType(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) windowFocus(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) windowClose(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) appStop(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) appLaunch(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) status(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) reset(json.RawMessage) (json.RawMessage, error) {
	return nil, errDesktopOnly
}
func (v *virtualUnavailable) Close() {}
