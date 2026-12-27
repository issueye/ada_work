//go:build !windows

package computeruse

import (
	"encoding/json"
	"errors"
)

var errDesktopOnly = errors.New("computer_use 只支持 Windows 桌面")

func (e *Engine) mouseMove(json.RawMessage) (json.RawMessage, error)    { return nil, errDesktopOnly }
func (e *Engine) mouseClick(json.RawMessage) (json.RawMessage, error)   { return nil, errDesktopOnly }
func (e *Engine) mouseScroll(json.RawMessage) (json.RawMessage, error)  { return nil, errDesktopOnly }
func (e *Engine) keyboardType(json.RawMessage) (json.RawMessage, error) { return nil, errDesktopOnly }
func (e *Engine) keyboardKey(json.RawMessage) (json.RawMessage, error)  { return nil, errDesktopOnly }
func (e *Engine) uiaList(json.RawMessage) (json.RawMessage, error)      { return nil, errDesktopOnly }
func (e *Engine) windowList(json.RawMessage) (json.RawMessage, error)   { return nil, errDesktopOnly }
func (e *Engine) windowClick(json.RawMessage) (json.RawMessage, error)  { return nil, errDesktopOnly }
func (e *Engine) windowType(json.RawMessage) (json.RawMessage, error)   { return nil, errDesktopOnly }
func (e *Engine) mouseDown(json.RawMessage) (json.RawMessage, error)    { return nil, errDesktopOnly }
func (e *Engine) mouseUp(json.RawMessage) (json.RawMessage, error)      { return nil, errDesktopOnly }
func (e *Engine) clipboardSet(json.RawMessage) (json.RawMessage, error) { return nil, errDesktopOnly }
