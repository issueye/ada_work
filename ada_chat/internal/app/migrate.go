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
	"encoding/json"
	"fmt"
	"io"
	"log"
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
	movedBots := 0
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		ws := a.legacyWorkspace(b)
		if ws == "" {
			continue
		}
		// 私有技能:旧位置按机器人 id 分目录,永远是它自己的。
		if moveHomePath(filepath.Join(ws, ".ada", "bot-skills", itoa(b.ID)), a.BotSkillDir(b.ID)) {
			movedBots++
		}
		// 共享清单:只有这个目录确实只归它时才搬。
		if !a.workspaceOwnerAlone(b, ws) {
			continue
		}
		moveHomePath(filepath.Join(ws, ".ada", "memory.json"), a.BotMemoryFile(b.ID))
		moveHomePath(filepath.Join(ws, ".ada", "mcp.json"), a.BotMCPFile(b.ID))
		moveHomePath(filepath.Join(ws, ".ada", "tasks.json"), a.BotTasksFile(b.ID))
		moveHomePath(filepath.Join(ws, ".ada", "schedules.json"), a.BotSchedulesFile(b.ID))
	}
	// 迁移是静默搬家:只在运行日志里留一行,用户至少能事后知道发生过。
	if movedBots > 0 {
		msg := fmt.Sprintf("已把旧 .ada 数据搬进家目录:机器人 %d 个", movedBots)
		log.Printf("[migrate] %s", msg)
		// 界面上弹一次 toast:搬了什么、搬到哪,用户至少能看到一次。
		a.homeNotice = msg + "\n家目录:" + a.HomeRoot()
	}
}

// moveOrMergeMemory 把一份旧的个人记忆并进目标:没有目标就整体搬过去,
// 已有目标就按记录 id/updatedAt 合并(不整文件覆盖),再删掉旧文件。
func moveOrMergeMemory(src, dst string) {
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return
	}
	srcRaw, err := os.ReadFile(src)
	if err != nil {
		return
	}
	if _, err := os.Stat(dst); err != nil {
		moveHomePath(src, dst)
		return
	}
	dstRaw, _ := os.ReadFile(dst)
	merged := mergeMemoryJSON(dstRaw, srcRaw)
	if len(merged) > 0 {
		if err := writeFileAtomic(dst, merged); err != nil {
			return
		}
	}
	_ = os.Remove(src)
}

// legacyWorkspace 是老布局里「技能与清单」所在的目录:机器人自己的工作区。
func (a *App) legacyWorkspace(b *Bot) string {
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
		if samePath(a.legacyWorkspace(other), ws) {
			return false
		}
	}
	return true
}

// moveHomePath 把 src 整棵搬到 dst;目标已存在或源不存在时静默跳过。
//
// 目标目录不存在时先建父目录再 rename;跨设备失败时退回复制 + 删除源。
func moveHomePath(src, dst string) bool {
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return false
	}
	if _, err := os.Stat(src); err != nil {
		return false
	}
	if _, err := os.Stat(dst); err == nil {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false
	}
	if err := os.Rename(src, dst); err == nil {
		return true
	}
	// 跨盘(或 Windows 上目标已占用):复制后删源。
	if err := copyTree(src, dst); err != nil {
		return false
	}
	_ = os.RemoveAll(src)
	return true
}

// mergeMoveDir 把 src 目录的内容并进 dst(目标已存在时逐项合并),然后删掉 src。
//
// 与 moveHomePath 的区别:目录可能需要合并(组家目录里可能已经有 skills/),
// 而文件级迁移不允许覆盖已有目标。
func mergeMoveDir(src, dst string) bool {
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return false
	}
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return false
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return false
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return false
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
	return ok
}

// itoa 把小整数转成字符串(家目录与成员目录名都用十进制 id)。
func itoa(v int) string { return strconv.Itoa(v) }

// samePath 比较两个路径是否指向同一位置(Windows 盘符/大小写不敏感)。
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if filepath.Clean(aa) == filepath.Clean(bb) {
		return true
	}
	if os.PathSeparator == '\\' {
		return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
	}
	return false
}

// mergeMemoryJSON 按 records[].id/updatedAt 合并两份 memory-helper 文件。
func mergeMemoryJSON(base, extra []byte) []byte {
	var b, e map[string]any
	_ = json.Unmarshal(base, &b)
	_ = json.Unmarshal(extra, &e)
	if e == nil {
		return base
	}
	if b == nil {
		return extra
	}
	records := map[string]map[string]any{}
	order := []string{}
	add := func(doc map[string]any) {
		list, _ := doc["records"].([]any)
		for _, item := range list {
			rec, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := rec["id"].(string)
			if id == "" {
				continue
			}
			old, exists := records[id]
			if !exists {
				records[id] = rec
				order = append(order, id)
				continue
			}
			if strOf(rec["updatedAt"]) > strOf(old["updatedAt"]) {
				records[id] = rec
			}
		}
	}
	add(b)
	add(e)
	out := make([]any, 0, len(order))
	for _, id := range order {
		out = append(out, records[id])
	}
	result := map[string]any{"version": 1, "records": out}
	if ts := strOf(e["updatedAt"]); ts != "" {
		result["updatedAt"] = ts
	} else {
		result["updatedAt"] = strOf(b["updatedAt"])
	}
	body, _ := json.MarshalIndent(result, "", "  ")
	return body
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

// copyTree 复制整棵树，保留每个文件的权限位与 mtime；符号链接与
// 非普通文件跳过，空目录保留。单文件也可以(mergeMoveDir 逐项搬)。
func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copyFile(src, dst)
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return err
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil || rel == "." {
			return rerr
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		return copyFile(path, target)
	})
}

// copyFile 复制文件并保留源文件的权限位与 mtime（先写临时文件再改名，
// 写一半失败不会留下截断的目标文件）。
func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if err := os.Chmod(tmp, info.Mode().Perm()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chtimes(tmp, info.ModTime(), info.ModTime()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
