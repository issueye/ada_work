package app

// 机器人的私有目录（「家目录」）与 leader 编排目录。
//
// 家目录与工作区**解绑**：技能、长期记忆、MCP、任务清单、定时任务、插件这些
// 属于「这个机器人」的数据放在这里，按 id 定位；工作区只是 agent 读写的
// 项目目录，换掉它不会动家目录里的任何东西，删掉它也不会让机器人失忆。
// 编排挂在 leader 机器人身上，它的共享目录也落在 leader 家目录下。
//
// 布局（<家目录根> 默认是 state.json 旁边的 home/，可在设置里改）：
//
//	<根>/bots/<id>/SOUL.md          人格/语气/价值观(注入在职责之前,见 bot_soul.go)
//	<根>/bots/<id>/skills/<技能>/SKILL.md
//	<根>/bots/<id>/data/{memory.json,mcp.json,tasks.json,schedules.json}
//	<根>/bots/<id>/plugins/<插件>/
//	<根>/bots/<id>/runs/session-<id>.jsonl  Run 事件日志（批 B，宿主写，不进 fs 白名单）
//	<根>/bots/<id>/mailbox.jsonl           统一持久信箱日志（批 1，宿主写，不进 fs 白名单）
//	<根>/bots/<leader id>/orchestration/skills/<技能>/SKILL.md
//	<根>/bots/<leader id>/orchestration/{mcp.json,plugins/<插件>/}
//	<根>/bots/<leader id>/orchestration/tasks/<任务 id>/...
//	<根>/bots/<leader id>/orchestration/copies/task-<任务 id>/...
//
// 旧项目组的 <根>/teams/<id>/ 不再读写,也不删除:启动探测到旧数据时明示路径,
// 由用户自行处置(见 state.go 的旧数据处理)。
//
// 为什么 **机器人** 的清单单独一层 data/：这几个 JSON 是插件经 ada:fs 读写的东西，
// 而 ada:fs 的绝对路径白名单是按**目录**放行的。把模型可能写到的文件收进 data/，
// 白名单就只需要放行这一个子目录，不必把整个家目录（含技能、插件）都开成可写。

import (
	"fmt"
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

// BotMCPFile 返回机器人自己的 MCP 配置。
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

// GlobalPluginsDir 返回全局插件目录:配置目录下的 .ada/plugins,与全局
// 技能(.ada/skills)同根,所有机器人共享。配置目录不可用时返回空串。
// 目录不存在也没关系,agent 侧按「没有全局插件」处理。
func GlobalPluginsDir() string {
	cfgFile, err := ConfigFile()
	if err != nil || cfgFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(cfgFile), ".ada", "plugins")
}

// BotRootDir 返回新建机器人项目目录的根:设置里填了用它,否则用 state.json 旁的 bots/。
func (a *App) BotRootDir() string {
	if a == nil {
		return ""
	}
	root := strings.TrimSpace(a.Prefs.BotRoot)
	if root != "" {
		if !filepath.IsAbs(root) {
			return "" // 相对路径不认:cwd 与用户选目录时看到的位置无关
		}
		return root
	}
	path, err := statePath()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(path), "bots")
}

// OrchHome 返回某个 leader 的编排目录(leader 家目录下的 orchestration/)。
func (a *App) OrchHome(leaderID int) string {
	if leaderID <= 0 {
		return ""
	}
	return homePath(a.BotHome(leaderID), "orchestration")
}

// LegacyTeamsDir 返回旧项目组家目录根(<家目录根>/teams);只用于启动时明示
// 旧数据位置,不再读写、不删除。
func (a *App) LegacyTeamsDir() string {
	return homePath(a.HomeRoot(), "teams")
}

// OrchSkillDir 返回编排共享技能目录(名单成员的任务进程都看得见)。
func (a *App) OrchSkillDir(leaderID int) string {
	return homePath(a.OrchHome(leaderID), "skills")
}

// OrchMCPFile 返回编排共享的 MCP 配置。
func (a *App) OrchMCPFile(leaderID int) string {
	return homePath(a.OrchHome(leaderID), "mcp.json")
}

// OrchPluginsDir 返回编排共享插件目录。
func (a *App) OrchPluginsDir(leaderID int) string {
	return homePath(a.OrchHome(leaderID), "plugins")
}

// BotTaskDir 返回某个任务在 leader 编排目录下的产物目录。
func (a *App) BotTaskDir(leaderID, taskID int) string {
	if taskID <= 0 {
		return ""
	}
	return homePath(a.OrchHome(leaderID), "tasks", strconv.Itoa(taskID))
}

// BotTaskCopyDir 返回任务副本目录（从任务基准工作区复制过来的工作副本）。
func (a *App) BotTaskCopyDir(leaderID, taskID int) string {
	if taskID <= 0 {
		return ""
	}
	return homePath(a.OrchHome(leaderID), "copies", "task-"+strconv.Itoa(taskID))
}

// ensureOrchDirs 创建编排目录;失败说明家目录不可写,编排没法正常用。
func (a *App) ensureOrchDirs(leaderID int) error {
	dir := a.OrchHome(leaderID)
	if dir == "" {
		return fmt.Errorf("编排目录不可用")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建编排目录失败: %w", err)
	}
	return nil
}

// MCPFileFor 返回这个机器人进程实际读写的 MCP 配置:任务进程克隆用所属
// leader 编排那份,leader 常驻进程用自己编排那份,其余用自己家目录那份。
func (a *App) MCPFileFor(b *Bot) string {
	if b == nil {
		return ""
	}
	if b.LeaderID > 0 {
		return a.OrchMCPFile(b.LeaderID)
	}
	if b.Orchestration != nil {
		return a.OrchMCPFile(b.ID)
	}
	return a.BotMCPFile(b.ID)
}

// writeFileAtomic 原子写文件(临时文件 + fsync + rename + 目录 fsync),
// 目录不存在时先建。state.json/记忆块/workbench/灵魂等全部走这里:
// 崩溃/断电在任一写入点,读到的要么是旧版要么是新版,不会是半截文件;
// 残留的 .tmp 是崩溃痕迹,下次写入覆盖,不参与读取。
func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDirBestEffort(filepath.Dir(path))
	return nil
}

// syncDirBestEffort 尽力 fsync 目录,让 rename/新建文件的目录项落盘。
// Windows 上打开目录 Sync 可能直接报错——忽略:文件内容已 fsync,
// 目录项持久性在 NTFS 上由日志保证,这里只是 Unix 侧的补强。
func syncDirBestEffort(dir string) {
	if dir == "" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
