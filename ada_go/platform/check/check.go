// Package check 是 `ada check <插件目录>` 的单目录校验机制:
// 按目标插件的清单声明自动拼一份最小 preset(必需 seam/provider +
// 目标插件),完成装配计划校验,并给出可操作的声明诊断。
//
// 归属:L2 基础设施(装载与校验机制,同 install/preset 一类),不是插件,
// 也不做宿主映射——参数解析、输出与冒烟的实际装配在 platform/host/cli。
// 本包因此不 import plugins/*:候选池只认清单数据(内置注册表经 catalog
// 导出、磁盘插件目录经 plugin.LoadDir),服务与插件的对应关系全部由
// 清单的 provide/inject/host/caps 声明推导,不写产品分支。
package check

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/catalog"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// Options 控制最小 preset 的推导。
type Options struct {
	// Smoke 为真时在最小 preset 之上再拼冒烟栈(agent-loop +
	// llm-replay + session-memory),并把回放脚本写进 llm-replay 配置:
	// 第一步由 replay 模型发出 SmokeTool 调用,第二步收尾文本。
	Smoke     bool
	SmokeTool string
	// SmokeArgs 是工具参数的 JSON 对象原文;为空按 {} 处理。
	SmokeArgs json.RawMessage
	// Workspace 是冒烟的隔离工作区(临时目录):fs/shell/workspace
	// 后端的根都指到这里,冒烟写文件不污染作者当前目录。
	Workspace string
}

// Derivation 是一次最小 preset 推导的结果。
type Derivation struct {
	// Manifests 是拼好的清单集(克隆,改配置不回写候选池与目标清单)。
	Manifests []*plugin.Manifest
	// Enable 是最小 preset 的 enable 名单,按装配计划顺序排列。
	Enable []string
	// Reasons 记录每个插件为什么被纳入(目标/服务/host 后端/冒烟栈)。
	Reasons map[string]string
	// Plan 是对 Manifests 的装配计划。
	Plan *assemble.Report
	// Problems 是推导期就确定的问题(缺服务、池中无插件等),
	// 措辞可操作:点名服务、提供者与补法。
	Problems []string
	// Warnings 是不阻断但作者必须知道的事(可选依赖未纳入等)。
	Warnings []string
}

// hostBacking 把 host 命名空间映射到它运行时需要的后端插件。
//
// 这不是产品硬编码:ada:fs 等模块由贡献者注册,但调用最终落到 seam
// 服务上,没有 seam + provider 时模块在场也调不通。映射只陈述
// 「这个命名空间的后端是谁」,与 preset 里手写 enable 时要补的名单一致;
// net/env 是机制出口、plan 是会话内实现、sched 是平台调度,都不需要插件。
var hostBacking = map[string][]string{
	"fs":        {"seam-fs", "fs-local"},
	"shell":     {"seam-shell", "shell-local"},
	"jobs":      {"seam-shell", "shell-local"},
	"host":      {"seam-host"},
	"tools":     {"seam-tools"},
	"prompt":    {"seam-prompts"},
	"session":   {"seam-session", "session-memory"},
	"llm":       {"seam-llm"},
	"secrets":   {"seam-secrets", "secrets-env"},
	"workspace": {"seam-workspace", "workspace-local"},
	"subagent":  {"seam-subagent", "subagent-local"},
	"ask":       {"seam-ask"},
}

// serviceProviderHint 是候选池里找不到提供者时的提示表:
// 只列不在 Go 内置注册表里的 TS 内置插件(compaction/retrospect)
// 与名字猜不出的服务,其余 seam 服务按 seam-<服务> 规律提示。
var serviceProviderHint = map[string]string{
	"compaction":   "compaction-basic",
	"retrospect":   "retrospect",
	"agent":        "agent-loop",
	"agent.runner": "agent-loop",
	"control":      "agent-control",
	"caps":         "caps-static",
	"host.modules": "host-modules",
}

// ProviderHint 返回服务 service 的已知提供者插件 id;未知返回空串。
func ProviderHint(service string) string {
	if id, ok := serviceProviderHint[service]; ok {
		return id
	}
	if caps.ValidHostNamespace(service) && service != "*" {
		// 多数 seam 服务由同名 seam 插件提供(tools→seam-tools 等);
		// prompt 是 prompts 的单数别名,单独点名。
		if service == "prompt" {
			return "seam-prompts"
		}
		return "seam-" + service
	}
	return ""
}

// Pool 拼候选池:内置注册表导出的 Go 插件清单为底,
// 能发现磁盘插件目录(仓库 plugins/ 或发布包 plugins/)时以磁盘清单
// 覆盖同 id 并补入 TS 内置插件。返回值第二项说明池的来源。
//
// 为什么两层都要:注册表保证在任何目录下 check 都能拼出 seam 栈;
// 磁盘层补上 compaction-basic/system-prompt 这类 TS 内置插件与
// mechanismFor/config 等注册表表达不了的清单字段。
func Pool(targetDir string) ([]*plugin.Manifest, string) {
	byID := map[string]*plugin.Manifest{}
	ids, err := catalog.BuiltinIDs()
	if err == nil {
		for _, id := range ids {
			m, merr := catalog.BuiltinManifest(id)
			if merr != nil {
				continue
			}
			mm := m
			// 注册表清单是编译进宿主的代码,信任按 builtin 计;
			// mechanismFor 注册表表达不了,按磁盘清单的声明补齐。
			mm.Trust = string(caps.TrustBuiltin)
			if id == "host-modules" {
				mm.MechanismFor = []string{"ts"}
			}
			byID[id] = &mm
		}
	}
	note := "候选池:内置注册表(未发现磁盘插件目录,TS 内置插件不在池中)"
	if dir, found := discoverPluginsDir(targetDir); found {
		ms, lerr := plugin.LoadDir(dir)
		if lerr != nil {
			note = fmt.Sprintf("候选池:内置注册表(磁盘插件目录 %s 加载失败:%v)", dir, lerr)
		} else {
			for _, m := range ms {
				byID[m.ID] = m
			}
			note = fmt.Sprintf("候选池:内置注册表 + 磁盘插件目录 %s(%d 个清单)", dir, len(ms))
		}
	}
	out := make([]*plugin.Manifest, 0, len(byID))
	for _, m := range byID {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, note
}

// discoverPluginsDir 从目标目录、当前目录、可执行文件目录逐级向上
// 找插件根:含 host-modules 清单的 plugins/ 目录(仓库是分类布局
// plugins/core/host-modules,发布包是扁平布局 plugins/host-modules)。
func discoverPluginsDir(targetDir string) (string, bool) {
	var starts []string
	if abs, err := filepath.Abs(targetDir); err == nil {
		starts = append(starts, abs)
	}
	if cwd, err := os.Getwd(); err == nil {
		starts = append(starts, cwd)
	}
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	seen := map[string]bool{}
	for _, start := range starts {
		for dir := start; ; dir = filepath.Dir(dir) {
			candidates := []string{filepath.Join(dir, "plugins"), filepath.Join(dir, "ada_go", "plugins")}
			if filepath.Base(dir) == "plugins" {
				candidates = append(candidates, dir)
			}
			for _, cand := range candidates {
				if seen[cand] {
					continue
				}
				seen[cand] = true
				for _, marker := range []string{
					filepath.Join(cand, "core", "host-modules", "plugin.json"),
					filepath.Join(cand, "host-modules", "plugin.json"),
				} {
					if _, err := os.Stat(marker); err == nil {
						return cand, true
					}
				}
			}
			if parent := filepath.Dir(dir); parent == dir {
				break
			}
		}
	}
	return "", false
}

// Derive 按目标清单声明推导最小 preset。
//
// 推导规则(全部来自声明,不猜):
//   - 目标插件本身;
//   - kind=ts 的插件需要 host-modules 机制依赖;
//   - inject.required 的每个服务,纳入池中提供它的插件(递归);
//   - host 命名空间与 caps 对应的后端插件(见 hostBacking);
//   - 声明了 caps 时纳入 caps-static,让授权表在冒烟时真实存在;
//   - inject.optional 不纳入(最小化),只告警并点名提供者;
//   - Smoke 时再纳入冒烟栈并写回放/隔离工作区配置。
//
// 纯 UI 插件(kind=ui)不参与 agent 装配:只返回它自己,
// Plan 为空报告,调用方按「界面校验」口径汇报。
func Derive(target *plugin.Manifest, pool []*plugin.Manifest, opts Options) *Derivation {
	d := &Derivation{Reasons: map[string]string{}}
	poolByID := map[string]*plugin.Manifest{}
	providers := map[string][]string{}
	for _, m := range pool {
		poolByID[m.ID] = m
	}
	// 目标覆盖池中同 id:作者改的正是这一份,池里那份是旧的。
	poolByID[target.ID] = target
	for _, m := range poolByID {
		for _, svc := range m.Provide {
			providers[svc] = append(providers[svc], m.ID)
		}
	}
	for svc := range providers {
		sort.Strings(providers[svc])
	}

	selected := map[string]*plugin.Manifest{}
	var queue []string
	add := func(id, reason string) {
		if _, ok := selected[id]; ok {
			return
		}
		m, ok := poolByID[id]
		if !ok {
			d.Problems = append(d.Problems, fmt.Sprintf(
				"最小 preset 需要插件 %q(%s),但候选池里没有它:确认它已随宿主发布,或在仓库/发布包目录下运行 ada check 以便发现磁盘插件目录", id, reason))
			return
		}
		clone := cloneManifest(m)
		clone.Disabled = false
		selected[id] = clone
		d.Reasons[id] = reason
		queue = append(queue, id)
	}

	add(target.ID, "目标插件")
	if target.Disabled {
		d.Warnings = append(d.Warnings, "清单声明了 disabled:true,check 时按启用校验;正式 preset 里它仍会被停用")
	}
	if opts.Smoke {
		add("agent-loop", "冒烟栈:驱动一轮工具调用")
		add("llm-replay", "冒烟栈:回放模型发出工具调用")
		add("session-memory", "冒烟栈:会话存储")
		if _, ok := poolByID["system-prompt"]; ok {
			add("system-prompt", "冒烟栈:系统提示")
		} else {
			d.Warnings = append(d.Warnings, "候选池里没有 system-prompt,冒烟在无系统提示下运行")
		}
	}

	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		m := selected[id]
		if m.Kind == "ts" {
			add("host-modules", fmt.Sprintf("%s 是 TS 插件的机制依赖", id))
		}
		for _, svc := range m.Inject.Required {
			ids := providers[svc]
			switch {
			case len(ids) == 0:
				d.Problems = append(d.Problems, missingServiceMsg(id, svc))
			case len(ids) == 1:
				add(ids[0], fmt.Sprintf("%s 的必需服务 %q", id, svc))
			default:
				pick := pickProvider(ids)
				d.Warnings = append(d.Warnings, fmt.Sprintf(
					"服务 %q 有多个提供者 %v,最小 preset 选用 %s;正式 preset 只能启用其中一个", svc, ids, pick))
				add(pick, fmt.Sprintf("%s 的必需服务 %q", id, svc))
			}
		}
		for _, ns := range m.Host {
			for _, backend := range hostBacking[ns] {
				add(backend, fmt.Sprintf("%s 的 host 命名空间 %q 的后端", id, ns))
			}
		}
		if len(m.Caps) > 0 {
			add("caps-static", fmt.Sprintf("%s 声明了 caps,授权表需在场", id))
			for _, spec := range m.Caps {
				c, err := caps.Parse(spec)
				if err != nil {
					continue // 非法 caps 已在清单校验期报错
				}
				hosts, _ := caps.HostNamespacesForCap(c)
				for _, ns := range hosts {
					for _, backend := range hostBacking[ns] {
						add(backend, fmt.Sprintf("%s 的能力 %q 的后端", id, spec))
					}
				}
			}
		}
	}

	// 可选依赖:未被其它声明顺带纳入时告警,并点名正式 preset 该启用谁。
	for _, id := range sortedIDs(selected) {
		for _, svc := range selected[id].Inject.Optional {
			ids := providers[svc]
			covered := false
			for _, pid := range ids {
				if _, ok := selected[pid]; ok {
					covered = true
				}
			}
			if covered {
				continue
			}
			hint := ProviderHint(svc)
			if len(ids) > 0 {
				hint = ids[0]
			}
			if hint != "" {
				d.Warnings = append(d.Warnings, fmt.Sprintf(
					"%s 的可选依赖 %q 未纳入最小 preset(按缺失处理);正式 preset 如需该能力,启用 %s", id, svc, hint))
			} else {
				d.Warnings = append(d.Warnings, fmt.Sprintf(
					"%s 的可选依赖 %q 未纳入最小 preset(按缺失处理),候选池里也没有提供者", id, svc))
			}
		}
	}

	if opts.Smoke {
		applySmokeConfig(selected, opts)
	}

	for _, id := range sortedIDs(selected) {
		d.Manifests = append(d.Manifests, selected[id])
	}
	if target.Kind == "ui" {
		d.Plan = &assemble.Report{Order: []string{target.ID}}
		d.Enable = []string{target.ID}
		return d
	}
	d.Plan = assemble.Plan(d.Manifests)
	// plan 的可选依赖告警与上面的点名告警重复,只保留点名版。
	for _, w := range d.Plan.Warnings {
		if strings.Contains(w, "可选依赖") || strings.Contains(w, "已被 disabled") {
			continue
		}
		d.Warnings = append(d.Warnings, w)
	}
	seen := map[string]bool{}
	for _, id := range d.Plan.Order {
		d.Enable = append(d.Enable, id)
		seen[id] = true
	}
	for _, id := range sortedIDs(selected) {
		if !seen[id] {
			d.Enable = append(d.Enable, id)
		}
	}
	return d
}

// missingServiceMsg 拼缺服务的可操作报错:谁需要、谁提供、怎么补。
func missingServiceMsg(consumer, service string) string {
	if hint := ProviderHint(service); hint != "" {
		return fmt.Sprintf("%s 需要服务 %q,但候选池里没有提供者:该服务由插件 %s 提供,确认它已随宿主发布,或在仓库/发布包目录下运行 ada check 以便发现磁盘插件目录;若服务名拼错,改清单 inject.required",
			consumer, service, hint)
	}
	return fmt.Sprintf("%s 需要服务 %q,但没有任何已知插件提供它:若是自有服务,提供者插件需先随宿主/安装根发布,check 只拼内置候选池;若服务名拼错,改清单 inject.required",
		consumer, service)
}

// pickProvider 在多个提供者里选一个:seam 插件优先(服务契约的家),
// 其余按 id 排序取首个,保证推导确定性。
func pickProvider(ids []string) string {
	for _, id := range ids {
		if strings.HasPrefix(id, "seam-") {
			return id
		}
	}
	return ids[0]
}

// applySmokeConfig 写冒烟配置:回放脚本、模型名与隔离工作区。
// 只改克隆清单的 config,不碰目标插件自己的配置。
func applySmokeConfig(selected map[string]*plugin.Manifest, opts Options) {
	set := func(id, key string, value any) {
		m, ok := selected[id]
		if !ok {
			return
		}
		if m.Config == nil {
			m.Config = map[string]any{}
		}
		m.Config[key] = value
	}
	args := map[string]any{}
	if len(opts.SmokeArgs) > 0 {
		_ = json.Unmarshal(opts.SmokeArgs, &args)
	}
	steps := []any{
		map[string]any{"response": map[string]any{
			"message":   map[string]any{"role": "assistant", "content": []any{map[string]any{"kind": "text", "text": "冒烟:调用工具"}}},
			"toolCalls": []any{map[string]any{"id": "smoke-1", "name": opts.SmokeTool, "args": args}},
			"usage":     map[string]any{"inputTokens": 1, "outputTokens": 1},
			"finish":    "tool_calls",
		}},
		map[string]any{"response": map[string]any{
			"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"kind": "text", "text": "冒烟完成"}}},
			"usage":   map[string]any{"inputTokens": 1, "outputTokens": 1},
			"finish":  "stop",
		}},
	}
	set("llm-replay", "steps", steps)
	set("llm-replay", "defaultModel", "replay")
	set("llm-replay", "models", []any{map[string]any{"id": "replay", "contextWindow": 8192, "maxOutput": 1024}})
	set("agent-loop", "model", "replay")
	set("system-prompt", "identity", "你是 ada check 的冒烟 agent。")
	if opts.Workspace != "" {
		set("fs-local", "workspace", opts.Workspace)
		set("fs-local", "tmp", filepath.Join(opts.Workspace, ".ada_tmp"))
		set("shell-local", "workspace", opts.Workspace)
		set("shell-local", "tmp", filepath.Join(opts.Workspace, ".ada_tmp"))
		if _, ok := selected["workspace-local"]; ok {
			set("workspace-local", "active", "smoke")
			set("workspace-local", "workspaces", []any{map[string]any{"id": "smoke", "root": opts.Workspace}})
		}
	}
}

// cloneManifest 浅克隆清单并复制 config:推导与冒烟改的是克隆,
// 候选池与目标清单原件不被污染(同进程多次 check 不串状态)。
func cloneManifest(m *plugin.Manifest) *plugin.Manifest {
	clone := *m
	if m.Config != nil {
		clone.Config = make(map[string]any, len(m.Config))
		for k, v := range m.Config {
			clone.Config[k] = v
		}
	}
	return &clone
}

func sortedIDs(selected map[string]*plugin.Manifest) []string {
	ids := make([]string, 0, len(selected))
	for id := range selected {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
