package app

// 语义索引模型(potion-code-16M-v2)的下载与状态管理。
//
// 模型默认关(Prefs.SemanticIndexModel),显式开启才下载;关着时
// ada_index 不传 --model-dir,纯 BM25 照常可用。下载本体走通用
// assets 机制(批 D):四文件声明为 ada_plugin.Asset(URL/大小/SHA256
// 锁定值在此一处),install.AssetStore 负责流式下载、断点续传、
// 内容寻址缓存(数据目录 assets-cache/)与校验,Materialize 硬链接
// 落到模型目录 models/potion-code-16M-v2/ 传给 ada_index,不复制
// 33MB。这里只剩设置开关、状态机与引擎调用,不再有私有下载实现。
//
// 声明放宿主而不是 index-helper 清单:模型开关是桌面设置(默认关、
// 显式开启才下),与插件安装同意/启停三态是两回事——清单声明会让
// 安装期下载语义与开关打架,落点还得进插件目录而非宿主数据目录。
// 宿主内置声明的信任来自随二进制发布的锁定哈希,开启开关即同意
// 从声明的 HuggingFace 地址下载。模型文件不进仓库。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/install"
	plugin "github.com/issueye/ada_plugin"
)

// IndexHelperPluginID 是 agent 侧索引工具插件的 id:归全局级(见
// docs/plugin-levels.md),启停走批 B 三态覆盖(全局默认 + 每机器人
// 覆盖),宿主反向 handler 按它做有效启停判定。
const IndexHelperPluginID = "index-helper"

// IndexModelName 是语义索引模型的目录名与展示名。
const IndexModelName = "potion-code-16M-v2"

// indexModelBaseURL 是模型文件的下载根;测试把声明 URL 换成
// httptest 地址,不真连外网,生产值不变。
const indexModelBaseURL = "https://huggingface.co/minishlab/potion-code-16M-v2/resolve/main"

// indexModelAssets 是模型四文件的 assets 声明:URL、大小与 SHA256
// 均为探针实测锁定值,下载源换文件会被引擎校验挡下并明示报错,
// 不会把对不上的文件留给 ada_index 加载。Path 是模型目录内落点名。
var indexModelAssets = []plugin.Asset{
	{Name: "config.json", URL: indexModelBaseURL + "/config.json", SHA256: "148e5691a6fcc553437156859701fba017a1ba5d340b170f17e0f3668fb861a7", Size: 59, Path: "config.json"},
	{Name: "modules.json", URL: indexModelBaseURL + "/modules.json", SHA256: "a68dcbed0429dcdd5bfdca92b0b03cc30d09122c0a3fcf4758787d4b244e45b2", Size: 278, Path: "modules.json"},
	{Name: "tokenizer.json", URL: indexModelBaseURL + "/tokenizer.json", SHA256: "107bbdcbad4bff1d299b7a4c3a2fb17c52890688b7dd0e4c9deab79d3c4f3d45", Size: 1024340, Path: "tokenizer.json"},
	{Name: "model.safetensors", URL: indexModelBaseURL + "/model.safetensors", SHA256: "75cf7a6c2171b230ad19b1e7d8e0b1aee86da5a02af8e7cacedd9921d227623c", Size: 32490072, Path: "model.safetensors"},
}

// indexModelCacheQuota 是 assets 缓存配额:2GiB 软上限,模型本体约
// 33MB,给未来共用同一缓存的资产留量;超额按 LRU 淘汰缓存条目,
// 已硬链接落盘的模型文件不受影响。
const indexModelCacheQuota = 2 << 30

// IndexModelState 是模型下载状态机的展示态。
type IndexModelState int

const (
	// IndexModelMissing 文件不齐(未下载或下载未完成),语义索引不可用。
	IndexModelMissing IndexModelState = iota
	// IndexModelDownloading 正在下载,File/DoneBytes/TotalBytes 有进度。
	IndexModelDownloading
	// IndexModelReady 四个文件齐全且都通过过 SHA256 校验。
	IndexModelReady
	// IndexModelFailed 上次下载失败,Err 明示原因,可重试。
	IndexModelFailed
)

// IndexModelStatus 是设置页/状态面展示用的模型状态快照。
type IndexModelStatus struct {
	State      IndexModelState
	Enabled    bool   // Prefs 开关当前值
	Dir        string // 模型目录(数据目录 models/potion-code-16M-v2)
	File       string // 下载中的文件名
	DoneBytes  int64  // 当前文件已下载字节(含续传前缀)
	TotalBytes int64  // 当前文件总字节(声明大小)
	Err        string // 失败原因(State=Failed 时)
}

// Label 是状态的一行中文文案,设置页与进程详情共用。
func (s IndexModelStatus) Label() string {
	switch s.State {
	case IndexModelDownloading:
		if s.TotalBytes > 0 {
			return fmt.Sprintf("下载中 %s %.0f%%", s.File, float64(s.DoneBytes)*100/float64(s.TotalBytes))
		}
		return fmt.Sprintf("下载中 %s %.1f MB", s.File, float64(s.DoneBytes)/(1<<20))
	case IndexModelReady:
		return "已就绪"
	case IndexModelFailed:
		return "下载失败:" + s.Err
	default:
		if s.Enabled {
			return "未下载"
		}
		return "未启用"
	}
}

// DataDir 返回数据目录(state.json 所在目录);拿不到时返回空串。
func (a *App) DataDir() string {
	path, err := statePath()
	if err != nil || strings.TrimSpace(path) == "" {
		return ""
	}
	return filepath.Dir(path)
}

// IndexCacheDir 是 ada_index 的 --data-dir(索引缓存根):数据目录
// index/。数据目录拿不到时回落系统缓存目录,索引是可重建缓存,
// 不该因为状态路径异常就让工具面整体不可用。
func (a *App) IndexCacheDir() string {
	if dir := a.DataDir(); dir != "" {
		return filepath.Join(dir, "index")
	}
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		return filepath.Join(cache, "ada_chat", "index")
	}
	return filepath.Join(os.TempDir(), "ada_chat-index")
}

// IndexModelDir 是模型落盘目录:数据目录 models/potion-code-16M-v2/,
// assets 硬链接落点,也是传给 ada_index 的 --model-dir。
// 数据目录拿不到时返回空串(模型无处落盘,按未就绪处理)。
func (a *App) IndexModelDir() string {
	dir := a.DataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "models", IndexModelName)
}

// indexAssetsCacheDir 是 assets 内容寻址缓存:数据目录 assets-cache/,
// 跨模型版本复用同一哈希本体。数据目录拿不到时返回空串。
func (a *App) indexAssetsCacheDir() string {
	dir := a.DataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "assets-cache")
}

// indexModelManager 是下载状态机;App 懒建一份,设置页与插件宿主共用。
type indexModelManager struct {
	dir    string // 模型落盘目录(Materialize 目标)
	assets []plugin.Asset
	store  *install.AssetStore
	// onChange 在进度/状态变化时回调(引擎已节流),供界面重绘与宿主
	// 刷新 ada_index 启动参数;回调里不要阻塞。
	onChange func()

	mu          sync.Mutex
	downloading bool
	cancel      context.CancelFunc
	file        string
	done        int64
	total       int64
	err         string
	// ready 表示本进程内已完成一次 Materialize(下载或缓存命中且
	// 校验通过);就绪判定靠它 + 落盘文件仍在且大小相符,避免每帧
	// 把 33MB 模型重算一遍哈希。
	ready bool
}

func newIndexModelManager(dir, cacheDir string, onChange func()) *indexModelManager {
	return &indexModelManager{
		dir:    dir,
		assets: indexModelAssets,
		store: &install.AssetStore{
			Dir:   cacheDir,
			Quota: indexModelCacheQuota,
			// 命中也全量验哈希:模型目录与缓存同 inode(硬链接),
			// 重启后 33MB 哈希一遍的成本可忽略,换回旧实现
			// 「重启先校验才传 --model-dir」的完整性口径。
			VerifyOnHit: true,
		},
		onChange: onChange,
	}
}

// status 返回当前快照。本进程还没完成过 Materialize 时(重启后
// 模型已在盘上)不在这里验哈希——那会卡住调用方;startDownload 在
// 后台走缓存命中校验,完成前按未就绪报,ada_index 先纯 BM25,
// 就绪后经 onChange 刷新启动参数整代重启。
func (m *indexModelManager) status(enabled bool) IndexModelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := IndexModelStatus{Enabled: enabled, Dir: m.dir}
	switch {
	case m.downloading:
		st.State = IndexModelDownloading
		st.File, st.DoneBytes, st.TotalBytes = m.file, m.done, m.total
	case m.err != "":
		st.State = IndexModelFailed
		st.Err = m.err
	case m.readyLocked():
		st.State = IndexModelReady
	default:
		st.State = IndexModelMissing
	}
	return st
}

// readyLocked 报告模型已就绪且落盘文件仍在、大小与声明相符。
// 调用方持 mu。
func (m *indexModelManager) readyLocked() bool {
	if !m.ready || m.dir == "" {
		return false
	}
	for _, a := range m.assets {
		info, err := os.Stat(filepath.Join(m.dir, filepath.FromSlash(a.Path)))
		if err != nil || info.IsDir() || info.Size() != a.Size {
			return false
		}
	}
	return true
}

// startDownload 后台确保模型就绪(认领旧文件 + Materialize);已在
// 下载或已就绪时是空操作。返回是否真的启动了。
func (m *indexModelManager) startDownload() bool {
	m.mu.Lock()
	if m.downloading || m.readyLocked() {
		m.mu.Unlock()
		return false
	}
	if m.dir == "" || m.store.Dir == "" {
		m.err = "数据目录不可用,模型无处落盘"
		m.mu.Unlock()
		m.notify()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.downloading = true
	m.cancel = cancel
	m.err = ""
	m.file, m.done, m.total = "", 0, 0
	m.mu.Unlock()
	m.notify()
	go m.download(ctx)
	return true
}

// cancelDownload 中止进行中的下载(关开关时);断点 .part 留在缓存
// 里,下次开启续传,不再整文件重下。
func (m *indexModelManager) cancelDownload() {
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// download 认领旧文件后 Materialize 全部资产;任一失败整批停下并
// 记错误,已落盘的文件保留,重试只补缺的(断点续传归引擎)。
func (m *indexModelManager) download(ctx context.Context) {
	err := m.ensure(ctx)
	m.mu.Lock()
	m.downloading = false
	m.cancel = nil
	m.file, m.done, m.total = "", 0, 0
	if err != nil {
		if ctx.Err() != nil {
			// 用户关开关主动中止:不是失败,不留错误态。
			m.err = ""
		} else {
			m.err = err.Error()
		}
	} else {
		m.ready = true
		m.err = ""
	}
	m.mu.Unlock()
	m.notify()
}

// ensure 先把旧版私有下载目录(models/potion-code-16M-v2/,即现
// 落盘目录)里已下载且哈希对上的文件认领进 assets 缓存,免重下;
// 认领不上(不存在/损坏)不报错,Materialize 下载覆盖。旧实现中断
// 留下的 .part 在落盘目录里已无用,顺手清掉(新断点在缓存里)。
func (m *indexModelManager) ensure(ctx context.Context) error {
	for _, a := range m.assets {
		legacy := filepath.Join(m.dir, filepath.FromSlash(a.Path))
		_, _ = m.store.Adopt(a, legacy)
		_ = os.Remove(legacy + ".part")
	}
	return m.store.Materialize(ctx, m.assets, m.dir, func(p install.AssetProgress) {
		m.mu.Lock()
		m.file, m.done, m.total = p.Name, p.Done, p.Total
		m.mu.Unlock()
		m.notify()
	})
}

func (m *indexModelManager) notify() {
	if m.onChange != nil {
		m.onChange()
	}
}

// —— App 侧入口 ——

// indexModel 返回 App 的模型管理器(懒建)。onChange 广播给监听者:
// 界面重绘 + 插件宿主刷新 ada_index 启动参数。
func (a *App) indexModel() *indexModelManager {
	a.indexModelMu.Lock()
	defer a.indexModelMu.Unlock()
	if a.indexModelMgr == nil {
		a.indexModelMgr = newIndexModelManager(a.IndexModelDir(), a.indexAssetsCacheDir(), a.notifyIndexModelChanged)
	}
	return a.indexModelMgr
}

// AddIndexModelListener 登记模型状态变化监听(进度已节流)。
// 监听者在下载协程上被调用,必须自己切回 UI 线程且不要阻塞。
func (a *App) AddIndexModelListener(fn func()) {
	if a == nil || fn == nil {
		return
	}
	a.indexModelMu.Lock()
	a.indexModelListeners = append(a.indexModelListeners, fn)
	a.indexModelMu.Unlock()
}

func (a *App) notifyIndexModelChanged() {
	a.indexModelMu.Lock()
	listeners := append([]func(){}, a.indexModelListeners...)
	a.indexModelMu.Unlock()
	for _, fn := range listeners {
		fn()
	}
}

// IndexModelStatus 返回模型状态快照(设置页/进程详情展示)。
func (a *App) IndexModelStatus() IndexModelStatus {
	if a == nil {
		return IndexModelStatus{}
	}
	return a.indexModel().status(a.Prefs.SemanticIndexModel)
}

// IndexModelDirIfReady 返回可传给 ada_index --model-dir 的目录:
// 开关开着且模型就绪才非空;关着或未就绪返回空串(纯 BM25)。
func (a *App) IndexModelDirIfReady() string {
	if a == nil || !a.Prefs.SemanticIndexModel {
		return ""
	}
	st := a.IndexModelStatus()
	if st.State != IndexModelReady {
		return ""
	}
	return st.Dir
}

// ApplySemanticIndexModelSetting 在设置保存后应用开关:开着就确保
// 模型下载/校验(已就绪是空操作),关着就中止下载。幂等,保存路径
// 无条件调用;状态变化经监听者通知宿主刷新 ada_index 参数——
// 开关关掉时也要通知,否则进程还带着旧 --model-dir 在跑。
func (a *App) ApplySemanticIndexModelSetting() {
	if a == nil {
		return
	}
	m := a.indexModel()
	if a.Prefs.SemanticIndexModel {
		m.startDownload()
	} else {
		m.cancelDownload()
	}
	a.notifyIndexModelChanged()
}

// SetSemanticIndexModelEnabled 是语义索引模型开关的同一事实源入口:
// 设置页保存与索引面板 host 服务都经它(或等价的整表保存)改
// Prefs.SemanticIndexModel,不许各存一份。写回偏好并落盘,保存失败
// 回滚内存值且不应用;成功后 ApplySemanticIndexModelSetting(开启
// 开始下载/校验,关闭中止下载并通知宿主刷新 ada_index 参数)。
// 调用方须在 UI 线程(Prefs 归 UI 线程所有,口径同设置页保存)。
func (a *App) SetSemanticIndexModelEnabled(enabled bool) error {
	if a == nil {
		return fmt.Errorf("应用未就绪,无法保存语义索引模型开关")
	}
	old := a.Prefs.SemanticIndexModel
	if old != enabled {
		a.Prefs.SemanticIndexModel = enabled
		if err := a.SavePrefs(); err != nil {
			// 写盘失败回滚:不把「已应用」当成「已保存」,与设置页
			// 保存失败恢复内存偏好的口径一致。
			a.Prefs.SemanticIndexModel = old
			return fmt.Errorf("保存语义索引模型开关失败: %w", err)
		}
	}
	a.ApplySemanticIndexModelSetting()
	return nil
}

// RetryIndexModelDownload 是设置页「重试下载」:清掉失败态重新下载
// 缺失文件。开关关着时不下载(显式开启才下载的口径不变)。
func (a *App) RetryIndexModelDownload() {
	if a == nil || !a.Prefs.SemanticIndexModel {
		return
	}
	m := a.indexModel()
	m.mu.Lock()
	m.err = ""
	m.mu.Unlock()
	m.startDownload()
}

// IsConfiguredWorkspace 报告 root 是否在已配置工作区集合内:任一
// 机器人的工作区/任务工作区,或任一编排的基准工作区。index 反向
// handler 用它兜底校验会话解析出的 root——解析本身只认会话绑定,
// 这里再挡一层「绑定指向已被改掉/未配置目录」的情况。
func (a *App) IsConfiguredWorkspace(root string) bool {
	if a == nil || strings.TrimSpace(root) == "" {
		return false
	}
	want := cleanAbsPath(root)
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		for _, ws := range []string{b.Workspace, b.TaskWorkspace} {
			if ws != "" && cleanAbsPath(ws) == want {
				return true
			}
		}
		if b.Orchestration != nil && b.Orchestration.Workspace != "" &&
			cleanAbsPath(b.Orchestration.Workspace) == want {
			return true
		}
	}
	return false
}

func cleanAbsPath(p string) string {
	abs, err := filepath.Abs(strings.TrimSpace(p))
	if err != nil {
		return filepath.Clean(strings.TrimSpace(p))
	}
	return abs
}
