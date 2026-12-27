package mygoui

// 声明式图标名 → Lucide SVG 的白名单;未知名字渲染为空。
// 图标集换 mygoicons(lucide,beta 兼容,ada_mobile 已在用),
// 替代已放弃的 lobe-mygo lucide 包;名字与旧白名单一致。

import (
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/ui"
)

func iconByName(name any) *ui.SVG {
	v, _ := name.(string)
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "list-todo":
		return lucide.ListTodo()
	case "chevron-down":
		return lucide.ChevronDown()
	case "chevron-right":
		return lucide.ChevronRight()
	case "check-circle-2":
		return lucide.CheckCircle2()
	case "circle":
		return lucide.Circle()
	case "circle-dot":
		return lucide.CircleDot()
	case "boxes":
		return lucide.Boxes()
	case "wrench":
		return lucide.Wrench()
	case "sparkles":
		return lucide.Sparkles()
	case "eye":
		return lucide.Eye()
	case "puzzle":
		return lucide.Puzzle()
	case "refresh-cw":
		return lucide.RefreshCw()
	case "file-text":
		return lucide.FileText()
	case "folder":
		return lucide.Folder()
	case "search":
		return lucide.Search()
	case "settings":
		return lucide.Settings()
	case "plus":
		return lucide.Plus()
	case "x":
		return lucide.X()
	case "check":
		return lucide.Check()
	case "alert-circle":
		return lucide.AlertCircle()
	case "info":
		return lucide.Info()
	case "arrow-right":
		return lucide.ArrowRight()
	case "user":
		return lucide.User()
	case "calendar":
		return lucide.Calendar()
	case "clock":
		return lucide.Clock()
	case "chevron-left":
		return lucide.ChevronLeft()
	case "chevron-up":
		return lucide.ChevronUp()
	case "cat":
		return lucide.Cat()
	case "terminal":
		return lucide.Terminal()
	case "file":
		return lucide.File()
	case "download":
		return lucide.Download()
	case "upload":
		return lucide.Upload()
	case "copy":
		return lucide.Copy()
	case "more-horizontal", "ellipsis":
		return lucide.Ellipsis()
	case "dog":
		return lucide.Dog()
	case "rabbit":
		return lucide.Rabbit()
	case "bird":
		return lucide.Bird()
	case "fish":
		return lucide.Fish()
	case "turtle":
		return lucide.Turtle()
	}
	return nil
}
