package app

// 机器人导出/导入:一个机器人包(.adabot,zip)装着资料、长期记忆与技能。
//
// 包里刻意不含:本机工作区路径、机器人 id、会话与对话、环境变量(可能含密钥)、
// MCP 配置(可能含 token)。导入时按「机器人根目录」新建工作区(默认是配置目录下的
// bots/<名字>),资料按清单重建,记忆与技能按原相对路径写回;任何越界路径都拒绝。
//
// 包结构:
//
//	manifest.json          资料与统计(format/version/bot/skills/memorySize)
//	files/.ada/memory.json 长期记忆(可选)
//	files/.ada/tasks.json  工作区任务清单(可选)
//	files/skills/...       工作区技能(可选)
//	files/.ada/skills/...  隐藏技能(可选)

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	// BundleFormat 是机器人包的格式标记;不认识就拒绝导入。
	BundleFormat = "ada-chat-bot"
	// BundleVersion 是机器人包的版本;字段语义变化时升版本。
	BundleVersion = 1
	// BundleExt 是默认扩展名(.adabot 本质是 zip)。
	BundleExt = ".adabot"

	bundleManifestName = "manifest.json"
	bundleFilesPrefix  = "files/"

	// bundleMaxFiles/bundleMaxBytes 是包内文件数与解压后总量的上限:
	// 记忆与技能都是文本,32 MiB 足够,同时挡住 zip 炸弹。
	bundleMaxFiles    = 2000
	bundleMaxBytes    = 32 << 20
	bundleMaxManifest = 1 << 20
)

// BotBundleInfo 是包里的机器人资料:不含本机路径、id、环境变量。
type BotBundleInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	Permission  string `json:"permission,omitempty"`
	Model       string `json:"model,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Color       string `json:"color,omitempty"`
}

// BotBundleManifest 是 manifest.json 的形状。
type BotBundleManifest struct {
	Format     string        `json:"format"`
	Version    int           `json:"version"`
	ExportedAt time.Time     `json:"exportedAt"`
	App        string        `json:"app,omitempty"`
	Bot        BotBundleInfo `json:"bot"`
	Skills     int           `json:"skills,omitempty"`
	MemorySize int64         `json:"memorySize,omitempty"`
}

// bundleFile 是待打包的一个文件:rel 是相对工作区的斜杠路径。
type bundleFile struct {
	rel string
	abs string
}

// BundleInfoOf 把机器人资料折成可导出的形状。
func BundleInfoOf(b *Bot) BotBundleInfo {
	if b == nil {
		return BotBundleInfo{}
	}
	return BotBundleInfo{
		Name:        b.Name,
		Description: b.Description,
		Instruction: b.Instruction,
		Permission:  EffectivePermission(b.Permission),
		Model:       b.Model,
		Thinking:    b.Thinking,
		Icon:        b.Icon,
		Color:       b.Color,
	}
}

// ExportBot 把机器人导出到 dst,返回包里的清单(用于提示导出了什么)。
func (a *App) ExportBot(id int, dst string) (BotBundleManifest, error) {
	bot := a.BotByID(id)
	if bot == nil {
		return BotBundleManifest{}, fmt.Errorf("机器人不存在")
	}
	return WriteBotBundle(bot.Workspace, BundleInfoOf(bot), dst)
}

// WriteBotBundle 把工作区里的记忆与技能写成机器人包。
// 它不读 App 状态,可以在 UI 线程之外执行(界面导出因此不阻塞渲染)。
func WriteBotBundle(workspace string, info BotBundleInfo, dst string) (BotBundleManifest, error) {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return BotBundleManifest{}, fmt.Errorf("机器人没有工作目录")
	}
	dst = strings.TrimSpace(dst)
	if dst == "" {
		return BotBundleManifest{}, fmt.Errorf("请选择保存位置")
	}
	files, skills, memSize, err := collectBotFiles(ws)
	if err != nil {
		return BotBundleManifest{}, err
	}
	man := BotBundleManifest{
		Format: BundleFormat, Version: BundleVersion, ExportedAt: time.Now().UTC(),
		App: "ada_chat", Bot: info, Skills: skills, MemorySize: memSize,
	}
	if err := writeBotBundle(dst, man, files); err != nil {
		return BotBundleManifest{}, err
	}
	return man, nil
}

// collectBotFiles 收集记忆与技能文件;返回技能数与记忆大小。
func collectBotFiles(ws string) ([]bundleFile, int, int64, error) {
	var files []bundleFile
	var total, memSize int64
	add := func(rel, abs string, size int64) error {
		if len(files) >= bundleMaxFiles {
			return fmt.Errorf("机器人包文件数超过上限(%d)", bundleMaxFiles)
		}
		total += size
		if total > bundleMaxBytes {
			return fmt.Errorf("机器人包超过 %d MiB", bundleMaxBytes>>20)
		}
		files = append(files, bundleFile{rel: rel, abs: abs})
		return nil
	}
	// 长期记忆:memory-helper 的单文档 JSON;任务清单也随机器人走。
	for _, rel := range []string{".ada/memory.json", ".ada/tasks.json"} {
		p := filepath.Join(ws, filepath.FromSlash(rel))
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if rel == ".ada/memory.json" {
			memSize = info.Size()
		}
		if err := add(rel, p, info.Size()); err != nil {
			return nil, 0, 0, err
		}
	}
	// 技能:skills/<id>、.ada/skills/<id> 与每个机器人的私有 .ada/bot-skills/<id>/<技能>。
	// 只收真正的技能目录(含 SKILL.md),按目录数计数。
	skillDirs := skillDirsIn(ws)
	skills := len(skillDirs)
	for _, dir := range skillDirs {
		werr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d == nil {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil || !info.Mode().IsRegular() {
				return nil
			}
			rel, rerr := filepath.Rel(ws, p)
			if rerr != nil {
				return nil
			}
			return add(filepath.ToSlash(rel), p, info.Size())
		})
		if werr != nil {
			return nil, 0, 0, werr
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, skills, memSize, nil
}

// skillDirsIn 列出工作区里所有技能目录:共享根 + 每个机器人的私有根。
//
// 私有根多一层机器人 id,所以不能只扫根的直接子目录;两层的结构必须一起认,
// 否则打包/复制机器人时私有技能会丢。
func skillDirsIn(ws string) []string {
	var dirs []string
	add := func(root string) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
				continue
			}
			dir := filepath.Join(root, e.Name())
			if hasSkillDoc(dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	for _, root := range skillRoots {
		add(filepath.Join(ws, root))
	}
	botRoot := BotSkillRoot(ws)
	bots, err := os.ReadDir(botRoot)
	if err != nil {
		return dirs
	}
	for _, b := range bots {
		if !b.IsDir() || b.Type()&fs.ModeSymlink != 0 {
			continue
		}
		add(filepath.Join(botRoot, b.Name()))
	}
	return dirs
}

// hasSkillDoc 判断目录里是否有 SKILL.md(或小写),与技能扫描口径一致。
func hasSkillDoc(dir string) bool {
	for _, name := range []string{"SKILL.md", "skill.md"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// writeBotBundle 先写同目录临时文件再改名,避免中途失败留下半个包。
func writeBotBundle(dst string, man BotBundleManifest, files []bundleFile) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".adabot-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	zw := zip.NewWriter(tmp)
	head := &zip.FileHeader{Name: bundleManifestName, Method: zip.Deflate}
	head.Modified = time.Now()
	mw, err := zw.CreateHeader(head)
	if err != nil {
		return fmt.Errorf("写入清单失败: %w", err)
	}
	enc := json.NewEncoder(mw)
	enc.SetIndent("", "  ")
	if err := enc.Encode(man); err != nil {
		return fmt.Errorf("序列化清单失败: %w", err)
	}
	for _, f := range files {
		src, err := os.Open(f.abs)
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", f.rel, err)
		}
		fh := &zip.FileHeader{Name: bundleFilesPrefix + f.rel, Method: zip.Deflate}
		fh.SetMode(0o644)
		fh.Modified = time.Now()
		w, err := zw.CreateHeader(fh)
		if err != nil {
			_ = src.Close()
			return fmt.Errorf("写入 %s 失败: %w", f.rel, err)
		}
		if _, err := io.Copy(w, src); err != nil {
			_ = src.Close()
			return fmt.Errorf("复制 %s 失败: %w", f.rel, err)
		}
		_ = src.Close()
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("结束压缩失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("落盘失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("保存机器人包失败: %w", err)
	}
	return nil
}

// ImportBot 读取机器人包,在「机器人根目录」下新建工作区并加入一个机器人。
// 文件写入与 AddBot 都在调用线程完成:它要改 App 状态,必须留在 UI 线程。
func (a *App) ImportBot(src string) (*Bot, error) { return a.ImportBotTo(src, "") }

// ImportBotTo 把机器人包导入到指定工作目录;dir 为空时与 ImportBot 相同
// (在机器人根目录下按名字新建子目录)。
//
// 指定 dir 时直接把它当工作区:记忆/任务/技能按包内相对路径写入,同名文件会被覆盖;
// 界面应在导入前用 CheckBotBundleConflicts 列出会覆盖的文件并让用户确认。
// 用户选的文件夹不会被删除:只有本次新建的托管目录在失败时清理。
func (a *App) ImportBotTo(src, dir string) (*Bot, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("请选择机器人包")
	}
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, fmt.Errorf("打开机器人包失败: %w", err)
	}
	defer func() { _ = zr.Close() }()

	man, err := readBundleManifest(zr)
	if err != nil {
		return nil, err
	}
	entries, err := planBundleFiles(zr)
	if err != nil {
		return nil, err
	}
	ws, created, err := a.prepareImportWorkspace(man.Bot.Name, dir)
	if err != nil {
		return nil, err
	}
	if err := extractBundleFiles(entries, ws); err != nil {
		if created {
			_ = os.RemoveAll(ws)
		}
		return nil, err
	}
	bot := Bot{
		Name:        uniqueBotName(a, man.Bot.Name),
		Description: man.Bot.Description,
		Instruction: man.Bot.Instruction,
		Permission:  man.Bot.Permission,
		Model:       man.Bot.Model,
		Thinking:    man.Bot.Thinking,
		Icon:        man.Bot.Icon,
		Color:       man.Bot.Color,
		Workspace:   ws,
	}
	added, err := a.AddBot(bot)
	if err != nil {
		if created {
			_ = os.RemoveAll(ws)
		}
		return nil, fmt.Errorf("创建机器人失败: %w", err)
	}
	return added, nil
}

// prepareImportWorkspace 决定导入的工作区:dir 为空时在机器人根目录下新建,
// 否则直接使用用户选的文件夹(必须已存在)。created 表示目录是本次新建的。
func (a *App) prepareImportWorkspace(name, dir string) (string, bool, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		root, err := a.bundleRoot()
		if err != nil {
			return "", false, err
		}
		ws, err := createBundleWorkspace(root, name)
		return ws, true, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false, fmt.Errorf("目标文件夹非法: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", false, fmt.Errorf("目标文件夹不存在或不是文件夹: %s", abs)
	}
	return abs, false, nil
}

// CheckBotBundleConflicts 列出导入到 dir 时会覆盖的文件(相对工作区,斜杠路径)。
// 界面用它决定是否需要弹「覆盖导入」确认;没有冲突直接导入。
func CheckBotBundleConflicts(src, dir string) ([]string, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("请选择机器人包")
	}
	abs, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return nil, fmt.Errorf("目标文件夹非法: %w", err)
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("目标文件夹不存在或不是文件夹: %s", abs)
	}
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, fmt.Errorf("打开机器人包失败: %w", err)
	}
	defer func() { _ = zr.Close() }()
	if _, err := readBundleManifest(zr); err != nil {
		return nil, err
	}
	entries, err := planBundleFiles(zr)
	if err != nil {
		return nil, err
	}
	conflicts := make([]string, 0, len(entries))
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(abs, filepath.FromSlash(e.rel))); err == nil {
			conflicts = append(conflicts, e.rel)
		}
	}
	sort.Strings(conflicts)
	return conflicts, nil
}

// readBundleManifest 读取并校验 manifest.json。
func readBundleManifest(zr *zip.ReadCloser) (BotBundleManifest, error) {
	var man BotBundleManifest
	found := false
	for _, f := range zr.File {
		if f.Name != bundleManifestName {
			continue
		}
		found = true
		if f.UncompressedSize64 > bundleMaxManifest {
			return man, fmt.Errorf("清单过大")
		}
		rc, err := f.Open()
		if err != nil {
			return man, fmt.Errorf("读取清单失败: %w", err)
		}
		dec := json.NewDecoder(io.LimitReader(rc, bundleMaxManifest+1))
		derr := dec.Decode(&man)
		_ = rc.Close()
		if derr != nil {
			return man, fmt.Errorf("清单不是合法 JSON: %w", derr)
		}
		break
	}
	if !found {
		return man, fmt.Errorf("不是机器人包: 缺少 manifest.json")
	}
	if man.Format != BundleFormat || man.Version != BundleVersion {
		return man, fmt.Errorf("不支持的机器人包格式: %s v%d", man.Format, man.Version)
	}
	man.Bot.Name = strings.TrimSpace(man.Bot.Name)
	if man.Bot.Name == "" {
		man.Bot.Name = "导入的机器人"
	}
	return man, nil
}

// planBundleFiles 先校验所有条目再解压:越界路径、符号链接、超限都在写盘前拒绝。
func planBundleFiles(zr *zip.ReadCloser) ([]bundleEntry, error) {
	out := make([]bundleEntry, 0, len(zr.File))
	var total int64
	for _, f := range zr.File {
		if f.Name == bundleManifestName {
			continue
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("机器人包里有符号链接: %s", f.Name)
		}
		rel, ok := safeBundleRel(f.Name)
		if !ok {
			return nil, fmt.Errorf("机器人包里有非法路径: %s", f.Name)
		}
		if len(out) >= bundleMaxFiles {
			return nil, fmt.Errorf("机器人包文件数超过上限(%d)", bundleMaxFiles)
		}
		total += int64(f.UncompressedSize64)
		if total > bundleMaxBytes {
			return nil, fmt.Errorf("机器人包超过 %d MiB", bundleMaxBytes>>20)
		}
		out = append(out, bundleEntry{rel: rel, f: f})
	}
	return out, nil
}

type bundleEntry struct {
	rel string
	f   *zip.File
}

// safeBundleRel 把 zip 条目名折成工作区内的相对路径;越界/绝对/盘符一律拒绝。
func safeBundleRel(name string) (string, bool) {
	if !strings.HasPrefix(name, bundleFilesPrefix) {
		return "", false
	}
	raw := strings.TrimPrefix(name, bundleFilesPrefix)
	if raw == "" || strings.ContainsAny(raw, "\\:") {
		return "", false
	}
	if pathpkg.IsAbs(raw) {
		return "", false
	}
	clean := pathpkg.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == ".." || seg == "" {
			return "", false
		}
	}
	return clean, true
}

// extractBundleFiles 把条目写进已有工作区;目标路径必须落在工作区内。
func extractBundleFiles(entries []bundleEntry, ws string) error {
	for _, e := range entries {
		dst := filepath.Join(ws, filepath.FromSlash(e.rel))
		if !pathWithin(ws, dst) {
			return fmt.Errorf("机器人包里的路径越界: %s", e.rel)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("创建目录失败: %w", err)
		}
		rc, err := e.f.Open()
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", e.rel, err)
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return fmt.Errorf("写入 %s 失败: %w", e.rel, err)
		}
		_, cerr := io.Copy(out, io.LimitReader(rc, int64(e.f.UncompressedSize64)+1))
		_ = out.Close()
		_ = rc.Close()
		if cerr != nil {
			return fmt.Errorf("写入 %s 失败: %w", e.rel, cerr)
		}
	}
	return nil
}

// pathWithin 报告 p 是否在 root 内(不跟随符号链接,仅做路径判定)。
func pathWithin(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != "" && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}

// bundleRoot 是导入机器人时新建工作区的根目录:设置里的「机器人根目录」优先,
// 留空回落到配置目录旁的 bots/。
//
// 相对路径不认:导入在 UI 线程完成,但宿主进程的 cwd 和用户选目录时看到的位置
// 没有关系,相对路径会落到不可预期的位置。
func (a *App) bundleRoot() (string, error) {
	root := strings.TrimSpace(a.Prefs.BotRoot)
	if root == "" {
		return bundleWorkspaceRoot()
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("机器人根目录必须是绝对路径: %s", root)
	}
	return root, nil
}

// createBundleWorkspace 在 root 下给导入的机器人新建一个工作区。
// 导入的包不还原原机器的绝对路径:那会把两台机器的目录结构混在一起。
func createBundleWorkspace(root, name string) (string, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("创建导入目录失败: %w", err)
	}
	slug := bundleSlug(name)
	for i := 1; i <= 99; i++ {
		dir := filepath.Join(root, slug)
		if i > 1 {
			dir = filepath.Join(root, fmt.Sprintf("%s-%d", slug, i))
		}
		if err := os.Mkdir(dir, 0o755); err == nil {
			return dir, nil
		} else if !os.IsExist(err) {
			return "", fmt.Errorf("创建导入目录失败: %w", err)
		}
	}
	return "", fmt.Errorf("同名机器人太多,请先整理导入目录")
}

// bundleWorkspaceRoot 是导入机器人的默认工作区根:与 state.json 同级的 bots/。
// 设置里填了「机器人根目录」时由 bundleRoot 覆盖。
func bundleWorkspaceRoot() (string, error) {
	path, err := statePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "bots"), nil
}

// bundleSlug 把机器人名折成安全的目录名:保留字母/数字/中文,其余折成 '-'.
func bundleSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	slug := strings.Trim(b.String(), "-_ ")
	if slug == "" {
		slug = "bot"
	}
	if runes := []rune(slug); len(runes) > 40 {
		slug = string(runes[:40])
	}
	return slug
}

// uniqueBotName 让导入的机器人在侧栏里不与现有机器人重名。
func uniqueBotName(a *App, name string) string {
	name = Clip(strings.TrimSpace(name), 40)
	if name == "" {
		name = "导入的机器人"
	}
	taken := make(map[string]bool, len(a.Bots)+1)
	for _, b := range a.Bots {
		taken[b.Name] = true
	}
	if !taken[name] {
		return name
	}
	for i := 2; i < 100; i++ {
		cand := Clip(fmt.Sprintf("%s %d", name, i), 40)
		if !taken[cand] {
			return cand
		}
	}
	return Clip(name+" (导入)", 40)
}
