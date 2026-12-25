package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 副本排除规则分层（O11 + CopyExclude + .gitignore）。
//
// 优先级从高到低：
//  1. 硬排除：任意深度的 .git / node_modules / .venv / __pycache__ /
//     .ada_tmp（及旧 .ada-tmp）目录。取反也救不回来。（.ada 由调用方
//     单独处理：整体排除、单独注入 .ada/skills 与 .ada/plugins，
//     不进这个判定器。）
//  2. Orchestration.CopyExclude：用户显式规则，后写优先，! 取反可覆盖下面两层。
//  3. .gitignore：仅当工作区是 git 仓库、开关开、且 git ls-files 能拿到
//     已跟踪集合时才生效（见 newCopyExcludeMatcher）。已跟踪文件与
//     .env / .env.* 永不被这一层排除。
//  4. 根层默认：仅项目根的 dist / build / bin / target 目录；子目录同名
//     目录（src/bin、cmd/x/build）是源码，正常进副本。
//
// 模式语义（CopyExclude 与 .gitignore 共用）：无斜杠按名匹配任意层级，
// 含斜杠相对锚点（CopyExclude 是项目根，.gitignore 是它所在目录），
// ** 跨段，尾随 / 仅目录，! 前缀取反。模式匹配到祖先目录时其下全部
// 按该模式判定，后写的取反可以把单个文件捞回来。
//
// 明确不读 .git/info/exclude 与全局 gitignore（core.excludesFile）：
// 副本范围只由项目内可见的规则决定，换台机器结果一致。

// MaxCopyExcludes 是 Orchestration.CopyExclude 的条数上限。
const MaxCopyExcludes = 64

// botTaskCopyHardDirs 是任意深度硬排除的目录名。
var botTaskCopyHardDirs = map[string]bool{
	".git": true, "node_modules": true, ".venv": true, "__pycache__": true,
	// 新版临时目录只使用 .ada_tmp；旧目录继续排除，避免升级前留下的任务副本噪声。
	WorkspaceTempDirName: true, ".ada-tmp": true,
}

// botTaskCopyRootDirs 是仅项目根排除的目录名。
var botTaskCopyRootDirs = map[string]bool{
	"dist": true, "build": true, "bin": true, "target": true,
}

// excludeLayer 标记一次排除判定由哪一层决定，walk 剪枝要用：
// 硬排除直接剪；.gitignore 层排除的目录要影子下探找受保护文件。
type excludeLayer int

const (
	excludeLayerNone excludeLayer = iota
	excludeLayerHard
	excludeLayerCopy
	excludeLayerGitignore
	excludeLayerRoot
)

// excludePattern 是一条编译后的排除/取反模式。
type excludePattern struct {
	raw      string
	neg      bool
	dirOnly  bool
	anchored bool
	// base 是锚点目录（相对项目根，"" 为根）；仅 .gitignore 模式非空。
	base     string
	segments []string
}

// compileExcludePattern 编译一条模式。gitignore=true 时按 gitignore 语法
// 容忍前导 /（锚定）与 \#、\! 转义；CopyExclude 的前导 / 是绝对路径，
// 在校验阶段就拒绝，这里只做编译。
func compileExcludePattern(raw string, base string, gitignore bool) (excludePattern, error) {
	p := excludePattern{raw: raw, base: base}
	s := raw
	if gitignore {
		// gitignore：行尾空格忽略（除非反斜杠转义），\# 与 \! 是字面量。
		s = trimGitignoreTrailingSpace(s)
		if strings.HasPrefix(s, `\#`) || strings.HasPrefix(s, `\!`) {
			s = s[1:]
		} else if strings.HasPrefix(s, "!") {
			p.neg = true
			s = s[1:]
		}
	} else {
		s = strings.TrimSpace(s)
		s = strings.ReplaceAll(s, "\\", "/")
		if strings.HasPrefix(s, "!") {
			p.neg = true
			s = s[1:]
		}
	}
	if strings.HasSuffix(s, "/") {
		p.dirOnly = true
		s = strings.TrimSuffix(s, "/")
	}
	if strings.HasPrefix(s, "/") {
		p.anchored = true
		s = strings.TrimPrefix(s, "/")
	}
	if strings.Contains(s, "/") {
		p.anchored = true
	}
	if s == "" {
		return p, fmt.Errorf("排除模式不能为空: %q", raw)
	}
	p.segments = strings.Split(s, "/")
	for _, seg := range p.segments {
		if seg == "" {
			return p, fmt.Errorf("排除模式含空段: %q", raw)
		}
		if _, err := path.Match(seg, ""); err != nil {
			return p, fmt.Errorf("排除模式通配符非法: %q", raw)
		}
	}
	return p, nil
}

func trimGitignoreTrailingSpace(s string) string {
	for strings.HasSuffix(s, " ") && !strings.HasSuffix(s, `\ `) {
		s = strings.TrimSuffix(s, " ")
	}
	return strings.ReplaceAll(s, `\ `, " ")
}

// validateCopyExclude 校验并归一化 CopyExclude 输入：去空白、
// 上限 64 条、拒绝绝对路径与 .. 段与空模式。返回归一化后的列表
// （空列表返回 nil）。
func validateCopyExclude(in []string) ([]string, error) {
	if len(in) > MaxCopyExcludes {
		return nil, fmt.Errorf("副本排除规则最多 %d 条，当前 %d 条", MaxCopyExcludes, len(in))
	}
	var out []string
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			return nil, fmt.Errorf("副本排除规则不能为空行")
		}
		body := strings.TrimPrefix(s, "!")
		if strings.TrimSpace(body) == "" {
			return nil, fmt.Errorf("副本排除规则不完整: %q", raw)
		}
		norm := strings.ReplaceAll(body, "\\", "/")
		if strings.HasPrefix(norm, "/") || isWindowsAbsPath(body) {
			return nil, fmt.Errorf("副本排除规则不能是绝对路径: %q", raw)
		}
		for _, seg := range strings.Split(strings.TrimSuffix(norm, "/"), "/") {
			if seg == ".." {
				return nil, fmt.Errorf("副本排除规则不能含 .. 段: %q", raw)
			}
			if seg == "." {
				return nil, fmt.Errorf("副本排除规则不能含 . 段: %q", raw)
			}
		}
		if _, err := compileExcludePattern(s, "", false); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func isWindowsAbsPath(s string) bool {
	return len(s) >= 2 && s[1] == ':' &&
		((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z'))
}

// matchSegments 判断模式段是否匹配路径段，** 跨零个或多个段。
func matchSegments(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(segs); i++ {
			if matchSegments(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(pat[0], segs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(pat[1:], segs[1:])
}

// matches 判断模式是否命中 rel（相对项目根、斜杠分隔）本身或其祖先目录。
// 祖先命中意味着整棵子树按此模式判定；dirOnly 模式只命中目录
// （祖先恒为目录，本体仅当 isDir）。
func (p excludePattern) matches(rel string, isDir bool) bool {
	relUnder := rel
	if p.base != "" {
		if rel == p.base {
			// 模式锚在 base 之下，base 本身不归它管。
			return false
		}
		if !strings.HasPrefix(rel, p.base+"/") {
			return false
		}
		relUnder = strings.TrimPrefix(rel, p.base+"/")
	}
	segs := strings.Split(relUnder, "/")
	if !p.anchored {
		// 无斜杠：单段按名匹配任意层级。命中祖先段（目录）或本体段。
		for i, seg := range segs {
			isLast := i == len(segs)-1
			if isLast && p.dirOnly && !isDir {
				continue
			}
			if ok, _ := path.Match(p.segments[0], seg); ok {
				return true
			}
		}
		return false
	}
	// 锚定：模式匹配本体或任一祖先前缀。
	for end := 1; end <= len(segs); end++ {
		isSelf := end == len(segs)
		if isSelf && p.dirOnly && !isDir {
			continue
		}
		if matchSegments(p.segments, segs[:end]) {
			return true
		}
	}
	return false
}

// mayMatchUnder 保守判断模式是否可能命中 rel 目录之下的某个路径，
// walk 剪枝时决定要不要影子下探找取反捞回的文件。宁可多下探，不可漏。
func (p excludePattern) mayMatchUnder(rel string) bool {
	if !p.anchored {
		// 按名匹配任意层级：rel 之下任何同名文件都可能命中。
		// 但模式只锚在 base 之下时，rel 必须与 base 有交叠。
		if p.base == "" {
			return true
		}
		return rel == p.base || strings.HasPrefix(rel, p.base+"/") ||
			strings.HasPrefix(p.base, rel+"/")
	}
	// 锚定模式的完整目标路径（base + segments）；取字面量前缀与 rel 比较。
	target := p.segments
	if p.base != "" {
		target = append(strings.Split(p.base, "/"), target...)
	}
	relSegs := strings.Split(rel, "/")
	for i := 0; i < len(relSegs) && i < len(target); i++ {
		seg := target[i]
		if seg == "**" || strings.ContainsAny(seg, "*?[") {
			return true
		}
		if seg != relSegs[i] {
			return false
		}
	}
	return true
}

// copyExcludeMatcher 是三处共用的排除判定器：创建副本、shared 基线
// 收集、应用阶段。应用时重新构造（.gitignore 与跟踪集合以应用时刻为准）。
type copyExcludeMatcher struct {
	copyPatterns []excludePattern
	gitPatterns  []excludePattern
	// tracked 是 git 已跟踪文件集合（相对项目根、斜杠分隔）；
	// gitignore 层生效时才有。trackedDirs 是它们的祖先目录集合。
	tracked     map[string]bool
	trackedDirs map[string]bool
}

// gitTrackedFiles 取 git 已跟踪文件集合。变量形式便于测试注入替身
// 模拟 git 不可用。git 不在 PATH 或命令失败都返回错误，调用方据此
// 让整层 .gitignore 失效——没有跟踪集合时裸用 .gitignore 会把已跟踪
// 文件丢出副本，宁可不排除。
var gitTrackedFiles = func(workspace string) ([]string, error) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gitPath, "-C", workspace, "ls-files", "-z", "--cached")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			files = append(files, filepath.ToSlash(name))
		}
	}
	return files, nil
}

// CopyGitignoreEnabled 返回编排是否启用 .gitignore 排除层(字段为 nil 时默认开)。
func (o *Orchestration) CopyGitignoreEnabled() bool {
	return o == nil || o.CopyUseGitignore == nil || *o.CopyUseGitignore
}

// newCopyExcludeMatcher 按编排设置构造判定器;workspace 是任务基准工作区
// (.gitignore 层按它判定,不随编排之后改基准而变)。o 为 nil 时只有硬排除与根层默认。
func newCopyExcludeMatcher(o *Orchestration, workspace string) *copyExcludeMatcher {
	m := &copyExcludeMatcher{}
	if o == nil {
		return m
	}
	for _, raw := range o.CopyExclude {
		// 落盘数据在创建/更新时已校验；这里编译失败就跳过该条，
		// 不让一条坏规则把整个任务打挂。
		if p, err := compileExcludePattern(raw, "", false); err == nil {
			m.copyPatterns = append(m.copyPatterns, p)
		}
	}
	if !o.CopyGitignoreEnabled() {
		return m
	}
	ws := workspace
	if ws == "" {
		return m
	}
	if _, err := os.Stat(filepath.Join(ws, ".git")); err != nil {
		// 不是 git 仓库：.gitignore 层不生效（哪怕目录里有 .gitignore 文件）。
		return m
	}
	tracked, err := gitTrackedFiles(ws)
	if err != nil {
		// git 不可用/命令失败：整层失效，硬排除与 CopyExclude 照常。
		return m
	}
	m.tracked = make(map[string]bool, len(tracked))
	m.trackedDirs = map[string]bool{}
	for _, rel := range tracked {
		m.tracked[rel] = true
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			m.trackedDirs[dir] = true
		}
	}
	m.gitPatterns = loadGitignorePatterns(ws)
	return m
}

// loadGitignorePatterns 预加载工作区内全部 .gitignore（根与嵌套）。
// 硬排除与 .ada 目录不下探；被上层规则排除的目录里的 .gitignore 也加载，
// 它的模式只匹配其子树，子树被排除时不起作用、被取反捞回时正好需要。
// 不读 .git/info/exclude 与全局 gitignore。
func loadGitignorePatterns(ws string) []excludePattern {
	const (
		maxGitignoreFiles = 1000
		maxGitignoreBytes = 1 << 20
	)
	type gitignoreFile struct {
		base string
		body []byte
	}
	var files []gitignoreFile
	_ = filepath.WalkDir(ws, func(p string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		rel, rerr := filepath.Rel(ws, p)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".ada" || botTaskCopyHardDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != ".gitignore" || len(files) >= maxGitignoreFiles {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() || info.Size() > maxGitignoreBytes {
			return nil
		}
		body, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		base := path.Dir(rel)
		if base == "." {
			base = ""
		}
		files = append(files, gitignoreFile{base: base, body: body})
		return nil
	})
	// 浅层在前、深层在后，同层按 walk 顺序；判定取最后命中的模式，
	// 即深层 .gitignore 优先于浅层、同文件后写优先。
	sort.SliceStable(files, func(i, j int) bool {
		di, dj := strings.Count(files[i].base, "/"), strings.Count(files[j].base, "/")
		if files[i].base == "" {
			di = -1
		}
		if files[j].base == "" {
			dj = -1
		}
		if di != dj {
			return di < dj
		}
		return files[i].base < files[j].base
	})
	var patterns []excludePattern
	for _, f := range files {
		for _, line := range strings.Split(string(f.body), "\n") {
			line = strings.TrimSuffix(line, "\r")
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if p, err := compileExcludePattern(line, f.base, true); err == nil {
				patterns = append(patterns, p)
			}
		}
	}
	return patterns
}

// decide 返回 rel 是否被排除及决定层。rel 相对项目根、斜杠分隔。
func (m *copyExcludeMatcher) decide(rel string, isDir bool) (bool, excludeLayer) {
	segs := strings.Split(rel, "/")
	// 1. 硬排除：任一目录段（祖先或本体目录）命中。
	for i, seg := range segs {
		isLast := i == len(segs)-1
		if isLast && !isDir {
			continue
		}
		if botTaskCopyHardDirs[seg] {
			return true, excludeLayerHard
		}
	}
	// 2. CopyExclude：后写优先。
	if excluded, matched := matchPatternLayer(m.copyPatterns, rel, isDir); matched {
		return excluded, excludeLayerCopy
	}
	// 3. .gitignore：已跟踪与 .env* 受保护，跳过整层。
	if len(m.gitPatterns) > 0 && !m.gitignoreProtected(rel, isDir) {
		if excluded, matched := matchPatternLayer(m.gitPatterns, rel, isDir); matched {
			return excluded, excludeLayerGitignore
		}
	}
	// 4. 根层默认：根目录段是 dist/build/bin/target（本体文件不算）。
	if len(segs) > 1 || isDir {
		if botTaskCopyRootDirs[segs[0]] {
			return true, excludeLayerRoot
		}
	}
	return false, excludeLayerNone
}

// gitignoreProtected 判断 rel 是否免于 .gitignore 层排除：已跟踪文件、
// .env / .env.* 文件（本地运行配置，副本任务常需要）。目录本体不受
// 保护（保护的是文件；目录被排除时靠影子下探把受保护文件捞出来）。
func (m *copyExcludeMatcher) gitignoreProtected(rel string, isDir bool) bool {
	if isDir {
		return false
	}
	if m.tracked[rel] {
		return true
	}
	name := path.Base(rel)
	return name == ".env" || strings.HasPrefix(name, ".env.")
}

// matchPatternLayer 在一层模式里取最后命中的一条：命中取反=包含，
// 命中普通=排除；无命中 matched=false，交给下一层。
func matchPatternLayer(patterns []excludePattern, rel string, isDir bool) (excluded, matched bool) {
	for _, p := range patterns {
		if p.matches(rel, isDir) {
			matched = true
			excluded = !p.neg
		}
	}
	return excluded, matched
}

// excluded 是 decide 的简写。
func (m *copyExcludeMatcher) excluded(rel string, isDir bool) bool {
	excluded, _ := m.decide(rel, isDir)
	return excluded
}

// dirWalkAction 是 walk 遇到目录时的处置。
type dirWalkAction int

const (
	// dirWalkNormal：正常下探，文件逐个判定。
	dirWalkNormal dirWalkAction = iota
	// dirWalkPrune：整棵剪掉，不下探。
	dirWalkPrune
	// dirWalkShadow：目录被排除但可能藏着要捞回的文件（取反命中、
	// 已跟踪、.env），影子下探：只收集最终判定包含的文件，
	// 忽略计数只记边界这一处。
	dirWalkShadow
)

// dirAction 决定 walk 如何处置一个目录。
func (m *copyExcludeMatcher) dirAction(rel string) dirWalkAction {
	excluded, layer := m.decide(rel, true)
	if !excluded {
		return dirWalkNormal
	}
	if layer == excludeLayerHard {
		return dirWalkPrune
	}
	// 取反模式可能捞回子树里的文件：影子下探。
	for _, patterns := range [][]excludePattern{m.copyPatterns, m.gitPatterns} {
		for _, p := range patterns {
			if p.neg && p.mayMatchUnder(rel) {
				return dirWalkShadow
			}
		}
	}
	if layer == excludeLayerGitignore {
		// 已跟踪文件与 .env 可能藏在被忽略的目录里，必须下探确认；
		// 只读目录项、不复制不哈希，代价远小于丢文件。
		return dirWalkShadow
	}
	return dirWalkPrune
}
