package app

// 老布局迁移:解绑工作区之前,机器人的技能/记忆/清单都在 <项目目录>/.ada 下。
// 升级后它们改读家目录,所以启动时把旧文件**搬**过去(只搬一次,不保留双份)。
//
// 三条原则:
//   - 只搬属于这个机器人的东西:bot-skills/<id> 是它私有的;memory/tasks/schedules/
//     mcp 只有在「这个目录只有一个机器人在用」时才搬,否则会抢走别人的数据。
//   - 目标已存在就跳过(幂等),不覆盖新数据。
//   - 只改名/移动,不删:跨盘 rename 失败时退回复制 + 删除源。

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// migrateLegacyHomes 把旧布局的数据搬进家目录;没有旧数据时什么都不做。
//
// 调用时机:restore 之后、任何进程启动之前。失败不阻塞启动——用户至少要能打开
// 界面看到问题;搬不走的文件留在原处,下一轮仍会尝试。
func (a *App) migrateLegacyHomes() {
	if a == nil {
		return
	}
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		ws := a.legacyWorkspace(b)
		if ws == "" {
			continue
		}
		// 私有技能:旧位置按机器人 id 分目录,永远是它自己的。
		moveHomePath(filepath.Join(ws, ".ada", "bot-skills", itoa(b.ID)), a.BotSkillDir(b.ID))
		// 共享清单:只有这个目录确实只归它时才搬。
		if !a.workspaceOwnerAlone(b, ws) {
			continue
		}
		moveHomePath(filepath.Join(ws, ".ada", "memory.json"), a.BotMemoryFile(b.ID))
		moveHomePath(filepath.Join(ws, ".ada", "mcp.json"), a.BotMCPFile(b.ID))
		moveHomePath(filepath.Join(ws, ".ada", "tasks.json"), a.BotTasksFile(b.ID))
		moveHomePath(filepath.Join(ws, ".ada", "schedules.json"), a.BotSchedulesFile(b.ID))
	}
	for _, t := range a.Teams {
		if t == nil || strings.TrimSpace(t.Workspace) == "" {
			continue
		}
		// 团队元数据整体进组家目录:memory.json / MEMORY.md / tasks/ / copies/。
		mergeMoveDir(filepath.Join(t.Workspace, ".ada", "team"), a.TeamHome(t.ID))
	}
}

// legacyWorkspace 是老布局里「技能与清单」所在的目录:团队成员用组基准工作区,
// 独立机器人用它自己的工作区。
func (a *App) legacyWorkspace(b *Bot) string {
	if t := a.TeamOfBot(b.ID); t != nil {
		return strings.TrimSpace(t.Workspace)
	}
	return strings.TrimSpace(b.Workspace)
}

// workspaceOwnerAlone 报告这个项目目录是不是只归这一个机器人用。
//
// 多个机器人指向同一目录时,`.ada/memory.json` 是它们共用的;搬家等于抢数据,
// 宁可留在原处让用户自己决定。
func (a *App) workspaceOwnerAlone(b *Bot, ws string) bool {
	if b == nil || ws == "" {
		return false
	}
	for _, other := range a.Bots {
		if other == nil || other.ID == b.ID {
			continue
		}
		if a.legacyWorkspace(other) == ws {
			return false
		}
	}
	return true
}

// moveHomePath 把 src 整棵搬到 dst;目标已存在或源不存在时静默跳过。
//
// 目标目录不存在时先建父目录再 rename;跨设备失败时退回复制 + 删除源。
func moveHomePath(src, dst string) {
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return
	}
	if _, err := os.Stat(src); err != nil {
		return
	}
	if _, err := os.Stat(dst); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return
	}
	if err := os.Rename(src, dst); err == nil {
		return
	}
	// 跨盘(或 Windows 上目标已占用):复制后删源。
	if err := copyTree(src, dst); err != nil {
		return
	}
	_ = os.RemoveAll(src)
}

// mergeMoveDir 把 src 目录的内容并进 dst(目标已存在时逐项合并),然后删掉 src。
//
// 与 moveHomePath 的区别:目录可能需要合并(组家目录里可能已经有 skills/),
// 而文件级迁移不允许覆盖已有目标。
func mergeMoveDir(src, dst string) {
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return
	}
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	ok := true
	for _, e := range entries {
		from := filepath.Join(src, e.Name())
		to := filepath.Join(dst, e.Name())
		if _, err := os.Stat(to); err == nil {
			if e.IsDir() {
				mergeMoveDir(from, to)
			}
			continue
		}
		if err := os.Rename(from, to); err != nil {
			if cerr := copyTree(from, to); cerr != nil {
				ok = false
				continue
			}
			_ = os.RemoveAll(from)
		}
	}
	if ok {
		_ = os.Remove(src)
	}
}

// itoa 把小整数转成字符串(家目录与成员目录名都用十进制 id)。
func itoa(v int) string { return strconv.Itoa(v) }
