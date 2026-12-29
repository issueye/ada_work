package hostmod

// ada:jobs 的宿主实现:后台命令(经 shell seam 与同一条策略链)。
//
// 不是第二条执行路径:job 的 shell.Run 与前台命令走同一个 shell 链(guard/
// sandbox/approval/workspace 全部照常);宿主只负责「在后台跑、记状态、带回输出」。
// job 状态在 agent 进程内存里,进程重启即丢。

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/shell"
)

const (
	jobsDefaultTimeout    = 10 * time.Minute
	jobsMaxTimeout        = 30 * time.Minute
	jobsMaxConcurrent     = 4
	jobsWaitLimit         = 5 * time.Minute
	jobsMaxJSONOutputSize = 64 << 10 // 单次 JSON 里的 stdout/stderr 上限
)

// jobsSpec 是 ada:jobs.run 的参数(program/args 来自插件配置)。
type jobsSpec struct {
	Command       string   `json:"command"`
	Label         string   `json:"label,omitempty"`
	Cwd           string   `json:"cwd,omitempty"`
	TimeoutMs     int64    `json:"timeoutMs,omitempty"`
	Program       string   `json:"program,omitempty"`
	Args          []string `json:"args,omitempty"`
	MaxConcurrent int      `json:"maxConcurrent,omitempty"`
}

type bgJob struct {
	id       string
	session  string
	label    string
	command  string
	started  time.Time
	done     chan struct{}
	cancel   context.CancelFunc
	status   string
	exitCode int
	stdout   []byte
	stderr   []byte
	errText  string
	duration time.Duration
	// timeout 是实际生效超时上限(默认/钳制后),clamped/defaulted
	// 标记宿主替调用方定的值,随 job JSON 明示。
	timeout   time.Duration
	clamped   bool
	defaulted bool
	notified  bool
}

// jobJSON 是给脚本的稳定形状;输出按 jobsMaxJSONOutputSize 截断。
type jobJSON struct {
	ID         string `json:"id"`
	Session    string `json:"session,omitempty"`
	Label      string `json:"label,omitempty"`
	Command    string `json:"command,omitempty"`
	Status     string `json:"status"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	Error      string `json:"error,omitempty"`
	Started    string `json:"started,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	// TimeoutMs 实际生效超时上限;TimeoutClamped/Defaulted 明示
	// 宿主钳制/默认,background 与 run_shell 同口径。
	TimeoutMs        int64 `json:"timeoutMs,omitempty"`
	TimeoutClamped   bool  `json:"timeoutClamped,omitempty"`
	TimeoutDefaulted bool  `json:"timeoutDefaulted,omitempty"`
	Notified         bool  `json:"notified,omitempty"`
}

type jobManager struct {
	mu     sync.Mutex
	jobs   map[string]*bgJob
	seq    atomic.Uint64
	closed bool
}

// defaultBackgroundShell 与 shell-helper 的 Windows 默认一致:模型按 PowerShell 语法写命令,
// 后台通道不能悄悄回落到 cmd.exe /C;其它平台仍用 /bin/sh -c。
func defaultBackgroundShell() (string, []string) {
	if runtime.GOOS == "windows" {
		return "powershell.exe", []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command"}
	}
	return "/bin/sh", []string{"-c"}
}

func newJobManager() *jobManager {
	return &jobManager{jobs: map[string]*bgJob{}}
}

// run 启动一个后台 job;返回 job JSON。
func (m *jobManager) run(ctx context.Context, chain *shell.Chain, specJSON, sessionID string) (string, error) {
	if chain == nil {
		return "", fmt.Errorf("shell 服务不可用:请挂载 seam-shell 与 shell provider")
	}
	if sessionID == "" {
		return "", fmt.Errorf("后台任务需要会话上下文")
	}
	var spec jobsSpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return "", fmt.Errorf("后台任务参数不是合法 JSON: %w", err)
	}
	command := strings.TrimSpace(spec.Command)
	if command == "" {
		return "", fmt.Errorf("command 不能为空")
	}
	program := strings.TrimSpace(spec.Program)
	args := spec.Args
	if program == "" {
		program, args = defaultBackgroundShell()
	}
	// 超时强制同 run_shell:不给走宿主默认上限,给过大钳制,
	// 实际值随 job 明示,不无限等待。
	timeout := time.Duration(spec.TimeoutMs) * time.Millisecond
	clamped, defaulted := false, false
	if timeout <= 0 {
		timeout, defaulted = jobsDefaultTimeout, true
	}
	if timeout > jobsMaxTimeout {
		timeout, clamped = jobsMaxTimeout, true
	}
	limit := spec.MaxConcurrent
	if limit <= 0 {
		limit = jobsMaxConcurrent
	}
	cmd := shell.Command{Program: program, Args: append(append([]string{}, args...), command), Timeout: timeout}
	if cwd := strings.TrimSpace(spec.Cwd); cwd != "" {
		cmd.Dir = shell.Path(cwd)
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", fmt.Errorf("插件已卸载")
	}
	running := 0
	for _, j := range m.jobs {
		if j.status == "running" {
			running++
		}
	}
	if running >= limit {
		m.mu.Unlock()
		return "", fmt.Errorf("后台任务已达上限 %d;先 wait/status 或等一个完成", limit)
	}
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	j := &bgJob{
		id: fmt.Sprintf("job-%d", m.seq.Add(1)), session: sessionID,
		label: strings.TrimSpace(spec.Label), command: command,
		started: time.Now(), done: make(chan struct{}), cancel: cancel, status: "running",
		timeout: timeout, clamped: clamped, defaulted: defaulted,
	}
	m.jobs[j.id] = j
	m.mu.Unlock()

	go m.execute(jobCtx, chain, j, cmd)
	return marshalJob(j), nil
}

func (m *jobManager) execute(ctx context.Context, chain *shell.Chain, j *bgJob, cmd shell.Command) {
	defer close(j.done)
	svc, err := chain.Get()
	var res shell.Result
	if err == nil {
		res, err = svc.Run(ctx, cmd)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	j.stdout, j.stderr = res.Stdout, res.Stderr
	j.exitCode = res.ExitCode
	j.duration = res.Duration
	switch {
	case err == nil:
		j.status = "completed"
	case seamerr.Is(err, shell.CodeTimeout):
		// 结构化超时:上限+已运行+命令摘要+输出尾段,明示换路。
		j.status = "timeout"
		j.errText = fmt.Sprintf(
			"后台命令超时被终止(超时上限 %s,已运行 %s,进程树已杀);命令: %s;最后输出尾段: %s;不要原样重试,拆小范围或缩短单次工作量",
			j.timeout.Round(time.Millisecond), j.duration.Round(time.Millisecond),
			outputTail([]byte(j.command), 200),
			outputTail(append(append([]byte{}, j.stdout...), j.stderr...), 2000))
	case ctx.Err() != nil:
		j.status = "canceled"
		j.errText = err.Error()
	default:
		j.status = "failed"
		j.errText = err.Error()
	}
}

// find 返回属于该会话的 job;跨会话按「找不到」处理(不泄露别人的任务)。
func (m *jobManager) find(id, sessionID string) *bgJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil || (sessionID != "" && j.session != sessionID) {
		return nil
	}
	return j
}

func (m *jobManager) get(id, sessionID string) (string, error) {
	if m.find(id, sessionID) == nil {
		return "", fmt.Errorf("找不到后台任务 %s", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j.status != "running" {
		j.notified = true
	}
	return marshalJob(j), nil
}

func (m *jobManager) list(includeDone bool, sessionID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]jobJSON, 0, len(m.jobs))
	for _, j := range m.jobs {
		if sessionID != "" && j.session != sessionID {
			continue
		}
		if !includeDone && j.status != "running" {
			continue
		}
		out = append(out, jobView(j))
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Started < out[k].Started })
	body, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("ada:jobs.list 编码失败: %w", err)
	}
	return string(body), nil
}

func (m *jobManager) wait(ctx context.Context, id, sessionID string, timeoutMs int64) (string, error) {
	j := m.find(id, sessionID)
	if j == nil {
		return "", fmt.Errorf("找不到后台任务 %s", id)
	}
	// wait 同样不无限等:不给走上限,给过大钳制到上限。
	wait := jobsWaitLimit
	if timeoutMs > 0 {
		wait = time.Duration(timeoutMs) * time.Millisecond
		if wait > jobsWaitLimit {
			wait = jobsWaitLimit
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-j.done:
	case <-timer.C:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if j.status != "running" {
		j.notified = true
	}
	return marshalJob(j), nil
}

func (m *jobManager) cancel(id, sessionID string) (string, error) {
	j := m.find(id, sessionID)
	if j == nil {
		return "", fmt.Errorf("找不到后台任务 %s", id)
	}
	m.mu.Lock()
	running := j.status == "running"
	cancel := j.cancel
	m.mu.Unlock()
	if running && cancel != nil {
		cancel()
	}
	body, err := json.Marshal(map[string]any{"id": id, "running": running})
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// takeCompleted 返回该会话「已结束且未投递」的 job,并标记已投递。
func (m *jobManager) takeCompleted(sessionID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]jobJSON, 0)
	for _, j := range m.jobs {
		if sessionID == "" || j.session != sessionID || j.status == "running" || j.notified {
			continue
		}
		j.notified = true
		out = append(out, jobView(j))
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Started < out[k].Started })
	body, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("ada:jobs.takeCompleted 编码失败: %w", err)
	}
	return string(body), nil
}

func (m *jobManager) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, j := range m.jobs {
		if j.cancel != nil {
			j.cancel()
		}
	}
}

func marshalJob(j *bgJob) string {
	body, _ := json.Marshal(jobView(j))
	return string(body)
}

func jobView(j *bgJob) jobJSON {
	out := jobJSON{
		ID: j.id, Session: j.session, Label: j.label, Command: j.command,
		Status: j.status, ExitCode: j.exitCode,
		Stdout: clipJobOutput(string(j.stdout)), Stderr: clipJobOutput(string(j.stderr)),
		Error: j.errText, DurationMs: j.duration.Milliseconds(), Notified: j.notified,
		TimeoutMs: j.timeout.Milliseconds(), TimeoutClamped: j.clamped,
		TimeoutDefaulted: j.defaulted,
	}
	if !j.started.IsZero() {
		out.Started = j.started.UTC().Format(time.RFC3339)
	}
	return out
}

func clipJobOutput(s string) string {
	if utf8.RuneCountInString(s) <= jobsMaxJSONOutputSize {
		return s
	}
	return string([]rune(s)[:jobsMaxJSONOutputSize]) + "…"
}
