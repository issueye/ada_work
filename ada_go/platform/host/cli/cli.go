// Package cli 是 host/cli 适配器:把 ada 的命令实现从 main 中分离出来,
// 以 io.Writer 注入输出,便于测试与嵌入其它宿主。
//
// 它只做平台映射(参数解析、退出码、文本输出),业务仍在内核/插件/基础设施里。
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/catalog"
	"github.com/issueye/ada_go_v2/platform/cli"
	"github.com/issueye/ada_go_v2/platform/host/builtins"
	hostlazy "github.com/issueye/ada_go_v2/platform/host/lazy"
	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
	hostrpc "github.com/issueye/ada_go_v2/platform/host/rpc"
	"github.com/issueye/ada_go_v2/platform/install"
	installcli "github.com/issueye/ada_go_v2/platform/install/cli"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/platform/preset"
	uipackcli "github.com/issueye/ada_go_v2/platform/uipack/cli"
	"github.com/issueye/ada_go_v2/platform/version"
	openai "github.com/issueye/ada_go_v2/plugins/provider/llm-openai"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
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
// 只有流式命令(rpc)会读 in;其余命令忽略它。单独暴露是为了让测试
// 不必替换 os.Stdin。
//
// 命令结束时恢复进入前的 cwd:装配基目录的切换只服务于本命令内的资源解析,
// 不能泄漏给同进程里的下一次调用(测试与内嵌宿主会一次跑多条命令)。
func RunWithIO(args []string, in io.Reader, out, errOut io.Writer) int {
	if len(args) == 0 {
		usage(errOut)
		return 2
	}
	if args[0] == "--version" || args[0] == "-version" {
		return cmdVersion(out)
	}
	if start, err := os.Getwd(); err == nil {
		defer func() { _ = os.Chdir(start) }()
	}
	// install 家族命令在 platform/install/cli:把总用法注入进去,
	// 参数错误时用户看到的仍是同一条用法表,而不是两个口径。
	inst := installcli.New(func(w io.Writer) { usage(w) })
	switch args[0] {
	case "plan":
		return cmdPlan(args[1:], out, errOut)
	case "up":
		return cmdUp(args[1:], out, errOut)
	case "inspect":
		return cmdInspect(args[1:], out, errOut)
	case "agent":
		return cmdAgent(args[1:], out, errOut)
	case "rpc":
		return cmdRPC(args[1:], in, out, errOut)
	case "relay":
		return cmdRelay(args[1:], out, errOut)
	case "verify":
		return inst.Verify(args[1:], out, errOut)
	case "install":
		return inst.Install(args[1:], out, errOut)
	case "list":
		return inst.List(args[1:], out, errOut)
	case "uninstall":
		return inst.Uninstall(args[1:], out, errOut)
	case "upgrade":
		return inst.Upgrade(args[1:], out, errOut)
	case "rollback":
		return inst.Rollback(args[1:], out, errOut)
	case "caps":
		return cmdCaps(args[1:], out, errOut)
	case "repo":
		return inst.Repo(args[1:], out, errOut)
	case "check":
		return cmdCheck(args[1:], out, errOut)
	case "pack":
		return uipackcli.New(func(w io.Writer) { usage(w) }).Pack(args[1:], out, errOut)
	case "serve-repo":
		return cmdServeRepo(args[1:], out, errOut)
	case "serve":
		return cmdServe(args[1:], out, errOut)
	case "update":
		return inst.Update(args[1:], out, errOut)
	case "version":
		return cmdVersion(out)
	default:
		usage(errOut)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `用法:
  ada version|--version                       打印版本/提交/构建时间(发布包里的版号来自仓库 VERSION)
  ada plan    <插件目录|--preset 文件> [-json]
  ada up      <插件目录|--preset 文件>
  ada inspect <插件目录|--preset 文件> [-json] [-chain]
  ada agent   <插件目录|--preset 文件> -message <文本> [-workspace <id>] [-json]
  ada rpc     <插件目录|--preset 文件> [-listen 地址 [-token 令牌] | -relay 地址 -room 房间 [-token 令牌]]
  ada relay   -listen 地址 [-token 令牌]
  ada verify  <插件目录> [-keys 密钥文件] [-require-signature]
  ada install <插件目录> -dest <安装根> [-keys 密钥文件] [-require-signature] [-yes]
  ada list    -dest <安装根>
  ada uninstall <插件 id> -dest <安装根>
  ada upgrade <插件目录> -dest <安装根> [-keys 密钥文件] [-require-signature] [-yes] [-keep]
  ada rollback <插件 id> -dest <安装根>
  ada caps    <插件目录|--preset 文件> [-json]
  ada repo    <仓库索引 URL> [-keys 密钥文件] [-require-repo-signature] [-json]
  ada check   <插件目录> [--smoke <工具名> --args '<JSON>'] [-json]
  ada check   <插件集合目录|--preset 文件> [-json]
  ada pack    <插件目录> [-types] [-key <ed25519 私钥文件> -key-id <密钥名>]   前端插件 format 3 打包(bundle+ui.manifest.json+签名)
  ada serve-repo -root <目录> -addr <地址> [-token <token>]
  ada serve   -root <目录> -addr <地址> [-token <token>] [-rate-limit N]
  ada update  <插件 id> -repo <仓库目录> |-repo-url <索引 URL> -dest <安装根> [-keys 密钥文件] [-require-signature] [-require-repo-signature] [-yes]

rpc 在 stdin/stdout 上说自研 RPC 控制协议(ADR 0026);
stdout 只输出协议消息,日志一律走 stderr。
rpc -listen 地址 改为 TCP 监听(建议同时设 -token;非本机监听必须设),
移动端 ada_mobile 通过「局域网模式」直连同一个 agent。
rpc -relay 地址 -room 房间 改为主动连接中继服务(ada relay);手机切到「中继模式」
填同一中继地址、房间与令牌即可从任意网络接入,无需在同一局域网。
relay 启动中继服务:只做握手鉴权与按房间转发,不解析 RPC;手机断开后电脑端保持在线。

退出码:0=成功,1=计划不可执行/装配或校验失败,2=用法错误。
`)
}

// targetFlagParser 是「目录 | --preset」这套目标参数的唯一声明。
//
// 所有装配类命令（plan/up/inspect/agent/rpc/caps/check）共用它：参数的形状是数据，
// 不再每条命令各写一遍遍历循环。
var targetFlagParser = cli.New(
	cli.Flag{Name: "-json"},
	cli.Flag{Name: "-chain", Aliases: []string{"--chain"}},
	cli.Flag{Name: "-preset", Aliases: []string{"--preset"}, HasValue: true},
)

type target struct {
	dir       string
	preset    string
	workspace string
	json      bool
	chain     bool
	bad       string
}

// parseTarget 解析目标参数。它保留 bad 字段而不是返回 error，
// 是因为调用方已经有「打错误 + 打用法 + 退出码 2」的统一出口（runAssemble）。
func parseTarget(args []string) target {
	var t target
	// 位置参数只允许一个（目录）；多余的位置参数由框架报「多余的参数」。
	p, err := targetFlagParser.Parse(args, 1)
	if err != nil {
		t.bad = err.Error()
		return t
	}
	t.json = p.Has("-json")
	t.chain = p.Has("-chain")
	t.preset = p.String("-preset")
	if len(p.Positional) > 0 {
		t.dir = p.Positional[0]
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

// mountLazy 是各装配类命令共用的挂载逻辑:只挂 startup 插件,
// on-demand 插件交给 hostlazy.Manager 在消费前激活;失败时停掉半装的 app。
//
// up/inspect 只看启动形态,不激活懒插件(那正是要观察的状态);
// agent/rpc 在轮次开始前 Ensure,工具面与全量挂载时一致。
// mountedAssembly 是一次装配的全部持有物:rpc 宿主还要用
// deferred/lookup 做动态装配(批 G1),其余命令只用前三件。
type mountedAssembly struct {
	app      *kernel.App
	up       *assemble.UpReport
	lazy     *hostlazy.Manager
	deferred *assemble.Deferred
	lookup   assemble.Lookup
}

func mountLazy(manifests []*plugin.Manifest, report *assemble.Report, out io.Writer) (*kernel.App, *assemble.UpReport, *hostlazy.Manager, error) {
	mounted, err := mountAssembly(manifests, report, out)
	if err != nil {
		return nil, nil, nil, err
	}
	return mounted.app, mounted.up, mounted.lazy, nil
}

func mountAssembly(manifests []*plugin.Manifest, report *assemble.Report, out io.Writer) (*mountedAssembly, error) {
	if err := builtins.ApplyAutoGrants(manifests); err != nil {
		return nil, err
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
	up, deferred, err := assemble.UpLazy(app, manifests, report, lookup)
	if err != nil {
		_ = app.Stop(context.Background())
		return nil, err
	}
	lazyMgr := hostlazy.New(deferred, func(format string, args ...any) {
		fmt.Fprintf(out, format+"\n", args...)
	})
	return &mountedAssembly{app: app, up: up, lazy: lazyMgr, deferred: deferred, lookup: lookup}, nil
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

	app, up, lazyMgr, err := mountLazy(manifests, report, out)
	if err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}
	ctx := context.Background()

	fmt.Fprintln(out, "装配完成:", strings.Join(up.Order, " → "))
	if ids := lazyMgr.IDs(); len(ids) > 0 {
		fmt.Fprintf(out, "懒激活未挂载(%d,消费前自动激活): %s\n", len(ids), strings.Join(ids, ", "))
	}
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
	app, _, lazyMgr, err := mountLazy(manifests, report, out)
	if err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}
	defer func() { _ = app.Stop(context.Background()) }()
	// 一次性 agent 命令马上就要跑一轮:轮次开始前激活懒插件,
	// 工具索引与暴露 schema 才与全量挂载时一致。
	if err := lazyMgr.Ensure(context.Background()); err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}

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
		chain, err := contract.Service[*seamworkspace.Chain](app.Root(), seamworkspace.ServiceName)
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

// cmdVersion 打印版本号：与各 sidecar 同口径的一行
// 「ada <版本> <提交> <构建时间>」后附平台，桌面端启动时据此核对
// 运行时是否与桌面同批（旧运行时不认 --version，只会走 usage 退出 2）。
//
// 版号在构建期由 ada_pack 从仓库根的 VERSION 文件读出来、经 -ldflags -X
// 注入 platform/version；源码直接 go build 时是 dev，一眼能看出「不是发布版」。
func cmdVersion(out io.Writer) int {
	fmt.Fprintf(out, "%s (%s/%s)\n", version.Line("ada"), runtime.GOOS, runtime.GOARCH)
	return 0
}

// rpcFlags 是 rpc 子命令自己的网络开关;其余参数仍交给 parseTarget。
type rpcFlags struct {
	listen string
	relay  string
	room   string
	token  string
}

// parseRPCFlags 从参数里摘出 -listen / -relay / -room / -token,其余原样返回给目标参数解析。
func parseRPCFlags(args []string) (rpcFlags, []string, string) {
	var f rpcFlags
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, val, hasEq := strings.Cut(arg, "=")
		switch name {
		case "-listen", "--listen", "-relay", "--relay", "-room", "--room", "-token", "--token":
			if !hasEq {
				if i+1 >= len(args) {
					return f, nil, name + " 需要值"
				}
				i++
				val = args[i]
			}
			switch name {
			case "-listen", "--listen":
				f.listen = strings.TrimSpace(val)
			case "-relay", "--relay":
				f.relay = strings.TrimSpace(val)
			case "-room", "--room":
				f.room = strings.TrimSpace(val)
			default:
				f.token = val
			}
		default:
			rest = append(rest, arg)
		}
	}
	return f, rest, ""
}

// requireTokenForRemote 报告监听地址是否暴露到非本机:非回环地址没有令牌时拒绝启动。
func requireTokenForRemote(addr, token string) error {
	if strings.TrimSpace(token) != "" {
		return nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("监听地址非法 %q: %w", addr, err)
	}
	if host == "" {
		return fmt.Errorf("监听 %s 会暴露到所有网卡,必须设置 -token", addr)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("监听 %s 不是本机地址,必须设置 -token", addr)
}

// cmdRPC 在 stdin/stdout 上跑自研 RPC(ADR 0026):装配 preset 后交给 host/rpc。
//
// 旧协议适配层已删除，协议唯一。
// stdout 只放协议消息;日志/警告/装配输出全部走 stderr,避免污染协议流。
// 指定 -listen 时改为 TCP 监听,供移动端/远程客户端连接。
func cmdRPC(args []string, in io.Reader, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return cmdRPCContext(ctx, args, in, out, errOut)
}

// cmdRPCContext 是 cmdRPC 的可取消版本(测试用来关闭 TCP 监听)。
func cmdRPCContext(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	rpc, args, bad := parseRPCFlags(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	if rpc.listen != "" && rpc.relay != "" {
		fmt.Fprintln(errOut, "-listen 与 -relay 不能同时使用")
		return 2
	}
	if rpc.listen != "" {
		if err := requireTokenForRemote(rpc.listen, rpc.token); err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
	}
	if rpc.relay != "" {
		if _, err := hostrelay.NormalizeAddr(rpc.relay); err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
		if rpc.room == "" {
			fmt.Fprintln(errOut, "中继模式需要 -room 房间号")
			return 2
		}
	}
	t := parseTarget(args)
	if t.bad != "" {
		fmt.Fprintln(errOut, t.bad)
		usage(errOut)
		return 2
	}
	// 先记下启动时的工作目录:loadTarget 会把进程切到装配基目录,
	// 而控制协议的工作区根要的是宿主启动 agent 时所在的目录(用户项目目录)。
	cwd, cwdErr := os.Getwd()
	manifests, err := loadTarget(t)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", err)
		return 1
	}
	if err := loadExtraPlugins(&manifests, os.Getenv); err != nil {
		fmt.Fprintln(errOut, "加载外部插件失败:", err)
		return 1
	}
	if cwdErr == nil {
		bindWorkspaceToCwd(manifests, cwd)
	}
	readDirs, writeDirs, err := envOverrides(manifests, os.Getenv)
	if err != nil {
		fmt.Fprintln(errOut, "宿主环境覆盖失败:", err)
		return 1
	}
	// consent 启动门禁(批 G2):pending/rejected 的外部插件
	// 重启也不能被扫描层自动装配绕过。
	consentStore := applyConsentStartupGate(manifests, os.Getenv, errOut)
	// 作用域目录先算出来:插件技能路径里的 ${WORKSPACE_PATH} 之类要靠它展开,
	// 两边必须用同一份目录,否则清单里写的和实际读到的会分叉。
	scopes := resolveSkillScopes(cwd, os.Getenv)
	applyPluginSkills(manifests, scopes, func(format string, args ...any) {
		fmt.Fprintf(errOut, "插件技能: "+format+"\n", args...)
	})
	applySkillScopes(manifests, scopes, readDirs, writeDirs, func(format string, args ...any) {
		fmt.Fprintf(errOut, "技能作用域: "+format+"\n", args...)
	})
	// plugin_scaffold 的四层落点与技能作用域同理:路径只有宿主知道,
	// 注入给 plugin-helper 并扩 fs 白名单;须在 applySkillScopes 之后。
	applyPluginScaffoldDirs(manifests, os.Getenv, func(format string, args ...any) {
		fmt.Fprintf(errOut, "插件落点: "+format+"\n", args...)
	})
	// 宿主给每个机器人选的权限档位在 rpc 命令下生效:它必须真的改变沙箱模式,
	// 否则界面上的三档只是装饰。
	if err := permissionOverride(manifests, os.Getenv); err != nil {
		fmt.Fprintln(errOut, "机器人权限覆盖失败:", err)
		return 1
	}
	// 宿主的供应商选择(ada_chat 的模型设置)在 rpc 命令下也生效:
	// 不读这套环境变量时,rpc-release 的 llm-replay 会一直用回放脚本作答。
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
	mounted, err := mountAssembly(manifests, report, errOut)
	if err != nil {
		fmt.Fprintln(errOut, "装配失败:", err)
		return 1
	}
	app, lazyMgr := mounted.app, mounted.lazy
	defer func() { _ = app.Stop(context.Background()) }()
	// 动态装配(批 G1):agent 生成的插件经 plugin_activate 在本
	// 进程增量装配,不重启。构造失败只降级该能力并明示,不拖垮
	// 整个机器人进程——其余工具照常可用。
	activator, actErr := buildActivator(mounted, manifests, os.Getenv, errOut, consentStore)
	if actErr != nil {
		fmt.Fprintln(errOut, "动态装配不可用:", actErr)
	}
	// 懒插件不在进程启动时挂载:闲置机器人只付 startup 成本;首轮
	// session.prompt/inject 前由 host/rpc 激活,空闲回收在后台周期执行。
	stopReclaim := lazyMgr.Start(ctx)
	defer stopReclaim()
	if rpc.relay != "" {
		target, _ := hostrelay.NormalizeAddr(rpc.relay)
		fmt.Fprintf(out, "中继连接: %s（房间 %s）\n", target, rpc.room)
		serve := func(conn io.ReadWriteCloser) error {
			return hostrpc.ServeWithOptions(ctx, app, conn, conn, hostrpc.Options{Manifests: manifests, Token: rpc.token, Lazy: lazyMgr, Activator: activator, ManifestsFn: manifestsFn(activator)})
		}
		err := hostrelay.RunAgent(ctx, hostrelay.AgentOptions{
			Addr: target, Room: rpc.room, Token: rpc.token,
			Logf: func(format string, args ...any) { fmt.Fprintf(errOut, "中继: "+format+"\n", args...) },
		}, serve)
		if err != nil {
			if ctx.Err() != nil {
				fmt.Fprintln(out, "已停止。")
				return 0
			}
			fmt.Fprintln(errOut, "中继服务失败:", err)
			return 1
		}
		fmt.Fprintln(out, "已停止。")
		return 0
	}
	if rpc.listen != "" {
		ln, err := net.Listen("tcp", rpc.listen)
		if err != nil {
			fmt.Fprintln(errOut, "监听失败:", err)
			return 1
		}
		fmt.Fprintf(out, "RPC 服务: tcp://%s\n", ln.Addr().String())
		if rpc.token == "" {
			fmt.Fprintln(errOut, "提示: 未设置 -token，仅建议本机回环地址使用。")
		}
		if err := hostrpc.ServeTCP(ctx, app, ln, hostrpc.TCPOptions{Manifests: manifests, Token: rpc.token, Lazy: lazyMgr, Activator: activator, ManifestsFn: manifestsFn(activator)}); err != nil {
			fmt.Fprintln(errOut, "控制服务失败:", err)
			return 1
		}
		fmt.Fprintln(out, "已停止。")
		return 0
	}
	if err := hostrpc.ServeWithOptions(ctx, app, in, out, hostrpc.Options{Manifests: manifests, Lazy: lazyMgr, Activator: activator, ManifestsFn: manifestsFn(activator)}); err != nil {
		fmt.Fprintln(errOut, "控制服务失败:", err)
		return 1
	}
	return 0
}

// cmdRelay 启动中继服务:手机与电脑都主动连它,按房间配对并逐行透传 RPC 帧。
func cmdRelay(args []string, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return cmdRelayContext(ctx, args, out, errOut)
}

// cmdRelayContext 是 cmdRelay 的可取消版本(测试用来关闭监听)。
func cmdRelayContext(ctx context.Context, args []string, out, errOut io.Writer) int {
	f, rest, bad := parseRPCFlags(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	if len(rest) > 0 {
		fmt.Fprintln(errOut, "未知参数:", rest[0])
		usage(errOut)
		return 2
	}
	if f.relay != "" || f.room != "" {
		fmt.Fprintln(errOut, "ada relay 不接受 -relay / -room（它们属于 ada rpc）")
		return 2
	}
	if f.listen == "" {
		fmt.Fprintln(errOut, "relay 需要 -listen 地址")
		usage(errOut)
		return 2
	}
	if err := requireTokenForRemote(f.listen, f.token); err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	ln, err := net.Listen("tcp", f.listen)
	if err != nil {
		fmt.Fprintln(errOut, "监听失败:", err)
		return 1
	}
	fmt.Fprintf(out, "中继服务: tcp://%s\n", ln.Addr().String())
	if f.token == "" {
		fmt.Fprintln(errOut, "提示: 未设置 -token，仅建议本机回环测试使用。")
	}
	opts := hostrelay.ServerOptions{
		Token: f.token,
		Logf:  func(format string, args ...any) { fmt.Fprintf(errOut, "中继: "+format+"\n", args...) },
	}
	if err := hostrelay.ServeTCP(ctx, ln, opts); err != nil {
		fmt.Fprintln(errOut, "中继服务失败:", err)
		return 1
	}
	fmt.Fprintln(out, "已停止。")
	return 0
}

// lastPluginConflicts 是最近一次 loadExtraPlugins 的冲突裁决记录,
// 供宿主界面查询展示(冲突不静默吞,见 platform/plugin 的等级规则)。
var lastPluginConflicts []plugin.Conflict

// LastPluginConflicts 返回最近一次外部插件装载的冲突清单(副本)。
func LastPluginConflicts() []plugin.Conflict {
	return append([]plugin.Conflict(nil), lastPluginConflicts...)
}

// loadExtraPlugins 加载宿主注入的外部插件目录(ADA_RPC_PLUGIN_DIRS)。
//
// 每项是 `等级=路径`(global/shared/workspace/private),等级决定同 id
// 冲突的覆盖权,规则与裁决在 platform/plugin.MergeScoped;这里只做
// 解析、打印与保留冲突清单。旧的无前缀纯路径格式不再接受:等级决定
// 信任,猜默认等级等于替注入方做信任决定。
func loadExtraPlugins(manifests *[]*plugin.Manifest, getenv func(string) string) error {
	if getenv == nil {
		return nil
	}
	dirs, err := plugin.ParseScopedDirs(getenv("ADA_RPC_PLUGIN_DIRS"))
	if err != nil {
		return fmt.Errorf("ADA_RPC_PLUGIN_DIRS: %w", err)
	}
	lastPluginConflicts = plugin.MergeScoped(manifests, dirs, func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	})
	for _, c := range lastPluginConflicts {
		fmt.Fprintf(os.Stderr, "插件冲突 %s:保留 %s(%s),丢弃 %s(%s):%s\n",
			c.ID, c.KeptScope, c.KeptDir, c.DroppedScope, c.DroppedDir, c.Reason)
	}
	return nil
}

// bindWorkspaceToCwd 把控制会话的工作区根绑到 agent 进程的 cwd:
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
			setManifestConfig(m, "tmp", filepath.Join(cwd, ".ada_tmp"))
		case "mcp-client":
			setManifestConfig(m, "file", filepath.Join(cwd, ".ada", "mcp.json"))
		case "session-jsonl":
			setManifestConfig(m, "dir", filepath.Join(cwd, ".ada", "sessions"))
		case "shell-local":
			// /tmp 只跟进程的 cwd 走，与是否启用 workspace 服务无关；托管模式只
			// 保留 workspace 根不覆盖（根由链按会话解析），tmp 仍要锁到当前项目。
			setManifestConfig(m, "tmp", filepath.Join(cwd, ".ada_tmp"))
			// 有 workspace 服务时根由链解析,不覆盖;独立模式才落到 cwd。
			if managed {
				continue
			}
			setManifestConfig(m, "workspace", cwd)
		}
	}
}

// envOverrides 处理桌面宿主按进程注入的绝对路径覆盖(分别覆盖 mcp-client.file、
// schedule-helper.file;ADA_RPC_DISABLE_PLUGINS 是逗号分隔的插件 id,
// 装配前标记 disabled),并返回这些文件所在的目录。
// 它们都是家目录里的清单:agent 的 cwd 是项目目录,不在 /workspace 下,必须绝对路径。
// 返回值是**两组目录**(读/写分开):schedules 由插件经 ada:fs 读写,进两张表;
// mcp 只由宿主的 Go 插件读,不进白名单——团队的 mcp.json 在组家目录根上,放进去等于
// 把 memory.json / copies 全开给模型。
func envOverrides(manifests []*plugin.Manifest, getenv func(string) string) (readDirs, writeDirs []string, err error) {
	if getenv == nil {
		return nil, nil, nil
	}
	for _, ov := range []struct{ env, pluginID, field string }{
		{HomeSchedulesEnv, "schedule-helper", "file"},
	} {
		path := strings.TrimSpace(getenv(ov.env))
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			return nil, nil, fmt.Errorf("%s 必须是绝对路径: %s", ov.env, path)
		}
		dir := filepath.Dir(path)
		readDirs = append(readDirs, dir)
		writeDirs = append(writeDirs, dir)
		for _, m := range manifests {
			if m != nil && m.ID == ov.pluginID {
				setManifestConfig(m, ov.field, path)
			}
		}
	}
	// MCP 配置文件路径覆盖;TS mcp-client 经 ada:fs 读它,所以只把**这一个文件**
	// 放进只读白名单(不是它所在的目录:组家目录根上还有 memory.json/tasks/copies)。
	if path := strings.TrimSpace(getenv(HomeMCPEnv)); path != "" {
		if !filepath.IsAbs(path) {
			return nil, nil, fmt.Errorf("%s 必须是绝对路径: %s", HomeMCPEnv, path)
		}
		for _, m := range manifests {
			if m != nil && m.ID == "mcp-client" {
				setManifestConfig(m, "file", path)
			}
		}
	}
	for _, m := range manifests {
		if m == nil || m.ID != "mcp-client" || m.Config == nil {
			continue
		}
		path, _ := m.Config["file"].(string)
		if path = strings.TrimSpace(path); path != "" && filepath.IsAbs(path) {
			readDirs = append(readDirs, path)
		}
		break
	}
	// 插件开关按进程注入:enable 先应用,用户在插件列表里的 disable 仍能覆盖。
	for _, ov := range []struct {
		env     string
		disable bool
	}{{"ADA_RPC_ENABLE_PLUGINS", false}, {"ADA_RPC_DISABLE_PLUGINS", true}} {
		raw := strings.TrimSpace(getenv(ov.env))
		if raw == "" {
			continue
		}
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			found := false
			for _, m := range manifests {
				if m != nil && m.ID == id {
					m.Disabled = ov.disable
					found = true
				}
			}
			if !found {
				return readDirs, writeDirs, fmt.Errorf("%s 引用了不存在的插件 %q", ov.env, id)
			}
		}
	}
	return readDirs, writeDirs, nil
}

// 技能作用域的目录环境变量。解绑工作区之后,技能不再跟着项目目录走:
//
//	global    <配置目录>/.ada/skills            ← 所有机器人与项目共用
//	bot       <家目录>/bots/<机器人 id>/skills   ← 只给这个机器人
//	leader    <家目录>/bots/<leader id>/orchestration/skills  ← 名单成员共享
//	workspace <项目目录>/.ada/skills             ← 项目自带的技能(跟着仓库走)
//	plugin    各插件包里的 skills/                ← 由清单声明,见 applyPluginSkills
//
// 前四者都是**绝对路径**:技能这一层没有虚拟根,清单与配置里用占位符表达
// (${GLOBAL_PATH} / ${BOT_PATH} / ${LEADER_PATH} / ${WORKSPACE_PATH}),
// 宿主在装配期展开成绝对路径。读靠 fs 的只读白名单,写靠可写白名单
// (见 fs-local 的 readRoots / writeRoots)。
//
// bot/leader 目录由宿主按家目录算好后直接给出(一个进程就是其中一个机器人),
// 不再需要「根目录 + id」两步推导。
const (
	// SkillGlobalEnv 指向全局技能目录(绝对路径)。
	SkillGlobalEnv = "ADA_SKILL_GLOBAL"
	// SkillBotEnv 指向当前机器人的私有技能目录(绝对路径)。
	SkillBotEnv = "ADA_SKILL_BOT"
	// SkillLeaderEnv 指向当前编排(leader)的共享技能目录(绝对路径)。
	SkillLeaderEnv = "ADA_SKILL_LEADER"
	// Home*Env 指向家目录里的清单:agent 的 cwd 是项目目录,
	// 这些文件不在 /workspace 下,插件必须拿绝对路径。
	HomeMCPEnv       = "ADA_RPC_MCP_FILE"
	HomeSchedulesEnv = "ADA_RPC_SCHEDULES_FILE"
)

// skillScopes 是算出来的作用域目录(plugin 由清单逐个给,这里只给前四层)。
type skillScopes struct {
	// Root 是项目目录的绝对路径。
	Root string
	// Global 是全局技能目录(绝对路径);为空表示这个宿主没有全局技能。
	Global string
	// Bot 是当前机器人私有的技能目录(绝对路径,在家目录里)。
	Bot string
	// Leader 是当前编排的共享技能目录(绝对路径)。
	Leader string
	// Workspace 是项目自带技能目录(<项目目录>/.ada/skills)。
	Workspace string
	// WorkspaceAlt 是旧位置的共享技能目录(<项目目录>/skills),继续装载。
	WorkspaceAlt string
}

// scopePlaceholders 把四个作用域占位符与目录配成对(目录可能为空)。
func (sc skillScopes) scopePlaceholders() []struct{ ph, dir string } {
	return []struct{ ph, dir string }{
		{plugin.GlobalPathPlaceholder, sc.Global},
		{plugin.WorkspacePathPlaceholder, sc.Workspace},
		{plugin.BotPathPlaceholder, sc.Bot},
		{plugin.LeaderPathPlaceholder, sc.Leader},
	}
}

// expandSkillPlaceholders 把技能路径里的作用域占位符换成绝对路径。
//
// 目录为空时报错而不是替换成空串:悄悄拼出 `/x/SKILL.md` 这种路径,
// 排查成本比一句「没有这个目录」高得多。${PLUGIN_PATH} 不在这里处理,
// 它要插件目录,由 plugin.Skill.ResolvePath 收尾。
func expandSkillPlaceholders(raw string, sc skillScopes) (string, error) {
	out := raw
	for _, p := range sc.scopePlaceholders() {
		if !strings.Contains(out, p.ph) {
			continue
		}
		if strings.TrimSpace(p.dir) == "" {
			return "", fmt.Errorf("用了占位符 %s,但当前宿主没有这个目录", p.ph)
		}
		out = strings.ReplaceAll(out, p.ph, filepath.ToSlash(p.dir))
	}
	return out, nil
}

// resolveSkillScopes 按项目目录与宿主环境算出作用域目录。
func resolveSkillScopes(workspace string, getenv func(string) string) skillScopes {
	var sc skillScopes
	if strings.TrimSpace(workspace) != "" {
		abs, err := filepath.Abs(workspace)
		if err == nil {
			sc.Root = abs
			// 项目自带的技能留在项目里(跟着仓库走);旧位置 <项目>/skills 继续装载。
			sc.Workspace = filepath.Join(abs, ".ada", "skills")
			sc.WorkspaceAlt = filepath.Join(abs, "skills")
		}
	}
	if getenv != nil {
		for _, item := range []struct {
			key  string
			dest *string
		}{
			{SkillGlobalEnv, &sc.Global},
			{SkillBotEnv, &sc.Bot},
			{SkillLeaderEnv, &sc.Leader},
		} {
			if v := strings.TrimSpace(getenv(item.key)); v != "" {
				if abs, err := filepath.Abs(v); err == nil {
					*item.dest = abs
				}
			}
		}
	}
	// 没有桌面宿主(CLI 直接跑 agent)时不注入家目录:Bot 作用域退回到
	// <项目目录>/.ada/bot-skills —— 单进程只有「这个 agent 自己」,一层目录就够。
	// Leader 作用域在 CLI 下没有对应实体,保持为空(用到 ${LEADER_PATH} 的清单会点名报错)。
	if sc.Bot == "" && sc.Root != "" {
		sc.Bot = filepath.Join(sc.Root, ".ada", "bot-skills")
	}
	return sc
}

// applySkillScopes 把作用域技能交给 skill-helper,并给 fs-local 一份只读白名单。
//
// 技能正文由**宿主读**:作用域目录是宿主绝对路径,而 ada:fs 只认虚拟根;
// 让 JS 拿绝对路径去读要穿过 seam/chain 与沙箱策略,既多一层不确定性,
// 也把「只读技能目录」和「可写工作区」混在同一个通道里。宿主本来就在装配时
// 拿着项目目录与插件目录,直接读更稳。
//
// 但**清单本身不能只吃装配期的快照**:用户在会话里新建/删掉技能后,进程没重启,
// 快照就一直不变(skill_scaffold 的「立刻能看到」曾经是假的)。所以除了一初始清单,
// 还把 scopeDirs 交给插件:每次 skill_list/skill_show 都按这些绝对目录重扫。
//
// extraRoots 是宿主另外注入的绝对路径(家目录里那几个清单文件所在的目录),
// 它们也要进 fs 白名单:memory/task/schedule 三个插件经 ada:fs 读写家目录。
func applySkillScopes(manifests []*plugin.Manifest, sc skillScopes, extraRead, extraWrite []string, warnf func(string, ...any)) []string {
	// 作用域与目录:workspace 有两个根(新位置与旧位置),scope 名相同。
	sources := []struct{ scope, dir string }{
		{"global", sc.Global},
		{"bot", sc.Bot},
		{"leader", sc.Leader},
		{"workspace", sc.Workspace},
		{"workspace", sc.WorkspaceAlt},
	}
	roots := make([]string, 0, 5)
	for _, d := range []string{sc.Global, sc.Bot, sc.Leader, sc.Workspace, sc.WorkspaceAlt} {
		if strings.TrimSpace(d) != "" {
			roots = append(roots, d)
		}
	}
	// 插件自带技能的目录也要进白名单:技能正文由宿主读,但正文里指向的
	// references/* 是模型按需用 skill_show file= 读的,那条路走 ada:fs。
	// 它与作用域目录无关,所以放在「作用域是否为空」的判断之外。
	pluginRoots := make([]string, 0, 4)
	for _, m := range manifests {
		if m == nil || len(m.Skills) == 0 || m.Dir == "" {
			continue
		}
		dir := filepath.Join(m.Dir, "skills")
		// 用绝对路径:readRoots 按绝对路径比对才放行,清单里的 Dir 可能是相对写法。
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		pluginRoots = append(pluginRoots, dir)
	}
	if len(roots) == 0 && len(pluginRoots) == 0 && len(extraRead) == 0 && len(extraWrite) == 0 {
		return nil
	}

	// 每个作用域目录下的一层子目录就是一个技能(有 SKILL.md 才算)。
	var entries []map[string]any
	var scopeDirs []map[string]any
	for _, item := range sources {
		if strings.TrimSpace(item.dir) == "" {
			continue
		}
		entries = append(entries, readSkillDir(item.scope, item.dir, warnf)...)
		scopeDirs = append(scopeDirs, map[string]any{"scope": item.scope, "dir": item.dir})
	}

	for _, m := range manifests {
		switch {
		case m == nil:
			continue
		case m.ID == "skill-helper":
			if len(entries) > 0 {
				setManifestConfig(m, "skillEntries", entries)
			}
			if len(scopeDirs) > 0 {
				setManifestConfig(m, "scopeDirs", scopeDirs)
			}
			// 写入目标都是**绝对路径**(技能这一层没有虚拟根),fs-local 靠可写白名单放行。
			if sc.Workspace != "" {
				setManifestConfig(m, "scaffoldWorkspace", filepath.ToSlash(sc.Workspace))
			}
			if sc.Bot != "" {
				setManifestConfig(m, "scaffoldBot", filepath.ToSlash(sc.Bot))
			}
			if sc.Leader != "" {
				setManifestConfig(m, "scaffoldLeader", filepath.ToSlash(sc.Leader))
			}
		case m.ID == "fs-local":
			all := append(append([]string(nil), roots...), pluginRoots...)
			all = append(all, extraRead...)
			setManifestConfig(m, "readRoots", all)
			// 可写白名单与只读白名单对称:技能目录 + 家目录里那几个清单目录可写,
			// 项目目录其余位置仍走 /workspace 的虚拟根与沙箱策略。
			writable := make([]string, 0, 4)
			for _, d := range []string{sc.Workspace, sc.Bot, sc.Leader} {
				if d != "" {
					writable = append(writable, d)
				}
			}
			writable = append(writable, extraWrite...)
			if len(writable) > 0 {
				setManifestConfig(m, "writeRoots", writable)
			}
		}
	}
	return roots
}

// skillSideFiles 列出技能目录里的附带文件(不含 SKILL.md),相对技能目录。
//
// 递归一层不够用:references/ 与 scripts/ 是子目录,所以整棵走一遍,
// 但设上限防止某个技能目录被塞成仓库。
func skillSideFiles(dir string) []string {
	const maxFiles = 60
	out := make([]string, 0, 8)
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if name == "SKILL.md" || name == "skill.md" {
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		if len(out) >= maxFiles {
			return filepath.SkipAll
		}
		return nil
	})
	return out
}

// readSkillDir 读一个作用域目录下的所有技能。
//
// 目录不存在是正常的(用户没建过),不告警;读单个 SKILL.md 失败才告警,
// 否则「技能少了」会没人知道为什么。
func readSkillDir(scope, dir string, warnf func(string, ...any)) []map[string]any {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	subs, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(subs))
	for _, sub := range subs {
		if !sub.IsDir() {
			continue
		}
		skillDir := filepath.Join(dir, sub.Name())
		var path string
		for _, name := range []string{"SKILL.md", "skill.md"} {
			cand := filepath.Join(skillDir, name)
			if info, serr := os.Stat(cand); serr == nil && !info.IsDir() {
				path = cand
				break
			}
		}
		if path == "" {
			// 没有 SKILL.md 的子目录不是技能,但要让人看见:静默跳过会让
			// 「我明明放了技能」查不出原因。
			out = append(out, map[string]any{
				"scope":   scope,
				"id":      sub.Name(),
				"path":    filepath.ToSlash(skillDir),
				"problem": "缺少 SKILL.md",
			})
			continue
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			if warnf != nil {
				warnf("读取技能 %s/%s 失败: %v", scope, sub.Name(), rerr)
			}
			continue
		}
		out = append(out, map[string]any{
			"scope": scope,
			"id":    sub.Name(),
			"path":  filepath.ToSlash(path),
			"body":  string(data),
			// 附带文件也由宿主列:技能目录是宿主绝对路径,插件侧读不到。
			"files": skillSideFiles(skillDir),
		})
	}
	return out
}

// PermissionEnv 是宿主为每个机器人选择权限档位的环境变量。
// 单源在 seam/control 词表(批 4),与桌面注入/bridge 白名单同源。
const PermissionEnv = seamcontrol.BotEnvPermission

// applyPluginSkills 把插件自带的技能交给 skill-helper。
//
// 为什么在宿主里做、而不是让 skill-helper 自己去读:
//   - 技能路径一律是**绝对路径**(清单里的 ${PLUGIN_PATH} / ${WORKSPACE_PATH}
//     等占位符在装配期展开),而插件的文件访问走 ada:fs,只认 /workspace、/tmp
//     与 /host;插件目录通常不在这些根下,JS 侧根本读不到。
//   - 宿主本来就在装配时拿到全部清单与插件目录,直接读文件最省事,也不需要给
//     fs 开新的挂载点。
//
// 读不到的技能只跳过并记一条日志:一个技能文件缺失不该让整个 agent 起不来,
// 但必须让人看得见(否则模型会"少一个技能"而没人知道为什么)。
func applyPluginSkills(manifests []*plugin.Manifest, sc skillScopes, warnf func(string, ...any)) {
	if len(manifests) == 0 {
		return
	}
	var entries []map[string]any
	for _, m := range manifests {
		if m == nil || m.Disabled || len(m.Skills) == 0 {
			continue
		}
		for _, s := range m.Skills {
			// 先展开作用域占位符(${WORKSPACE_PATH} 等),再由 ResolvePath 收尾
			// ${PLUGIN_PATH} 并补成绝对路径。
			expanded, perr := expandSkillPlaceholders(s.Path, sc)
			if perr != nil {
				if warnf != nil {
					warnf("插件 %s: 技能 %q: %v", m.ID, s.Name, perr)
				}
				continue
			}
			skill := s
			skill.Path = expanded
			abs, err := skill.ResolvePath(m.Dir)
			if err != nil {
				if warnf != nil {
					warnf("插件 %s: %v", m.ID, err)
				}
				continue
			}
			data, err := os.ReadFile(abs)
			if err != nil {
				if warnf != nil {
					warnf("插件 %s: 读取技能 %q 失败(%s): %v", m.ID, s.Name, abs, err)
				}
				continue
			}
			entries = append(entries, map[string]any{
				"name":        s.Name,
				"description": s.Description,
				"path":        filepath.ToSlash(abs),
				"plugin":      m.ID,
				"body":        string(data),
				// 附带文件(渐进引入的那半):技能目录可能不在 fs 虚拟根下,
				// 让 JS 自己 list 会撞沙箱,所以和正文一样由宿主列好。
				// 文件名是相对技能目录的路径,skill_show file= 直接用它。
				"files": skillSideFiles(filepath.Dir(abs)),
			})
		}
	}
	if len(entries) == 0 {
		return
	}
	for _, m := range manifests {
		if m != nil && m.ID == "skill-helper" {
			setManifestConfig(m, "pluginSkills", entries)
			return
		}
	}
	// 没有 skill-helper 就没有技能能力,这些声明无处可用;说清楚而不是静默丢弃。
	if warnf != nil {
		warnf("有 %d 个插件技能,但 preset 里没有 skill-helper,它们不会对模型可见", len(entries))
	}
}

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
		applyThinkingToReasoningBudget(manifests, thinking)
		return catalog.ApplySwitch(manifests, catalog.Switch{EnableID: "llm-openai", Config: map[string]any{"reasoningEffort": thinking}})
	case "openai":
		model := catalog.PickNonBlank(getenv("ADA_LLM_MODEL"), openai.DefaultModel)
		conf := map[string]any{"endpoint": catalog.PickNonBlank(getenv("ADA_LLM_ENDPOINT"), openai.DefaultEndpoint), "model": model, "apiKeyEnv": "ADA_LLM_API_KEY"}
		if thinking := strings.TrimSpace(getenv("ADA_LLM_THINKING")); thinking != "" {
			conf["reasoningEffort"] = thinking
		}
		if err := catalog.ApplySwitch(manifests, catalog.Switch{EnableID: "llm-openai", DisableID: "llm-replay", AgentID: "agent-loop", Model: model, Config: conf}); err != nil {
			return err
		}
		applyThinkingToReasoningBudget(manifests, strings.TrimSpace(getenv("ADA_LLM_THINKING")))
		applyContextSettings(manifests, model, getenv)
		return nil
	case "replay":
		return catalog.ApplySwitch(manifests, catalog.Switch{EnableID: "llm-replay", DisableID: "llm-openai", AgentID: "agent-loop", Model: catalog.PickModel(manifests, "llm-replay", getenv("ADA_LLM_MODEL"), "replay")})
	default:
		return fmt.Errorf("未知的 LLM provider: %q(只支持 openai / replay)", provider)
	}
}

// applyThinkingToReasoningBudget 把当前思考档位同步给 reasoning-budget:
// 思考软预算降档要知道阶梯起点,reasoning-budget 自己读不到 llm-openai
// 的配置。preset 没启用 reasoning-budget 时什么都不做;档位为空不写,
// 免得覆盖 preset 里手写的 reasoningEffort。
func applyThinkingToReasoningBudget(manifests []*plugin.Manifest, thinking string) {
	if thinking == "" {
		return
	}
	for _, m := range manifests {
		if m != nil && m.ID == "reasoning-budget" && !m.Disabled {
			setManifestConfig(m, "reasoningEffort", thinking)
		}
	}
}

// applyContextSettings 把桌面模型设置里的上下文窗口与摘要阈值下发到运行时：
// 窗口写入 llm-openai 的 models 元数据，百分比写入 agent-loop.compactThreshold。
func applyContextSettings(manifests []*plugin.Manifest, model string, getenv func(string) string) {
	positive := func(name string) int {
		n, _ := strconv.Atoi(strings.TrimSpace(getenv(name)))
		if n <= 0 {
			return 0
		}
		return n
	}
	window, threshold := positive("ADA_LLM_CONTEXT_WINDOW"), positive("ADA_LLM_SUMMARY_THRESHOLD")
	for _, m := range manifests {
		switch {
		case m == nil:
		case m.ID == "llm-openai" && window > 0:
			setManifestConfig(m, "models", []map[string]any{{"id": model, "contextWindow": window}})
		case m.ID == "agent-loop" && threshold > 0:
			setManifestConfig(m, "compactThreshold", threshold)
		}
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

	app, up, lazyMgr, err := mountLazy(manifests, report, out)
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
			Deferred []string         `json:"deferred,omitempty"`
		}{Order: up.Order, Events: snap.Events, Deferred: lazyMgr.IDs()}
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
	if ids := lazyMgr.IDs(); len(ids) > 0 {
		fmt.Fprintf(out, "懒激活未挂载(%d,消费前自动激活): %s\n", len(ids), strings.Join(ids, ", "))
	}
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
