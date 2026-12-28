package ui

// sideMenuItem 是侧栏会话右键菜单项描述(批 E 收尾从
// internal/lobe/overlay 迁入,lobe 整删;菜单本体走 beta 菜单)。
import "github.com/egoist/mygo/ui"

type sideMenuItem struct {
	Key      string
	Label    string
	Icon     *ui.SVG
	Hotkey   string
	Extra    string
	Danger   bool
	Checked  bool
	Disabled bool
	Divider  bool
}
