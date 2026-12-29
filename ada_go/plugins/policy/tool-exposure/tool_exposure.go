// Package toolexposure 是工具暴露裁剪 policy 插件(下沉批D):原
// core/agent-loop 的 toolsCompact/toolsExpose 配置裁剪与
// tool_find/tool_exec 逃生口补齐迁到 agent 层独立策略,由 preset
// 组合决定是否装载,与 policy/robot-tool-face 同层可组合。
//
// 组合顺序(优先级登记 205,见 seam/llm):本插件先于
// robot-tool-face(200)把全量工具面裁到暴露名单+逃生口,
// robot-tool-face 再在裁剪面上收窄/展开,tool-helper(90)最后
// 按最终面派生隐藏集索引——与下沉前 agent-loop 先 compact、
// waterfall 再收窄的顺序逐字等价。反过来(robot 先收窄全量面、
// 本插件再按名单裁)会把不在暴露名单的派发工具(bot_* 等)从
// 机器人默认面裁掉,不等价,故优先级必须高于 200。
//
// 边界:
//   - 只改 llm/request 的 Tools schema 列表,不注册 Guard、不改
//     tools.Scope、不拦截执行:模型猜中隐藏工具名照常执行(经
//     scope/guard/审批/超时/caps),裁剪是上下文优化不是安全边界;
//   - 逃生口不变量:toolsCompact 开启时,只要 tool_find/tool_exec
//     在注册表 List(当前 scope)里,裁剪后必在面内——名单漏写、
//     上游插件误删都补齐;scope 外的逃生口不补(子代理范围是
//     安全真相,裁剪只少给不多给);
//   - 插件缺失/停用或 toolsCompact 关闭 = 全暴露(全部工具
//     schema 直接进请求),这是降级不是等价:宿主降级登记明示
//     (degradation 自声明+种子 order 80),不静默。
package toolexposure

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id。
const PluginName = "tool-exposure"

// llm/request 优先级见 seam/llm 登记表 PriorityToolExposure。

// 逃生口:访问隐藏工具的两个入口,裁剪时必须始终暴露(注册表
// 里有且在当前 scope 内才补,见文件头不变量)。
const (
	FindToolName = "tool_find"
	ExecToolName = "tool_exec"
)

type config struct {
	// Compact 为 true 时只把 ToolsExpose 里的工具直接写进请求
	// tools 列表;其余工具不进 schema,模型按工具索引经
	// tool_find/tool_exec 访问。键名与下沉前 agent-loop 配置
	// 同名,旧 preset 的 patch.agent-loop 两键由 preset 层
	// 迁移到本插件(见 platform/preset)。
	Compact bool `json:"toolsCompact,omitempty"`
	// ToolsExpose 是 Compact 时直接暴露的工具名。tool_find/
	// tool_exec 自动补上(注册表里有才补):它们是访问隐藏工具
	// 的唯一入口,漏配等于把工具全部锁死,不能交给数据层
	// 「记得写对」。发布/示例 preset 的名单来自单一事实源
	// scripts/tool-expose.json,不要在 preset 里手写维护。
	ToolsExpose []string `json:"toolsExpose,omitempty"`
}

// compactSchemas 按暴露名单裁剪请求工具面并补齐逃生口。
//
// registered 是注册表 List(当前 scope)结果:顺序真相与逃生口
// 是否可达都以它为准。输出顺序与下沉前 compactTools 等价:
// 注册表顺序过滤;请求里已有 schema 原样保留(上游改写不丢),
// 只有被上游删掉的逃生口才按注册表元数据合成补回原位。
// 名单外名称(拼错、插件禁用)安静忽略,不回退全暴露;请求里
// 不在注册表的合成 schema(如其它插件注入)只在名单内保留。
func compactSchemas(reqTools []llm.ToolSchema, registered []tools.ToolInfo, expose []string) []llm.ToolSchema {
	allow := make(map[string]bool, len(expose)+2)
	for _, name := range expose {
		if name = strings.TrimSpace(name); name != "" {
			allow[name] = true
		}
	}
	registeredNames := make(map[string]bool, len(registered))
	for _, t := range registered {
		registeredNames[t.Name] = true
	}
	for _, name := range []string{FindToolName, ExecToolName} {
		if registeredNames[name] {
			allow[name] = true
		}
	}
	byName := make(map[string]llm.ToolSchema, len(reqTools))
	for _, s := range reqTools {
		if _, ok := byName[s.Name]; !ok {
			byName[s.Name] = s
		}
	}
	out := make([]llm.ToolSchema, 0, len(allow))
	seen := make(map[string]bool, len(allow))
	for _, t := range registered {
		if !allow[t.Name] || seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		if s, ok := byName[t.Name]; ok {
			out = append(out, s)
			continue
		}
		if t.Name == FindToolName || t.Name == ExecToolName {
			// 逃生口补齐:上游删了也补回,合成口径与 agent-loop
			// 组装 schema 一致(Summary 作描述、Input 原样)。
			s := llm.ToolSchema{Name: t.Name, Description: t.Summary}
			if t.Input != nil {
				if raw, err := json.Marshal(t.Input.Raw()); err == nil {
					s.Input = raw
				}
			}
			out = append(out, s)
		}
		// 名单内普通工具不在请求里(上游有意删除)不复活:
		// 只有逃生口有补齐不变量。
	}
	for _, s := range reqTools {
		if allow[s.Name] && !registeredNames[s.Name] && !seen[s.Name] {
			seen[s.Name] = true
			out = append(out, s)
		}
	}
	return out
}

// Plugin 返回 tool-exposure 策略插件。
func Plugin() contract.Plugin {
	return contract.Func(PluginName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "tool-exposure: 解析配置失败: %v", err)
		}
		if !conf.Compact {
			// 显式关闭裁剪=全暴露:不注册 waterfall,请求面原样
			// 下传。这是 preset 的显式选择,不是降级。
			return nil, nil
		}
		ctx.OnWaterfall(llm.EventRequest, func(reqCtx context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			req, ok := input.(*llm.Request)
			if !ok || req == nil {
				return next(input)
			}
			list, lerr := reg.List(reqCtx)
			if lerr != nil {
				// 读不到注册表时不猜面:原样下传全暴露并留痕,
				// 不把请求裁成空面锁死模型。
				ctx.Log().Warn("tool-exposure: 读工具注册表失败,本步不裁剪(全暴露)", "err", lerr)
				return next(input)
			}
			req.Tools = compactSchemas(req.Tools, list, conf.ToolsExpose)
			return next(input)
		}, contract.WithPriority(llm.PriorityToolExposure))
		return nil, nil
	}).WithInject("tools")
}
