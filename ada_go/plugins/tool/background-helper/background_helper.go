// Package backgroundhelper 是 `tool/background-helper`:把命令/脚本放到后台执行,
// 让模型拿到 job id 后继续当前轮;完成结果在下一次 llm/request 自动注入同一会话。
//
// 执行仍走 seam/shell:命令经过 shell-local/shell-guard/sandbox 与 workspace 绑定;
// 本插件只做「什么时候开始、怎么查询、什么时候把结果带回上下文」。
//
// 边界:
//   - job 状态在 agent 进程内存里,进程重启即丢;跨重启的持久任务应走 jobs/seam。
//   - 取消只作用于该 job 的 ctx;用户点「停止生成」不会杀掉已启动的后台任务。
package backgroundhelper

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

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "background-helper"

const (
	runTool    = "background_run"
	statusTool = "background_status"
	listTool   = "background_list"
	waitTool   = "background_wait"
	cancelTool = "background_cancel"

	defaultMaxConcurrent = 4
	defaultTimeout       = 10 * time.Minute
	defaultMaxTimeout    = 30 * time.Minute
	defaultMaxOutput     = 16 << 10
	waitLimit            = 5 * time.Minute
)

type config struct {
	Program                string   `json:"program,omitempty"`
	Args                   []string `json:"args,omitempty"`
	MaxConcurrent          int      `json:"maxConcurrent,omitempty"`
	DefaultTimeoutSeconds  int      `json:"defaultTimeoutSeconds,omitempty"`
	MaxTimeoutSeconds      int      `json:"maxTimeoutSeconds,omitempty"`
	MaxInjectBytes         int      `json:"maxInjectBytes,omitempty"`
	InjectCompletedResults *bool    `json:"injectCompletedResults,omitempty"`
}

type job struct {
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
	notified bool
}

type manager struct {
	chain    *seamshell.Chain
	shell    seamshell.Shell
	program  string
	args     []string
	maxConc  int
	timeout  time.Duration
	maxTime  time.Duration
	maxBytes int
	inject   bool

	seq  atomic.Uint64
	mu   sync.Mutex
	jobs map[string]*job
}

// Plugin 返回 background-helper:注入 tools 与 shell,注册 5 个工具并监听 llm/request。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "background-helper: 解析配置失败: %v", err)
		}
		reg, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		chainVal, err := kernel.Service[*seamshell.Chain](ctx, "shell")
		if err != nil {
			return nil, err
		}
		m := newManager(chainVal, conf)
		defs := []tools.ToolDef{runDef(), statusDef(), listDef(), waitDef(), cancelDef()}
		var disposers []kernel.Dispose
		for _, def := range defs {
			d, rerr := reg.Register(m.bind(def))
			if rerr != nil {
				for _, prior := range disposers {
					_ = prior(context.Background())
				}
				return nil, rerr
			}
			disposers = append(disposers, d)
		}
		waterfall := ctx.OnWaterfall(seamllm.EventRequest, m.injectResults, kernel.WithPriority(150))
		return func(c context.Context) error {
			_ = waterfall(c)
			m.close()
			var first error
			for i := len(disposers) - 1; i >= 0; i-- {
				if err := disposers[i](c); err != nil && first == nil {
					first = err
				}
			}
			return first
		}, nil
	}).WithInject("tools", "shell")
}

func newManager(chain *seamshell.Chain, conf config) *manager {
	program := strings.TrimSpace(conf.Program)
	if program == "" {
		if runtime.GOOS == "windows" {
			program = "cmd.exe"
		} else {
			program = "/bin/sh"
		}
	}
	args := conf.Args
	if len(args) == 0 {
		if runtime.GOOS == "windows" {
			args = []string{"/C"}
		} else {
			args = []string{"-c"}
		}
	}
	maxConc := conf.MaxConcurrent
	if maxConc <= 0 {
		maxConc = defaultMaxConcurrent
	}
	timeout := time.Duration(conf.DefaultTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxTimeout := time.Duration(conf.MaxTimeoutSeconds) * time.Second
	if maxTimeout <= 0 {
		maxTimeout = defaultMaxTimeout
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}
	maxBytes := conf.MaxInjectBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxOutput
	}
	inject := true
	if conf.InjectCompletedResults != nil {
		inject = *conf.InjectCompletedResults
	}
	return &manager{
		chain: chain, program: program, args: args,
		maxConc: maxConc, timeout: timeout, maxTime: maxTimeout, maxBytes: maxBytes,
		inject: inject, jobs: map[string]*job{},
	}
}

func (m *manager) bind(def tools.ToolDef) tools.ToolDef {
	switch def.Name {
	case runTool:
		def.Handler = m.run
	case statusTool:
		def.Handler = m.status
	case listTool:
		def.Handler = m.list
	case waitTool:
		def.Handler = m.wait
	case cancelTool:
		def.Handler = m.cancelJob
	}
	return def
}

func (m *manager) run(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		Command        string `json:"command"`
		Label          string `json:"label"`
		Cwd            string `json:"cwd"`
		TimeoutSeconds int    `json:"timeoutSeconds"`
	}
	if err := jsonArgs(call.Args, &args); err != nil {
		return fail("参数解析失败: " + err.Error()), nil
	}
	command := strings.TrimSpace(args.Command)
	if command == "" {
		return fail("command 不能为空"), nil
	}
	timeout := m.timeout
	if args.TimeoutSeconds > 0 {
		timeout = time.Duration(args.TimeoutSeconds) * time.Second
	}
	if timeout > m.maxTime {
		timeout = m.maxTime
	}
	cmd := seamshell.Command{
		Program: m.program,
		Args:    append(append([]string{}, m.args...), command),
		Timeout: timeout,
	}
	if strings.TrimSpace(args.Cwd) != "" {
		cmd.Dir = seamshell.Path(strings.TrimSpace(args.Cwd))
	}
	shell, err := m.getShell()
	if err != nil {
		return fail("shell 未就绪: " + err.Error()), nil
	}
	m.mu.Lock()
	running := 0
	for _, j := range m.jobs {
		if j.status == "running" {
			running++
		}
	}
	if running >= m.maxConc {
		m.mu.Unlock()
		return fail(fmt.Sprintf("后台任务已达上限 %d;先 wait/status 或等一个完成", m.maxConc)), nil
	}
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	j := &job{
		id: fmt.Sprintf("job-%d", m.seq.Add(1)), session: call.SessionID,
		label: strings.TrimSpace(args.Label), command: command,
		started: time.Now(), done: make(chan struct{}), cancel: cancel,
		status: "running",
	}
	m.jobs[j.id] = j
	m.mu.Unlock()
	go m.execute(jobCtx, j, cmd, shell)
	return ok(fmt.Sprintf("已启动后台任务 %s\n命令: %s\n超时: %s\n它不会阻塞本轮;用 %s id=%s 查询,完成后结果会自动进入下一轮上下文。",
		j.id, command, timeout, statusTool, j.id)), nil
}

func (m *manager) execute(ctx context.Context, j *job, cmd seamshell.Command, shell seamshell.Shell) {
	defer close(j.done)
	res, err := shell.Run(ctx, cmd)
	m.mu.Lock()
	defer m.mu.Unlock()
	j.stdout = res.Stdout
	j.stderr = res.Stderr
	j.exitCode = res.ExitCode
	j.duration = res.Duration
	switch {
	case err == nil:
		j.status = "completed"
	case seamerr.Is(err, seamshell.CodeTimeout):
		j.status = "timeout"
		j.errText = err.Error()
	case ctx.Err() != nil:
		j.status = "canceled"
		j.errText = err.Error()
	default:
		j.status = "failed"
		j.errText = err.Error()
	}
}

func (m *manager) status(_ context.Context, call tools.CallInfo) (tools.Result, error) {
	id, bad := jobID(call.Args)
	if bad != "" {
		return fail(bad), nil
	}
	m.mu.Lock()
	j := m.jobs[id]
	if j == nil {
		m.mu.Unlock()
		return fail("找不到后台任务 " + id), nil
	}
	text := m.render(j)
	if j.status != "running" {
		j.notified = true
	}
	m.mu.Unlock()
	return ok(text), nil
}

func (m *manager) list(_ context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		IncludeDone bool `json:"includeDone"`
	}
	if err := jsonArgs(call.Args, &args); err != nil {
		return fail("参数解析失败: " + err.Error()), nil
	}
	m.mu.Lock()
	jobs := make([]*job, 0, len(m.jobs))
	for _, j := range m.jobs {
		if call.SessionID != "" && j.session != call.SessionID {
			continue
		}
		if !args.IncludeDone && j.status != "running" {
			continue
		}
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].started.Before(jobs[k].started) })
	if len(jobs) == 0 {
		m.mu.Unlock()
		return ok("没有后台任务"), nil
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("后台任务(%d 个):\n", len(jobs)))
	for _, j := range jobs {
		b.WriteString("- ")
		b.WriteString(m.renderLine(j))
		b.WriteString("\n")
	}
	m.mu.Unlock()
	return ok(strings.TrimSpace(b.String())), nil
}

func (m *manager) wait(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	var args struct {
		ID             string `json:"id"`
		TimeoutSeconds int    `json:"timeoutSeconds"`
	}
	if err := jsonArgs(call.Args, &args); err != nil {
		return fail("参数解析失败: " + err.Error()), nil
	}
	id := strings.TrimSpace(args.ID)
	if id == "" {
		return fail("id 不能为空"), nil
	}
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return fail("找不到后台任务 " + id), nil
	}
	wait := waitLimit
	if args.TimeoutSeconds > 0 {
		wait = time.Duration(args.TimeoutSeconds) * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-j.done:
		m.mu.Lock()
		text := m.render(j)
		if j.status != "running" {
			j.notified = true
		}
		m.mu.Unlock()
		return ok(text), nil
	case <-timer.C:
		return ok(fmt.Sprintf("后台任务 %s 仍在运行(已等待 %s);可稍后 status/list 或继续当前工作。", id, wait)), nil
	case <-ctx.Done():
		return fail("等待被取消: " + ctx.Err().Error()), nil
	}
}

func (m *manager) cancelJob(_ context.Context, call tools.CallInfo) (tools.Result, error) {
	id, bad := jobID(call.Args)
	if bad != "" {
		return fail(bad), nil
	}
	m.mu.Lock()
	j := m.jobs[id]
	running := j != nil && j.status == "running"
	m.mu.Unlock()
	if j == nil {
		return fail("找不到后台任务 " + id), nil
	}
	if !running {
		return ok("后台任务 " + id + " 已结束,无需取消"), nil
	}
	if j.cancel != nil {
		j.cancel()
	}
	return ok("已请求取消后台任务 " + id), nil
}

func (m *manager) getShell() (seamshell.Shell, error) {
	m.mu.Lock()
	if m.shell != nil {
		s := m.shell
		m.mu.Unlock()
		return s, nil
	}
	m.mu.Unlock()
	shell, err := m.chain.Get()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.shell = shell
	m.mu.Unlock()
	return shell, nil
}

func (m *manager) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.cancel != nil {
			j.cancel()
		}
	}
}

// injectResults 把未投递的完成结果追加到当前会话的 system 消息。
// 只投递一次:status/wait 已经返回过的任务不会重复注入。
func (m *manager) injectResults(_ context.Context, _ *kernel.Context, input any, next kernel.Next) (any, error) {
	req, ok := input.(*seamllm.Request)
	if !ok || req == nil || req.SessionID == "" || !m.inject {
		return next(input)
	}
	text := m.takeCompleted(req.SessionID)
	if text == "" {
		return next(input)
	}
	msg := seamllm.Message{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: text}}}
	at := 0
	for i, item := range req.Messages {
		if item.Role == seamllm.RoleSystem {
			at = i + 1
			break
		}
	}
	req.Messages = append(req.Messages, seamllm.Message{})
	copy(req.Messages[at+1:], req.Messages[at:])
	req.Messages[at] = msg
	return next(input)
}

func (m *manager) takeCompleted(sessionID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var jobs []*job
	for _, j := range m.jobs {
		if j.session != sessionID || j.status == "running" || j.notified {
			continue
		}
		jobs = append(jobs, j)
	}
	if len(jobs) == 0 {
		return ""
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].started.Before(jobs[k].started) })
	var b strings.Builder
	b.WriteString("【后台任务完成】\n")
	included := make([]*job, 0, len(jobs))
	for _, j := range jobs {
		b.WriteString(m.render(j))
		b.WriteString("\n")
		included = append(included, j)
		if b.Len() >= m.maxBytes {
			b.WriteString("…(其余结果已省略)")
			break
		}
	}
	for _, j := range included {
		j.notified = true
	}
	return clip(b.String(), m.maxBytes)
}

func (m *manager) render(j *job) string {
	var b strings.Builder
	b.WriteString(m.renderLine(j))
	if j.errText != "" {
		b.WriteString("\n错误: ")
		b.WriteString(j.errText)
	}
	b.WriteString("\n输出:\n")
	b.WriteString(clip(output(j), 4000))
	return b.String()
}

func (m *manager) renderLine(j *job) string {
	status := j.status
	if status == "" {
		status = "running"
	}
	var b strings.Builder
	b.WriteString(j.id)
	if j.session != "" {
		b.WriteString(" [session ")
		b.WriteString(j.session)
		b.WriteString("]")
	}
	b.WriteString(" ")
	b.WriteString(status)
	if j.label != "" {
		b.WriteString(" · ")
		b.WriteString(j.label)
	}
	if j.command != "" {
		b.WriteString(" · `")
		b.WriteString(clip(j.command, 80))
		b.WriteString("`")
	}
	if j.status == "running" {
		b.WriteString(fmt.Sprintf(" · %s", time.Since(j.started).Round(time.Second)))
	} else {
		if j.exitCode != 0 {
			b.WriteString(fmt.Sprintf(" · exit=%d", j.exitCode))
		}
		b.WriteString(fmt.Sprintf(" · %s", j.duration.Round(time.Second)))
	}
	return b.String()
}

func output(j *job) string {
	var parts []string
	if len(j.stdout) > 0 {
		parts = append(parts, string(j.stdout))
	}
	if len(j.stderr) > 0 {
		parts = append(parts, "stderr:\n"+string(j.stderr))
	}
	if len(parts) == 0 {
		return "(无输出)"
	}
	return strings.Join(parts, "\n")
}

func clip(s string, n int) string {
	if n <= 0 || len([]rune(s)) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

func jobID(raw []byte) (string, string) {
	var args struct {
		ID string `json:"id"`
	}
	if err := jsonArgs(raw, &args); err != nil {
		return "", "参数解析失败: " + err.Error()
	}
	id := strings.TrimSpace(args.ID)
	if id == "" {
		return "", "id 不能为空"
	}
	return id, ""
}

func jsonArgs(raw []byte, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func fail(text string) tools.Result { return result(tools.StatusError, text) }
func ok(text string) tools.Result   { return result(tools.StatusOK, text) }
func result(status tools.Status, text string) tools.Result {
	return tools.Result{Status: status, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: text}}}
}

func runDef() tools.ToolDef {
	return tools.ToolDef{
		Name: runTool, Source: PluginName,
		Summary: "把命令/脚本放到后台执行,立即返回 job id;完成后结果自动进入会话上下文",
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"command"},
			"properties": map[string]any{
				"command":        map[string]any{"type": "string", "description": "要执行的命令/脚本(交给 cmd.exe /C 或 sh -c)"},
				"label":          map[string]any{"type": "string", "description": "给人看的一句话说明"},
				"cwd":            map[string]any{"type": "string", "description": "可选工作目录(虚拟路径,如 /workspace/sub)"},
				"timeoutSeconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800, "description": "超时秒数,默认 600,最长 1800"},
			},
		}),
		Timeout: 30 * time.Second,
	}
}

func statusDef() tools.ToolDef {
	return tools.ToolDef{
		Name: statusTool, Source: PluginName, ReadOnly: true,
		Summary: "查询后台任务状态与已有输出(不阻塞)",
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"id"},
			"properties": map[string]any{"id": map[string]any{"type": "string", "description": "background_run 返回的 job id"}},
		}),
		Timeout: 10 * time.Second,
	}
}

func listDef() tools.ToolDef {
	return tools.ToolDef{
		Name: listTool, Source: PluginName, ReadOnly: true,
		Summary: "列出当前会话的后台任务",
		Input: schema.FromMap(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"includeDone": map[string]any{"type": "boolean", "description": "是否包含已结束任务;默认只看运行中的"},
			},
		}),
		Timeout: 10 * time.Second,
	}
}

func waitDef() tools.ToolDef {
	return tools.ToolDef{
		Name: waitTool, Source: PluginName, ReadOnly: true,
		Summary: "等待后台任务完成(最多 5 分钟),完成则返回输出",
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"id"},
			"properties": map[string]any{
				"id":             map[string]any{"type": "string"},
				"timeoutSeconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 300, "description": "本次最多等多久,默认 300 秒"},
			},
		}),
		Timeout: waitLimit + 30*time.Second,
	}
}

func cancelDef() tools.ToolDef {
	return tools.ToolDef{
		Name: cancelTool, Source: PluginName, ReadOnly: false,
		Summary: "取消一个仍在运行的后台任务",
		Input: schema.FromMap(map[string]any{
			"type": "object", "required": []any{"id"},
			"properties": map[string]any{"id": map[string]any{"type": "string"}},
		}),
		Timeout: 10 * time.Second,
	}
}
