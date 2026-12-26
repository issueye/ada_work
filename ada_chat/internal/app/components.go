package app

// 五件套版本检测:桌面启动时逐件跑 --version 核对提交,footer 常驻展示
// 桌面与 ada 运行时版本,设置→关于列全五件。背景是缓存修复在 ada.exe
// 的 Go 内置插件里,只换桌面+plugins 没换运行时修复不生效且无任何提示
// (2026-12-26 实证);检测结果必须明示,不能静默。

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ComponentStatus 是一件组件与桌面提交的核对结论。
type ComponentStatus int

const (
	// ComponentOK 提交与桌面一致(同批)。
	ComponentOK ComponentStatus = iota
	// ComponentMismatch 报告了提交但与桌面不一致(混批)。
	ComponentMismatch
	// ComponentMissing 文件不存在。
	ComponentMissing
	// ComponentUnknown 文件在但不报告提交(旧版 --version 无提交字段或探测失败)。
	ComponentUnknown
	// ComponentDev 桌面自身是 dev 构建(无提交戳),不判定对错,只展示数值。
	ComponentDev
)

// Label 是状态的短中文名,footer/关于页/详情弹窗共用。
func (s ComponentStatus) Label() string {
	switch s {
	case ComponentOK:
		return "同批"
	case ComponentMismatch:
		return "不一致"
	case ComponentMissing:
		return "缺失"
	case ComponentUnknown:
		return "未报告提交"
	default:
		return "dev 不判定"
	}
}

// Bad 报告该状态是否需要警告(不一致/缺失/未报告)。
func (s ComponentStatus) Bad() bool {
	return s == ComponentMismatch || s == ComponentMissing || s == ComponentUnknown
}

// ComponentVersion 是一件组件的探测结果。
type ComponentVersion struct {
	Name      string // 程序名:ada_chat/ada/ada_pty/computer_use/ada_index
	Label     string // 展示名
	Path      string // 探测的文件路径;桌面自身为空
	Version   string
	Commit    string
	BuildTime string
	Detail    string // 缺失/未报告的原因说明;正常为空
	Status    ComponentStatus
}

// ComponentReport 是五件套 + plugins 的一次检测快照。
type ComponentReport struct {
	Components    []ComponentVersion
	DesktopCommit string
	PluginsDir    string
	Plugins       int
	PluginsFound  bool
}

// Runtime 返回 ada 运行时那一件;报告为空时返回 nil。
func (r *ComponentReport) Runtime() *ComponentVersion {
	if r == nil {
		return nil
	}
	for i := range r.Components {
		if r.Components[i].Name == "ada" {
			return &r.Components[i]
		}
	}
	return nil
}

// BadComponents 返回需要警告的组件(不含桌面自身)。
func (r *ComponentReport) BadComponents() []ComponentVersion {
	if r == nil {
		return nil
	}
	var out []ComponentVersion
	for _, c := range r.Components {
		if c.Name != "ada_chat" && c.Status.Bad() {
			out = append(out, c)
		}
	}
	return out
}

// componentSpec 是五件套登记:展示名与 exe 定位(env 覆盖键与 sidecar
// 登记 sidecarSpecs 同键,保证探针探的正是实际启动的那一份)。
type componentSpec struct {
	name, label, envKey string
}

var componentSpecs = []componentSpec{
	{name: "ada", label: "ada Agent 运行时"},
	{name: "ada_pty", label: "ada_pty 终端", envKey: "ADA_PTY_EXE"},
	{name: "computer_use", label: "computer_use 屏幕", envKey: "ADA_COMPUTER_USE_EXE"},
	{name: "ada_index", label: "ada_index 索引", envKey: "ADA_INDEX_EXE"},
}

// ProbeComponents 探测五件套版本。runtimePath 是配置里的 Agent 路径
// (Prefs.RuntimePath,加载时已自愈到随包 ada);为空时按桌面同目录找。
// 桌面自身不跑子进程,直接用注入的 Version/Commit/BuildTime。
func ProbeComponents(runtimePath string) ComponentReport {
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	return probeComponents(exeDir, runtimePath, Commit, runVersionProbe)
}

// versionRunner 跑一次 <path> <args...> 并返回 stdout;测试注入假实现。
type versionRunner func(path string, args ...string) (string, error)

func probeComponents(exeDir, runtimePath, desktopCommit string, run versionRunner) ComponentReport {
	rep := ComponentReport{DesktopCommit: desktopCommit}
	self := ComponentVersion{
		Name: "ada_chat", Label: "ada_chat 桌面", Version: Version,
		Commit: desktopCommit, BuildTime: BuildTime, Status: ComponentOK,
	}
	if desktopCommit == "" {
		self.Status = ComponentDev
	}
	rep.Components = append(rep.Components, self)

	probed := make([]ComponentVersion, len(componentSpecs))
	var wg sync.WaitGroup
	for i, spec := range componentSpecs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			probed[i] = probeOne(spec, exeDir, runtimePath, desktopCommit, run)
		}()
	}
	wg.Wait()
	rep.Components = append(rep.Components, probed...)

	rep.PluginsDir, rep.Plugins, rep.PluginsFound = countPluginsDir(exeDir)
	return rep
}

func probeOne(spec componentSpec, exeDir, runtimePath, desktopCommit string, run versionRunner) ComponentVersion {
	c := ComponentVersion{Name: spec.name, Label: spec.label}
	c.Path = componentPath(spec, exeDir, runtimePath)
	if c.Path == "" || !fileExists(c.Path) {
		c.Status = ComponentMissing
		if desktopCommit == "" {
			// dev 构建同目录本来就没有配套件,不把缺失当故障报。
			c.Status = ComponentDev
		}
		c.Detail = "未找到文件"
		return c
	}
	out, err := run(c.Path, "--version")
	ver, commit, buildTime, ok := parseVersionLine(out)
	if !ok && spec.name == "ada" {
		// 旧 ada 不认 --version(走 usage 退出 2),但认 version 子命令,
		// 旧格式「ada 0.4.0(提交 abc1234)(windows/amd64)」仍可核对提交。
		out, err = run(c.Path, "version")
		ver, commit, buildTime, ok = parseVersionLine(out)
	}
	if !ok {
		c.Status = ComponentUnknown
		c.Detail = "--version 无可解析输出"
		if err != nil {
			c.Detail += "(" + err.Error() + ")"
		}
		if desktopCommit == "" {
			c.Status = ComponentDev
		}
		return c
	}
	c.Version, c.Commit, c.BuildTime = ver, commit, buildTime
	switch {
	case desktopCommit == "":
		c.Status = ComponentDev
	case commit == "":
		c.Status = ComponentUnknown
		c.Detail = "旧版未报告提交,请同批换新"
	case commit == desktopCommit:
		c.Status = ComponentOK
	default:
		c.Status = ComponentMismatch
	}
	return c
}

// componentPath 定位一件组件:ada 优先配置路径,其余 env 覆盖优先,
// 然后桌面同目录与同目录 bin/(发布布局与 ada_pack 产物布局)。
func componentPath(spec componentSpec, exeDir, runtimePath string) string {
	if spec.name == "ada" {
		if p := strings.TrimSpace(runtimePath); p != "" {
			return p
		}
	}
	if spec.envKey != "" {
		if p := strings.TrimSpace(os.Getenv(spec.envKey)); p != "" {
			return p
		}
	}
	if exeDir == "" {
		return ""
	}
	name := spec.name
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, cand := range []string{
		filepath.Join(exeDir, name),
		filepath.Join(exeDir, "bin", name),
	} {
		if fileExists(cand) {
			return cand
		}
	}
	return filepath.Join(exeDir, name)
}

// parseVersionLine 解析 --version 一行。认三种形状:
//   - 新口径:「ada 0.4.0 abc1234 2026-12-26T00:00:00Z (windows/amd64)」
//     缺失字段为「-」占位;
//   - 旧 sidecar:「computer_use 0.3.0 abc1234」或「ada_pty 0.1.0」(无提交);
//   - 旧 ada version 子命令:「ada 0.4.0(提交 abc1234)(windows/amd64)」。
func parseVersionLine(out string) (version, commit, buildTime string, ok bool) {
	line := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return "", "", "", false
	}
	version = fields[1]
	if i := strings.Index(version, "("); i >= 0 {
		// 旧 ada 形状:版本与「(提交 xxx)」粘在一起。
		rest := line[strings.Index(line, "("):]
		version = version[:i]
		if strings.HasPrefix(rest, "(提交 ") {
			// 「(提交 abc1234)(windows/amd64)」提交与平台粘连,截到右括号。
			commit = strings.SplitN(strings.Fields(rest)[1], ")", 2)[0]
		}
		return version, commit, "", version != ""
	}
	if len(fields) >= 3 && fields[2] != "-" {
		commit = fields[2]
	}
	if len(fields) >= 4 && fields[3] != "-" {
		buildTime = fields[3]
	}
	return version, commit, buildTime, true
}

// countPluginsDir 数桌面同目录 plugins/ 下的插件目录数(发布布局;
// ada_pack 产物是 bin/ 与 plugins/ 并列,故也看上一级)。
func countPluginsDir(exeDir string) (dir string, count int, found bool) {
	if exeDir == "" {
		return "", 0, false
	}
	for _, cand := range []string{
		filepath.Join(exeDir, "plugins"),
		filepath.Join(exeDir, "..", "plugins"),
	} {
		entries, err := os.ReadDir(cand)
		if err != nil {
			continue
		}
		n := 0
		for _, e := range entries {
			if e.IsDir() {
				n++
			}
		}
		abs, err := filepath.Abs(cand)
		if err != nil {
			abs = cand
		}
		return abs, n, true
	}
	return filepath.Join(exeDir, "plugins"), 0, false
}

// runVersionProbe 真跑一次 --version:3 秒超时杀掉,不让挂死的旧件
// 拖住桌面启动;控制台窗口隐藏,stdout 只取版本行。
func runVersionProbe(path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	hideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}
