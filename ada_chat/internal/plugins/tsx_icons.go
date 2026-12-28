package plugins

// ada_tsx <Icon name> 的图标解析:宿主注入 IconResolver,名字是
// Lucide 名(kebab-case),白名单与旧 ada_t 映射一致(另补 monitor,
// 旧映射缺它时 computer-use 的图标画空)。未知名字返回 nil,
// ada_tsx 画空不崩。

import (
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/ui"
)

func resolvePluginIcon(name string) *ui.SVG {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "list-todo":
		return lucide.ListTodo()
	case "chevron-down":
		return lucide.ChevronDown()
	case "chevron-right":
		return lucide.ChevronRight()
	case "chevron-left":
		return lucide.ChevronLeft()
	case "chevron-up":
		return lucide.ChevronUp()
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
	case "cat":
		return lucide.Cat()
	case "terminal":
		return lucide.Terminal()
	case "monitor":
		return lucide.Monitor()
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
