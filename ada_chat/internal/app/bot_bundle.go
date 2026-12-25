package app

// 机器人导出/导入:一个机器人包(.adabot,zip)装着资料、长期记忆与技能。
//
// 包里刻意不含:本机工作区路径、机器人 id、会话与对话、环境变量(可能含密钥)、
// MCP 配置(可能含 token)。导入时按「机器人根目录」新建工作区(默认是配置目录下的
// bots/<名字>),资料按清单重建,记忆与技能按原相对路径写回;任何越界路径都拒绝。
//
// 包结构:
//
//	manifest.json            资料与统计(format/version/bot/skills/memorySize)
//	files/SOUL.md            人格/语气/价值观(家目录整棵进包,随之导出导入)
//	files/skills/...         机器人私有技能
//	files/data/memory.json   个人长期记忆
//	files/data/tasks.json    任务清单
//	(MCP 配置不进包:可能含 token)
//	files/data/schedules.json 定时任务
//	files/plugins/...        机器人自带的插件(可选)
//
// v2 起包 = **家目录整棵**:解绑工作区之后,技能/记忆/清单都在家目录里,
// 项目目录(用户自己的代码目录)不进包。

import (
	"archive/zip"
	"bytes"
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
	BundleVersion = 2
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
	// PluginOverrides 是机器人层插件启停覆盖(见 plugin_toggle.go),
	// 随包走:它表达「这个机器人要哪些插件」,与全局层默认无关。
	PluginOverrides map[string]bool `json:"pluginOverrides,omitempty"`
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
	// data 非 nil 时直接作为内容写入包，不走磁盘临时文件（团队记忆来自 memory.Store）。
	data []byte
}

// BundleInfoOf 把机器人资料折成可导出的形状。
func BundleInfoOf(b *Bot) BotBundleInfo {
	if b == nil {
		return BotBundleInfo{}
	}
	return BotBundleInfo{
		Name:            b.Name,
		Description:     b.Description,
		Instruction:     b.Instruction,
		Permission:      EffectivePermission(b.Permission),
		Model:           b.Model,
		Thinking:        b.Thinking,
		Icon:            b.Icon,
		Color:           b.Color,
		PluginOverrides: clonePluginOverrides(b.PluginOverrides),
	}
}

// ExportBot 把机器人导出到 dst,返回包里的清单(用于提示导出了什么)。
func (a *App) ExportBot(id int, dst string) (BotBundleManifest, error) {
	bot := a.BotByID(id)
	if bot == nil {
		return BotBundleManifest{}, fmt.Errorf("机器人不存在")
	}
	return WriteBotBundle(a.BotHome(bot.ID), BundleInfoOf(bot), dst)
}

// WriteBotBundle 把工作区里的记忆与技能写成机器人包。
// 它不读 App 状态,可以在 UI 线程之外执行(界面导出因此不阻塞渲染)。
func WriteBotBundle(home string, info BotBundleInfo, dst string) (BotBundleManifest, error) {
	home = strings.TrimSpace(home)
	if home == "" {
		return BotBundleManifest{}, fmt.Errorf("机器人没有家目录")
	}
	dst = strings.TrimSpace(dst)
	if dst == "" {
		return BotBundleManifest{}, fmt.Errorf("请选择保存位置")
	}
	files, skills, memSize, err := collectBotFiles(home)
	if err != nil {
		return BotBundleManifest{}, err
	}
	man := BotBundleManifest{
		Format: BundleFormat, Version: BundleVersion, ExportedAt: time.Now().UTC(),
		App: "ada_chat", Bot: info, Skills: skills, MemorySize: memSize,
	}
	if err := writeBundle(dst, man, files); err != nil {
		return BotBundleManifest{}, err
	}
	return man, nil
}

// collectBotFiles 收集家目录里的全部文件（技能、四个清单、自带插件）：
// 机器人包 = 家目录，项目目录不进包（它属于用户，不属于机器人）。
func collectBotFiles(home string) ([]bundleFile, int, int64, error) {
	return collectHomeFiles(home, bundleCollectOpts{
		// MCP 配置可能带 token:家目录里留着,但不进包(与 v1 的口径一致)。
		skipFiles: []string{"data/mcp.json"},
		memFile:   "data/memory.json",
	})
}

// bundleCollectOpts 描述「哪些东西不进包」与记忆文件的位置(不同包的布局不同)。
type bundleCollectOpts struct {
	// memFile 是用来统计「记忆大小」的相对路径(斜杠)。
	memFile string
	// skipFiles 是逐个跳过的文件(相对路径),skipDirs 是整棵跳过的目录(相对路径)。
	skipFiles []string
	skipDirs  []string
}

// collectHomeFiles 收集某个家目录里的文件,返回技能数(含 SKILL.md 的目录数)与记忆大小。
//
// 符号链接与非常规文件一律跳过:包是纯数据,不该沿着链接把系统目录装进去。
func collectHomeFiles(home string, opt bundleCollectOpts) ([]bundleFile, int, int64, error) {
	var files []bundleFile
	var total, memSize int64
	skills := 0
	skipFile := map[string]bool{}
	for _, rel := range opt.skipFiles {
		skipFile[rel] = true
	}
	skipDir := map[string]bool{}
	for _, rel := range opt.skipDirs {
		skipDir[rel] = true
	}
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(home, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && skipDir[rel] {
				return fs.SkipDir
			}
			if hasSkillDoc(p) {
				skills++
			}
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if skipFile[rel] {
			return nil
		}
		if rel == opt.memFile {
			memSize = info.Size()
		}
		if len(files) >= bundleMaxFiles {
			return fmt.Errorf("包内文件数超过上限(%d)", bundleMaxFiles)
		}
		total += info.Size()
		if total > bundleMaxBytes {
			return fmt.Errorf("包超过 %d MiB", bundleMaxBytes>>20)
		}
		files = append(files, bundleFile{rel: rel, abs: p})
		return nil
	})
	if err != nil {
		return nil, 0, 0, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, skills, memSize, nil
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

// writeBundle 先写同目录临时文件再改名,避免中途失败留下半个包。
// man 是机器人包的清单:这里只做 JSON 序列化与压缩。
func writeBundle(dst string, man any, files []bundleFile) error {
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
		var rc io.ReadCloser
		if f.data != nil {
			rc = io.NopCloser(bytes.NewReader(f.data))
		} else {
			src, openErr := os.Open(f.abs)
			if openErr != nil {
				return fmt.Errorf("读取 %s 失败: %w", f.rel, openErr)
			}
			rc = src
		}
		fh := &zip.FileHeader{Name: bundleFilesPrefix + f.rel, Method: zip.Deflate}
		fh.SetMode(0o644)
		fh.Modified = time.Now()
		w, err := zw.CreateHeader(fh)
		if err != nil {
			_ = rc.Close()
			return fmt.Errorf("写入 %s 失败: %w", f.rel, err)
		}
		if _, err := io.Copy(w, rc); err != nil {
			_ = rc.Close()
			return fmt.Errorf("复制 %s 失败: %w", f.rel, err)
		}
		_ = rc.Close()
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

// ImportBot 读取机器人包,新建一个机器人并把包里的文件写进它的家目录。
//
// 导入不再问「写到哪个文件夹」:家目录由机器人 id 决定,包里的相对路径就是家目录
// 里的相对路径,不可能覆盖别人。项目目录另建一个(在「机器人根目录」下按名字),
// 它只是 agent 干活的地方,包里的技能/记忆/清单都不在那里。
func (a *App) ImportBot(src string) (*Bot, error) {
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
	ws, created, err := a.prepareImportWorkspace(man.Bot.Name)
	if err != nil {
		return nil, err
	}
	// 先建记录但不启动进程:家目录按 id 定位,写文件失败就把机器人和项目目录一起撤掉。
	// 先启动的话,agent 会在空家目录里跑一帧(技能/记忆都是空的),没必要。
	added, err := a.newBot(Bot{
		Name:            uniqueBotName(a, man.Bot.Name),
		Description:     man.Bot.Description,
		Instruction:     man.Bot.Instruction,
		Permission:      man.Bot.Permission,
		Model:           man.Bot.Model,
		Thinking:        man.Bot.Thinking,
		Icon:            man.Bot.Icon,
		Color:           man.Bot.Color,
		PluginOverrides: clonePluginOverrides(man.Bot.PluginOverrides),
		Workspace:       ws,
	})
	if err != nil {
		if created {
			_ = os.RemoveAll(ws)
		}
		return nil, fmt.Errorf("创建机器人失败: %w", err)
	}
	home := a.BotHome(added.ID)
	if err := extractBundleFiles(entries, home); err != nil {
		a.DeleteBot(added.ID)
		if created {
			_ = os.RemoveAll(ws)
		}
		return nil, err
	}
	a.StartBot(added.ID)
	a.persist()
	return added, nil
}

// prepareImportWorkspace 在「机器人根目录」下按名字新建一个项目目录:
// 导入的机器人也要有个干活的地方。created 表示目录是本次新建的。
func (a *App) prepareImportWorkspace(name string) (string, bool, error) {
	root, err := a.bundleRoot()
	if err != nil {
		return "", false, err
	}
	ws, err := createBundleWorkspace(root, name)
	return ws, true, err
}

// readBundleManifest 读取并校验机器人包的 manifest.json。
func readBundleManifest(zr *zip.ReadCloser) (BotBundleManifest, error) {
	raw, err := readBundleManifestRaw(zr)
	if err != nil {
		return BotBundleManifest{}, err
	}
	var man BotBundleManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		return man, fmt.Errorf("清单不是合法 JSON: %w", err)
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

// readBundleManifestRaw 只把 manifest.json 读成字节;格式与版本由调用方校验
// (机器人包共用这一层)。
func readBundleManifestRaw(zr *zip.ReadCloser) ([]byte, error) {
	for _, f := range zr.File {
		if f.Name != bundleManifestName {
			continue
		}
		if f.UncompressedSize64 > bundleMaxManifest {
			return nil, fmt.Errorf("清单过大")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("读取清单失败: %w", err)
		}
		raw, rerr := io.ReadAll(io.LimitReader(rc, bundleMaxManifest+1))
		_ = rc.Close()
		if rerr != nil {
			return nil, fmt.Errorf("读取清单失败: %w", rerr)
		}
		return raw, nil
	}
	return nil, fmt.Errorf("不是包: 缺少 manifest.json")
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

// clonePluginOverrides 深拷贝覆盖表;空表返回 nil,避免包里出现空对象。
func clonePluginOverrides(in map[string]bool) map[string]bool {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
