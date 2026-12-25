package plugins

// index_panel.go 是索引面板插件的宿主数据通道:host.indexPanel.*
// 服务把 ada_index 进程状态、语义模型开关/下载、已打开工作区索引
// 与检索暴露给面板 UI。面板只声明 capabilities 里精确列出的
// host.indexPanel.<方法> 才能调用(默认拒绝,口径同其它 host 服务)。
//
// 边界:
//   - root 只认「当前会话机器人有效工作区」或「宿主账本里已打开的
//     root」,任意路径一律拒绝——面板不能借它索引/关闭/打开任意目录;
//   - get 不强行拉起进程(沿用 IndexStatus 口径):未启动/启动中/
//     退避中只报宿主已知状态,运行中才发 index.status 列全部 root;
//   - 模型开关走 app.SetSemanticIndexModelEnabled 同一事实源
//     (Prefs.SemanticIndexModel),与设置页保存同一份,不另存状态;
//   - search/rebuild/close 会拉起进程并可能等数十秒,面板应走
//     ctx.api.callAsync,不要用同步 call 堵 JS loop。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"ada_chat/internal/app"
	"ada_chat/procplugin"
)

// IndexPanelProcess 是面板看到的 ada_index 进程状态。state 为稳定
// 枚举(unconfigured/idle/starting/running/backoff),label 为中文
// 文案;未启动(idle)与退避中(backoff)可区分。version 为最近一次
// hello 自报版本,未握手过为空串;protocol 未握手时为宿主要求的
// 协议版本(procplugin.Protocol)。时间字段为 RFC3339,无则空串。
type IndexPanelProcess struct {
	State              string `json:"state"`
	Label              string `json:"label"`
	Running            bool   `json:"running"`
	PID                int    `json:"pid"`
	Protocol           int    `json:"protocol"`
	Version            string `json:"version"`
	RestartCount       int    `json:"restartCount"`
	ConsecutiveCrashes int    `json:"consecutiveCrashes"`
	InBackoff          bool   `json:"inBackoff"`
	BackoffUntil       string `json:"backoffUntil"`
	LastExitError      string `json:"lastExitError"`
	LastExitAt         string `json:"lastExitAt"`
	Detail             string `json:"detail"`
}

// IndexPanelModel 是语义模型开关与下载状态。state 为稳定枚举
// (missing/downloading/ready/failed),label 为中文文案(同设置页);
// percent 为当前文件下载百分比 0..100,就绪为 100,其余无进度为 0。
type IndexPanelModel struct {
	Enabled    bool    `json:"enabled"`
	State      string  `json:"state"`
	Label      string  `json:"label"`
	File       string  `json:"file"`
	DoneBytes  int64   `json:"doneBytes"`
	TotalBytes int64   `json:"totalBytes"`
	Percent    float64 `json:"percent"`
	Error      string  `json:"error"`
	Dir        string  `json:"dir"`
}

// IndexPanelIndex 是 index.status 的面板形状:roots 透传 sidecar 的
// RootStatus 字段(含 cacheBytes/cacheDir/updatedAt/building/
// buildDone/buildTotal),宿主不裁剪;进程未运行时 roots 为空表,
// model/dataDir/modelDir 为宿主按当前设置合成的口径。
type IndexPanelIndex struct {
	Roots      []json.RawMessage `json:"roots"`
	Model      string            `json:"model"`
	DataDir    string            `json:"dataDir"`
	ModelDir   string            `json:"modelDir"`
	ModelError string            `json:"modelError"`
	Running    bool              `json:"running"`
}

// IndexPanelInfo 是 host.indexPanel.get 的返回形状。currentRoot 为
// 当前会话机器人有效工作区(已校验在已配置工作区内且存在),拿不到
// 时为空串;currentBotName 为该机器人名字(无当前会话时为空串)。
type IndexPanelInfo struct {
	Process        IndexPanelProcess `json:"process"`
	Model          IndexPanelModel   `json:"model"`
	Index          IndexPanelIndex   `json:"index"`
	CurrentRoot    string            `json:"currentRoot"`
	CurrentBotName string            `json:"currentBotName"`
}

// IndexPanelSetModelInput 是 host.indexPanel.setModel 的参数。
type IndexPanelSetModelInput struct {
	Enabled bool `json:"enabled"`
}

// IndexPanelSearchInput 是 host.indexPanel.search 的参数。root 为空
// 表示当前工作区;mode 为空表示 hybrid;limit 为 0 表示 sidecar
// 缺省,超过 100 按 100 封顶(口径同 index-helper 工具面)。
type IndexPanelSearchInput struct {
	Root  string `json:"root"`
	Query string `json:"query"`
	Mode  string `json:"mode"`
	Limit int    `json:"limit"`
}

// IndexPanelRootInput 是 rebuild/closeRoot/openCacheDir 的参数。
type IndexPanelRootInput struct {
	Root string `json:"root"`
}

// IndexPanelCopyPathInput 是 host.indexPanel.copyPath 的参数:path
// 为检索结果的相对路径(斜杠分隔),root 口径同 search。
type IndexPanelCopyPathInput struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

// indexPanelOpenPath / indexPanelWriteClipboard 是打开目录与写剪贴板
// 的落点,包级变量供测试注入替身(避免真打开文件管理器/真写系统
// 剪贴板)。两者都由 mygo 自己切回主线程,宿主服务在 JS loop 的
// goroutine 上直接调用即可;needsApp 要求应用已运行,生产路径满足。
var (
	indexPanelOpenPath       = func(path string) error { return mygo.Shell.OpenPath(path) }
	indexPanelWriteClipboard = func(text string) error {
		return mygo.Clipboard.Write(transfer.TextData(text))
	}
)

// exposeIndexPanel 注册 host.indexPanel.* 服务;在 exposeServices 里
// 调用一次。每个方法一个对象参数(无参方法传 {}),参数个数与
// ada_t 服务桥的精确匹配口径一致。
func (h *Host) exposeIndexPanel() {
	_ = h.adat.ExposeHost("host", "indexPanel.get", func(struct{}) (IndexPanelInfo, error) {
		return h.indexPanelGet()
	})
	_ = h.adat.ExposeHost("host", "indexPanel.setModel", h.indexPanelSetModel)
	_ = h.adat.ExposeHost("host", "indexPanel.retryModel", func(struct{}) (IndexPanelInfo, error) {
		return h.indexPanelRetryModel()
	})
	_ = h.adat.ExposeHost("host", "indexPanel.search", h.indexPanelSearch)
	_ = h.adat.ExposeHost("host", "indexPanel.rebuild", h.indexPanelRebuild)
	_ = h.adat.ExposeHost("host", "indexPanel.closeRoot", h.indexPanelCloseRoot)
	_ = h.adat.ExposeHost("host", "indexPanel.openCacheDir", h.indexPanelOpenCacheDir)
	_ = h.adat.ExposeHost("host", "indexPanel.copyPath", h.indexPanelCopyPath)
}

// indexPanelGet 组装面板状态:进程/模型/索引三块 + 当前工作区。
// 不强行拉起进程:只有进程已 ready(running)才发 index.status;
// 未启动/启动中/退避中/未配置都只报宿主已知状态。status RPC 失败
// 明示报错,不拿空表装作没有索引。
func (h *Host) indexPanelGet() (IndexPanelInfo, error) {
	if h == nil {
		return IndexPanelInfo{}, fmt.Errorf("插件宿主不可用")
	}
	currentRoot, currentBotName := h.currentIndexRoot()
	info := IndexPanelInfo{
		Process:        h.indexPanelProcess(),
		Model:          h.indexPanelModel(),
		CurrentRoot:    currentRoot,
		CurrentBotName: currentBotName,
	}
	index, err := h.indexPanelIndex(info.Process)
	if err != nil {
		return IndexPanelInfo{}, err
	}
	info.Index = index
	return info, nil
}

// indexPanelProcess 折算进程状态:未配置与 procplugin 的
// idle/starting/running/backoff 一一对应,中文 label 随行。
func (h *Host) indexPanelProcess() IndexPanelProcess {
	out := IndexPanelProcess{Protocol: procplugin.Protocol, Detail: h.IndexDetail()}
	h.indexMu.Lock()
	client := h.index
	h.indexMu.Unlock()
	if client == nil {
		out.State, out.Label = "unconfigured", "未配置"
		return out
	}
	st := client.process.Status()
	out.State, out.Running, out.PID = st.State, st.Running, st.PID
	out.RestartCount = st.RestartCount
	out.ConsecutiveCrashes = st.ConsecutiveCrashes
	out.InBackoff = st.InBackoff
	out.LastExitError = st.LastExitError
	if !st.BackoffUntil.IsZero() {
		out.BackoffUntil = st.BackoffUntil.Format(time.RFC3339)
	}
	if !st.LastExitAt.IsZero() {
		out.LastExitAt = st.LastExitAt.Format(time.RFC3339)
	}
	switch st.State {
	case "running":
		out.Label = "运行中"
	case "starting":
		out.Label = "启动中"
	case "backoff":
		out.Label = "退避中"
	default:
		out.State, out.Label = "idle", "未启动"
	}
	if hello, ok := client.process.Hello(); ok {
		out.Protocol, out.Version = hello.Protocol, hello.Version
	}
	return out
}

// indexPanelModel 折算模型状态:开关与下载进度都读 app 的同一份
// 状态(口径同设置页),percent 在这里算好给面板直接画进度条。
func (h *Host) indexPanelModel() IndexPanelModel {
	if h.app == nil {
		return IndexPanelModel{State: "missing", Label: "未启用"}
	}
	st := h.app.IndexModelStatus()
	out := IndexPanelModel{
		Enabled: st.Enabled, Label: st.Label(), File: st.File,
		DoneBytes: st.DoneBytes, TotalBytes: st.TotalBytes,
		Error: st.Err, Dir: st.Dir,
	}
	switch st.State {
	case app.IndexModelDownloading:
		out.State = "downloading"
		if st.TotalBytes > 0 {
			out.Percent = float64(st.DoneBytes) * 100 / float64(st.TotalBytes)
		}
	case app.IndexModelReady:
		out.State, out.Percent = "ready", 100
	case app.IndexModelFailed:
		out.State = "failed"
	default:
		out.State = "missing"
	}
	if out.Percent < 0 {
		out.Percent = 0
	}
	if out.Percent > 100 {
		out.Percent = 100
	}
	return out
}

// indexPanelIndex 组装索引块:进程 ready 时转发 index.status{}
// 列全部已打开 root 并透传;否则合成未运行形状(口径同
// IndexStatus:模型 ready/missing 按宿主已知就绪态,dataDir 为将传
// 的 --data-dir,modelDir 为将传的 --model-dir,未就绪为空)。
func (h *Host) indexPanelIndex(process IndexPanelProcess) (IndexPanelIndex, error) {
	out := IndexPanelIndex{Roots: []json.RawMessage{}, Running: process.Running}
	if process.State != "running" {
		out.Model = "missing"
		out.DataDir = h.indexCacheDir()
		if h.app != nil {
			if dir := h.app.IndexModelDirIfReady(); dir != "" {
				out.Model, out.ModelDir = "ready", dir
			}
		}
		return out, nil
	}
	client, err := h.currentIndex()
	if err != nil {
		return IndexPanelIndex{}, err
	}
	raw, err := h.indexInvoke(context.Background(), client, "index.status", map[string]any{})
	if err != nil {
		return IndexPanelIndex{}, err
	}
	var status struct {
		Roots      []json.RawMessage `json:"roots"`
		Model      string            `json:"model"`
		DataDir    string            `json:"dataDir"`
		ModelDir   string            `json:"modelDir"`
		ModelError string            `json:"modelError"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return IndexPanelIndex{}, fmt.Errorf("ada_index index.status 响应非法: %w", err)
	}
	if status.Roots != nil {
		out.Roots = status.Roots
	}
	out.Model, out.DataDir = status.Model, status.DataDir
	out.ModelDir, out.ModelError = status.ModelDir, status.ModelError
	return out, nil
}

// currentIndexRoot 推导当前工作区:当前会话 → 机器人 → 有效工作区
// (EffectiveWorkspace,口径同 index-helper 工具面),再校验在已配置
// 工作区集合内且真实存在;任一步拿不到 root 为空串(机器人名仍尽量
// 给)。读 App 必须回 UI 线程(口径同 bus/mcp 服务);UI 线程忙超时
// 时降级为空,不让 get 整体失败。
func (h *Host) currentIndexRoot() (root, botName string) {
	if h == nil || h.app == nil {
		return "", ""
	}
	h.onUI(func() {
		cur := h.app.Current()
		if cur == nil {
			return
		}
		bot := h.app.BotByID(cur.BotID)
		if bot == nil {
			return
		}
		botName = bot.Name
		ws := strings.TrimSpace(h.app.EffectiveWorkspace(bot))
		if ws == "" {
			return
		}
		abs := absCleanPath(ws)
		if !h.app.IsConfiguredWorkspace(abs) {
			return
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			return
		}
		root = abs
	})
	return root, botName
}

// absCleanPath 把路径规范成绝对 Clean 形式做比较键(口径同 app 的
// cleanAbsPath:不做大小写折叠,面板回传的 root 本就是 get/status
// 给出的原样字符串)。
func absCleanPath(p string) string {
	abs, err := filepath.Abs(strings.TrimSpace(p))
	if err != nil {
		return filepath.Clean(strings.TrimSpace(p))
	}
	return abs
}

// pathWithin 报告 p 是否等于 dir 或在其之内(词法判定,不解析符号
// 链接;入参都应先 absCleanPath)。
func pathWithin(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// openedIndexRoots 返回宿主账本里本进程代已打开的 root 列表。
func (h *Host) openedIndexRoots() []string {
	h.indexMu.Lock()
	defer h.indexMu.Unlock()
	out := make([]string, 0, len(h.indexOpened))
	for root := range h.indexOpened {
		out = append(out, root)
	}
	return out
}

// validatePanelRoot 校验面板传入的 root 并返回应使用的规范形式:
// 已打开的返回账本里的原样键(保证 close 删账本删得中),当前工作区
// 返回 currentIndexRoot 的规范形式。root 为空表示当前工作区。
// allowCurrent 为 false 时只认已打开(rebuild/close/openCacheDir);
// 其余任意路径一律拒绝。
func (h *Host) validatePanelRoot(root string, allowCurrent bool) (string, error) {
	root = strings.TrimSpace(root)
	opened := h.openedIndexRoots()
	if root != "" {
		canon := absCleanPath(root)
		for _, candidate := range opened {
			if absCleanPath(candidate) == canon {
				return candidate, nil
			}
		}
		if !allowCurrent {
			return "", fmt.Errorf("root %q 尚未打开索引,拒绝操作未打开的目录", root)
		}
		current, _ := h.currentIndexRoot()
		if current != "" && absCleanPath(current) == canon {
			return current, nil
		}
		return "", fmt.Errorf("root %q 不在已打开索引或当前工作区内,拒绝任意路径", root)
	}
	current, _ := h.currentIndexRoot()
	if current == "" {
		return "", fmt.Errorf("当前会话没有可用工作区,请先打开绑定工作区的会话")
	}
	for _, candidate := range opened {
		if absCleanPath(candidate) == absCleanPath(current) {
			return candidate, nil
		}
	}
	if allowCurrent {
		return current, nil
	}
	return "", fmt.Errorf("当前工作区 %q 尚未打开索引,拒绝操作未打开的目录", current)
}

// indexPanelSetModel 改模型开关:走同一事实源
// app.SetSemanticIndexModelEnabled(保存失败回滚、成功应用),在 UI
// 线程执行(口径同设置页保存);返回最新 get 形状。
func (h *Host) indexPanelSetModel(in IndexPanelSetModelInput) (IndexPanelInfo, error) {
	if h == nil || h.app == nil {
		return IndexPanelInfo{}, fmt.Errorf("插件宿主不可用")
	}
	var err error
	if !h.onUI(func() { err = h.app.SetSemanticIndexModelEnabled(in.Enabled) }) {
		return IndexPanelInfo{}, fmt.Errorf("宿主忙,模型开关未保存")
	}
	if err != nil {
		return IndexPanelInfo{}, err
	}
	return h.indexPanelGet()
}

// indexPanelRetryModel 重试模型下载(开关关着时 app 侧是空操作,
// 口径同设置页重试按钮),返回最新 get 形状。
func (h *Host) indexPanelRetryModel() (IndexPanelInfo, error) {
	if h == nil || h.app == nil {
		return IndexPanelInfo{}, fmt.Errorf("插件宿主不可用")
	}
	if !h.onUI(func() { h.app.RetryIndexModelDownload() }) {
		return IndexPanelInfo{}, fmt.Errorf("宿主忙,重试未执行")
	}
	return h.indexPanelGet()
}

// indexPanelSearch 转发检索:root/mode 先校验,走 IndexSearch
// (首次自动 index.open),结果透传 sidecar 的 SearchResult
// (hits/generation/coverage/pending/model)。
func (h *Host) indexPanelSearch(in IndexPanelSearchInput) (json.RawMessage, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return nil, fmt.Errorf("检索需要非空 query")
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	switch mode {
	case "", "hybrid", "bm25", "vector":
	default:
		return nil, fmt.Errorf("mode %q 不合法,只允许 hybrid/bm25/vector", in.Mode)
	}
	if in.Limit < 0 {
		return nil, fmt.Errorf("limit 不能为负")
	}
	limit := in.Limit
	if limit > 100 {
		limit = 100
	}
	root, err := h.validatePanelRoot(in.Root, true)
	if err != nil {
		return nil, err
	}
	return h.IndexSearch(context.Background(), root, query, limit, mode)
}

// indexPanelRebuild 对已打开 root 发 index.rebuild(异步重建,进度
// 看 status 的 building/buildDone/buildTotal);账本保持已打开,
// 返回最新 get 形状。
func (h *Host) indexPanelRebuild(in IndexPanelRootInput) (IndexPanelInfo, error) {
	root, err := h.validatePanelRoot(in.Root, false)
	if err != nil {
		return IndexPanelInfo{}, err
	}
	client, err := h.currentIndex()
	if err != nil {
		return IndexPanelInfo{}, err
	}
	if _, err := h.indexInvoke(context.Background(), client, "index.rebuild",
		map[string]any{"root": root}); err != nil {
		return IndexPanelInfo{}, err
	}
	// 重建不关 root:账本保持已打开(同进程代内补记,防校验与调用
	// 之间恰好换代时把新代账本写错)。
	h.indexMu.Lock()
	if h.index == client {
		if h.indexOpened == nil {
			h.indexOpened = map[string]bool{}
		}
		h.indexOpened[root] = true
	}
	h.indexMu.Unlock()
	return h.indexPanelGet()
}

// indexPanelCloseRoot 对已打开 root 发 index.close,成功后同步删
// 宿主账本——下次 search 会自动重开。RPC 失败不删账本(进程退避/
// 版本不匹配时 root 在 sidecar 里仍开着,留账本可重试关闭)。
func (h *Host) indexPanelCloseRoot(in IndexPanelRootInput) (IndexPanelInfo, error) {
	root, err := h.validatePanelRoot(in.Root, false)
	if err != nil {
		return IndexPanelInfo{}, err
	}
	client, err := h.currentIndex()
	if err != nil {
		return IndexPanelInfo{}, err
	}
	if _, err := h.indexInvoke(context.Background(), client, "index.close",
		map[string]any{"root": root}); err != nil {
		return IndexPanelInfo{}, err
	}
	h.indexMu.Lock()
	if h.index == client {
		delete(h.indexOpened, root)
	}
	h.indexMu.Unlock()
	return h.indexPanelGet()
}

// indexPanelOpenCacheDir 打开已打开 root 的索引缓存目录:cacheDir
// 取自 index.status 的该 root 条目,且必须落在宿主 IndexCacheDir
// 之内才打开——sidecar 报什么就开什么不设防的话,面板等于有了
// 任意目录打开器。
func (h *Host) indexPanelOpenCacheDir(in IndexPanelRootInput) (map[string]any, error) {
	root, err := h.validatePanelRoot(in.Root, false)
	if err != nil {
		return nil, err
	}
	cacheDir, err := h.indexRootCacheDir(root)
	if err != nil {
		return nil, err
	}
	base := absCleanPath(h.indexCacheDir())
	if !pathWithin(base, cacheDir) {
		return nil, fmt.Errorf("缓存目录 %q 不在索引缓存根 %q 内,拒绝打开", cacheDir, base)
	}
	if err := indexPanelOpenPath(cacheDir); err != nil {
		return nil, fmt.Errorf("打开缓存目录失败: %w", err)
	}
	return map[string]any{"ok": true, "path": cacheDir}, nil
}

// indexRootCacheDir 从运行中进程的 index.status 里取某 root 的
// cacheDir;进程未运行、root 不在 status 里或条目没报 cacheDir
// 都明示报错(旧版 sidecar 不报该字段,需重新构建)。
func (h *Host) indexRootCacheDir(root string) (string, error) {
	client, err := h.currentIndex()
	if err != nil {
		return "", err
	}
	if _, running := client.process.PID(); !running {
		return "", fmt.Errorf("ada_index 未运行,没有可打开的缓存目录")
	}
	raw, err := h.indexInvoke(context.Background(), client, "index.status",
		map[string]any{"root": root})
	if err != nil {
		return "", err
	}
	var status struct {
		Roots []struct {
			Root     string `json:"root"`
			CacheDir string `json:"cacheDir"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return "", fmt.Errorf("ada_index index.status 响应非法: %w", err)
	}
	for _, entry := range status.Roots {
		if absCleanPath(entry.Root) != absCleanPath(root) {
			continue
		}
		if strings.TrimSpace(entry.CacheDir) == "" {
			return "", fmt.Errorf("ada_index 未报告 %q 的缓存目录,请重新构建 ada_index", root)
		}
		return absCleanPath(entry.CacheDir), nil
	}
	return "", fmt.Errorf("ada_index 未报告 %q 的状态,缓存目录不可用", root)
}

// indexPanelCopyPath 把检索结果的相对路径拼成绝对路径写剪贴板:
// path 必须是 root 内的相对路径,逃逸一律拒绝。返回拼好的绝对
// 路径,面板可同时展示作反馈。
func (h *Host) indexPanelCopyPath(in IndexPanelCopyPathInput) (map[string]any, error) {
	root, err := h.validatePanelRoot(in.Root, true)
	if err != nil {
		return nil, err
	}
	rel := strings.TrimSpace(in.Path)
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(filepath.ToSlash(rel), "/") {
		return nil, fmt.Errorf("path %q 不是相对路径,拒绝复制", in.Path)
	}
	abs := absCleanPath(filepath.Join(root, filepath.FromSlash(rel)))
	if abs == absCleanPath(root) || !pathWithin(absCleanPath(root), abs) {
		return nil, fmt.Errorf("path %q 逃逸工作区 %q,拒绝复制", in.Path, root)
	}
	if err := indexPanelWriteClipboard(abs); err != nil {
		return nil, fmt.Errorf("写剪贴板失败: %w", err)
	}
	return map[string]any{"ok": true, "path": abs}, nil
}
