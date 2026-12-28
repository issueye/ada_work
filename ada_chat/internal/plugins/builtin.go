package plugins

// 内置 UI 插件的**磁盘**装载:清单与组件源码都只有一份,放在 ada_go/plugins/<分类>/<id>/。
//
// 为什么不再 go:embed:
//   - embed 的路径不能越出模块根(../ 报 invalid pattern syntax),而插件必须只有一份,
//     不能"后端在 ada_go、界面在 ada_chat"各存一份;
//   - 单一副本 + 磁盘装载让 plugin.json 就是唯一真相源,与外部插件走同一条解析/编译路径。
//
// 代价与对策:
//   - 运行时必须能找到那份目录。发布包由 package.ps1 把它拷到 <pkg>/plugins/ 并写 .ada-base,
//     源码开发时从可执行文件/cwd 向上找 go.mod 或 .ada-base 定位仓库根;
//   - 找不到目录时内置面板不显示(打一条 warn),而不是让窗口起不来——
//     内置 chrome 是体验增强,不是启动前提。
//
// 信任:标 builtin(trustOf 按 builtinIDs 判定),因为它们随发行包发布、不经安装根验签。

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"
)

// builtinRootEnv 可以显式覆盖内置插件根(发布包与测试用)。
const builtinRootEnv = "ADA_CHAT_BUILTIN_PLUGINS"

// builtinIDs 是随桌面发布的内置 UI 插件,顺序即装载顺序。
//
// 它们与后端插件同目录(ada_go/plugins/<分类>/<id>/):能配对的已经并进
// schedule-helper / ask-helper / mcp-client 的 ui/ 段,
// 只有整块都是界面的任务面板留在 plugins/ui/。
var builtinIDs = []string{
	"todo-panel",
	"review-panel",
	"review-row",
	"bus-panel",
	"mcp-client",
	"ask-helper",
	"schedule-helper",
	"pty-console",
	"computer-use",
	"process-manager",
	"index-panel",
	"rpc-link",
	"pet-buddy",
}

// BuiltinHealth 是内置 UI 插件装载健康快照(设置「关于」页明示):
// 期望数按 builtinIDs 口径,实际装载按运行时现算(运行期启停后
// 随之变化),缺失=既没装载也没被用户停用,Errors 是启动装载
// 时每个缺失 id 的失败原因。装载失败不再静默:关于页看得见。
type BuiltinHealth struct {
	Expected int
	Loaded   []string
	Missing  []string
	Disabled []string
	Root     string
	Errors   map[string]string
}

// ExpectedBuiltinCount 是 builtinIDs 期望数(插件宿主未启动时关于页用)。
func ExpectedBuiltinCount() int { return len(builtinIDs) }

// BuiltinHealth 现算装载健康:已装载看运行时 PluginInfo,已停用
// 看用户停用意图,其余即缺失。
func (h *Host) BuiltinHealth() BuiltinHealth {
	health := BuiltinHealth{Expected: len(builtinIDs), Errors: map[string]string{}}
	if h == nil {
		health.Missing = append(health.Missing, builtinIDs...)
		return health
	}
	h.mu.Lock()
	health.Root = h.builtinRootPath
	for id, msg := range h.builtinErrs {
		health.Errors[id] = msg
	}
	h.mu.Unlock()
	for _, id := range builtinIDs {
		switch {
		case h.pluginLoaded(id):
			health.Loaded = append(health.Loaded, id)
		case h.app != nil && !h.app.PluginEnabled(id):
			health.Disabled = append(health.Disabled, id)
		default:
			health.Missing = append(health.Missing, id)
		}
	}
	return health
}

// pickBuiltinRoot 在候选根里挑第一个真含内置插件目录的:平铺
// 布局 exe 旁 plugins/ 与发布包 ../plugins 都认,但仓库根的
// plugins/(sidecar 源码)这类同名目录不能误认,否则内置全缺失
// 还挡住仓库回退。
func pickBuiltinRoot(candidates ...string) string {
	for _, p := range candidates {
		if !isDir(p) {
			continue
		}
		for _, id := range builtinIDs {
			if _, ok := builtinDir(p, id); ok {
				return p
			}
		}
	}
	return ""
}

// builtinRoot 解析内置插件根(含 <分类>/<id>/plugin.json 的目录)。
//
// 顺序:环境变量 → exe 旁 plugins/(平铺配套)→ ../plugins(发布包
// bin/ 布局)→ 源码仓库的 ada_go/plugins。找不到返回空串降级。
func builtinRoot() string {
	if p := strings.TrimSpace(os.Getenv(builtinRootEnv)); p != "" {
		if isDir(p) {
			return p
		}
		log.Printf("[plugin] %s 指向的目录不存在: %s", builtinRootEnv, p)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if p := pickBuiltinRoot(filepath.Join(dir, "plugins"), filepath.Join(dir, "..", "plugins")); p != "" {
			return p
		}
	}
	// 源码开发:从 cwd 与可执行文件位置向上找 ada_go 模块(有 go.mod 且含 plugins/ 子目录)。
	for _, start := range startDirs() {
		if p, ok := findRepoPlugins(start); ok {
			return p
		}
	}
	return ""
}

// startDirs 返回向上查找的起点:cwd 与可执行文件所在目录。
func startDirs() []string {
	var out []string
	if wd, err := os.Getwd(); err == nil {
		out = append(out, wd)
	}
	if exe, err := os.Executable(); err == nil {
		out = append(out, filepath.Dir(exe))
	}
	return out
}

// findRepoPlugins 从 dir 逐级向上,找到仓库布局下的 ada_go/plugins。
//
// 不能只看「当前目录有没有 plugins/」:ada_chat 自己也可能有(空的)plugins/ 目录,
// 那会把内置插件根指错。判据是「同级有 ada_go 模块」——即仓库根。
func findRepoPlugins(dir string) (string, bool) {
	for i := 0; i < 12; i++ {
		if p := filepath.Join(dir, "ada_go", "plugins"); isDir(p) {
			return p, true
		}
		// 自己就在 ada_go 模块里时,(向上找到的是)模块根的 plugins/。
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if p := filepath.Join(dir, "plugins"); isDir(p) {
				if _, ok := builtinDir(p, "todo-panel"); ok {
					return p, true
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
	return "", false
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// builtinDir 在内置插件根下按 id 找目录。
//
// 两种布局都要认,因为它们来自不同的产出路径:
//   - **平铺** `<root>/<id>/`:发布包由 builtins-dump 导出成这个形状;
//   - **分类** `<root>/<分类>/<id>/`:源码仓库用这个形状组织。
//
// 必须先试平铺:发布包里 id 目录就是第一层,若不先试,后面的分类探测会把
// `<root>/<id>/<id>` 这种不存在的路径试一遍,一个插件也装不上
// (表现为 toast「adat: 插件 xxx 未装载」)。
func builtinDir(root, id string) (string, bool) {
	if root == "" {
		return "", false
	}
	if dir := filepath.Join(root, id); isDir(dir) {
		return dir, true
	}
	for _, cat := range []string{"tool", "core", "provider", "policy", "ui"} {
		if dir := filepath.Join(root, cat, id); isDir(dir) {
			return dir, true
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if dir := filepath.Join(root, e.Name(), id); isDir(dir) {
			return dir, true
		}
	}
	return "", false
}

// loadBuiltins 装载全部内置 UI 插件;找不到根时只告警(面板不显示,窗口照常打开)。
// 健康快照(根/逐 id 失败原因)记进 Host,关于页明示缺失,不再静默。
func (h *Host) loadBuiltins() []error {
	root := builtinRoot()
	h.mu.Lock()
	h.builtinRootPath = root
	h.builtinErrs = map[string]string{}
	h.mu.Unlock()
	if root == "" {
		log.Printf("[plugin] 找不到内置插件根(设 %s 或用发布包布局);内置面板将不显示", builtinRootEnv)
		h.mu.Lock()
		for _, id := range builtinIDs {
			h.builtinErrs[id] = "找不到内置插件根(需 exe 旁 plugins/ 或发布包布局)"
		}
		h.mu.Unlock()
		return nil
	}
	var errs []error
	builtinSet := make(map[string]bool, len(builtinIDs))
	for _, id := range builtinIDs {
		builtinSet[id] = true
		if err := h.loadBuiltin(root, id); err != nil {
			// 单个面板失败不拖垮窗口:内置 chrome 是体验增强。
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			h.mu.Lock()
			h.builtinErrs[id] = err.Error()
			h.mu.Unlock()
		}
	}
	// 打包脚本会把源码里所有 kind=ui 的插件复制进包内 plugins/，但不强制每个都改
	// builtinIDs。发布包（父目录有 .ada-base）里未登记的可选界面插件按普通磁盘插件
	// 装载，走用户停用与运行期启停；源码树里的未登记文件不自动混进开发/测试宿主。
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), ".ada-base")); err != nil {
		return errs
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return append(errs, fmt.Errorf("读取内置插件根 %s: %w", root, err))
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		first := filepath.Join(root, e.Name())
		if _, statErr := os.Stat(filepath.Join(first, plugin.ManifestName)); statErr == nil {
			if err := h.loadOptionalUI(first, builtinSet); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		// 源码仓库按 <分类>/<id>/ 组织，发布包则是上面的平铺 <id>/ 布局。
		children, listErr := os.ReadDir(first)
		if listErr != nil {
			continue
		}
		for _, child := range children {
			if !child.IsDir() || strings.HasPrefix(child.Name(), ".") {
				continue
			}
			dir := filepath.Join(first, child.Name())
			if _, statErr := os.Stat(filepath.Join(dir, plugin.ManifestName)); statErr != nil {
				continue
			}
			if err := h.loadOptionalUI(dir, builtinSet); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errs
}

// loadOptionalUI 装载一个不在 builtinIDs 里的纯界面插件。它仍走普通磁盘插件的
// 停用检查与来源记录，因此用户停用后可在运行期重新启用，而不是被当成内置 chrome。
func (h *Host) loadOptionalUI(dir string, builtinSet map[string]bool) error {
	m, err := plugin.Load(dir)
	if err != nil {
		return fmt.Errorf("读取可选 UI 清单 %s: %w", dir, err)
	}
	if m.Kind != "ui" || builtinSet[m.ID] {
		return nil
	}
	if _, err := h.loadManifest(dir, m); err != nil {
		return fmt.Errorf("可选 UI 插件 %s: %w", m.ID, err)
	}
	return nil
}

// loadBuiltin 从磁盘装载一个内置 UI 插件:清单 + 组件源码,与外部插件同一入口解析/编译。
func (h *Host) loadBuiltin(root, id string) error {
	dir, ok := builtinDir(root, id)
	if !ok {
		return fmt.Errorf("内置插件目录不存在(%s)", id)
	}
	return h.loadBuiltinDir(dir, id)
}

// loadBuiltinDir 从已定位的目录装载内置插件；保留 builtin 信任来源。
// 必须和 loadManifest 一样尊重用户停用意图：内置 UI 插件（尤其 pet-buddy
// 这类常驻浮层）停用后重启不能再被无条件装载。已停用也记下来源目录，
// 让插件列表点「启用」能在运行期重新装载。
func (h *Host) loadBuiltinDir(dir, id string) error {
	m, err := plugin.Load(dir)
	if err != nil {
		return fmt.Errorf("读取清单: %w", err)
	}
	if m.ID != id {
		return fmt.Errorf("清单 id=%q 与目录名 %q 不一致", m.ID, id)
	}
	if h.app != nil && !h.app.PluginEnabled(m.ID) {
		h.mu.Lock()
		h.loaded[m.ID] = dir
		h.mu.Unlock()
		log.Printf("内置插件已跳过(用户停用): %s", m.ID)
		return nil
	}
	// format 3 产物与真 TSX 源码走 ada_tsx 宿主桥(内置信任由
	// trustOf 按 builtinIDs 给);legacy 源码走 ada_t 过渡路径。
	if routeTSX(dir, m) != tsxRouteNone {
		if _, err := h.loadTSXPlugin(dir, m); err != nil {
			return err
		}
		return nil
	}
	pkg, err := adat.CompilePluginManifest(dir, m)
	if err != nil {
		return fmt.Errorf("编译组件: %w", err)
	}
	if err := h.checkCapabilities(m); err != nil {
		return err
	}
	if _, err := h.adat.LoadBuiltinPlugin(pkg, m); err != nil {
		return fmt.Errorf("装载: %w", err)
	}
	h.mu.Lock()
	h.loaded[m.ID] = dir
	h.mu.Unlock()
	log.Printf("内置插件已装载: %s(%d 个槽位贡献)", m.ID, len(m.UISlots()))
	return nil
}
