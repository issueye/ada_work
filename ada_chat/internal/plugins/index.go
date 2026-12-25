package plugins

// index.go 是独立进程 ada_index 的宿主适配:按需启动、hello 校验、
// 工作区打开(宿主按 root 打开一次,进程内计数/淘汰归进程自己)、
// search/touch/status 转发与状态详情缓存。
//
// 打开策略选「宿主 open-once」而不是按会话引用计数:会话结束没有
// 可靠的宿主钩子,引用计数只增不减等于不关,还多一层假账。宿主只
// 保证同一进程代内每个 root 至多 index.open 一次(并发首查合并),
// 不主动 index.close;进程重启/参数刷新后 opened 集清空,下一次
// search/touch 自动重开。索引缓存的淘汰由 ada_index 自己管。
//
// 进程缺失/未配置/hello 不对时一律返回带「回退 search_files」的
// 明确错误,供工具面提示模型改用文件搜索,不静默装作没结果。

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"ada_chat/internal/app"
	"ada_chat/procplugin"
)

// indexStatusStale 是状态详情缓存的保鲜期:进程管理页每帧读
// Detail,不能每帧发 RPC;过期且进程在跑时后台刷新一份。
// 请求超时不在这里写死,统一声明在 ProcessOptions（见
// refreshIndexClient 的 RequestTimeout/MethodTimeouts）。
const indexStatusStale = 5 * time.Second

// indexClient 是一个 ada_index 进程代:exe + 启动参数定死,参数变
// (模型开关/就绪)就整代换掉,不热改运行中的进程。
type indexClient struct {
	process *procplugin.Process
	exe     string
	args    []string
}

// indexStatus 是 index.open/search/status 返回里宿主关心的字段
// (契约见 plugins/ada_index/types.go):coverage 为 0..1 比例,
// pending 为待更新文件数,model 为 ready/missing/error。
// status 是 {roots:[...],model,...} 包裹形状,open/search 是单对象。
type indexStatus struct {
	Root       string   `json:"root"`
	Generation int64    `json:"generation"`
	Files      int64    `json:"files"`
	Chunks     int64    `json:"chunks"`
	Coverage   *float64 `json:"coverage"`
	Pending    int      `json:"pending"`
	Model      string   `json:"model"`
}

// parseIndexStatus 容忍两种 status 形状:单对象,或 {roots:[...]} /
// {indexes:[...]} 列表(取覆盖率最低的一份,详情行报最差情况)。
func parseIndexStatus(raw json.RawMessage) (indexStatus, bool) {
	var single indexStatus
	if err := json.Unmarshal(raw, &single); err == nil &&
		(single.Coverage != nil || single.Generation != 0 || single.Root != "") {
		return single, true
	}
	var wrapped struct {
		Roots []indexStatus `json:"roots"`
		Model string        `json:"model"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return indexStatus{}, false
	}
	if len(wrapped.Roots) == 0 {
		// 还没有打开的工作区:只有模型状态可报。
		if wrapped.Model != "" {
			return indexStatus{Model: wrapped.Model}, true
		}
		return indexStatus{}, false
	}
	worst := wrapped.Roots[0]
	for _, st := range wrapped.Roots[1:] {
		if coverageOf(st) < coverageOf(worst) {
			worst = st
		}
	}
	if worst.Model == "" {
		worst.Model = wrapped.Model
	}
	return worst, true
}

func coverageOf(st indexStatus) float64 {
	if st.Coverage == nil {
		return 0
	}
	return *st.Coverage
}

// modelLabel 把契约的 model 状态(ready/missing/error)压成中文文案;
// 未知取值原样展示,不猜。
func modelLabel(model string) string {
	switch model {
	case "ready":
		return "已就绪"
	case "missing":
		return "缺失(纯 BM25)"
	case "error":
		return "模型错误(纯 BM25)"
	case "":
		return ""
	default:
		return model
	}
}

// UseIndexProcess 打开独立 ada_index 进程(桌面入口经 sidecar 注册表
// 调用)。只登记 exe 与参数,不立刻拉起进程:首次 search/touch 才启动。
// 同时登记模型状态监听:模型下载就绪/开关变化时刷新启动参数。
func (h *Host) UseIndexProcess(exe string) {
	if h == nil {
		return
	}
	h.indexMu.Lock()
	h.indexExe = exe
	h.indexMu.Unlock()
	if h.app != nil {
		h.app.AddIndexModelListener(func() { h.refreshIndexClient() })
		// 开关开着时确保模型校验/下载在后台进行(重启后盘上已有模型
		// 也要先校验才传 --model-dir);关着时这里是空操作。
		h.app.ApplySemanticIndexModelSetting()
	}
	h.refreshIndexClient()
}

// indexArgs 按当前设置拼启动参数:--data-dir 必传,--model-dir 只在
// 语义模型开启且就绪时传,关时不传(纯 BM25)。
func (h *Host) indexArgs() []string {
	args := []string{"--data-dir", h.indexCacheDir()}
	if h.app != nil {
		if dir := h.app.IndexModelDirIfReady(); dir != "" {
			args = append(args, "--model-dir", dir)
		}
	}
	return args
}

func (h *Host) indexCacheDir() string {
	if h.app != nil {
		return h.app.IndexCacheDir()
	}
	return (&app.App{}).IndexCacheDir()
}

// refreshIndexClient 在 exe/参数变化时换一整代进程:关旧进程、清空
// opened 集与状态缓存,下一次调用按新参数拉起并重开 root。
// 参数没变时是空操作(模型进度回调会频繁走到这里)。
func (h *Host) refreshIndexClient() {
	if h == nil {
		return
	}
	args := h.indexArgs()
	h.indexMu.Lock()
	if h.indexExe == "" {
		h.indexMu.Unlock()
		return
	}
	if h.index != nil && h.index.exe == h.indexExe && equalStrings(h.index.args, args) {
		h.indexMu.Unlock()
		return
	}
	old := h.index
	exe := h.indexExe
	h.index = &indexClient{
		exe:  exe,
		args: args,
		process: procplugin.NewProcess(procplugin.ProcessOptions{
			Executable:     exe,
			Args:           args,
			ExpectProtocol: procplugin.Protocol,
			// 0.2.0 起协议 v3（proc.ping 看门狗 + proc.shutdown
			// 优雅停机落盘 delta）；0.3.0 起 RootStatus 带
			// cacheBytes/cacheDir/updatedAt/building/buildDone/
			// buildTotal 且支持 index.rebuild（索引面板依赖）。
			MinVersion:     "0.3.0",
			RequestTimeout: 60 * time.Second,
			MethodTimeouts: map[string]time.Duration{
				"index.touch":  30 * time.Second,
				"index.status": 10 * time.Second,
			},
			// 停机钩子要压实 delta 落盘,给足时间再 Kill 兜底。
			ShutdownTimeout: 15 * time.Second,
			OnEvent:         h.onIndexEvent,
			OnExit: func(err error, restartCount int) {
				log.Printf("[ada_index] 进程意外退出（连续第 %d 次）: %v", restartCount, err)
			},
		}),
	}
	h.indexOpened = map[string]bool{}
	h.indexOpening = map[string]chan struct{}{}
	h.indexStatusCache = indexStatus{}
	h.indexStatusAt = time.Time{}
	h.indexMu.Unlock()
	if old != nil {
		old.process.Close()
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// onIndexEvent 收 index.progress/index.changed:只更新状态缓存供
// 详情行展示,不打日志(进度事件可能很密)。
func (h *Host) onIndexEvent(event string, payload json.RawMessage) {
	switch event {
	case "index.progress":
		var ev struct {
			Root  string `json:"root"`
			Done  int    `json:"done"`
			Total int    `json:"total"`
		}
		if err := json.Unmarshal(payload, &ev); err != nil || ev.Total <= 0 {
			return
		}
		coverage := float64(ev.Done) / float64(ev.Total)
		h.indexMu.Lock()
		st := h.indexStatusCache
		st.Root = ev.Root
		st.Coverage = &coverage
		st.Pending = ev.Total - ev.Done
		h.indexStatusCache = st
		h.indexStatusAt = time.Now()
		h.indexMu.Unlock()
	case "index.changed":
		var ev struct {
			Root       string `json:"root"`
			Generation int64  `json:"generation"`
			Pending    int    `json:"pending"`
		}
		if err := json.Unmarshal(payload, &ev); err != nil {
			return
		}
		h.indexMu.Lock()
		st := h.indexStatusCache
		st.Root = ev.Root
		st.Generation = ev.Generation
		st.Pending = ev.Pending
		h.indexStatusCache = st
		h.indexStatusAt = time.Now()
		h.indexMu.Unlock()
	}
}

func (h *Host) cacheIndexStatus(st indexStatus) {
	h.indexMu.Lock()
	h.indexStatusCache = st
	h.indexStatusAt = time.Now()
	h.indexMu.Unlock()
}

// indexUnavailable 是进程缺失/未配置时的统一明确错误。
func indexUnavailable(reason string) error {
	return fmt.Errorf("ada_index 不可用(%s),请回退 search_files", reason)
}

// currentIndex 返回当前进程代;未配置返回明确错误。
func (h *Host) currentIndex() (*indexClient, error) {
	if h == nil {
		return nil, indexUnavailable("桌面宿主未就绪")
	}
	h.indexMu.Lock()
	client := h.index
	h.indexMu.Unlock()
	if client == nil {
		return nil, indexUnavailable("独立进程未配置")
	}
	return client, nil
}

// invoke 调一个 index.* 方法并把启动失败翻译成带回退提示的错误;
// 成功时顺手缓存返回里的状态字段。
func (h *Host) indexInvoke(ctx context.Context, client *indexClient, method string, params any) (json.RawMessage, error) {
	raw, err := client.process.Invoke(ctx, method, params)
	if err != nil {
		return nil, fmt.Errorf("ada_index %s 失败: %w(可回退 search_files)", method, err)
	}
	if st, ok := parseIndexStatus(raw); ok && st.Coverage != nil {
		h.cacheIndexStatus(st)
	}
	return raw, nil
}

// ensureIndexOpen 保证 root 已在当前进程代打开:首次调用发
// index.open,并发首查合并到同一次打开;打开失败不记账,下次重试。
func (h *Host) ensureIndexOpen(ctx context.Context, client *indexClient, root string) error {
	for {
		h.indexMu.Lock()
		if h.index != client {
			// 参数刷新换了进程代:旧代的打开不算数,调用方应重试整调用。
			h.indexMu.Unlock()
			return indexUnavailable("进程参数已刷新,请重试")
		}
		if h.indexOpened[root] {
			h.indexMu.Unlock()
			return nil
		}
		if wait, opening := h.indexOpening[root]; opening {
			h.indexMu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		done := make(chan struct{})
		if h.indexOpening == nil {
			h.indexOpening = map[string]chan struct{}{}
		}
		h.indexOpening[root] = done
		h.indexMu.Unlock()

		err := h.openIndexRoot(ctx, client, root)

		h.indexMu.Lock()
		delete(h.indexOpening, root)
		if err == nil && h.index == client {
			if h.indexOpened == nil {
				h.indexOpened = map[string]bool{}
			}
			h.indexOpened[root] = true
		}
		h.indexMu.Unlock()
		close(done)
		return err
	}
}

// openIndexRoot 启动进程、校验 hello 扩展含 index,再 index.open。
func (h *Host) openIndexRoot(ctx context.Context, client *indexClient, root string) error {
	// hello 自带上限、退避期内快速失败,不再叠写死超时。
	err := client.process.Ensure(ctx)
	if err != nil {
		return fmt.Errorf("ada_index 启动失败: %w(可回退 search_files)", err)
	}
	if exts := client.process.Extensions(); len(exts) > 0 {
		found := false
		for _, ext := range exts {
			if ext == "index" {
				found = true
				break
			}
		}
		if !found {
			return indexUnavailable(fmt.Sprintf("hello 扩展 %v 不含 index,进程与宿主版本不匹配,请重新构建 ada_index", exts))
		}
	}
	_, err = h.indexInvoke(ctx, client, "index.open", map[string]any{"root": root})
	return err
}

// IndexSearch 转发 index.search:root 由宿主按会话解析后传入,
// query/limit/mode 来自模型。首次调用自动 index.open 该 root。
func (h *Host) IndexSearch(ctx context.Context, root, query string, limit int, mode string) (json.RawMessage, error) {
	client, err := h.currentIndex()
	if err != nil {
		return nil, err
	}
	if err := h.ensureIndexOpen(ctx, client, root); err != nil {
		return nil, err
	}
	params := map[string]any{"root": root, "query": query}
	if limit > 0 {
		params["limit"] = limit
	}
	if strings.TrimSpace(mode) != "" {
		params["mode"] = mode
	}
	return h.indexInvoke(ctx, client, "index.search", params)
}

// IndexTouch 转发 index.touch:paths 已由 handler 校验为 root 内
// 相对路径。首次调用自动 index.open 该 root。
//
// touch 是写后通知,调用方(fs-index-touch)只等 200ms:已受理的
// 更新不随调用方超时取消,脱离 ctx 用自己的超时跑完,否则首次
// 打开/大文件更新永远被短超时掐掉、只能靠轮询兜底。
func (h *Host) IndexTouch(ctx context.Context, root string, paths []string) (json.RawMessage, error) {
	client, err := h.currentIndex()
	if err != nil {
		return nil, err
	}
	ctx = context.WithoutCancel(ctx)
	if err := h.ensureIndexOpen(ctx, client, root); err != nil {
		return nil, err
	}
	return h.indexInvoke(ctx, client, "index.touch", map[string]any{
		"root": root, "paths": paths,
	})
}

// IndexStatus 转发 index.status{root}。进程未启动时不强行拉起,
// 返回合成的未启动状态;未配置则明确报错。
func (h *Host) IndexStatus(ctx context.Context, root string) (json.RawMessage, error) {
	client, err := h.currentIndex()
	if err != nil {
		return nil, err
	}
	if _, running := client.process.PID(); !running {
		model := "missing"
		if h.app != nil && h.app.IndexModelDirIfReady() != "" {
			model = "ready"
		}
		return json.Marshal(map[string]any{
			"roots": []any{}, "running": false, "pending": 0,
			"model": model,
		})
	}
	return h.indexInvoke(ctx, client, "index.status", map[string]any{"root": root})
}

// indexModelLabel 是宿主侧已知的模型状态文案(进程未起时详情行用)。
func (h *Host) indexModelLabel() string {
	if h == nil || h.app == nil {
		return "未启用"
	}
	return h.app.IndexModelStatus().Label()
}

// IndexProcessStatus 返回 ada_index 进程 PID / 是否运行,不触发启动。
func (h *Host) IndexProcessStatus() (int, bool) {
	if h == nil {
		return 0, false
	}
	h.indexMu.Lock()
	client := h.index
	h.indexMu.Unlock()
	if client == nil {
		return 0, false
	}
	return client.process.PID()
}

// IndexHealth 返回 ada_index 的结构化健康状态（运行/退避/最近
// 退出错误/连续崩溃/丢事件数），供健康面与进程管理 Detail 展示；
// 未配置时返回 idle 零值。
func (h *Host) IndexHealth() procplugin.ProcessStatus {
	if h == nil {
		return procplugin.ProcessStatus{State: "idle"}
	}
	h.indexMu.Lock()
	client := h.index
	h.indexMu.Unlock()
	if client == nil {
		return procplugin.ProcessStatus{State: "idle"}
	}
	return client.process.Status()
}

// StopIndexProcess 优雅关闭 ada_index 进程（proc.shutdown 压实
// delta 落盘后退出，超时 Kill 兜底）;下一次调用按需重启并重开
// root。人工停止同时清掉崩溃退避。
func (h *Host) StopIndexProcess() {
	if h == nil {
		return
	}
	h.indexMu.Lock()
	client := h.index
	h.indexOpened = map[string]bool{}
	h.indexStatusCache = indexStatus{}
	h.indexStatusAt = time.Time{}
	h.indexMu.Unlock()
	if client != nil {
		client.process.Close()
	}
}

// IndexDetail 是进程管理页 ada_index 行的说明:未启动时明示未启动与
// 模型状态(不强行拉起进程查状态);运行中显示缓存的覆盖率/
// generation/模型/pending,缓存过期时后台经 index.status 刷新。
func (h *Host) IndexDetail() string {
	base := "独立进程 · procplugin · index"
	if h == nil {
		return base + " · 未启动 · 模型:" + h.indexModelLabel()
	}
	h.indexMu.Lock()
	client := h.index
	st := h.indexStatusCache
	at := h.indexStatusAt
	refreshing := h.indexStatusRefreshing
	h.indexMu.Unlock()
	if client == nil {
		return base + " · 未配置 · 模型:" + h.indexModelLabel()
	}
	if _, running := client.process.PID(); !running {
		if health := client.process.Status(); health.InBackoff {
			return fmt.Sprintf("%s · 退避中（连续崩溃 %d 次，%s 后可重试）· 最近退出:%s",
				base, health.ConsecutiveCrashes,
				time.Until(health.BackoffUntil).Round(time.Second), health.LastExitError)
		}
		return base + " · 未启动 · 模型:" + h.indexModelLabel()
	}
	if time.Since(at) > indexStatusStale && !refreshing {
		h.indexMu.Lock()
		h.indexStatusRefreshing = true
		h.indexMu.Unlock()
		go func() {
			defer func() {
				h.indexMu.Lock()
				h.indexStatusRefreshing = false
				h.indexMu.Unlock()
			}()
			if _, err := h.indexInvoke(context.Background(), client, "index.status", map[string]any{}); err != nil {
				log.Printf("[ada_index] 状态刷新失败: %v", err)
			}
		}()
	}
	parts := []string{base, "运行中"}
	if st.Coverage != nil {
		coverage := *st.Coverage
		if coverage <= 1 {
			coverage *= 100
		}
		parts = append(parts, fmt.Sprintf("覆盖率 %.0f%%", coverage))
	}
	if st.Generation != 0 {
		parts = append(parts, fmt.Sprintf("generation %d", st.Generation))
	}
	if label := modelLabel(st.Model); label != "" {
		parts = append(parts, "模型:"+label)
	} else {
		parts = append(parts, "模型:"+h.indexModelLabel())
	}
	if st.Pending > 0 {
		parts = append(parts, fmt.Sprintf("%d 个文件待更新", st.Pending))
	}
	return strings.Join(parts, " · ")
}
