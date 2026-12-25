package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/check"
	"github.com/issueye/ada_go_v2/platform/cli"
	"github.com/issueye/ada_go_v2/platform/host/registry"
	"github.com/issueye/ada_go_v2/platform/host/server"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	seamsession "github.com/issueye/ada_go_v2/plugins/seam/session"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// checkResult 是 `ada check` 的结构化结果。
type checkResult struct {
	OK         bool              `json:"ok"`
	Mode       string            `json:"mode,omitempty"` // single | collection | preset
	Target     string            `json:"target,omitempty"`
	Plugins    int               `json:"plugins"`
	Preset     []string          `json:"presetEnable,omitempty"`
	Reasons    map[string]string `json:"presetReasons,omitempty"`
	PlanOK     bool              `json:"planOk"`
	PlanErrs   []string          `json:"planErrors,omitempty"`
	CapsOK     bool              `json:"capsOk"`
	CapsErr    string            `json:"capsError,omitempty"`
	CompileOK  bool              `json:"compileOk"`
	Compiled   []string          `json:"compiled,omitempty"`
	CompileErr string            `json:"compileError,omitempty"`
	Problems   []string          `json:"problems,omitempty"`
	Warnings   []string          `json:"warnings,omitempty"`
	Notes      []string          `json:"notes,omitempty"`
	Placement  string            `json:"placement,omitempty"`
	Smoke      *smokeResult      `json:"smoke,omitempty"`
}

// smokeResult 是一次 --smoke 工具调用冒烟的结果。
type smokeResult struct {
	Tool      string `json:"tool"`
	OK        bool   `json:"ok"`
	Status    string `json:"status,omitempty"`
	Result    string `json:"result,omitempty"`
	Error     string `json:"error,omitempty"`
	FinalText string `json:"finalText,omitempty"`
	ToolCalls int    `json:"toolCalls,omitempty"`
	Workspace string `json:"workspace,omitempty"`
}

// checkFlagParser 是 check 自己的开关声明:在通用目标参数之外
// 多 -smoke/-args。-smoke 只对单插件目录有意义(见 cmdCheck)。
var checkFlagParser = cli.New(
	cli.Flag{Name: "-json", Aliases: []string{"--json"}},
	cli.Flag{Name: "-preset", Aliases: []string{"--preset"}, HasValue: true},
	cli.Flag{Name: "-smoke", Aliases: []string{"--smoke"}, HasValue: true},
	cli.Flag{Name: "-args", Aliases: []string{"--args"}, HasValue: true},
)

type checkArgs struct {
	dir      string
	preset   string
	json     bool
	smoke    string
	smokeArg string
	hasArgs  bool
}

func parseCheckArgs(args []string) (checkArgs, string) {
	var a checkArgs
	p, err := checkFlagParser.Parse(args, 1)
	if err != nil {
		return a, err.Error()
	}
	a.json = p.Has("-json")
	a.preset = p.String("-preset")
	a.smoke = p.String("-smoke")
	a.smokeArg = p.String("-args")
	a.hasArgs = p.Has("-args")
	if len(p.Positional) > 0 {
		a.dir = p.Positional[0]
	}
	switch {
	case a.dir != "" && a.preset != "":
		return a, "目录与 --preset 不能同时给出"
	case a.dir == "" && a.preset == "":
		return a, "需要给出插件目录或 --preset 文件"
	case a.smoke != "" && a.preset != "":
		return a, "--smoke 只用于单插件目录:ada check <插件目录> --smoke <工具名> --args '<JSON>'(--preset 是整份组合校验,不拼回放脚本)"
	case a.hasArgs && a.smoke == "":
		return a, "--args 需要与 --smoke 一起给出"
	}
	return a, ""
}

// cmdCheck 是 `ada check` 的入口,三种目标:
//   - 单插件目录(根下有 plugin.json):自动拼最小 preset 校验,
//     可选 --smoke 用 replay 驱动一次工具调用;
//   - 插件集合目录:逐个编译 + 整集计划(打包自检 `ada check plugins`);
//   - --preset 文件:整份组合的计划/能力校验(产品口径,不拼最小集)。
//
// --preset 保留不删:它校验的是「这份产品组合能不能装配」,
// 与单目录的「这个插件声明对不对」是两个问题;打包脚本与 CI
// 都在用前者,删掉会让整份 preset 失去校验入口。
func cmdCheck(args []string, out, errOut io.Writer) int {
	a, bad := parseCheckArgs(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	if a.preset != "" {
		return checkPreset(a, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(a.dir, "plugin.json")); err == nil {
		return checkSingle(a, out, errOut)
	}
	if a.smoke != "" {
		fmt.Fprintln(errOut, "--smoke 需要单插件目录(目录根下有 plugin.json),得到集合目录", a.dir)
		usage(errOut)
		return 2
	}
	return checkCollection(a, out, errOut)
}

// checkSingle 是单目录模式:清单 → 权限诊断 → 编译 → 最小 preset
// 计划/能力 → 可选冒烟。每一步的问题都汇总进结果,不在第一处停下,
// 作者一次能看全要改的地方。
func checkSingle(a checkArgs, out, errOut io.Writer) int {
	target, err := plugin.Load(a.dir)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", check.Explain(err))
		return 1
	}
	if target.Kind == "ts" {
		// 磁盘 TS 插件信任一律 third-party;纯 UI 插件的 caps ui
		// 靠签名安装提升,不在这里降级误报。
		plugin.ApplySourceTrust(target)
	}
	res := checkResult{Mode: "single", Target: target.ID, Plugins: 1,
		PlanOK: true, CapsOK: true, CompileOK: true}

	problems, warnings := check.Diagnose(target)
	res.Problems = append(res.Problems, problems...)
	res.Warnings = append(res.Warnings, warnings...)

	// 落点明示:校验只证明清单/编译/计划没问题,不证明会被发现。
	// 插件建在扫描层外时 check 全绿、重启却看不到,是真机事故形态,
	// 必须在报告里把「校验通过≠能被发现」说在前面。警告不改变
	// 通过/失败:落点错不是清单错,冒烟照常跑。
	placement, placementWarning, placementNote := checkPlacement(a.dir, target.ID)
	res.Placement = placement
	if placementWarning != "" {
		res.Warnings = append(res.Warnings, placementWarning)
	}
	if placementNote != "" {
		res.Notes = append(res.Notes, placementNote)
	}

	notes, compileErr := check.Compile(target)
	res.Notes = append(res.Notes, notes...)
	if compileErr != nil {
		res.CompileOK = false
		res.CompileErr = compileErr.Error()
		res.Problems = append(res.Problems, "编译: "+compileErr.Error())
	}

	pool, poolNote := check.Pool(a.dir)
	res.Notes = append(res.Notes, poolNote)

	opts := check.Options{Smoke: a.smoke != "", SmokeTool: a.smoke}
	if a.smoke != "" {
		raw, bad := parseSmokeArgs(a.smokeArg)
		if bad != "" {
			fmt.Fprintln(errOut, bad)
			usage(errOut)
			return 2
		}
		opts.SmokeArgs = raw
		ws, werr := os.MkdirTemp("", "ada-check-smoke-*")
		if werr != nil {
			fmt.Fprintln(errOut, "建冒烟工作区失败:", werr)
			return 1
		}
		defer os.RemoveAll(ws)
		opts.Workspace = ws
	}
	derivation := check.Derive(target, pool, opts)
	res.Preset = derivation.Enable
	res.Reasons = derivation.Reasons
	res.Plugins = len(derivation.Manifests)
	res.Problems = append(res.Problems, derivation.Problems...)
	res.Warnings = append(res.Warnings, derivation.Warnings...)
	if target.Kind == "ui" {
		res.Notes = append(res.Notes, "纯 UI 插件不参与 agent 装配:只校验清单/ui 段/能力,计划跳过")
	} else if !derivation.Plan.OK() {
		res.PlanOK = false
		for _, p := range derivation.Plan.Problems {
			// 缺服务已在推导期以可操作措辞点名,plan 的同类问题不重复报。
			if p.Kind == assemble.ProblemMissingProvider && len(derivation.Problems) > 0 {
				continue
			}
			res.PlanErrs = append(res.PlanErrs, enrichPlanProblem(p))
		}
		res.Problems = append(res.Problems, res.PlanErrs...)
	}
	if target.Kind != "ui" {
		broker := caps.NewBroker(nil)
		if err := assemble.GrantManifests(broker, derivation.Manifests); err != nil {
			res.CapsOK = false
			res.CapsErr = err.Error()
			res.Problems = append(res.Problems, "能力: "+err.Error())
		}
	}

	res.OK = res.PlanOK && res.CapsOK && res.CompileOK && len(res.Problems) == 0
	if a.smoke != "" {
		res.Smoke = &smokeResult{Tool: a.smoke, Workspace: opts.Workspace}
		if !res.OK {
			res.Smoke.Error = "前置校验未通过,冒烟未运行(先修上面的问题)"
		} else if target.Kind == "ui" {
			res.Smoke.Error = "纯 UI 插件没有 agent 工具,不能冒烟;带 ui 段的 TS 全栈插件(kind=ts + ui 段)可以"
			res.OK = false
		} else {
			runSmoke(derivation, a.smoke, out, res.Smoke)
			if !res.Smoke.OK {
				res.OK = false
			}
		}
	}
	return emitCheckResult(res, derivation.Plan.Order, a.json, out, errOut)
}

// checkPlacement 判定单目录当前是否会被五级扫描层发现。
//
// 有 ADA_RPC_PLUGIN_DIRS(机器人进程内跑 check 时宿主已注入)就按
// 注入目录精确判定;没有时只能按路径形状与当前目录推断:在 cwd 的
// plugins/、.ada 非标准位置或 cwd 根下是已知误放形状,明确警告;
// 其余形状无法确认,如实说无法确认,不编造「会被发现」。
func checkPlacement(dir, id string) (placement, warning, note string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	suggest := ""
	if dirs, err := plugin.ParseScopedDirs(os.Getenv("ADA_RPC_PLUGIN_DIRS")); err == nil && len(dirs) > 0 {
		for _, sd := range dirs {
			if sd.Scope == plugin.ScopeWorkspace {
				suggest = filepath.Join(sd.Dir, id)
			}
		}
		if scope, found := plugin.Placement(abs, dirs); found {
			label := plugin.ScopeLabel(scope)
			return "在" + label + "层扫描目录内", "",
				"落点:在" + label + "层扫描目录内,重启桌面/机器人进程后会被发现"
		}
		if suggest == "" {
			if cwd, err := os.Getwd(); err == nil {
				suggest = filepath.Join(cwd, ".ada", "plugins", id)
			}
		}
		return "不在五级扫描层内", placementWarningText(abs, suggest), ""
	}

	cwd, cwdErr := os.Getwd()
	if cwdErr == nil {
		if rel, err := filepath.Rel(cwd, abs); err == nil &&
			rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			parts := strings.Split(rel, string(filepath.Separator))
			suggest = filepath.Join(cwd, ".ada", "plugins", id)
			switch {
			case len(parts) == 3 && parts[0] == ".ada" && parts[1] == "plugins":
				return "项目层形状(.ada/plugins)", "",
					"落点:位于当前目录 .ada/plugins/ 下,是项目层扫描形状;未注入 ADA_RPC_PLUGIN_DIRS,无法核对宿主实际注入的目录,重启桌面/机器人进程后应会被发现"
			case parts[0] == "plugins" && len(parts) <= 3,
				parts[0] == ".ada" && len(parts) <= 3 && parts[1] != "plugins" && parts[1] != "skills",
				len(parts) == 1:
				return "不在五级扫描层内(已知误放位置)", placementWarningText(abs, suggest), ""
			}
		}
	}
	// 与 cwd 无关的已知误放形状:.ada 非标准子目录下的插件,以及
	// 工作区根 plugins/<id>(同级有 .ada 目录佐证这是工作区根)。
	if filepath.Base(filepath.Dir(abs)) == ".ada" {
		root := filepath.Dir(filepath.Dir(abs))
		return "不在五级扫描层内(已知误放位置)",
			placementWarningText(abs, filepath.Join(root, ".ada", "plugins", id)), ""
	}
	if grand := filepath.Dir(filepath.Dir(abs)); filepath.Base(grand) == ".ada" &&
		filepath.Base(filepath.Dir(abs)) != "plugins" && filepath.Base(filepath.Dir(abs)) != "skills" {
		root := filepath.Dir(grand)
		return "不在五级扫描层内(已知误放位置)",
			placementWarningText(abs, filepath.Join(root, ".ada", "plugins", id)), ""
	}
	if filepath.Base(filepath.Dir(abs)) == "plugins" {
		root := filepath.Dir(filepath.Dir(abs))
		if info, err := os.Stat(filepath.Join(root, ".ada")); err == nil && info.IsDir() {
			return "不在五级扫描层内(已知误放位置)",
				placementWarningText(abs, filepath.Join(root, ".ada", "plugins", id)), ""
		}
	}
	if filepath.Base(filepath.Dir(abs)) == "plugins" &&
		filepath.Base(filepath.Dir(filepath.Dir(abs))) == ".ada" {
		return "项目层/全局层形状(.ada/plugins)", "",
			"落点:位于 .ada/plugins/ 下,是扫描层形状;未注入 ADA_RPC_PLUGIN_DIRS,无法核对它是否正是宿主注入的那一层"
	}
	return "无法确认", "",
		"落点:未注入 ADA_RPC_PLUGIN_DIRS,无法确认该目录是否在五级扫描层(全局/编排/项目 .ada/plugins/机器人家目录)内;校验通过≠能被发现,请确认它位于某一层扫描目录下,移动后重启桌面/机器人进程生效"
}

// placementWarningText 是落点警告的统一措辞。
func placementWarningText(abs, suggest string) string {
	text := "落点警告:" + abs + " 不在五级扫描层内,校验通过≠能被发现——重启桌面与机器人也看不到它。"
	if suggest != "" {
		text += "请把整个目录移到 " + suggest + "(项目层),或用 plugin_scaffold 按等级落点重新生成;移动后重启桌面与机器人进程生效。"
	} else {
		text += "请把整个目录移到五级扫描层之一(全局/编排/项目 .ada/plugins/机器人家目录),移动后重启桌面与机器人进程生效。"
	}
	return text
}

// enrichPlanProblem 给计划问题补可操作信息(缺服务点名提供者)。
func enrichPlanProblem(p assemble.Problem) string {
	if p.Kind == assemble.ProblemMissingProvider && p.Service != "" {
		if hint := check.ProviderHint(p.Service); hint != "" {
			return p.String() + fmt.Sprintf(";该服务由插件 %s 提供,正式 preset 需启用它", hint)
		}
	}
	if p.Kind == assemble.ProblemUIPlugin {
		return p.String() + ";纯 UI 插件请单独 check 它的目录,或从 agent preset 的 enable 里移除"
	}
	return p.String()
}

// parseSmokeArgs 校验 --args 是 JSON 对象;工具参数恒为对象,
// 传数组/标量只会让工具在运行期报参数错,这里先拦下并给示例。
func parseSmokeArgs(raw string) (json.RawMessage, string) {
	if strings.TrimSpace(raw) == "" {
		return json.RawMessage("{}"), ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, fmt.Sprintf("--args 不是合法的 JSON 对象:%v(示例:--args '{\"path\":\"a.txt\"}')", err)
	}
	return json.RawMessage(raw), ""
}

// runSmoke 用最小 preset + 冒烟栈真实装配,经 replay 模型驱动
// 一次工具调用,并从会话事件里读回工具结果判定成败。
//
// 不装 approval-gate/caps-gate 等策略插件:冒烟是作者显式点名的
// 一次调用,策略是否放行是产品 preset 的口径,不在这里替它决定;
// 工具本身的权限声明已在 Diagnose/GrantManifests 校验。
func runSmoke(derivation *check.Derivation, tool string, out io.Writer, smoke *smokeResult) {
	report := derivation.Plan
	app, _, lazyMgr, err := mountLazy(derivation.Manifests, report, io.Discard)
	if err != nil {
		smoke.Error = "装配失败: " + err.Error()
		return
	}
	defer func() { _ = app.Stop(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := lazyMgr.Ensure(ctx); err != nil {
		smoke.Error = "懒激活失败: " + err.Error()
		return
	}
	// 先确认工具真的注册了:名字拼错或插件没注册时,
	// 直接列出已注册工具,而不是让 replay 调用撞一个不存在的工具。
	if raw, serr := app.Root().Service("tools"); serr == nil {
		if reg, ok := raw.(*seamtools.Registry); ok {
			infos, lerr := reg.List(ctx)
			if lerr == nil {
				found := false
				var names []string
				for _, info := range infos {
					names = append(names, info.Name)
					if info.Name == tool {
						found = true
					}
				}
				if !found {
					sort.Strings(names)
					smoke.Error = fmt.Sprintf("工具 %q 未注册;当前已注册工具:%s(确认工具名与插件 apply 里的注册一致)",
						tool, strings.Join(names, ", "))
					return
				}
			}
		}
	}
	raw, err := app.Root().Service("agent.runner")
	if err != nil {
		smoke.Error = "没有 agent.runner 服务: " + err.Error()
		return
	}
	runner, ok := raw.(seamagent.Runner)
	if !ok {
		smoke.Error = "agent.runner 类型不正确"
		return
	}
	sess, err := runner.Open(ctx, seamsession.Meta{Title: "ada-check-smoke"})
	if err != nil {
		smoke.Error = "打开会话失败: " + err.Error()
		return
	}
	result, err := runner.Run(ctx, sess, "冒烟:调用工具 "+tool)
	if err != nil {
		smoke.Error = "agent 运行失败: " + err.Error()
		return
	}
	smoke.FinalText = result.Text
	smoke.ToolCalls = result.ToolCalls
	events, err := sess.Events(0, 0)
	if err != nil {
		smoke.Error = "读会话事件失败: " + err.Error()
		return
	}
	for _, ev := range events {
		if ev.Type != seamsession.TypeToolResult {
			continue
		}
		var payload struct {
			Call struct {
				Name string `json:"name"`
			} `json:"call"`
			Result seamtools.Result `json:"result"`
		}
		if json.Unmarshal(ev.Data, &payload) != nil || payload.Call.Name != tool {
			continue
		}
		smoke.Status = string(payload.Result.Status)
		var texts []string
		for _, block := range payload.Result.Content {
			if block.Text != "" {
				texts = append(texts, block.Text)
			}
		}
		smoke.Result = strings.Join(texts, "\n")
		smoke.OK = payload.Result.Status != seamtools.StatusError
		if !smoke.OK && smoke.Error == "" {
			smoke.Error = "工具返回错误状态"
		}
		return
	}
	smoke.Error = "会话里没有该工具的结果事件(replay 未驱动到工具调用)"
}

// checkCollection 是集合目录模式:逐个编译 + 整集计划/能力。
func checkCollection(a checkArgs, out, errOut io.Writer) int {
	manifests, err := plugin.LoadDir(a.dir)
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", check.Explain(err))
		return 1
	}
	res := checkResult{Mode: "collection", Plugins: len(manifests),
		PlanOK: true, CapsOK: true, CompileOK: true}
	for _, m := range manifests {
		notes, compileErr := check.Compile(m)
		res.Notes = append(res.Notes, notes...)
		if compileErr != nil {
			res.CompileOK = false
			res.CompileErr = fmt.Sprintf("插件 %s 编译/校验失败: %v", m.ID, compileErr)
			res.Problems = append(res.Problems, res.CompileErr)
			break
		}
		res.Compiled = append(res.Compiled, m.ID)
	}
	report := assemble.Plan(manifests)
	if !report.OK() {
		res.PlanOK = false
		for _, p := range report.Problems {
			res.PlanErrs = append(res.PlanErrs, enrichPlanProblem(p))
		}
	}
	broker := caps.NewBroker(nil)
	if err := assemble.GrantManifests(broker, manifests); err != nil {
		res.CapsOK = false
		res.CapsErr = err.Error()
		res.Problems = append(res.Problems, "能力: "+err.Error())
	}
	res.OK = res.PlanOK && res.CapsOK && res.CompileOK
	return emitCheckResult(res, report.Order, a.json, out, errOut)
}

// checkPreset 是 --preset 模式:整份组合校验,跳过逐插件编译
// (preset 引用的目录可能不在本机,编译是单目录/集合模式的事)。
func checkPreset(a checkArgs, out, errOut io.Writer) int {
	manifests, err := loadTarget(target{preset: a.preset})
	if err != nil {
		fmt.Fprintln(errOut, "加载失败:", check.Explain(err))
		return 1
	}
	res := checkResult{Mode: "preset", Plugins: len(manifests),
		PlanOK: true, CapsOK: true, CompileOK: true}
	report := assemble.Plan(manifests)
	if !report.OK() {
		res.PlanOK = false
		for _, p := range report.Problems {
			res.PlanErrs = append(res.PlanErrs, enrichPlanProblem(p))
		}
	}
	broker := caps.NewBroker(nil)
	if err := assemble.GrantManifests(broker, manifests); err != nil {
		res.CapsOK = false
		res.CapsErr = err.Error()
		res.Problems = append(res.Problems, "能力: "+err.Error())
	}
	res.OK = res.PlanOK && res.CapsOK
	res.Notes = append(res.Notes, "preset 目标跳过逐插件编译;单个插件用 ada check <插件目录> 校验")
	return emitCheckResult(res, report.Order, a.json, out, errOut)
}

// emitCheckResult 输出结果并返回退出码。
func emitCheckResult(res checkResult, order []string, asJSON bool, out, errOut io.Writer) int {
	if asJSON {
		b, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			fmt.Fprintln(errOut, "序列化失败:", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		if !res.OK {
			return 1
		}
		return 0
	}
	switch res.Mode {
	case "single":
		fmt.Fprintf(out, "清单: OK(%s)\n", res.Target)
		fmt.Fprintf(out, "最小 preset: %s\n", strings.Join(res.Preset, ", "))
	default:
		fmt.Fprintf(out, "清单: OK(%d 个插件)\n", res.Plugins)
	}
	if res.PlanOK {
		fmt.Fprintf(out, "计划: OK(顺序 %v)\n", order)
	} else {
		fmt.Fprintln(out, "计划: 不可执行")
		for _, p := range res.PlanErrs {
			fmt.Fprintln(out, "  -", p)
		}
	}
	if res.CapsOK {
		fmt.Fprintln(out, "能力: OK")
	} else {
		fmt.Fprintln(out, "能力: 失败 -", res.CapsErr)
	}
	if res.CompileOK {
		if res.Mode == "preset" {
			fmt.Fprintln(out, "编译: 跳过(preset 目标)")
		} else {
			fmt.Fprintln(out, "编译: OK")
		}
	} else {
		fmt.Fprintln(out, "编译: 失败 -", res.CompileErr)
	}
	for _, p := range res.Problems {
		// 计划/编译/能力已在上面分段报过,这里只补诊断类问题。
		if strings.HasPrefix(p, "编译: ") || strings.HasPrefix(p, "能力: ") {
			continue
		}
		duplicated := false
		for _, pe := range res.PlanErrs {
			if pe == p {
				duplicated = true
			}
		}
		if !duplicated {
			fmt.Fprintln(out, "问题:", p)
		}
	}
	for _, w := range res.Warnings {
		fmt.Fprintln(out, "警告:", w)
	}
	for _, n := range res.Notes {
		fmt.Fprintln(out, "注:", n)
	}
	if res.Smoke != nil {
		s := res.Smoke
		if s.OK {
			fmt.Fprintf(out, "冒烟: OK(工具 %s,状态 %s,隔离工作区已清理)\n", s.Tool, s.Status)
			if s.Result != "" {
				fmt.Fprintln(out, "工具结果:", truncateSmoke(s.Result))
			}
		} else {
			fmt.Fprintf(out, "冒烟: 失败(工具 %s)- %s\n", s.Tool, s.Error)
			if s.Result != "" {
				fmt.Fprintln(out, "工具结果:", truncateSmoke(s.Result))
			}
		}
	}
	if res.OK {
		fmt.Fprintln(out, "结果: 通过")
		return 0
	}
	fmt.Fprintln(out, "结果: 失败")
	return 1
}

// truncateSmoke 截断工具结果的终端输出,全文在 -json 里。
func truncateSmoke(s string) string {
	const limit = 500
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…(截断,全文见 -json)"
}

// serveFlags 是 serve / serve-repo 共用的命令行参数。
type serveFlags struct {
	root      string
	addr      string
	token     string
	certFile  string
	keyFile   string
	rateLimit int
}

// serveFlagParser 是 serve / serve-repo 共用的开关声明。
//
// 两个子命令的开关集完全相同（仓库服务多一个可选 -rate-limit 的默认值），
// 因此共用一份声明；分成两份曾让 cmdServe 里出现重复分支。
var serveFlagParser = cli.New(
	cli.Flag{Name: "-root", HasValue: true},
	cli.Flag{Name: "-addr", HasValue: true},
	cli.Flag{Name: "-token", HasValue: true},
	cli.Flag{Name: "-cert", HasValue: true},
	cli.Flag{Name: "-key", HasValue: true},
	cli.Flag{Name: "-rate-limit", HasValue: true},
)

// parseServeFlags 解析共用参数;地址缺省是 127.0.0.1:8080。
func parseServeFlags(args []string) (serveFlags, string) {
	f := serveFlags{addr: "127.0.0.1:8080"}
	p, err := serveFlagParser.Parse(args, 0)
	if err != nil {
		return f, err.Error()
	}
	f.root = p.String("-root")
	if v := p.String("-addr"); v != "" {
		f.addr = v
	}
	f.token = p.String("-token")
	f.certFile = p.String("-cert")
	f.keyFile = p.String("-key")
	n, err := p.Int("-rate-limit")
	if err != nil {
		return f, err.Error()
	}
	f.rateLimit = n
	if f.root == "" {
		return f, "需要 -root 根目录"
	}
	return f, ""
}

// serveCommand 是 serve / serve-repo 的共同实现:解析参数、监听、交给适配器。
//
// 两个适配器的 Options 是各自包里的类型(字段同形但不通用),所以由调用方把
// flags 折成自己的 Options;这里只共享参数、监听与输出。
func serveCommand(args []string, out, errOut io.Writer, label string,
	serve func(context.Context, serveFlags, net.Listener) error) int {
	f, bad := parseServeFlags(args)
	if bad != "" {
		fmt.Fprintln(errOut, bad)
		usage(errOut)
		return 2
	}
	ln, err := net.Listen("tcp", f.addr)
	if err != nil {
		fmt.Fprintln(errOut, "监听失败:", err)
		return 1
	}
	fmt.Fprintf(out, "%s: http://%s\n", label, ln.Addr().String())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := serve(ctx, f, ln); err != nil {
		fmt.Fprintln(errOut, "服务失败:", err)
		return 1
	}
	fmt.Fprintln(out, "已停止。")
	return 0
}

func cmdServeRepo(args []string, out, errOut io.Writer) int {
	return serveCommand(args, out, errOut, "仓库服务",
		func(ctx context.Context, f serveFlags, ln net.Listener) error {
			return registry.Serve(ctx, registry.Options{
				Root: f.root, Token: f.token, RateLimit: f.rateLimit,
				CertFile: f.certFile, KeyFile: f.keyFile,
			}, ln)
		})
}

func cmdServe(args []string, out, errOut io.Writer) int {
	return serveCommand(args, out, errOut, "HTTP 服务",
		func(ctx context.Context, f serveFlags, ln net.Listener) error {
			return server.Serve(ctx, server.Options{
				Root: f.root, Token: f.token, RateLimit: f.rateLimit,
				CertFile: f.certFile, KeyFile: f.keyFile,
			}, ln)
		})
}
