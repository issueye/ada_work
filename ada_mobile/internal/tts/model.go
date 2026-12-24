package tts

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Kokoro 多语言 int8 模型包（sherpa-onnx 官方 tts-models 发布）。
// 包约 140MB（147052523 字节），Kokoro 与 sherpa-onnx 均
// Apache-2.0；包内顶层目录 kokoro-int8-multi-lang-v1_1/，含
// model.int8.onnx、voices.bin、tokens.txt、lexicon-*.txt、
// *-zh.fst、dict/、espeak-ng-data/、LICENSE。
const (
	ModelName    = "kokoro-int8-multi-lang-v1_1"
	ModelURL     = "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/kokoro-int8-multi-lang-v1_1.tar.bz2"
	ModelSize    = int64(147052523)
	ModelSHA256  = "259c9c8bc906d6078e4e0570421885dabb68b539c2f970fcbb890a58eeaf3e9c"
	modelArchive = ModelName + ".tar.bz2"
)

// ModelKeyFiles 是判定模型就绪必需的关键文件（相对模型目录）。
var ModelKeyFiles = []string{"model.int8.onnx", "voices.bin", "tokens.txt", "lexicon-zh.txt"}

// ModelState 是模型下载状态机：未下载/下载中/校验解压中/就绪/失败。
type ModelState int

const (
	StateNotDownloaded ModelState = iota
	StateDownloading
	StateVerifying // SHA256 校验 + 解压
	StateReady
	StateFailed // 可重试（.part 保留时重试会断点续传）
)

// ModelStatus 是一次状态快照，供 UI 展示进度/失败原因。
type ModelStatus struct {
	State      ModelState
	Downloaded int64
	Total      int64
	Err        string
}

// Percent 返回下载进度百分比 [0,100]；就绪为 100。
func (s ModelStatus) Percent() int {
	if s.State == StateReady {
		return 100
	}
	if s.Total <= 0 {
		return 0
	}
	p := int(s.Downloaded * 100 / s.Total)
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// ModelManager 管理模型包的断点续传下载、SHA256 校验与解压。
// 目录布局：<baseDir>/tts/kokoro-int8-multi-lang-v1_1 为模型目录
// （baseDir 是配置目录，与 mobile.json 同目录）；下载中的包落在
// <baseDir>/tts/*.tar.bz2.part，校验解压成功后删除包文件，只留
// 模型目录，避免 140MB 双份占用。
type ModelManager struct {
	baseDir string
	url     string
	size    int64
	sha256  string
	client  *http.Client

	mu     sync.Mutex
	status ModelStatus
	cancel context.CancelFunc
	onProg func(ModelStatus)
	lastAt time.Time
	lastPc int
}

// NewModelManager 以配置目录为基目录创建模型管理器。
func NewModelManager(baseDir string) *ModelManager {
	return &ModelManager{
		baseDir: baseDir,
		url:     ModelURL,
		size:    ModelSize,
		sha256:  ModelSHA256,
		client:  &http.Client{},
		status:  ModelStatus{State: StateNotDownloaded, Total: ModelSize},
	}
}

// ModelDir 返回解压后的模型目录（传给原生 speak 的 modelDir）。
func (m *ModelManager) ModelDir() string {
	return filepath.Join(m.baseDir, "tts", ModelName)
}

func (m *ModelManager) partPath() string {
	return filepath.Join(m.baseDir, "tts", modelArchive+".part")
}

// ModelReady 判定模型目录关键文件是否齐全（存在且非空）。
func ModelReady(dir string) bool {
	if dir == "" {
		return false
	}
	for _, name := range ModelKeyFiles {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.IsDir() || info.Size() == 0 {
			return false
		}
	}
	return true
}

// Status 返回当前状态快照。
func (m *ModelManager) Status() ModelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Refresh 按磁盘实际状态刷新：模型齐全→就绪；下载/校验中不打扰；
// 其余保留失败信息或回到未下载（带 .part 已下载字节数供 UI 提示续传）。
func (m *ModelManager) Refresh() ModelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.State == StateDownloading || m.status.State == StateVerifying {
		return m.status
	}
	if ModelReady(m.ModelDir()) {
		m.status = ModelStatus{State: StateReady, Downloaded: m.size, Total: m.size}
		return m.status
	}
	if m.status.State != StateFailed {
		m.status = ModelStatus{State: StateNotDownloaded, Total: m.size}
		if info, err := os.Stat(m.partPath()); err == nil {
			m.status.Downloaded = info.Size()
		}
	}
	return m.status
}

// Start 在后台开始下载（已就绪直接回就绪；下载中重复调用报错）。
// onUpdate 收到节流后的进度回调（百分比变化或状态变化时），回调
// 在下载 goroutine 触发，上层须自行切回 UI 线程。
func (m *ModelManager) Start(onUpdate func(ModelStatus)) error {
	m.mu.Lock()
	if m.status.State == StateDownloading || m.status.State == StateVerifying {
		m.mu.Unlock()
		return errors.New("语音模型正在下载")
	}
	if ModelReady(m.ModelDir()) {
		m.status = ModelStatus{State: StateReady, Downloaded: m.size, Total: m.size}
		st := m.status
		m.mu.Unlock()
		if onUpdate != nil {
			onUpdate(st)
		}
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.onProg = onUpdate
	m.lastPc = -1
	m.status = ModelStatus{State: StateDownloading, Total: m.size}
	if info, err := os.Stat(m.partPath()); err == nil {
		m.status.Downloaded = info.Size()
	}
	m.mu.Unlock()
	m.emit(true)
	go func() {
		err := m.download(ctx)
		m.mu.Lock()
		m.cancel = nil
		switch {
		case err == nil:
			m.status = ModelStatus{State: StateReady, Downloaded: m.size, Total: m.size}
		case errors.Is(err, context.Canceled):
			// 取消回未下载，.part 保留，下次下载断点续传。
			m.status = ModelStatus{State: StateNotDownloaded, Total: m.size}
			if info, serr := os.Stat(m.partPath()); serr == nil {
				m.status.Downloaded = info.Size()
			}
		default:
			m.status = ModelStatus{State: StateFailed, Total: m.size, Err: err.Error()}
			if info, serr := os.Stat(m.partPath()); serr == nil {
				m.status.Downloaded = info.Size()
			}
		}
		m.mu.Unlock()
		m.emit(true)
	}()
	return nil
}

// Cancel 取消进行中的下载；.part 保留供下次续传。空闲时空操作。
func (m *ModelManager) Cancel() {
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// emit 节流回调：force 或百分比变化、且距上次至少 200ms 时才回调，
// 避免 140MB 下载把 UI 线程刷满。状态变化由调用方 force。
func (m *ModelManager) emit(force bool) {
	m.mu.Lock()
	st, fn := m.status, m.onProg
	pc := st.Percent()
	now := time.Now()
	if !force && (pc == m.lastPc || now.Sub(m.lastAt) < 200*time.Millisecond) {
		m.mu.Unlock()
		return
	}
	m.lastPc, m.lastAt = pc, now
	m.mu.Unlock()
	if fn != nil {
		fn(st)
	}
}

func (m *ModelManager) setState(state ModelState, downloaded int64) {
	m.mu.Lock()
	m.status.State = state
	if downloaded >= 0 {
		m.status.Downloaded = downloaded
	}
	m.mu.Unlock()
	m.emit(true)
}

// download 是同步核心：续传下载→SHA256 校验→解压就绪判定。
func (m *ModelManager) download(ctx context.Context) error {
	ttsDir := filepath.Join(m.baseDir, "tts")
	if err := os.MkdirAll(ttsDir, 0o755); err != nil {
		return fmt.Errorf("创建模型目录失败: %w", err)
	}
	part := m.partPath()
	var have int64
	if info, err := os.Stat(part); err == nil {
		have = info.Size()
	}
	if have > m.size {
		_ = os.Remove(part)
		have = 0
	}
	if have < m.size {
		if err := m.fetch(ctx, part, have); err != nil {
			return err
		}
	}
	m.setState(StateVerifying, m.size)
	if err := verifySHA256(part, m.sha256); err != nil {
		// 哈希不符说明包已损坏/被换，删包报错，重试从头下。
		_ = os.Remove(part)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.extract(part, ttsDir); err != nil {
		return err
	}
	_ = os.Remove(part)
	if !ModelReady(m.ModelDir()) {
		return errors.New("模型解压后关键文件不齐全，请重试")
	}
	return nil
}

// fetch 把包下载到 .part：已有 have 字节时发 Range 续传；服务器
// 不支持 Range（回 200）则截断重下；416 且本地已满直接返回。
func (m *ModelManager) fetch(ctx context.Context, part string, have int64) error {
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url, nil)
		if err != nil {
			return err
		}
		if have > 0 {
			req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
		}
		resp, err := m.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("下载语音模型失败: %w", err)
		}
		switch {
		case resp.StatusCode == http.StatusPartialContent && have > 0:
			if start, ok := contentRangeStart(resp.Header.Get("Content-Range")); !ok || start != have {
				resp.Body.Close()
				// 续传偏移对不上：删掉重下一次，避免拼出坏包。
				_ = os.Remove(part)
				have = 0
				continue
			}
		case resp.StatusCode == http.StatusOK:
			have = 0 // 服务器不支持 Range（或从头下）：截断重写
		case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have >= m.size:
			resp.Body.Close()
			return nil
		default:
			resp.Body.Close()
			return fmt.Errorf("下载语音模型失败: 服务器返回 %s", resp.Status)
		}
		err = m.writePart(ctx, part, have, resp.Body)
		resp.Body.Close()
		return err
	}
	return errors.New("下载语音模型失败: 服务器续传响应异常，请重试")
}

func (m *ModelManager) writePart(ctx context.Context, part string, have int64, body io.Reader) error {
	flag := os.O_CREATE | os.O_WRONLY
	if have > 0 {
		flag |= os.O_APPEND
	} else {
		flag |= os.O_TRUNC
	}
	f, err := os.OpenFile(part, flag, 0o644)
	if err != nil {
		return fmt.Errorf("写入模型包失败: %w", err)
	}
	defer f.Close()
	buf := make([]byte, 64*1024)
	done := have
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return fmt.Errorf("写入模型包失败: %w", werr)
			}
			done += int64(n)
			m.mu.Lock()
			m.status.Downloaded = done
			m.mu.Unlock()
			m.emit(false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("下载语音模型中断（已保留进度，可重试续传）: %w", rerr)
		}
	}
	if done != m.size {
		return fmt.Errorf("下载语音模型不完整: 得到 %d 字节，期望 %d 字节（可重试续传）", done, m.size)
	}
	return nil
}

func contentRangeStart(v string) (int64, bool) {
	// 形如 "bytes 123-456/789"。
	v = strings.TrimSpace(strings.TrimPrefix(v, "bytes "))
	dash := strings.IndexByte(v, '-')
	if dash <= 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(v[:dash], 10, 64)
	return n, err == nil
}

func verifySHA256(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打开模型包失败: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("校验模型包失败: %w", err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return errors.New("语音模型校验失败（SHA256 不符），已删除损坏的包，请重试")
	}
	return nil
}

// extract 把 tar.bz2 解到临时目录，防路径穿越、只接受普通文件与
// 目录（链接一律拒绝）；校验关键文件齐全后整目录改名到模型目录，
// 半成品不会冒充就绪。
func (m *ModelManager) extract(part, ttsDir string) error {
	f, err := os.Open(part)
	if err != nil {
		return fmt.Errorf("打开模型包失败: %w", err)
	}
	defer f.Close()
	tmp, err := os.MkdirTemp(ttsDir, ".extract-")
	if err != nil {
		return fmt.Errorf("创建解压临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmp)
	tr := tar.NewReader(bzip2.NewReader(f))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("解压语音模型失败: %w", err)
		}
		target, err := safeJoin(tmp, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("解压语音模型失败: %w", err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("解压语音模型失败: %w", err)
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				return fmt.Errorf("解压语音模型失败: %w", err)
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return fmt.Errorf("解压语音模型失败: %w", copyErr)
			}
			if closeErr != nil {
				return fmt.Errorf("解压语音模型失败: %w", closeErr)
			}
		default:
			return fmt.Errorf("语音模型包含不支持的条目 %q，已拒绝解压", hdr.Name)
		}
	}
	// 包内顶层目录是模型名；也容忍关键文件直接在根目录的包。
	root := filepath.Join(tmp, ModelName)
	if !ModelReady(root) {
		root = tmp
	}
	if !ModelReady(root) {
		return errors.New("语音模型包关键文件不齐全（缺 model.int8.onnx/voices.bin/tokens.txt/lexicon-zh.txt）")
	}
	dest := m.ModelDir()
	if err := os.RemoveAll(dest); err != nil {
		return fmt.Errorf("替换旧模型目录失败: %w", err)
	}
	if root == tmp {
		// 关键文件在包根：临时目录本身改名为模型目录，
		// 之后的 RemoveAll(tmp) 对已改名路径是空操作。
		if err := os.Rename(tmp, dest); err != nil {
			return fmt.Errorf("安装语音模型失败: %w", err)
		}
		return nil
	}
	if err := os.Rename(root, dest); err != nil {
		return fmt.Errorf("安装语音模型失败: %w", err)
	}
	return nil
}

// safeJoin 把 tar 条目名安全拼到 root 下，拒绝绝对路径与 .. 穿越。
func safeJoin(root, name string) (string, error) {
	clean := filepath.Clean("/" + strings.ReplaceAll(name, "\\", "/"))
	if clean == "/" {
		return root, nil
	}
	target := filepath.Join(root, clean)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("语音模型包含路径穿越条目 %q，已拒绝解压", name)
	}
	// Clean("/"+name) 会把 ../x 折成 /x 而非拒绝；显式检查原始
	// 条目中的 .. 段，穿越条目必须报错而不是被悄悄改名落盘。
	for _, seg := range strings.Split(strings.ReplaceAll(name, "\\", "/"), "/") {
		if seg == ".." {
			return "", fmt.Errorf("语音模型包含路径穿越条目 %q，已拒绝解压", name)
		}
	}
	if strings.HasPrefix(name, "/") || filepath.IsAbs(name) {
		return "", fmt.Errorf("语音模型包含绝对路径条目 %q，已拒绝解压", name)
	}
	return target, nil
}
