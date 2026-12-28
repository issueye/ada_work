package plugins

// 桌面插件动态发现与面板挂载(批 G3)。
//
// agent 生成/更新插件并激活后,桌面收到 topic/plugin/activated
// 通知重扫搜索根:新插件的 panel.right/page.main 等槽位无重启
// 挂载出现;通知指向的已装载插件换新版(先预编译校验再卸载旧
// 版,编译失败保留旧面板);目录已被删除的插件动态卸载(卸载/
// 停用不再等重启)。无事件时插件列表的「刷新」走同一条 Rescan。
//
// 边界:
//   - 项目层(workspace)桌面不扫:通知 scope=workspace 时不装载
//     面板,结果里明示;agent 侧工具仍可激活,那是机器人进程的事。
//   - consent 未同意/已拒绝的插件不挂载(见 loadManifest 的
//     PluginConsentBlocked 挡板):通知可被 agent 自己伪造,
//     记录才是门禁依据。
//   - 用户停用的插件重扫不复活(loadManifest 的停用检查)。

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"
)

// errConsentBlocked 标记「因 consent 记录未同意而未挂载」,
// Rescan 据此分类而不是当成装载失败。
var errConsentBlocked = errors.New("插件 consent 未同意")

// IsConsentBlocked 报告装载错误是否只是 consent 挡板(待同意/
// 已拒绝不挂载),调用方据此区分「等用户确认」与真装载失败。
func IsConsentBlocked(err error) bool { return errors.Is(err, errConsentBlocked) }

// RescanResult 是一次重扫的结果,供界面明示发生了什么。
type RescanResult struct {
	Loaded   []string // 新挂载的插件 id
	Reloaded []string // 换新版的插件 id
	Removed  []string // 目录已删除、动态卸载的插件 id
	Blocked  []string // consent 未同意而未挂载的插件 id
	Notes    []string // 给用户的口径说明(如项目层不挂载)
	Errors   []error  // 单个插件的装载失败(不中断整轮重扫)
}

// SetRootsProvider 注册搜索根的现算函数:机器人新建后它的私有
// 插件目录要进搜索根,启动时算一次的根表不够。main 注入
// pluginRoots(state);不注入时用 LoadRoots 记下的根。
func (h *Host) SetRootsProvider(fn func() []string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.rootsProvider = fn
	h.mu.Unlock()
}

// rememberRoots 把 LoadRoots 用过的根记下来,Rescan 无 provider
// 时复用(测试与嵌入场景)。
func (h *Host) rememberRoots(roots []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[string]bool{}
	for _, r := range h.roots {
		seen[r] = true
	}
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		h.roots = append(h.roots, r)
	}
}

// rescanRoots 取本轮搜索根:provider 现算优先。
func (h *Host) rescanRoots() []string {
	h.mu.Lock()
	provider := h.rootsProvider
	stored := append([]string(nil), h.roots...)
	h.mu.Unlock()
	if provider != nil {
		if roots := provider(); len(roots) > 0 {
			h.rememberRoots(roots)
			return roots
		}
	}
	return stored
}

// Rescan 重扫搜索根并把面板挂载状态对齐磁盘。noticeID/
// noticeDir/noticeScope 来自激活通知(手动刷新时全空):通知
// 指向的已装载插件换新版,通知目录不在搜索根内时直接装载该
// 目录(新机器人私有层等),scope=workspace 时不装载并明示。
//
// 并发:重扫串行(rescanMu),通知风暴不会交叉拆装同一插件。
// 调用方在 UI 线程调(与启停装载同口径:装载要读停用表与
// consent 记录);激活钩子先返回、重扫排下一帧,不堵 agent
// 的 bus.publish。挂载完成后 dispatch 一帧重绘即可见。
func (h *Host) Rescan(noticeID, noticeDir, noticeScope string) RescanResult {
	var res RescanResult
	if h == nil {
		return res
	}
	h.rescanMu.Lock()
	defer h.rescanMu.Unlock()

	before := map[string]bool{}
	for _, p := range h.Plugins() {
		before[p.ID] = true
	}

	// 目录已删除的磁盘插件动态卸载:卸载/停用不再等重启。
	// 内置插件不走这条(它们随发行包,目录缺失是发布问题)。
	h.mu.Lock()
	known := make(map[string]string, len(h.loaded))
	for id, dir := range h.loaded {
		known[id] = dir
	}
	h.mu.Unlock()
	for id, dir := range known {
		if IsBuiltinUI(id) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, plugin.ManifestName)); err == nil {
			continue
		}
		wasLoaded := before[id]
		if wasLoaded {
			if err := h.Unload(id); err != nil {
				res.Errors = append(res.Errors, fmt.Errorf("卸载已删除的插件 %s: %w", id, err))
				continue
			}
			res.Removed = append(res.Removed, id)
			delete(before, id)
		}
		h.mu.Lock()
		delete(h.loaded, id)
		h.mu.Unlock()
		log.Printf("[plugin] 重扫:插件 %s 目录已删除,已动态移除", id)
	}

	// 通知指向的已装载插件换新版(agent 改完面板再激活)。
	// 项目层不挂载,连换版也不做。
	if noticeID != "" && before[noticeID] && noticeScope != "workspace" &&
		(h.app == nil || h.app.PluginEnabled(noticeID)) {
		if dir, ok := h.PluginDir(noticeID); ok && !IsBuiltinUI(noticeID) &&
			(noticeDir == "" || samePluginDir(dir, noticeDir)) {
			if err := h.reloadDir(noticeID, dir); err != nil {
				if errors.Is(err, errConsentBlocked) {
					res.Blocked = append(res.Blocked, noticeID)
				} else {
					res.Errors = append(res.Errors, err)
				}
			} else {
				res.Reloaded = append(res.Reloaded, noticeID)
			}
		}
	}

	roots := h.rescanRoots()
	ids, errs := h.LoadRoots(roots...)
	for _, id := range ids {
		if !before[id] {
			res.Loaded = append(res.Loaded, id)
			before[id] = true
		}
	}
	for _, err := range errs {
		if errors.Is(err, errConsentBlocked) {
			// LoadRoots 的错误里带插件 id 的只有挡板文案;分类
			// 靠文案提取不可靠,这里只记说明,Blocked 以通知
			// 插件与下方直装判定为准。
			res.Notes = append(res.Notes, err.Error())
			continue
		}
		res.Errors = append(res.Errors, err)
	}

	// 通知目录不在搜索根内(新机器人私有层还没进根表等):
	// 直接装载该目录。项目层明示不挂载,不假装能挂。
	if noticeID != "" && !before[noticeID] {
		switch {
		case noticeScope == "workspace":
			res.Notes = append(res.Notes,
				"插件 "+noticeID+" 在项目层:桌面不扫描项目层,面板不会挂载(agent 侧工具仍可激活)")
		case noticeDir != "" && !underRoots(noticeDir, roots):
			if _, err := os.Stat(filepath.Join(noticeDir, plugin.ManifestName)); err == nil {
				id, err := h.LoadDir(noticeDir)
				switch {
				case err != nil && errors.Is(err, errConsentBlocked):
					res.Blocked = append(res.Blocked, noticeID)
				case err != nil:
					res.Errors = append(res.Errors, err)
				case id != "":
					res.Loaded = append(res.Loaded, id)
				}
			}
		}
	}

	sort.Strings(res.Loaded)
	sort.Strings(res.Reloaded)
	sort.Strings(res.Removed)
	sort.Strings(res.Blocked)
	if len(res.Loaded)+len(res.Reloaded)+len(res.Removed) > 0 {
		log.Printf("[plugin] 重扫完成:新挂载 %v 换版 %v 移除 %v", res.Loaded, res.Reloaded, res.Removed)
	}
	if h.dispatch != nil {
		h.dispatch(func() {})
	}
	return res
}

// reloadDir 把已装载插件换成磁盘上的新版:先解析+预编译+能力
// 校验,都过了才卸载旧版装新版——新版坏了保留旧面板,不把
// 用户正在看的卡片弄没。consent 挡板与停用检查在 loadManifest
// 里再走一遍(预检不替代它)。
func (h *Host) reloadDir(id, dir string) error {
	m, err := plugin.Load(dir)
	if err != nil {
		return fmt.Errorf("重载插件 %s 读取清单失败,保留旧版: %w", id, err)
	}
	if !hasUI(m) {
		return fmt.Errorf("重载插件 %s 新版没有界面段,保留旧版", id)
	}
	if h.app != nil {
		if blocked, reason := h.app.PluginConsentBlocked(m.ID, dir); blocked {
			return fmt.Errorf("%w: %s", errConsentBlocked, reason)
		}
		if !h.app.PluginEnabled(m.ID) {
			return nil // 用户已停用:不换版也不复活
		}
	}
	if route := routeTSX(dir, m); route != tsxRouteNone {
		if _, _, err := h.resolveTSXBundle(dir, m, route); err != nil {
			return fmt.Errorf("重载插件 %s 编译失败,保留旧版: %w", id, err)
		}
	} else if _, err := adat.CompilePluginManifest(dir, m); err != nil {
		return fmt.Errorf("重载插件 %s 编译失败,保留旧版: %w", id, err)
	}
	if err := h.checkCapabilities(m); err != nil {
		return fmt.Errorf("重载插件 %s 能力校验失败,保留旧版: %w", id, err)
	}
	if err := h.Unload(id); err != nil {
		return fmt.Errorf("重载插件 %s 卸载旧版失败: %w", id, err)
	}
	if _, err := h.loadManifest(dir, m); err != nil {
		return fmt.Errorf("重载插件 %s 装载新版失败: %w", id, err)
	}
	return nil
}

// samePluginDir 比较两个插件目录是否同一处。
func samePluginDir(a, b string) bool {
	ca, errA := filepath.Abs(a)
	cb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return filepath.Clean(ca) == filepath.Clean(cb)
}

// underRoots 报告 dir 是否在任一搜索根之下(含根自身)。
func underRoots(dir string, roots []string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	abs = filepath.Clean(abs)
	for _, root := range roots {
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		r = filepath.Clean(r)
		if abs == r || strings.HasPrefix(abs, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
