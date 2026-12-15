package app

// 机器人 / 项目组的私有目录（「家目录」）。
//
// 家目录与工作区**解绑**：技能、长期记忆、MCP、任务清单、定时任务、插件这些
// 属于「这个机器人/这个组」的数据放在这里，按 id 定位；工作区只是 agent 读写的
// 项目目录，换掉它不会动家目录里的任何东西，删掉它也不会让机器人失忆。
//
// 布局（<家目录根> 默认是 state.json 旁边的 home/，可在设置里改）：
//
//	<根>/bots/<id>/skills/<技能>/SKILL.md
//	<根>/bots/<id>/data/{memory.json,mcp.json,tasks.json,schedules.json}
//	<根>/bots/<id>/plugins/<插件>/
//	<根>/teams/<id>/skills/<技能>/SKILL.md
//	<根>/teams/<id>/{memory.json,MEMORY.md,mcp.json}
//	<根>/teams/<id>/plugins/<插件>/
//	<根>/teams/<id>/tasks/<任务 id>/...
//	<根>/teams/<id>/copies/task-<任务 id>/...
//
// 为什么 **机器人** 的清单单独一层 data/：这几个 JSON 是插件经 ada:fs 读写的东西，
// 而 ada:fs 的绝对路径白名单是按**目录**放行的。把模型可能写到的文件收进 data/，
// 白名单就只需要放行这一个子目录，不必把整个家目录（含技能、插件）都开成可写。
// 组家目录没有这层：团队记忆/MCP 只由宿主读写，模型碰不到。

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// HomeDirName 是家目录根在数据目录（state.json 所在目录）下的名字。
const HomeDirName = "home"

// HomeRoot 返回家目录根：设置里指定的目录优先，否则是 state.json 旁边的 home/。
//
// 不在这里建目录：还没有机器人时不该在硬盘上留下一棵空树。目录由写入方按需创建。
func (a *App) HomeRoot() string {
	if a != nil {
		if root := strings.TrimSpace(a.Prefs.HomeRoot); root != "" {
			if abs, err := filepath.Abs(root); err == nil {
				return abs
			}
		}
	}
	path, err := statePath()
	if err != nil || strings.TrimSpace(path) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(path), HomeDirName)
}

// homePath 在某个家目录下拼子路径；根为空时返回空串（调用方据此判断「没有家目录」）。
func homePath(home string, elem ...string) string {
	if strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(append([]string{home}, elem...)...)
}

// TakeHomeNotice 取走「旧数据已搬家」的一次性提示;没有时返回空串。
func (a *App) TakeHomeNotice() string {
	if a == nil {
		return ""
	}
	msg := a.homeNotice
	a.homeNotice = ""
	return msg
}

// ensureHomes 给每个机器人建好 data/：老机器人升级后家目录可能还不存在，
// 而 memory/task/schedule 的第一次写要落进这个目录（fs 的绝对路径写入按目录放行）。
func (a *App) ensureHomes() {
	if a == nil {
		return
	}
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		if dir := a.BotDataDir(b.ID); dir != "" {
			_ = os.MkdirAll(dir, 0o755)
		}
	}
}

// BotHome 返回某个机器人的家目录。
func (a *App) BotHome(botID int) string {
	if botID <= 0 {
		return ""
	}
	return homePath(a.HomeRoot(), "bots", strconv.Itoa(botID))
}

// BotSkillDir 返回机器人私有技能目录（只对它自己生效）。
func (a *App) BotSkillDir(botID int) string {
	return homePath(a.BotHome(botID), "skills")
}

// BotDataDir 返回机器人私有数据目录（四个 JSON 清单）。
func (a *App) BotDataDir(botID int) string {
	return homePath(a.BotHome(botID), "data")
}

// BotMemoryFile 返回个人长期记忆文件。
func (a *App) BotMemoryFile(botID int) string {
	return homePath(a.BotDataDir(botID), "memory.json")
}

// BotMCPFile 返回 MCP 配置（非团队成员用；团队成员用团队那份）。
func (a *App) BotMCPFile(botID int) string {
	return homePath(a.BotDataDir(botID), "mcp.json")
}

// BotTasksFile 返回任务清单文件。
func (a *App) BotTasksFile(botID int) string {
	return homePath(a.BotDataDir(botID), "tasks.json")
}

// BotSchedulesFile 返回定时任务清单文件。
func (a *App) BotSchedulesFile(botID int) string {
	return homePath(a.BotDataDir(botID), "schedules.json")
}

// BotPluginsDir 返回机器人自带的插件目录。
func (a *App) BotPluginsDir(botID int) string {
	return homePath(a.BotHome(botID), "plugins")
}

// BotRootDir 返回新建机器人项目目录的根:设置里填了用它,否则用 state.json 旁的 bots/。
func (a *App) BotRootDir() string {
	if a == nil {
		return ""
	}
	root, err := a.bundleRoot()
	if err != nil {
		return ""
	}
	return root
}

// TeamHome 返回某个项目组的家目录:组上填了自家目录就用它,否则按 id 落在
// 数据目录下(<数据目录>/teams/<id>)。
func (a *App) TeamHome(teamID int) string {
	if teamID <= 0 {
		return ""
	}
	if t := a.TeamByID(teamID); t != nil {
		if home := strings.TrimSpace(t.Home); home != "" {
			if abs, err := filepath.Abs(home); err == nil {
				return abs
			}
		}
	}
	return homePath(a.HomeRoot(), "teams", strconv.Itoa(teamID))
}

// TeamSkillDir 返回组共享技能目录（组内所有成员都看得见）。
func (a *App) TeamSkillDir(teamID int) string {
	return homePath(a.TeamHome(teamID), "skills")
}

// TeamMemoryFile 返回旧版团队记忆文件路径；现在只用于升级时一次性导入和备份，
// 运行期的事实来源是统一记忆服务 memory.Store。
func (a *App) TeamMemoryFile(teamID int) string {
	return homePath(a.TeamHome(teamID), "memory.json")
}

// TeamMemoryMDFile 返回旧版团队记忆摘要路径；同样只用于升级/备份，不再写入。
func (a *App) TeamMemoryMDFile(teamID int) string {
	return homePath(a.TeamHome(teamID), "MEMORY.md")
}

// TeamMCPFile 返回组共享的 MCP 配置。
func (a *App) TeamMCPFile(teamID int) string {
	return homePath(a.TeamHome(teamID), "mcp.json")
}

// TeamPluginsDir 返回组共享插件目录。
func (a *App) TeamPluginsDir(teamID int) string {
	return homePath(a.TeamHome(teamID), "plugins")
}

// TeamTaskDir 返回某个任务在组家目录下的产物目录。
func (a *App) TeamTaskDir(teamID, taskID int) string {
	if taskID <= 0 {
		return ""
	}
	return homePath(a.TeamHome(teamID), "tasks", strconv.Itoa(taskID))
}

// TeamCopyDir 返回任务副本目录（从项目源复制过来的工作副本）。
func (a *App) TeamCopyDir(teamID, taskID int) string {
	if taskID <= 0 {
		return ""
	}
	return homePath(a.TeamHome(teamID), "copies", "task-"+strconv.Itoa(taskID))
}

// MCPFileFor 返回这个机器人实际读写的 MCP 配置：团队成员用组共享那份，
// 独自干活的机器人用自己家目录那份。
func (a *App) MCPFileFor(b *Bot) string {
	if b == nil {
		return ""
	}
	if t := a.TeamOfBot(b.ID); t != nil {
		return a.TeamMCPFile(t.ID)
	}
	return a.BotMCPFile(b.ID)
}
