// Package cli 是 host/cli 适配器:把 ada 的命令实现从 main 中分离出来,
// 以 io.Writer 注入输出,便于测试与嵌入其它宿主。
//
// 它只做平台映射(参数解析、退出码、文本输出),业务仍在内核/插件/基础设施里。
package cli

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/catalog"
	hostacp "github.com/issueye/ada_go_v2/platform/host/acp"
	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/platform/preset"
	openai "github.com/issueye/ada_go_v2/plugins/provider/llm-openai"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	seamsandbox "github.com/issueye/ada_go_v2/plugins/seam/sandbox"
	seamsession "github.com/issueye/ada_go_v2/plugins/seam/session"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	seamworkspace "github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

// Run 执行一条命令并返回退出码:0 成功 / 1 计划或装配失败 / 2 用法错误。
func Run(args []string, out, errOut io.Writer) int {
	return RunWithIO(args, os.Stdin, out, errOut)
}

// RunWithIO 与 Run 相同,但显式注入标准输入。
//
// 只有流式命令(acp)会读 in;其余命令忽略它。单独暴露是为了让测试
// 不必替换 os.Stdin。
//
// 命令结束时恢复进入前的 cwd:装配基目录的切换只服务于本命令内的资源解析,
// 不能泄漏给同进程里的下一次调用(测试与内嵌宿主会一次跑多条命令)。
func RunWithIO(args []string, in io.Reader, out, errOut io.Writer) int {
	if len(args) == 0 {
		usage(errOut)
		return 2
	}
	if start, err := os.Getwd(); err == nil {
		defer func() { _ = os.Chdir(start) }()
	}
	switch args[0] {
	case "plan":
		return cmdPlan(args[1:], out, errOut)
	case "up":
		return cmdUp(args[1:], out, errOut)
	case "inspect":
		return cmdInspect(args[1:], out, errOut)
	case "agent":
		return cmdAgent(args[1:], out, errOut)
	case "acp":
		return cmdACP(args[1:], in, out, errOut)
	case "verify":
		return cmdVerify(args[1:], out, errOut)
	case "install":
		return cmdInstall(args[1:], out, errOut)
	case "list":
		return cmdList(args[1:], out, errOut)
	case "uninstall":
		return cmdUninstall(args[1:], out, errOut)
	case "upgrade":
		return cmdUpgrade(args[1:], out, errOut)
	case "rollback":
		return cmdRollback(args[1:], out, errOut)
	case "caps":
		return cmdCaps(args[1:], out, errOut)
	case "repo":
		return cmdRepo(args[1:], out, errOut)
	case "check":
		return cmdCheck(args[1:], out, errOut)
	case "serve-repo":
		return cmdServeRepo(args[1:], out, errOut)
	case "serve":
		return cmdServe(args[1:], out, errOut)
	case "update":
		return cmdUpdate(args[1:], out, errOut)
	default:
		usage(errOut)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `用法:
  ada plan    <插件目录|--preset 文件> [-json]
  ada up      <插件目录|--preset 文件>
  ada inspect <插件目录|--preset 文件> [-json] [-chain]
  ada agent   <插件目录|--preset 文件> -message <文本> [-workspace <id>] [-json]
  ada acp     <插件目录|--preset 文件>
  ada verify  <插件目录> [-keys 密钥文件] [-require-signature]
  ada install <插件目录> -dest <安装根> [-keys 密钥文件] [-require-signature] [-yes]
  ada list    -dest <安装根>
  ada uninstall <插件 id> -dest <安装根>
  ada upgrade <插件目录> -dest <安装根> [-keys 密钥文件] [-require-signature] [-yes] [-keep]
  ada rollback <插件 id> -dest <安装根>
  ada caps    <插件目录|--preset 文件> [-json]
  ada repo    <仓库索引 URL> [-keys 密钥文件] [-require-repo-signature] [-json]
  ada check   <插件目录|--preset 文件> [-json]
  ada serve-repo -root <目录> -addr <地址> [-token <token>]
  ada serve   -root <目录> -addr <地址> [-token <token>] [-rate-limit N]
  ada update  <插件 id> -repo <仓库目录> |-repo-url <索引 URL> -dest <安装根> [-keys 密钥文件] [-require-signature] [-require-repo-signature] [-yes]

acp 在 stdin/stdout 上说 JSON-RPC 2.0(ACP);stdout 只输出协议消息,日志一律走 stderr。

退出码:0=成功,1=计划不可执行/装配或校验失败,2=用法错误。
`)
}

type target struct {
	dir       string
	preset    string
	workspace string
	json      bool
	chain     bool
	bad       string
}

func parseTarget(args []string) target {
	var t target
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-json":
			t.json = true
		case a == "-chain" || a == "--chain":
			t.chain = true
		case a == "--preset" || a == "-preset":
			if i+1 >= len(args) {
				t.bad = "--preset 缺少文件参数"
				return t
			}
			t.preset = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			t.bad = "未知参数 " + a
			return t
		default:
			if t.dir == "" {
				t.dir = a
			} else {
				t.bad = "多余的参数 " + a
				return t
			}
		}
	}
	if t.dir != "" && t.preset != "" {
		t.bad = "目录与 --preset 不能同时给出"
	}
	return t
}

func loadTarget(t target) ([]*plugin.Manifest, error) {
	switch {
	case t.preset != "":
		// preset 里的资源路径按包根书写;宿主(ada_chat、编辑器)常在用户工作区里
		// 启动 agent,不切到基目录就会去用户目录里找 replay/workspace 文件而装配失败。
		presetPath, err := enterPresetBase(t.preset)
		if err != nil {
			return nil, err
		}
		p, err := preset.Load(presetPath)
		if err != nil {
			return nil, err
		}
		return p.Expand()
	case t.dir != "":
		// 安装根目录要先按 index.json 的 trust 加载;否则 TS 插件会被降为 third-party。
		if _, err := os.Stat(filepath.Join(t.dir, install.IndexFile)); err == nil {
			return install.LoadDir(t.dir)
		}
		return plugin.LoadDir(t.dir)
	default:
		return nil, fmt.Errorf("需要给出插件目录或 --preset 文件")
	}
}

// enterPresetBase 进入 preset 所在包的装配基目录,返回 preset 的绝对路径。
//
// 基目录是从 preset 目录向上找到 go.mod(源码)或 .ada-base(发布包)的目录;
// 找不到就按原样(相对当前 cwd)加载,不猜路径。
func enterPresetBase(presetPath string) (string, error) {
	abs, err := filepath.Abs(presetPath)
	if err != nil {
		return "", fmt.Errorf("解析 preset 路径 %s: %w", presetPath, err)
	}
	base := catalog.FindBase(filepath.Dir(abs))
	if base == "" {
		return abs, nil
	}
	cwd, err := os.Getwd()
	if err == nil && catalog.SameIndir(base, cwd) {
		return abs, nil
	}
	if err := os.Chdir(base); err != nil {
		return "", fmt.Errorf("进入 preset 基目录 %s: %w", base, err)
	}
	return abs, nil
}

// mountAll 是 up 与 inspect 共用的挂载逻辑:失败时停掉半装的 app。
func mountAll(manifests []*plugin.Manifest, report *assemble.Report, out io.Writer) (*kernel.App, *assemble.UpReport, error) {
	if err := builtins.ApplyAutoGrants(manifests); err != nil {
		return nil, nil, err
	}
	logger := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelWarn}))
	app := kernel.New(kernel.Options{Logger: logger})
	lookup := loader.Lookup(loader.Options{
		// 内置 Go 插件注册表:CLI 也能挂安全栈;第三方 Go 插件仍需宿主编译时注册。
		Go: builtins.Plugins(),
		Logf: func(format string, args ...any) {
			fmt.Fprintf(out, "  [js] %s\n", fmt.Sprintf(format, args...))
		},
	})
	up, err := assemble.Up(app, manifests, report, lookup)
	if err != nil {
		_ = app.Stop(context.Background())
		return nil, nil, err
	}
	return app, up, nil
}

func cmdPlan(args []string, out, errOut io.Writer) int {
	t := parseTarget(args)
	if t.bad != "" {
		fmt.Fprintln(errOut, t.bad)
		usage(errOut)
		return 2
	}
	manifests, err := loadTarget(t)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", err)
		return 1
	}
	report := assemble.Plan(manifests)

	if t.json {
		payload := struct {
			OK       bool               `json:"ok"`
			Plugins  []string           `json:"plugins"`
			Order    []string           `json:"order"`
			Warnings []string           `json:"warnings,omitempty"`
			Problems []assemble.Problem `json:"problems,omitempty"`
		}{OK: report.OK(), Order: report.Order, Warnings: report.Warnings, Problems: report.Problems}
		for _, m := range manifests {
			payload.Plugins = append(payload.Plugins, m.String())
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			fmt.Fprintln(errOut, "序列化失败:", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		if !report.OK() {
			return 1
		}
		return 0
	}

	names := make([]string, 0, len(manifests))
	for _, m := range manifests {
		names = append(names, m.String())
	}
	fmt.Fprintf(out, "清单(%d): %s\n", len(names), strings.Join(names, ", "))
	order := strings.Join(report.Order, " → ")
	if order == "" {
		order = "(空)"
	}
	fmt.Fprintln(out, "顺序:", order)
	for _, w := range report.Warnings {
		fmt.Fprintln(out, "警告:", w)
	}
	for _, p := range report.Problems {
		fmt.Fprintln(out, "问题:", p.String())
	}
	if !report.OK() {
		fmt.Fprintln(out, "结果: 不可装配")
		return 1
	}
	fmt.Fprintln(out, "结果: 可装配")
	return 0
}

func cmdUp(args []string, out, errOut io.Writer) int {
	t := parseTarget(args)
	if t.bad != "" {
		fmt.Fprintln(errOut, t.bad)
		usage(errOut)
		return 2
	}
	manifests, err := loadTarget(t)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", err)
		return 1
	}
	report := assemble.Plan(manifests)
	if !report.OK() {
		for _, w := range report.Warnings {
			fmt.Fprintln(out, "警告:", w)
		}
		for _, p := range report.Problems {
			fmt.Fprintln(out, "问题:", p.String())
		}
		fmt.Fprintln(out, "结果: 不可装配")
		return 1
	}

	app, up, err := mountAll(manifests, report, out)
	if err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}
	ctx := context.Background()

	fmt.Fprintln(out, "装配完成:", strings.Join(up.Order, " → "))
	snap := app.Inspect()
	for _, f := range snap.Fibers {
		fmt.Fprintf(out, "  fiber   %-12s %s\n", f.Plugin, f.State)
	}
	for _, s := range snap.Services {
		fmt.Fprintf(out, "  service %-12s provider=%s dependents=%d\n", s.Name, s.Provider, len(s.Dependents))
	}

	if err := app.Stop(ctx); err != nil {
		fmt.Fprintln(errOut, "停止时出错:", err)
		return 1
	}
	fmt.Fprintln(out, "已停止。")
	return 0
}

type jsonFiber struct {
	ID     string `json:"id"`
	Plugin string `json:"plugin"`
	State  string `json:"state"`
	Epoch  uint64 `json:"epoch"`
	Parent string `json:"parent,omitempty"`
}

type jsonService struct {
	Name       string   `json:"name"`
	Version    int      `json:"version"`
	Kind       string   `json:"kind"`
	Provider   string   `json:"provider"`
	Dependents []string `json:"dependents,omitempty"`
}

type jsonEffect struct {
	Fiber  string `json:"fiber"`
	Plugin string `json:"plugin"`
	Label  string `json:"label"`
}

// parseAgentArgs 解析 `ada agent`;target 参数与 plan/up 保持一致。
func parseAgentArgs(args []string) (target, string, string) {
	var t target
	var message, bad string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-json":
			t.json = true
		case a == "-message" || a == "--message":
			if i+1 >= len(args) {
				return t, message, "-message 缺少文本参数"
			}
			message = args[i+1]
			i++
		case a == "--preset" || a == "-preset":
			if i+1 >= len(args) {
				return t, message, "--preset 缺少文件参数"
			}
			t.preset = args[i+1]
			i++
		case a == "-workspace" || a == "--workspace":
			if i+1 >= len(args) {
				return t, message, "--workspace 缺少工作区 id"
			}
			t.workspace = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			return t, message, "未知参数 " + a
		default:
			if t.dir == "" {
				t.dir = a
			} else {
				return t, message, "多余的参数 " + a
			}
		}
	}
	if t.dir != "" && t.preset != "" {
		bad = "目录与 --preset 不能同时给出"
	}
	if message == "" {
		bad = "-message 不能为空"
	}
	return t, message, bad
}

func cmdAgent(args []string, out, errOut io.Writer) int {
	t, message, bad := parseAgentArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	manifests, err := loadTarget(t)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", err)
		return 1
	}
	report := assemble.Plan(manifests)
	if !report.OK() {
		for _, p := range report.Problems {
			fmt.Fprintln(out, "问题:", p.String())
		}
		fmt.Fprintln(out, "结果: 不可装配")
		return 1
	}
	app, _, err := mountAll(manifests, report, out)
	if err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}
	defer func() { _ = app.Stop(context.Background()) }()

	// 走 seam/agent 而不是 core/agent-loop 的具体类型:换一个 agent 实现时
	// ada agent 仍能工作,控制层也不必认识 core 插件的内部类型。
	raw, err := app.Root().Service("agent.runner")
	if err != nil {
		fmt.Fprintln(errOut, "没有 agent.runner 服务(需要在 preset 里启用 agent-loop):", err)
		return 1
	}
	ag, ok := raw.(seamagent.Runner)
	if !ok {
		fmt.Fprintln(errOut, "agent.runner 类型不正确")
		return 1
	}
	ctx := context.Background()
	meta := seamsession.Meta{Title: "cli"}
	if t.workspace != "" {
		// 只接工作区 ID,不接路径:根由 preset 配置,命令行不绕过宿主策略。
		chain, err := kernel.Service[*seamworkspace.Chain](app.Root(), seamworkspace.ServiceName)
		if err != nil {
			fmt.Fprintln(errOut, "没有 workspace 服务:", err)
			return 1
		}
		svc, err := chain.Get()
		if err != nil {
			fmt.Fprintln(errOut, "没有 workspace provider:", err)
			return 1
		}
		if _, err := svc.Get(ctx, seamworkspace.ID(t.workspace)); err != nil {
			fmt.Fprintln(errOut, "工作区不存在:", err)
			return 1
		}
		meta.Workspace = t.workspace
	}
	sess, err := ag.Open(ctx, meta)
	if err != nil {
		fmt.Fprintln(errOut, "打开会话失败:", err)
		return 1
	}
	res, err := ag.Run(ctx, sess, message)
	if err != nil {
		fmt.Fprintln(errOut, "agent 运行失败:", err)
		return 1
	}
	if t.json {
		payload := struct {
			OK        bool        `json:"ok"`
			TurnID    string      `json:"turnId"`
			Text      string      `json:"text"`
			Steps     int         `json:"steps"`
			ToolCalls int         `json:"toolCalls"`
			Usage     interface{} `json:"usage"`
		}{OK: true, TurnID: res.TurnID, Text: res.Text, Steps: res.Steps, ToolCalls: res.ToolCalls, Usage: res.Usage}
		b, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Fprintln(out, string(b))
		return 0
	}
	if res.Text == "" {
		fmt.Fprintln(out, "(空回复)")
	} else {
		fmt.Fprintln(out, res.Text)
	}
	return 0
}

// cmdACP 在 stdin/stdout 上跑 ACP:装配 preset 后交给 host/acp。
//
// stdout 只放协议消息;日志/警告/装配输出全部走 stderr,避免污染 JSON-RPC。
func cmdACP(args []string, in io.Reader, out, errOut io.Writer) int {
	t := parseTarget(args)
	if t.bad != "" {
		fmt.Fprintln(errOut, t.bad)
		usage(errOut)
		return 2
	}
	// 先记下启动时的工作目录:loadTarget 会把进程切到装配基目录,
	// 而 ACP 的工作区根要的是宿主启动 agent 时所在的目录(用户项目目录)。
	cwd, cwdErr := os.Getwd()
	manifests, err := loadTarget(t)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", err)
		return 1
	}
	if err := loadExtraPlugins(&manifests, os.Getenv); err != nil {
		fmt.Fprintln(errOut, "加载团队插件失败:", err)
		return 1
	}
	if cwdErr == nil {
		bindWorkspaceToCwd(manifests, cwd)
	}
	if err := envOverrides(manifests, os.Getenv); err != nil {
		fmt.Fprintln(errOut, "宿主环境覆盖失败:", err)
		return 1
	}
	// 宿主给每个机器人选的权限档位在 ACP 模式下生效:它必须真的改变沙箱模式,
	// 否则界面上的三档只是装饰。
	if err := permissionOverride(manifests, os.Getenv); err != nil {
		fmt.Fprintln(errOut, "机器人权限覆盖失败:", err)
		return 1
	}
	// 宿主的供应商选择(ada_chat 的模型设置)在 ACP 模式下也生效:
	// 不读这套环境变量时,acp-release 的 llm-replay 会一直用回放脚本作答。
	if err := providerOverride(manifests, os.Getenv); err != nil {
		fmt.Fprintln(errOut, "供应商覆盖失败:", err)
		return 1
	}
	report := assemble.Plan(manifests)
	if !report.OK() {
		for _, p := range report.Problems {
			fmt.Fprintln(errOut, "问题:", p.String())
		}
		fmt.Fprintln(errOut, "结果: 不可装配")
		return 1
	}
	app, _, err := mountAll(manifests, report, errOut)
	if err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}
	defer func() { _ = app.Stop(context.Background()) }()
	if err := hostacp.Serve(context.Background(), app, in, out); err != nil {
		fmt.Fprintln(errOut, "ACP 服务失败:", err)
		return 1
	}
	return 0
}

// loadExtraPlugins 加载桌面宿主注入的额外插件目录（团队工作区的 plugins/）。
// 同 id 的第一份清单优先:内置/发布 preset 不应被工作区里的同名插件悄悄替换。
func loadExtraPlugins(manifests *[]*plugin.Manifest, getenv func(string) string) error {
	if getenv == nil {
		return nil
	}
	raw := strings.TrimSpace(getenv("ADA_ACP_PLUGIN_DIRS"))
	if raw == "" {
		return nil
	}
	seen := map[string]bool{}
	for _, m := range *manifests {
		if m != nil {
			seen[m.ID] = true
		}
	}
	for i, dir := range strings.Split(raw, string(os.PathListSeparator)) {
		if i >= 32 {
			return fmt.Errorf("ADA_ACP_PLUGIN_DIRS 最多 32 个目录")
		}
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		info, err := os.Stat(abs)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if !info.IsDir() {
			continue
		}
		extra, err := plugin.LoadDir(abs)
		if err != nil {
			// 团队工作区里的插件是用户/agent 生成的，单个坏清单不能拖垮
			// 整个成员进程：跳过该目录，把原因写到 stderr 供排查。
			fmt.Fprintf(os.Stderr, "跳过无效团队插件目录 %s: %v\n", abs, err)
			continue
		}
		for _, m := range extra {
			if m == nil || m.Kind == "ui" || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			*manifests = append(*manifests, m)
		}
	}
	return nil
}

// bindWorkspaceToCwd 把 ACP 会话的工作区根绑到 agent 进程的 cwd:
// 启动时的用户项目目录才是 workspace,preset 里写死的 workspace/ 只适合示例。
func bindWorkspaceToCwd(manifests []*plugin.Manifest, cwd string) {
	if cwd == "" {
		return
	}
	managed := false
	for _, m := range manifests {
		if m.ID == "workspace-local" && !m.Disabled {
			managed = true
		}
	}
	for _, m := range manifests {
		switch m.ID {
		case "fs-local":
			setManifestConfig(m, "workspace", cwd)
			setManifestConfig(m, "tmp", filepath.Join(cwd, ".ada-tmp"))
		case "mcp-client":
			setManifestConfig(m, "file", filepath.Join(cwd, ".ada", "mcp.json"))
		case "session-jsonl":
			setManifestConfig(m, "dir", filepath.Join(cwd, ".ada", "sessions"))
		case "shell-local":
			// 有 workspace 服务时根由链解析,不覆盖;独立模式才落到 cwd。
			if managed {
				continue
			}
			setManifestConfig(m, "workspace", cwd)
			setManifestConfig(m, "tmp", filepath.Join(cwd, ".ada-tmp"))
		}
	}
}

// envOverrides 处理桌面宿主按进程注入的 ACP 覆盖：
//
//   - ADA_ACP_MEMORY_FILE:覆盖 memory-helper.path（团队成员的私有记忆文件）；
//   - ADA_ACP_DISABLE_PLUGINS:逗号分隔的插件 id，在装配前标记 disabled。
//
// 只由 host adapter 读取；preset 仍是装配的底稿，这里只做进程级覆盖。
func envOverrides(manifests []*plugin.Manifest, getenv func(string) string) error {
	if getenv == nil {
		return nil
	}
	if path := strings.TrimSpace(getenv("ADA_ACP_MEMORY_FILE")); path != "" {
		for _, m := range manifests {
			if m != nil && m.ID == "memory-helper" {
				setManifestConfig(m, "path", path)
			}
		}
	}
	if file := strings.TrimSpace(getenv("ADA_ACP_MCP_FILE")); file != "" {
		for _, m := range manifests {
			if m != nil && m.ID == "mcp-client" {
				setManifestConfig(m, "file", file)
			}
		}
	}
	raw := strings.TrimSpace(getenv("ADA_ACP_DISABLE_PLUGINS"))
	if raw == "" {
		return nil
	}
	known := map[string]bool{}
	for _, m := range manifests {
		if m != nil {
			known[m.ID] = true
		}
	}
	for _, id := range strings.Split(raw, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if !known[id] {
			return fmt.Errorf("ADA_ACP_DISABLE_PLUGINS 引用了不存在的插件 %q", id)
		}
		for _, m := range manifests {
			if m != nil && m.ID == id {
				m.Disabled = true
			}
		}
	}
	return nil
}

// PermissionEnv 是宿主为每个机器人选择权限档位的环境变量。
const PermissionEnv = "ADA_BOT_PERMISSION"

// permissionOverride 把宿主注入的权限档位折成沙箱配置。
//
// 只读档必须启用 fs-sandbox:fs-local 只负责把虚拟路径映射到根目录,不做只读判定;
// 不启用策略层时,read-only 只是把 shell 白名单收紧,文件照样能写。工作区修改与完全
// 权限只写模式,文件写入靠 fs-local 的根目录(只暴露 /workspace 与 /tmp)约束。
//
// 只读档还会停掉会执行命令的工具插件(shell-helper / background-helper /
// command-helper):它们经 shell 服务绕开文件沙箱,而 preset 不一定接了 shell-guard。
//
// 只有真正读模式的消费者才要求沙箱栈:接了 shell-guard 的 shell 栈、或只读档带 fs 能力。
// 没有 fs/shell 能力的 preset(例如只跑 tool-helper 的示例)不做改动,档位没有可约束的对象;
// 未知档位直接报错,需要沙箱栈却缺插件也报错,否则界面上的档位只是装饰。
func permissionOverride(manifests []*plugin.Manifest, getenv func(string) string) error {
	raw := strings.TrimSpace(getenv(PermissionEnv))
	if raw == "" {
		return nil
	}
	mode := seamsandbox.Mode(raw)
	if !seamsandbox.ValidMode(mode) {
		return fmt.Errorf("未知的机器人权限 %q(只支持 %s / %s / %s)",
			raw, seamsandbox.ModeReadOnly, seamsandbox.ModeWorkspaceWrite, seamsandbox.ModeDanger)
	}

	byID := make(map[string]*plugin.Manifest, len(manifests))
	for _, m := range manifests {
		if m != nil {
			byID[m.ID] = m
		}
	}
	fsActive := enabled(byID["seam-fs"]) && enabled(byID["fs-local"])
	shellActive := enabled(byID["seam-shell"]) && enabled(byID["shell-local"])
	if !fsActive && !shellActive {
		// preset 没有文件/命令能力,权限档位没有可约束的对象。
		return nil
	}

	// 沙箱模式必须写进后端:shell-guard 读它决定只读白名单,fs-sandbox 读它决定写入。
	// 工作区修改/完全权限不强制打开 fs-sandbox —— fs-local 本身只暴露 /workspace 与
	// /tmp,而启用策略装饰器会让 node:fs 整体关闭(见 bridge.nodePermissions)。
	// 只有真正读模式的消费者才算「需要沙箱栈」:shell-guard 决定命令门,只读档的
	// fs-sandbox 决定文件写。只有 shell 而没有 shell-guard 的 preset 不必报错,
	// 那种 preset 的命令本来就不受模式约束。
	needSandbox := (shellActive && enabled(byID["shell-guard"])) ||
		(mode == seamsandbox.ModeReadOnly && fsActive)
	if needSandbox {
		for _, id := range []string{"seam-sandbox", "sandbox-none"} {
			m := byID[id]
			if m == nil {
				return fmt.Errorf("preset 缺少 %s,无法应用机器人权限 %q", id, raw)
			}
			m.Disabled = false
		}
	}
	// 后端在候选清单里就写模式:即使它没被启用(例如没有 shell 的 preset),
	// 以后接上 shell-guard 时也不会读到旧模式。
	if m := byID["sandbox-none"]; m != nil {
		setManifestConfig(m, "mode", string(mode))
	}
	// 完全权限才打开 /host 宿主路径;其它档位保持默认关闭。
	// 即使打开,也把插件目录列为禁写:改 agent 自己的代码属于「极危险操作」。
	if m := byID["fs-local"]; m != nil {
		setManifestConfig(m, "allowHost", mode == seamsandbox.ModeDanger)
		if protect := pluginHostDirs(manifests); len(protect) > 0 {
			setManifestConfig(m, "protectHost", protect)
		}
	}
	// 命令的工作目录同样支持 /host(例如在工作区外的 git 仓库里跑 git)。
	if m := byID["shell-local"]; m != nil {
		setManifestConfig(m, "allowHost", mode == seamsandbox.ModeDanger)
	}

	if mode == seamsandbox.ModeReadOnly {
		// 只读档必须让文件写真的失败:fs-sandbox 打开后,ada:fs 的写入被拒绝,
		// node:fs 也因策略链存在而关闭。
		if fsActive {
			m := byID["fs-sandbox"]
			if m == nil {
				return fmt.Errorf("preset 缺少 fs-sandbox,无法应用机器人权限 %q", raw)
			}
			m.Disabled = false
			if backend, _ := m.Config["backend"].(string); strings.TrimSpace(backend) == "" {
				setManifestConfig(m, "backend", "sandbox-none")
			}
		}
		// 会执行命令的工具绕开文件沙箱,而 preset 不一定接了 shell-guard。
		for _, id := range []string{"shell-helper", "background-helper", "command-helper"} {
			if m := byID[id]; m != nil {
				m.Disabled = true
			}
		}
	}
	return nil
}

// enabled 报告清单存在且未被 preset 停用。
func enabled(m *plugin.Manifest) bool { return m != nil && !m.Disabled }

// pluginHostDirs 返回候选清单的宿主目录(去重、绝对、排序)。
// 它们交给 fs-local 作为 /host 的禁写目录:完全权限仍不许改插件/运行时。
func pluginHostDirs(manifests []*plugin.Manifest) []string {
	seen := make(map[string]bool, len(manifests))
	out := make([]string, 0, len(manifests))
	for _, m := range manifests {
		if m == nil || strings.TrimSpace(m.Dir) == "" {
			continue
		}
		abs, err := filepath.Abs(m.Dir)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		if seen[abs] {
			continue
		}
		seen[abs] = true
		out = append(out, abs)
	}
	sort.Strings(out)
	return out
}

// providerOverride 把宿主注入的供应商选择折成清单覆盖:环境变量语义属于宿主,
// catalog 只做机械改写。未知 provider 报错,不静默回落。
func providerOverride(manifests []*plugin.Manifest, getenv func(string) string) error {
	switch provider := strings.ToLower(strings.TrimSpace(getenv("ADA_LLM_PROVIDER"))); provider {
	case "":
		// 没显式选 provider 时仍然要让思考等级生效:preset 已启用 llm-openai 才写进它的配置。
		thinking := strings.TrimSpace(getenv("ADA_LLM_THINKING"))
		if thinking == "" || !catalog.Enabled(manifests, "llm-openai") {
			return nil
		}
		return catalog.ApplySwitch(manifests, catalog.Switch{EnableID: "llm-openai", Config: map[string]any{"reasoningEffort": thinking}})
	case "openai":
		model := catalog.PickNonBlank(getenv("ADA_LLM_MODEL"), openai.DefaultModel)
		conf := map[string]any{"endpoint": catalog.PickNonBlank(getenv("ADA_LLM_ENDPOINT"), openai.DefaultEndpoint), "model": model, "apiKeyEnv": "ADA_LLM_API_KEY"}
		if thinking := strings.TrimSpace(getenv("ADA_LLM_THINKING")); thinking != "" {
			conf["reasoningEffort"] = thinking
		}
		return catalog.ApplySwitch(manifests, catalog.Switch{EnableID: "llm-openai", DisableID: "llm-replay", AgentID: "agent-loop", Model: model, Config: conf})
	case "replay":
		return catalog.ApplySwitch(manifests, catalog.Switch{EnableID: "llm-replay", DisableID: "llm-openai", AgentID: "agent-loop", Model: catalog.PickModel(manifests, "llm-replay", getenv("ADA_LLM_MODEL"), "replay")})
	default:
		return fmt.Errorf("未知的 LLM provider: %q(只支持 openai / replay)", provider)
	}
}

// setManifestConfig 写入清单配置(Config 可能为 nil)。
func setManifestConfig(m *plugin.Manifest, key string, value any) {
	if m == nil {
		return
	}
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	m.Config[key] = value
}

func cmdInspect(args []string, out, errOut io.Writer) int {
	t := parseTarget(args)
	if t.bad != "" {
		fmt.Fprintln(errOut, t.bad)
		usage(errOut)
		return 2
	}
	manifests, err := loadTarget(t)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", err)
		return 1
	}
	report := assemble.Plan(manifests)
	if !report.OK() {
		for _, w := range report.Warnings {
			fmt.Fprintln(out, "警告:", w)
		}
		for _, p := range report.Problems {
			fmt.Fprintln(out, "问题:", p.String())
		}
		fmt.Fprintln(out, "结果: 不可装配")
		return 1
	}

	app, up, err := mountAll(manifests, report, out)
	if err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}
	defer func() { _ = app.Stop(context.Background()) }()
	snap := app.Inspect()

	if t.json {
		payload := struct {
			Order    []string         `json:"order"`
			Fibers   []jsonFiber      `json:"fibers"`
			Services []jsonService    `json:"services"`
			Effects  []jsonEffect     `json:"effects"`
			Events   []string         `json:"events"`
			Chains   map[string][]int `json:"chains,omitempty"`
		}{Order: up.Order, Events: snap.Events}
		if t.chain {
			payload.Chains = inspectChains(app)
		}
		for _, f := range snap.Fibers {
			payload.Fibers = append(payload.Fibers, jsonFiber{ID: f.ID, Plugin: f.Plugin, State: f.State, Epoch: f.Epoch, Parent: f.Parent})
		}
		for _, s := range snap.Services {
			payload.Services = append(payload.Services, jsonService{Name: s.Name, Version: s.Version, Kind: s.Kind, Provider: s.Provider, Dependents: s.Dependents})
		}
		for _, e := range snap.Effects {
			payload.Effects = append(payload.Effects, jsonEffect{Fiber: e.Fiber, Plugin: e.Plugin, Label: e.Label})
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			fmt.Fprintln(errOut, "序列化失败:", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		return 0
	}

	fmt.Fprintln(out, "顺序:", strings.Join(up.Order, " → "))
	fmt.Fprintln(out, "fibers:")
	for _, f := range snap.Fibers {
		parent := f.Parent
		if parent == "" {
			parent = "-"
		}
		fmt.Fprintf(out, "  %-12s %-10s epoch=%-8d parent=%s\n", f.Plugin, f.State, f.Epoch, parent)
	}
	fmt.Fprintln(out, "services:")
	for _, s := range snap.Services {
		fmt.Fprintf(out, "  %-12s v%d provider=%s dependents=%d\n", s.Name, s.Version, s.Provider, len(s.Dependents))
	}
	fmt.Fprintln(out, "effects:")
	for _, e := range snap.Effects {
		fmt.Fprintf(out, "  %-12s %s\n", e.Plugin, e.Label)
	}
	fmt.Fprintln(out, "events:", strings.Join(snap.Events, ", "))
	if t.chain {
		fmt.Fprintln(out, "chains:")
		chains := inspectChains(app)
		for _, name := range []string{"fs", "shell", "workspace"} {
			p, ok := chains[name]
			if !ok {
				continue
			}
			fmt.Fprintf(out, "  %-6s priorities=%v\n", name, p)
		}
	}
	return 0
}

// inspectChains 读取 fs/shell/workspace 三个 chain 的装饰器优先级(外层到内层)。
//
// net 链已随 ADR 0012 移除:网络不再有受控 seam,Node 网络模块直连标准库。
func inspectChains(app *kernel.App) map[string][]int {
	out := map[string][]int{}
	if v, ok := app.Root().TryService("fs"); ok {
		if c, ok := v.(*seamfs.Chain); ok {
			out["fs"] = c.Applied()
		}
	}
	if v, ok := app.Root().TryService("shell"); ok {
		if c, ok := v.(*seamshell.Chain); ok {
			out["shell"] = c.Applied()
		}
	}
	if v, ok := app.Root().TryService(seamworkspace.ServiceName); ok {
		if c, ok := v.(*seamworkspace.Chain); ok {
			out["workspace"] = c.Applied()
		}
	}
	return out
}

type keyFileEntry struct {
	Public string `json:"public"`
	Trust  string `json:"trust"`
}

func loadKeyRing(path string) (map[string]install.Key, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]keyFileEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]install.Key, len(raw))
	for id, entry := range raw {
		pub, err := base64.StdEncoding.DecodeString(entry.Public)
		if err != nil {
			return nil, fmt.Errorf("密钥 %q 不是合法 base64: %w", id, err)
		}
		trust, err := install.TrustFromKey(entry.Trust)
		if err != nil {
			return nil, err
		}
		out[id] = install.Key{Public: ed25519.PublicKey(pub), Trust: trust}
	}
	return out, nil
}

func parseVerifyArgs(args []string) (dir, keys string, require bool, bad string) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-keys":
			if i+1 >= len(args) {
				return "", "", false, "-keys 缺少文件参数"
			}
			keys = args[i+1]
			i++
		case a == "-require-signature":
			require = true
		case strings.HasPrefix(a, "-"):
			return "", "", false, "未知参数 " + a
		default:
			if dir != "" {
				return "", "", false, "多余的参数 " + a
			}
			dir = a
		}
	}
	if dir == "" {
		return "", "", false, "需要给出插件目录"
	}
	return dir, keys, require, ""
}

func cmdVerify(args []string, out, errOut io.Writer) int {
	dir, keysPath, require, bad := parseVerifyArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	info, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "校验失败:", err)
		return 1
	}
	capList := strings.Join(info.Manifest.Caps, ", ")
	if capList == "" {
		capList = "(无)"
	}
	fmt.Fprintf(out, "插件: %s@%s(%s)\n摘要: %s\n信任: %s\n已签名: %v\n能力: %s\n",
		info.ID, info.Version, info.Kind, info.Digest, info.Trust, info.Signed, capList)
	return 0
}

// parseInstallArgs 解析 install 参数;-dest 是 install 专属,不能走 verify 的参数解析。
func cmdUninstall(args []string, out, errOut io.Writer) int {
	id := ""
	dest := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				fmt.Fprintln(errOut, "-dest 缺少目录参数")
				usage(errOut)
				return 2
			}
			dest = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			fmt.Fprintln(errOut, "未知参数 "+a)
			usage(errOut)
			return 2
		default:
			if id != "" {
				fmt.Fprintln(errOut, "多余的参数 "+a)
				usage(errOut)
				return 2
			}
			id = a
		}
	}
	if id == "" || dest == "" {
		fmt.Fprintln(errOut, "需要插件 id 与 -dest 安装根目录")
		usage(errOut)
		return 2
	}
	removed, err := install.Uninstall(dest, id)
	if err != nil {
		fmt.Fprintln(errOut, "卸载失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已卸载: %s(删除 %d 个版本)\n", id, removed)
	return 0
}

// consent 是安装/升级共用的同意检查:声明能力的插件需要 -yes。
func consent(info *install.Info, yes bool, out, errOut io.Writer) bool {
	if len(info.Manifest.Caps) == 0 || yes {
		return true
	}
	fmt.Fprintf(out, "插件: %s@%s(信任 %s,已签名 %v)\n能力: %s\n",
		info.ID, info.Version, info.Trust, info.Signed, strings.Join(info.Manifest.Caps, ", "))
	fmt.Fprintln(errOut, "该插件声明了能力,需要 -yes 确认")
	return false
}

func cmdUpgrade(args []string, out, errOut io.Writer) int {
	dir, dest, keysPath, require, yes, keep, bad := parseInstallArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	preview, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "校验失败:", err)
		return 1
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.Upgrade(dir, dest, install.Options{Keys: keys, RequireSignature: require, KeepPrevious: keep})
	if err != nil {
		fmt.Fprintln(errOut, "升级失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已升级: %s@%s → %s\n", info.ID, info.Version, info.Dir)
	return 0
}

func cmdCaps(args []string, out, errOut io.Writer) int {
	t := parseTarget(args)
	if t.bad != "" {
		fmt.Fprintln(errOut, t.bad)
		usage(errOut)
		return 2
	}
	manifests, err := loadTarget(t)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", err)
		return 1
	}
	broker := caps.NewBroker(nil)
	grantErr := assemble.GrantManifests(broker, manifests)

	type capRow struct {
		ID      string   `json:"id"`
		Version string   `json:"version"`
		Trust   string   `json:"trust"`
		Caps    []string `json:"caps"`
	}
	rows := make([]capRow, 0, len(manifests))
	for _, m := range manifests {
		trust := m.Trust
		if trust == "" {
			trust = string(caps.TrustThirdParty)
		}
		rows = append(rows, capRow{ID: m.ID, Version: m.Version, Trust: trust, Caps: m.Caps})
	}

	if t.json {
		payload := struct {
			OK      bool     `json:"ok"`
			Error   string   `json:"error,omitempty"`
			Plugins []capRow `json:"plugins"`
		}{OK: grantErr == nil, Plugins: rows}
		if grantErr != nil {
			payload.Error = grantErr.Error()
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			fmt.Fprintln(errOut, "序列化失败:", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		if grantErr != nil {
			return 1
		}
		return 0
	}

	for _, row := range rows {
		capsList := strings.Join(row.Caps, ", ")
		if capsList == "" {
			capsList = "(无)"
		}
		fmt.Fprintf(out, "  %s@%s trust=%s caps=%s\n", row.ID, row.Version, row.Trust, capsList)
	}
	if grantErr != nil {
		fmt.Fprintln(out, "结果: 不可授权")
		fmt.Fprintln(errOut, "授权失败:", grantErr)
		return 1
	}
	fmt.Fprintln(out, "结果: 可授权")
	return 0
}

// cmdRepo 在线读取仓库索引(可选验签),列出可用版本。
func cmdRepo(args []string, out, errOut io.Writer) int {
	url := ""
	keysPath := ""
	requireRepo := false
	asJSON := false
	bad := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-keys":
			if i+1 >= len(args) {
				bad = "-keys 缺少文件参数"
				break
			}
			keysPath = args[i+1]
			i++
		case a == "-require-repo-signature":
			requireRepo = true
		case a == "-json":
			asJSON = true
		case strings.HasPrefix(a, "-"):
			bad = "未知参数 " + a
		default:
			if url != "" {
				bad = "多余的参数 " + a
			} else {
				url = a
			}
		}
		if bad != "" {
			break
		}
	}
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	if url == "" {
		fmt.Fprintln(errOut, "需要仓库索引 URL")
		usage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	entries, err := install.FetchRepoIndex(context.Background(), url, keys, requireRepo)
	if err != nil {
		fmt.Fprintln(errOut, "读取仓库失败:", err)
		return 1
	}
	if asJSON {
		b, err := json.MarshalIndent(map[string]any{"ok": true, "entries": entries}, "", "  ")
		if err != nil {
			fmt.Fprintln(errOut, "序列化失败:", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		return 0
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, "仓库: (空)")
		return 0
	}
	fmt.Fprintf(out, "仓库插件(%d):\n", len(entries))
	for _, e := range entries {
		fmt.Fprintf(out, "  %s@%s dir=%s\n", e.ID, e.Version, e.Dir)
	}
	return 0
}

func cmdUpdate(args []string, out, errOut io.Writer) int {
	id := ""
	repo := ""
	repoURL := ""
	dest := ""
	keysPath := ""
	require := false
	requireRepo := false
	yes := false
	bad := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-repo":
			if i+1 >= len(args) {
				bad = "-repo 缺少目录参数"
				break
			}
			repo = args[i+1]
			i++
		case a == "-repo-url":
			if i+1 >= len(args) {
				bad = "-repo-url 缺少 URL 参数"
				break
			}
			repoURL = args[i+1]
			i++
		case a == "-dest":
			if i+1 >= len(args) {
				bad = "-dest 缺少目录参数"
				break
			}
			dest = args[i+1]
			i++
		case a == "-keys":
			if i+1 >= len(args) {
				bad = "-keys 缺少文件参数"
				break
			}
			keysPath = args[i+1]
			i++
		case a == "-require-signature":
			require = true
		case a == "-require-repo-signature":
			requireRepo = true
		case a == "-yes":
			yes = true
		case strings.HasPrefix(a, "-"):
			bad = "未知参数 " + a
		default:
			if id != "" {
				bad = "多余的参数 " + a
			} else {
				id = a
			}
		}
		if bad != "" {
			break
		}
	}
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	if id == "" || (repo == "" && repoURL == "") || dest == "" || (repo != "" && repoURL != "") {
		fmt.Fprintln(errOut, "需要插件 id、且 -repo 与 -repo-url 二选一、-dest 安装根")
		usage(errOut)
		return 2
	}
	if repoURL != "" {
		return runRemoteUpdate(id, repoURL, dest, keysPath, require, requireRepo, yes, out, errOut)
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	opts := install.Options{Keys: keys, RequireSignature: require, RepoKeys: keys, RequireRepoSignature: requireRepo}
	preview, err := install.PreviewRepoUpdate(repo, id, opts)
	if err != nil {
		fmt.Fprintln(errOut, "校验仓库版本失败:", err)
		return 1
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.UpdateFromRepo(repo, id, dest, opts)
	if err != nil {
		fmt.Fprintln(errOut, "更新失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已更新: %s@%s → %s\n", info.ID, info.Version, info.Dir)
	return 0
}

// runRemoteUpdate 从在线仓库更新:先预览/同意,再下载 artifact 安装。
func runRemoteUpdate(id, repoURL, dest, keysPath string, require, requireRepo, yes bool, out, errOut io.Writer) int {
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	opts := install.Options{
		Keys: keys, RequireSignature: require,
		RepoKeys: keys, RequireRepoSignature: requireRepo,
	}
	preview, err := install.PreviewRemoteUpdate(context.Background(), repoURL, id, opts)
	if err != nil {
		fmt.Fprintln(errOut, "校验在线版本失败:", err)
		return 1
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.UpdateFromRemote(context.Background(), repoURL, id, dest, opts)
	if err != nil {
		fmt.Fprintln(errOut, "更新失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已更新: %s@%s → %s\n", info.ID, info.Version, info.Dir)
	return 0
}

func cmdRollback(args []string, out, errOut io.Writer) int {
	id := ""
	dest := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				fmt.Fprintln(errOut, "-dest 缺少目录参数")
				usage(errOut)
				return 2
			}
			dest = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			fmt.Fprintln(errOut, "未知参数 "+a)
			usage(errOut)
			return 2
		default:
			if id != "" {
				fmt.Fprintln(errOut, "多余的参数 "+a)
				usage(errOut)
				return 2
			}
			id = a
		}
	}
	if id == "" || dest == "" {
		fmt.Fprintln(errOut, "需要插件 id 与 -dest 安装根目录")
		usage(errOut)
		return 2
	}
	version, err := install.Rollback(dest, id)
	if err != nil {
		fmt.Fprintln(errOut, "回滚失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已回滚: %s → %s\n", id, version)
	return 0
}

// cmdList 列出安装根目录的索引。
func cmdList(args []string, out, errOut io.Writer) int {
	dest := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				fmt.Fprintln(errOut, "-dest 缺少目录参数")
				usage(errOut)
				return 2
			}
			dest = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			fmt.Fprintln(errOut, "未知参数 "+a)
			usage(errOut)
			return 2
		default:
			fmt.Fprintln(errOut, "多余的参数 "+a)
			usage(errOut)
			return 2
		}
	}
	if dest == "" {
		fmt.Fprintln(errOut, "缺少 -dest 安装根目录")
		usage(errOut)
		return 2
	}
	entries, err := install.List(dest)
	if err != nil {
		fmt.Fprintln(errOut, "读取索引失败:", err)
		return 1
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, "已安装插件: (空)")
		return 0
	}
	fmt.Fprintf(out, "已安装插件(%d):\n", len(entries))
	for _, e := range entries {
		capsList := strings.Join(e.Caps, ", ")
		if capsList == "" {
			capsList = "(无)"
		}
		fmt.Fprintf(out, "  %s@%s trust=%s signed=%v caps=%s\n", e.ID, e.Version, e.Trust, e.Signed, capsList)
	}
	return 0
}

func parseInstallArgs(args []string) (dir, dest, keys string, require, yes, keep bool, bad string) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-dest":
			if i+1 >= len(args) {
				return "", "", "", false, false, false, "-dest 缺少目录参数"
			}
			dest = args[i+1]
			i++
		case a == "-keys":
			if i+1 >= len(args) {
				return "", "", "", false, false, false, "-keys 缺少文件参数"
			}
			keys = args[i+1]
			i++
		case a == "-require-signature":
			require = true
		case a == "-yes":
			yes = true
		case a == "-keep":
			keep = true
		case strings.HasPrefix(a, "-"):
			return "", "", "", false, false, false, "未知参数 " + a
		default:
			if dir != "" {
				return "", "", "", false, false, false, "多余的参数 " + a
			}
			dir = a
		}
	}
	if dir == "" {
		return "", "", "", false, false, false, "需要给出插件目录"
	}
	if dest == "" {
		return "", "", "", false, false, false, "缺少 -dest 安装根目录"
	}
	return dir, dest, keys, require, yes, keep, ""
}

func cmdInstall(args []string, out, errOut io.Writer) int {
	dir, dest, keysPath, require, yes, keep, bad := parseInstallArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	keys, err := loadKeyRing(keysPath)
	if err != nil {
		fmt.Fprintln(errOut, "加载密钥失败:", err)
		return 1
	}
	preview, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "校验失败:", err)
		return 1
	}
	if keep {
		fmt.Fprintln(errOut, "-keep 只用于 upgrade")
		return 2
	}
	if !consent(preview, yes, out, errOut) {
		return 2
	}
	info, err := install.Install(dir, dest, install.Options{Keys: keys, RequireSignature: require})
	if err != nil {
		fmt.Fprintln(errOut, "安装失败:", err)
		return 1
	}
	fmt.Fprintf(out, "已安装: %s@%s → %s(信任 %s,已签名 %v)\n", info.ID, info.Version, info.Dir, info.Trust, info.Signed)
	return 0
}
