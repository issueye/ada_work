// Package shelllocal 是 shell seam 的本地实现:无 shell 直接 exec、受管环境、
// 超时终止、输出上限、流式回调。
//
// 进程树终止:POSIX 用进程组;Windows 用 Job Object(见 process_windows.go),
// 完整 Job Object 支持列入 docs/seam-shell.md 的边界清单。
package shelllocal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

// ProviderName 是 provider 名与插件 id。
const ProviderName = "shell-local"

// workspaceTempDirName 是 /tmp 的默认宿主落点：工作区下的 .ada_tmp。
const workspaceTempDirName = ".ada_tmp"

// hostMount 与 fs-local 一致:宿主绝对路径的虚拟根(仅完全权限打开)。
const hostMount = "/host"

// Options 配置本地执行。
type Options struct {
	// Workspace 是独立模式的 /workspace 根;托管模式下可为空。
	Workspace string
	// Tmp 是 /tmp 根;托管模式且 Workspace 为空时必须显式给出。
	Tmp string
	// WorkspaceChain 非 nil 时启用托管模式,优先用 workspace 服务解析 /workspace。
	WorkspaceChain *workspace.Chain
	AllowedEnv     []string
	AllowShell     bool
	// AllowHost 允许命令在 /host/<宿主绝对路径> 目录里执行(完全权限才打开)。
	AllowHost    bool
	ShellProgram string
	MaxOutput    int64
}

// Shell 是本地实现。
type Shell struct {
	workspace    string
	tm           string
	env          *managedEnv
	allowShell   bool
	allowHost    bool
	shellProgram string
	maxOutput    int64
	wschain      *workspace.Chain
}

// New 创建实现。
func New(opts Options) (*Shell, error) {
	if opts.Workspace == "" && opts.WorkspaceChain == nil {
		return nil, seamshell.Invalid("shell-local: Workspace 不能为空(或启用 workspace 托管模式)")
	}
	var ws string
	var err error
	if opts.Workspace != "" {
		ws, err = filepath.Abs(opts.Workspace)
		if err != nil {
			return nil, seamshell.Invalid(fmt.Sprintf("shell-local: Workspace 非法: %v", err))
		}
	}
	tm := opts.Tmp
	if tm == "" {
		if ws == "" {
			return nil, seamshell.Invalid("shell-local: 托管模式且 Workspace 为空时必须配置 tmp")
		}
		tm = filepath.Join(ws, workspaceTempDirName)
	}
	if tm, err = filepath.Abs(tm); err != nil {
		return nil, seamshell.Invalid(fmt.Sprintf("shell-local: Tmp 非法: %v", err))
	}
	// 子进程的 TEMP/TMP/TMPDIR 都指向 /tmp 的宿主根；目录要在第一条命令前存在。
	if err := os.MkdirAll(tm, 0o755); err != nil {
		return nil, seamshell.Invalid(fmt.Sprintf("shell-local: 创建临时目录失败: %v", err))
	}
	maxOutput := opts.MaxOutput
	if maxOutput <= 0 {
		maxOutput = seamshell.MaxOutputBytes
	}
	return &Shell{
		workspace: ws, tm: tm, wschain: opts.WorkspaceChain,
		env:          newManagedEnv(opts.AllowedEnv, os.Environ()),
		allowShell:   opts.AllowShell,
		allowHost:    opts.AllowHost,
		shellProgram: opts.ShellProgram,
		maxOutput:    maxOutput,
	}, nil
}

// Name 返回 provider 名。
func (s *Shell) Name() string { return ProviderName }

// Env 返回受管环境注册表。
func (s *Shell) Env() seamshell.Env { return s.env }

// Run 执行一条命令,收集全部输出。
func (s *Shell) Run(ctx context.Context, cmd seamshell.Command) (seamshell.Result, error) {
	return s.exec(ctx, cmd, nil)
}

// Stream 边跑边推增量;onChunk 同步调用,慢消费者会形成回压。
func (s *Shell) Stream(ctx context.Context, cmd seamshell.Command, onChunk func(seamshell.Chunk) error) (seamshell.Result, error) {
	if onChunk == nil {
		return seamshell.Result{}, seamshell.Invalid("shell-local: Stream 需要 onChunk")
	}
	return s.exec(ctx, cmd, onChunk)
}

func (s *Shell) exec(ctx context.Context, cmd seamshell.Command, onChunk func(seamshell.Chunk) error) (seamshell.Result, error) {
	inv, err := s.prepare(ctx, cmd)
	if err != nil {
		return seamshell.Result{}, err
	}

	runCtx, cancel := context.WithTimeout(ctx, inv.idle)
	defer cancel()

	command := exec.CommandContext(runCtx, inv.program, inv.args...)
	command.Dir = inv.dir
	command.Env = inv.env
	if len(cmd.Stdin) > 0 {
		command.Stdin = bytes.NewReader(cmd.Stdin)
	}
	configure(command)
	// 进程退出/超时后,子进程可能仍持有 stdout/stderr 管道;WaitDelay 让 Wait 不被无限拖住。
	command.WaitDelay = 2 * time.Second

	stdoutPipe, err := command.StdoutPipe()
	if err != nil {
		return seamshell.Result{}, err
	}
	stderrPipe, err := command.StderrPipe()
	if err != nil {
		return seamshell.Result{}, err
	}
	start := time.Now()
	if err := command.Start(); err != nil {
		return seamshell.Result{}, err
	}
	if err := afterStart(command); err != nil {
		// 启动后装配失败也要回收进程,不留僵尸占管道/句柄。
		terminate(command)
		_ = command.Wait()
		cleanup(command)
		return seamshell.Result{}, err
	}

	outCap := newCapture("stdout", s.maxOutput, onChunk, cancel)
	errCap := newCapture("stderr", s.maxOutput, onChunk, cancel)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(outCap, stdoutPipe) }()
	go func() { defer wg.Done(); _, _ = io.Copy(errCap, stderrPipe) }()

	// 超时/取消时终止进程(组);CommandContext 只杀父进程,这里补上整棵树。
	done := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			terminate(command)
		case <-done:
		}
	}()

	waitErr := command.Wait()
	close(done)
	// cleanup(Windows 关 Job 句柄 KILL_ON_JOB_CLOSE)先于等管道
	// 读者:孙进程占管道时先杀整棵树,读者才收得到 EOF。
	cleanup(command)
	// 管道读者兜底上限:WaitDelay 已关 parent 管道,正常随即返回;
	// 极端下读者仍卡住也不无限阻断后续,capture 快照线程安全。
	readersDone := make(chan struct{})
	go func() { wg.Wait(); close(readersDone) }()
	select {
	case <-readersDone:
	case <-time.After(3 * time.Second):
	}
	duration := time.Since(start)

	chunkErr := outCap.chunkError()
	if chunkErr == nil {
		chunkErr = errCap.chunkError()
	}

	result := seamshell.Result{
		// 输出在这里就归一成 UTF-8:再往上走是 JSON 边界,非 UTF-8 字节会被替换成
		// U+FFFD,界面上只剩一片「���」(见 text.go)。
		Stdout:    append([]byte(nil), decodeText(outCap.bytes())...),
		Stderr:    append([]byte(nil), decodeText(errCap.bytes())...),
		Truncated: outCap.overLimit() || errCap.overLimit(),
		Duration:  duration,
		// 实际生效超时上限明示(默认/钳制后),超时结果带
		// 已运行与输出尾段供模型换路。
		Timeout:  inv.idle,
		TimedOut: runCtx.Err() == context.DeadlineExceeded,
		Facts:    seamshell.Facts{Enforced: false, Backend: "none"},
	}
	if ps := command.ProcessState; ps != nil {
		result.ExitCode = ps.ExitCode()
	} else {
		result.ExitCode = -1
	}

	if result.Truncated {
		// 输出超限:命令被终止,结果照常返回(截断可见)。
		return result, nil
	}
	if chunkErr != nil {
		return result, seamerr.Wrap(seamshell.CodeInvalid, ProviderName, "流式回调失败", chunkErr)
	}
	if waitErr != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			// 结构化超时:上限+已运行明示,不带 context canceled
			// 错误链让模型误判;进程树已由 terminate 整棵终止
			// (Windows Job Object/Unix 进程组)。
			return result, seamshell.Timeout(fmt.Sprintf(
				"命令超时被终止(超时上限 %s,已运行 %s,进程树已杀;不要原样重试,拆小范围或用 background_run 后台执行)",
				inv.idle.Round(time.Millisecond), duration.Round(time.Millisecond)), nil)
		}
		if runCtx.Err() == context.Canceled {
			return result, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, fmt.Sprintf(
				"命令被取消(已运行 %s,超时上限 %s,进程树已杀)",
				duration.Round(time.Millisecond), inv.idle.Round(time.Millisecond)), nil)
		}
		if errors.Is(waitErr, exec.ErrWaitDelay) {
			// 进程已退出、孙进程占管道拖过 WaitDelay:命令本身
			// 已完成,按截断结果返回,不误报失败阻断后续。
			result.Truncated = true
			return result, nil
		}
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
			return result, nil // 非零退出不是错误,退出码就是结果
		}
		return result, waitErr
	}
	return result, nil
}

func validateProgram(program string) error {
	if program == "" {
		return seamshell.Invalid("shell-local: Program 不能为空")
	}
	if strings.ContainsAny(program, " \t\r\n\x00") {
		return seamshell.Invalid(fmt.Sprintf("shell-local: Program 不能包含空白: %q", program))
	}
	return nil
}

func (s *Shell) resolveDir(ctx context.Context, p seamshell.Path) (string, error) {
	if p == "" {
		p = workspace.MountRoot
	}
	v := string(p)
	if strings.ContainsRune(v, 0) || strings.Contains(v, `\`) {
		return "", seamshell.Invalid("shell-local: Dir 含非法字符")
	}
	if !strings.HasPrefix(v, "/") {
		return "", seamshell.Invalid("shell-local: Dir 必须是虚拟路径")
	}
	clean := path.Clean(v)
	if clean == hostMount || strings.HasPrefix(clean, hostMount+"/") {
		return s.resolveHostDir(ctx, clean)
	}

	// 托管模式只接管 /workspace;/tmp 仍是本 provider 自己的目录。
	if s.wschain != nil && (clean == workspace.MountRoot || strings.HasPrefix(clean, workspace.MountRoot+"/")) {
		svc, gerr := s.wschain.Get()
		if gerr != nil {
			if s.workspace == "" {
				return "", gerr
			}
			// 已配置独立根:provider 未就绪时保持旧行为。
		} else {
			target, rerr := svc.ResolveHost(ctx, workspace.OpExec, clean)
			if rerr != nil {
				return "", rerr
			}
			if s.workspace != "" && !sameDirectory(s.workspace, target.Root) {
				return "", seamerr.New(workspace.CodeConflict, ProviderName, "shell-local: 配置的 workspace 与 workspace 服务根不一致", false)
			}
			info, ierr := os.Stat(target.Host)
			if ierr != nil {
				return "", ierr
			}
			if !info.IsDir() {
				return "", seamshell.Invalid(fmt.Sprintf("shell-local: Dir 不是目录: %s", p))
			}
			return target.Host, nil
		}
	}

	var root, rel string
	switch {
	case clean == "/workspace" || strings.HasPrefix(clean, "/workspace/"):
		root, rel = s.workspace, strings.TrimPrefix(clean, "/workspace")
	case clean == "/tmp" || strings.HasPrefix(clean, "/tmp/"):
		root, rel = s.tm, strings.TrimPrefix(clean, "/tmp")
	default:
		return "", seamshell.Denied("sandbox", fmt.Sprintf("不支持的虚拟根: %s", clean))
	}
	if root == "" {
		return "", seamerr.Unimplemented(ProviderName, "workspace 服务未就绪")
	}
	host := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(rel, "/")))
	resolvedRoot := root
	if v, err := filepath.EvalSymlinks(root); err == nil {
		resolvedRoot = v
	}
	target, err := filepath.EvalSymlinks(host)
	if err != nil {
		if os.IsNotExist(err) {
			return "", &seamerr.Error{Code: seamshell.CodeNotFound, Provider: ProviderName, Message: fmt.Sprintf("工作目录不存在: %s", p)}
		}
		return "", err
	}
	if !withinDir(resolvedRoot, target) {
		return "", seamshell.Denied("sandbox", fmt.Sprintf("工作目录符号链接指向根外: %s", p))
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", seamshell.Invalid(fmt.Sprintf("shell-local: Dir 不是目录: %s", p))
	}
	return target, nil
}

// resolveHostDir 处理 /host/<宿主绝对路径> 作为命令工作目录:
// 工作区/临时目录内的路径交回原解析(保留符号链接检查),根外目录只在 allowHost 打开时放行。
func (s *Shell) resolveHostDir(ctx context.Context, v string) (string, error) {
	rel := strings.TrimPrefix(v, hostMount)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return "", seamshell.Invalid("shell-local: 宿主工作目录不能为空")
	}
	host, ok := hostPathFromSlash(rel)
	if !ok {
		return "", seamshell.Denied("sandbox", fmt.Sprintf("不支持的宿主工作目录: %s", v))
	}
	host = filepath.Clean(host)
	if !filepath.IsAbs(host) {
		return "", seamshell.Invalid("shell-local: 宿主工作目录必须是绝对路径")
	}
	if s.workspace != "" && withinLexical(s.workspace, host) {
		relWS, err := filepath.Rel(s.workspace, host)
		if err == nil {
			return s.resolveDir(ctx, seamshell.Path(path.Join("/workspace", filepath.ToSlash(relWS))))
		}
	}
	if withinLexical(s.tm, host) {
		relTmp, err := filepath.Rel(s.tm, host)
		if err == nil {
			return s.resolveDir(ctx, seamshell.Path(path.Join("/tmp", filepath.ToSlash(relTmp))))
		}
	}
	if !s.allowHost {
		return "", seamshell.Denied("sandbox", fmt.Sprintf("宿主目录 %s 不在工作区内;当前权限不允许在这里执行命令", filepath.ToSlash(host)))
	}
	info, err := os.Stat(host)
	if err != nil {
		if os.IsNotExist(err) {
			return "", &seamerr.Error{Code: seamshell.CodeNotFound, Provider: ProviderName, Message: fmt.Sprintf("工作目录不存在: %s", v)}
		}
		return "", err
	}
	if !info.IsDir() {
		return "", seamshell.Invalid(fmt.Sprintf("shell-local: Dir 不是目录: %s", v))
	}
	return host, nil
}

func hostPathFromSlash(rel string) (string, bool) {
	if runtime.GOOS == "windows" {
		if len(rel) < 2 || rel[1] != ':' {
			return "", false
		}
		if len(rel) == 2 {
			rel += "/"
		}
		return filepath.FromSlash(rel), true
	}
	return "/" + rel, true
}

// withinLexical 是大小写不敏感(仅 Windows)的词法包含判断;真正的越界仍由
// resolveDir 的 EvalSymlinks 复核。
func withinLexical(root, p string) bool {
	if root == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		root, p = strings.ToLower(root), strings.ToLower(p)
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// sameDirectory 用 os.SameFile 比较两个目录,避免大小写/符号链接导致的误判。
func sameDirectory(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// withinDir 判断 target 是否在 root 内(两者都应是已解析的真实路径)。
func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// buildEnv 的宿主快照只包含受管变量与 ADA_* 前缀;调用方显式传入的键值
// 只作用于本次命令(值由调用方负责,不会把宿主未受管变量带进来)。
func (s *Shell) buildEnv(extra map[string]string) ([]string, error) {
	values := s.env.Snapshot()
	if len(extra) > 0 {
		for k, v := range extra {
			// 注入键也走归一化,避免同一变量以两种大小写同时进入子进程。
			values[envNameCanonical(k)] = v
		}
	}
	// 临时目录是宿主硬边界：即使调用方在命令级 env 里传了 TEMP/TMP/TMPDIR，
	// 也不能把子进程默认临时文件改到工作区 .ada_tmp 之外。三者统一到 /tmp 根。
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		values[envNameCanonical(name)] = s.tm
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+values[k])
	}
	return out, nil
}

// managedEnv 是受管环境注册表。
//
// values/names 的键在 Windows 上统一为大写:环境变量名在 Windows 不区分大小写,
// 且系统环境块常见写法是 "Path"/"SystemRoot"。按字面比较会把 PATH 整条丢掉,
// 子进程里所有外部命令都会变成「不是内部或外部命令」。
type managedEnv struct {
	values map[string]string
	names  map[string]bool
}

var defaultEnvNames = []string{"PATH", "PATHEXT", "SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "COMSPEC", "HOME", "TEMP", "TMP", "TMPDIR", "USERPROFILE", "LANG", "LC_ALL"}

// envNameCanonical 返回用于比较的环境变量名。
//
// 只影响比较键;子进程收到的仍是 "KEY=value"(Windows 不分大小写)。
func envNameCanonical(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

func newManagedEnv(allowed []string, environ []string) *managedEnv {
	names := map[string]bool{}
	for _, n := range defaultEnvNames {
		names[envNameCanonical(n)] = true
	}
	for _, n := range allowed {
		if n = strings.TrimSpace(n); n != "" {
			names[envNameCanonical(n)] = true
		}
	}
	values := map[string]string{}
	for _, kv := range environ {
		key, val, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			continue
		}
		ck := envNameCanonical(key)
		if names[ck] || strings.HasPrefix(ck, "ADA_") {
			values[ck] = val
			names[ck] = true
		}
	}
	env := &managedEnv{values: values, names: names}
	env.ensureWindowsDefaults()
	return env
}

// ensureWindowsDefaults 在 PATH/PATHEXT 缺失或为空时补系统默认值。
//
// 桌面宿主从快捷方式或裁剪过环境的启动器拉起 runtime 时,父进程可能没有 PATH;
// 这时连 where/findstr/curl 都找不到,agent 会把「命令不存在」误判成环境问题。
// 只在缺失时补,不覆盖显式 PATH(环境净化仍是策略默认值)。
func (e *managedEnv) ensureWindowsDefaults() {
	if runtime.GOOS != "windows" {
		return
	}
	root := strings.TrimSpace(e.values["SYSTEMROOT"])
	if root == "" {
		// os.Getenv 在 Windows 上走 GetEnvironmentVariable,不区分大小写。
		root = strings.TrimSpace(os.Getenv("SystemRoot"))
	}
	if root == "" {
		root = strings.TrimSpace(e.values["WINDIR"])
	}
	if root == "" {
		if drive := strings.TrimSpace(e.values["SYSTEMDRIVE"]); drive != "" {
			root = drive + `\Windows`
		} else {
			root = `C:\Windows`
		}
	}
	// SystemRoot/WINDIR/SystemDrive/ComSpec 是 Windows 加载 DLL、cmd.exe 与批处理
	// 初始化的基础环境。桌面机器人可能从裁剪过环境的启动器继承不到它们,而 PATH
	// 单独补系统目录不足以让系统 shell 可靠启动;这些值都是非敏感的系统路径。
	if strings.TrimSpace(e.values["SYSTEMROOT"]) == "" {
		e.values["SYSTEMROOT"] = root
		e.names["SYSTEMROOT"] = true
	}
	if strings.TrimSpace(e.values["WINDIR"]) == "" {
		e.values["WINDIR"] = root
		e.names["WINDIR"] = true
	}
	if strings.TrimSpace(e.values["SYSTEMDRIVE"]) == "" {
		if drive := filepath.VolumeName(root); drive != "" {
			e.values["SYSTEMDRIVE"] = drive
			e.names["SYSTEMDRIVE"] = true
		}
	}
	// ComSpec 指向真实系统 cmd,避免 PATH 前置目录里的同名 shim 被批处理包装误用。
	e.values["COMSPEC"] = filepath.Join(root, "System32", "cmd.exe")
	e.names["COMSPEC"] = true
	if strings.TrimSpace(e.values["PATH"]) == "" {
		e.values["PATH"] = strings.Join([]string{
			filepath.Join(root, "System32"),
			root,
			filepath.Join(root, "System32", "Wbem"),
			filepath.Join(root, "System32", "WindowsPowerShell", "v1.0"),
		}, ";")
		e.names["PATH"] = true
	}
	if strings.TrimSpace(e.values["PATHEXT"]) == "" {
		e.values["PATHEXT"] = ".COM;.EXE;.BAT;.CMD;.VBS;.VBE;.JS;.JSE;.WSF;.WSH;.MSC"
		e.names["PATHEXT"] = true
	}
}

func (e *managedEnv) Get(name string) (string, bool) {
	v, ok := e.values[envNameCanonical(name)]
	return v, ok
}

func (e *managedEnv) Snapshot() map[string]string {
	out := make(map[string]string, len(e.values))
	for k, v := range e.values {
		out[k] = v
	}
	return out
}

// capture 收集输出(有上限),同时按块回调。
type capture struct {
	stream  string
	limit   int64
	onChunk func(seamshell.Chunk) error
	onLimit func()

	mu         sync.Mutex
	buf        []byte
	over       bool
	seq        int
	cancelOnce sync.Once
	chunkErr   error
}

func newCapture(stream string, limit int64, onChunk func(seamshell.Chunk) error, onLimit func()) *capture {
	return &capture{stream: stream, limit: limit, onChunk: onChunk, onLimit: onLimit}
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	if !c.over {
		remaining := c.limit - int64(len(c.buf))
		if remaining <= 0 {
			c.over = true
		} else if int64(len(p)) > remaining {
			c.buf = append(c.buf, p[:remaining]...)
			c.over = true
		} else {
			c.buf = append(c.buf, p...)
		}
	}
	over := c.over
	err := c.chunkErr
	c.mu.Unlock()

	if over {
		c.cancelOnce.Do(c.onLimit)
	}
	if c.onChunk != nil && len(p) > 0 && err == nil {
		// 增量也做同样的归一。逐块判断的代价是「一个多字节字符横跨两块」时
		// 首块末尾会变成替换符,但这只在旧式代码页输出上出现,比整段乱码轻得多。
		text := decodeText(p)
		if int64(len(text)) > seamshell.MaxChunkBytes {
			text = text[:seamshell.MaxChunkBytes]
		}
		c.mu.Lock()
		c.seq++
		seq := c.seq
		c.mu.Unlock()
		if cerr := c.onChunk(seamshell.Chunk{Stream: c.stream, Text: string(text), Seq: seq}); cerr != nil {
			c.mu.Lock()
			c.chunkErr = cerr
			c.mu.Unlock()
			// 回压失败:终止命令,让等待方尽快返回。
			c.cancelOnce.Do(c.onLimit)
		}
	}
	return len(p), nil
}

func (c *capture) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.buf...)
}

func (c *capture) overLimit() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.over
}

func (c *capture) chunkError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chunkErr
}

// Plugin 返回 shell-local 插件:inject shell seam,把本地实现安装进 Chain。
//
// workspace 是可选依赖:旧 preset 没有 workspace 栈时完全按自己的根工作。
func Plugin() contract.Plugin {
	return contract.Func(ProviderName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[*seamshell.Chain](ctx, "shell")
		if err != nil {
			return nil, err
		}
		var wschain *workspace.Chain
		if v, ok := ctx.TryService(workspace.ServiceName); ok {
			if ch, ok := v.(*workspace.Chain); ok {
				wschain = ch
			}
		}
		workspaceCfg := cfg.String("workspace")
		if wschain != nil && workspaceCfg != "" {
			if svc, gerr := wschain.Get(); gerr == nil {
				target, rerr := svc.ResolveHost(ctx.Context(), workspace.OpExec, workspace.MountRoot)
				if rerr != nil {
					return nil, rerr
				}
				abs, aerr := filepath.Abs(workspaceCfg)
				if aerr != nil || !sameDirectory(abs, target.Root) {
					return nil, seamerr.New(workspace.CodeConflict, ProviderName, "shell-local: 配置的 workspace 与 workspace 服务根不一致", false)
				}
			}
		}
		impl, err := New(Options{
			Workspace:      workspaceCfg,
			Tmp:            cfg.String("tmp"),
			WorkspaceChain: wschain,
			AllowedEnv:     cfg.Strings("env"),
			AllowShell:     cfg.Bool("allowShell"),
			AllowHost:      cfg.Bool("allowHost"),
			ShellProgram:   cfg.String("shellProgram"),
		})
		if err != nil {
			return nil, err
		}
		return chain.Install(impl)
	}).WithInject("shell").WithOptional(workspace.ServiceName)
}
