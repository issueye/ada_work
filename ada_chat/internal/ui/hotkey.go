package ui

// HotkeyBinding 解析 "mod+k" 类快捷键描述(批 E 收尾从
// internal/lobe/display 迁入,lobe 整删)。
import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

const HotkeyAuto = 0

// HotkeyBinding 把 "mod+k" 解析为修饰键+按键。
func HotkeyBinding(s string, _ int) (ui.Modifiers, ui.Key, bool) {
	var mods ui.Modifiers
	var key ui.Key
	for _, part := range strings.Split(strings.ToLower(s), "+") {
		switch part {
		case "mod":
			mods |= ui.Cmd
		case "ctrl", "control":
			mods |= ui.Ctrl
		case "alt", "option":
			mods |= ui.Alt
		case "shift":
			mods |= ui.Shift
		case "meta", "cmd", "command":
			mods |= ui.Super
		case "comma":
			key = ui.KeyComma
		case "enter":
			key = ui.KeyEnter
		case "escape", "esc":
			key = ui.KeyEscape
		default:
			if len(part) == 1 {
				key = keyForLetter(rune(part[0]))
			}
		}
	}
	_ = runtime.GOOS
	return mods, key, key != 0
}

func keyForLetter(r rune) ui.Key {
	switch r {
	case 'a':
		return ui.KeyA
	case 'c':
		return ui.KeyC
	case 'f':
		return ui.KeyF
	case 'k':
		return ui.KeyK
	case 'n':
		return ui.KeyN
	case 's':
		return ui.KeyS
	case 'v':
		return ui.KeyV
	case 'x':
		return ui.KeyX
	case 'z':
		return ui.KeyZ
	}
	return 0
}
