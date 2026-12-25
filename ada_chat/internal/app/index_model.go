package app

// 语义索引模型(potion-code-16M-v2)的下载与状态管理。
//
// 模型默认关(Prefs.SemanticIndexModel),显式开启才从 HuggingFace 下载
// 到数据目录 models/potion-code-16M-v2/;关着时 ada_index 不传
// --model-dir,纯 BM25 照常可用。每个文件流式下载到 .part 临时文件、
// 整文件 SHA256 校验通过后原子改名;不做断点续传,中断/校验不符都
// 删掉临时文件,重试时整文件重下(已就绪的文件跳过,不重复下载)。
// 校验值是探针实测锁定值,下载源换文件会被校验挡下并明示报错,
// 不会把对不上的文件留给 ada_index 加载。模型文件不进仓库。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// IndexHelperPluginID 是 agent 侧索引工具插件的 id:归全局级(见
// docs/plugin-levels.md),启停走批 B 三态覆盖(全局默认 + 每机器人
// 覆盖),宿主反向 handler 按它做有效启停判定。
const IndexHelperPluginID = "index-helper"

// IndexModelName 是语义索引模型的目录名与展示名。
const IndexModelName = "potion-code-16M-v2"

// indexModelBaseURL 是模型文件的下载根;测试用 httptest 替换,不真连外网。
const indexModelBaseURL = "https://huggingface.co/minishlab/potion-code-16M-v2/resolve/main"

// indexModelFile 是一个待下载文件的锁定校验值。
type indexModelFile struct {
	Name   string
	SHA256 string
}

// indexModelFiles 是模型文件清单与 SHA256 锁定值(探针实测)。
var indexModelFiles = []indexModelFile{
	{Name: "config.json", SHA256: "148e5691a6fcc553437156859701fba017a1ba5d340b170f17e0f3668fb861a7"},
	{Name: "modules.json", SHA256: "a68dcbed0429dcdd5bfdca92b0b03cc30d09122c0a3fcf4758787d4b244e45b2"},
	{Name: "tokenizer.json", SHA256: "107bbdcbad4bff1d299b7a4c3a2fb17c52890688b7dd0e4c9deab79d3c4f3d45"},
	{Name: "model.safetensors", SHA256: "75cf7a6c2171b230ad19b1e7d8e0b1aee86da5a02af8e7cacedd9921d227623c"},
}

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
	DoneBytes  int64  // 当前文件已下载字节
	TotalBytes int64  // 当前文件总字节;服务器没给 Content-Length 时为 0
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

// IndexModelDir 是模型落盘目录:数据目录 models/potion-code-16M-v2/。
// 数据目录拿不到时返回空串(模型无处落盘,按未就绪处理)。
func (a *App) IndexModelDir() string {
	dir := a.DataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "models", IndexModelName)
}

// indexModelManager 是下载状态机;App 懒建一份,设置页与插件宿主共用。
type indexModelManager struct {
	dir     string
	baseURL string
	client  *http.Client
	files   []indexModelFile
	// onChange 在进度/状态变化时回调(已节流),供界面重绘与宿主刷新
	// ada_index 启动参数;回调里不要阻塞。
	onChange func()

	mu          sync.Mutex
	downloading bool
	cancel      context.CancelFunc
	file        string
	done        int64
	total       int64
	err         string
	// verified 记录本进程内已校验通过的文件名 -> 校验时的文件大小;
	// 就绪判定靠它 + 文件仍在,避免每帧把 33MB 模型重算一遍哈希。
	verified map[string]int64
}

func newIndexModelManager(dir string, onChange func()) *indexModelManager {
	return &indexModelManager{
		dir:      dir,
		baseURL:  indexModelBaseURL,
		client:   &http.Client{},
		files:    indexModelFiles,
		onChange: onChange,
		verified: map[string]int64{},
	}
}

// status 返回当前快照。文件齐全但本进程没校验过时(重启后模型已在
// 盘上)不在这里算哈希——那会卡住调用方;verifyOnDisk 在后台补校验,
// 校验完成前按未就绪报,ada_index 先纯 BM25,校验通过后经 onChange
// 刷新启动参数。校验不符的文件直接删除并报错,不留坏模型。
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

// readyLocked 报告全部文件都在盘上且本进程校验通过。调用方持 mu。
func (m *indexModelManager) readyLocked() bool {
	if m.dir == "" {
		return false
	}
	for _, f := range m.files {
		size, ok := m.verified[f.Name]
		if !ok {
			return false
		}
		info, err := os.Stat(filepath.Join(m.dir, f.Name))
		if err != nil || info.IsDir() || info.Size() != size {
			return false
		}
	}
	return true
}

// startDownload 后台下载缺失文件;已在下载或已就绪时是空操作。
// 返回是否真的启动了下载。
func (m *indexModelManager) startDownload() bool {
	m.mu.Lock()
	if m.downloading || m.readyLocked() {
		m.mu.Unlock()
		return false
	}
	if m.dir == "" {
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

// cancelDownload 中止进行中的下载(关开关时);临时文件由下载协程清理。
func (m *indexModelManager) cancelDownload() {
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// download 逐个下载未校验通过的文件;任一失败整批停下并记错误,
// 已就绪的文件保留,重试只补缺的(失败文件整文件重下,不续传)。
func (m *indexModelManager) download(ctx context.Context) {
	err := m.downloadAll(ctx)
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
	}
	m.mu.Unlock()
	m.notify()
}

func (m *indexModelManager) downloadAll(ctx context.Context) error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return fmt.Errorf("建模型目录失败: %w", err)
	}
	for _, f := range m.files {
		if m.fileVerified(f) {
			continue
		}
		// 盘上有同名文件但没校验过(上次下载后重启):先校验,
		// 对得上就免下载,对不上删掉重下。
		if ok, err := m.verifyOnDisk(f); err != nil {
			return err
		} else if ok {
			continue
		}
		if err := m.downloadFile(ctx, f); err != nil {
			return err
		}
	}
	return nil
}

// fileVerified 报告文件已在本进程校验通过且仍在盘上。
func (m *indexModelManager) fileVerified(f indexModelFile) bool {
	m.mu.Lock()
	size, ok := m.verified[f.Name]
	m.mu.Unlock()
	if !ok {
		return false
	}
	info, err := os.Stat(filepath.Join(m.dir, f.Name))
	return err == nil && !info.IsDir() && info.Size() == size
}

// verifyOnDisk 校验盘上已有文件:不存在返回 (false,nil) 待下载;
// 哈希对上登记 verified 返回 (true,nil);对不上删除文件并报错
// (重试时整文件重下)——坏文件不留给 ada_index,也不静默吞掉。
func (m *indexModelManager) verifyOnDisk(f indexModelFile) (bool, error) {
	path := filepath.Join(m.dir, f.Name)
	sum, size, err := hashModelFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("读模型文件 %s 失败: %w", f.Name, err)
	}
	if sum != f.SHA256 {
		_ = os.Remove(path)
		return false, fmt.Errorf("模型文件 %s 校验不符(SHA256 %s),已删除,请重试", f.Name, sum)
	}
	m.mu.Lock()
	m.verified[f.Name] = size
	m.mu.Unlock()
	return true, nil
}

// downloadFile 流式下载一个文件到 .part,边下边算 SHA256,整文件
// 校验通过才原子改名到正式名;任何失败都删掉 .part,不留半成品。
func (m *indexModelManager) downloadFile(ctx context.Context, f indexModelFile) error {
	url := strings.TrimSuffix(m.baseURL, "/") + "/" + f.Name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("下载 %s 失败: %w", f.Name, err)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("下载 %s 失败: %w", f.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 %s 失败: 服务器返回 %s", f.Name, resp.Status)
	}
	part := filepath.Join(m.dir, f.Name+".part")
	out, err := os.Create(part)
	if err != nil {
		return fmt.Errorf("写模型文件 %s 失败: %w", f.Name, err)
	}
	m.setProgress(f.Name, 0, resp.ContentLength)
	h := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(out, h), &progressReader{
		r: resp.Body,
		onProgress: func(n int64) {
			m.setProgress(f.Name, n, resp.ContentLength)
		},
	})
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(part)
		return fmt.Errorf("下载 %s 中断: %w(重试将整文件重下)", f.Name, copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(part)
		return fmt.Errorf("写模型文件 %s 失败: %w", f.Name, closeErr)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != f.SHA256 {
		_ = os.Remove(part)
		return fmt.Errorf("模型文件 %s 校验不符(SHA256 %s),已删除,请重试", f.Name, sum)
	}
	if err := os.Rename(part, filepath.Join(m.dir, f.Name)); err != nil {
		_ = os.Remove(part)
		return fmt.Errorf("落盘模型文件 %s 失败: %w", f.Name, err)
	}
	m.mu.Lock()
	m.verified[f.Name] = written
	m.mu.Unlock()
	return nil
}

// setProgress 更新进度并节流通知:每 256KB 或文件切换才回调,
// 避免下载回调把界面重绘打满。
func (m *indexModelManager) setProgress(file string, done, total int64) {
	m.mu.Lock()
	changed := file != m.file || done-m.done >= 256<<10 || (total > 0 && done >= total)
	m.file, m.done, m.total = file, done, total
	m.mu.Unlock()
	if changed {
		m.notify()
	}
}

func (m *indexModelManager) notify() {
	if m.onChange != nil {
		m.onChange()
	}
}

// progressReader 统计已读字节并回调。
type progressReader struct {
	r          io.Reader
	n          int64
	onProgress func(n int64)
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 {
		p.n += int64(n)
		if p.onProgress != nil {
			p.onProgress(p.n)
		}
	}
	return n, err
}

// hashFile 算文件 SHA256 与大小。
func hashModelFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

// —— App 侧入口 ——

// indexModel 返回 App 的模型管理器(懒建)。onChange 广播给监听者:
// 界面重绘 + 插件宿主刷新 ada_index 启动参数。
func (a *App) indexModel() *indexModelManager {
	a.indexModelMu.Lock()
	defer a.indexModelMu.Unlock()
	if a.indexModelMgr == nil {
		a.indexModelMgr = newIndexModelManager(a.IndexModelDir(), a.notifyIndexModelChanged)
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
