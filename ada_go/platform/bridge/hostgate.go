package bridge

// TS 插件的宿主能力白名单:按清单的 `host` 字段裁剪 __adaHost 命名空间与 ada:* 模块。
//
// 为什么需要:__adaHost 目前对每个 TS 插件整体可见(fs/shell/secrets/llm/tools…),
// manifest 的 caps 只约束 seam 链路(fs-sandbox/shell-guard),不约束脚本直接调用
// 哪些宿主命名空间。第三方插件声明 `host: ["fs","prompt"]` 后,装配时只注入这些命名空间;
// 未列出的回调置 nil,jsrt 就不会把它们挂到 __adaHost 上,对应模块也不会进入模块表。
//
// 兼容性:字段缺省(nil)表示旧行为——除「需显式声明」的命名空间外全部开放;
// 显式空数组表示一个都不开;含 "*" 表示全部开放。

import (
	"reflect"

	"github.com/MoeForge/moejs"
	"github.com/issueye/ada_jsrt/jsrt"
)

// hostFieldNamespace 把 jsrt.Host 的回调字段映射到命名空间。
// 新增 Host 字段而没有在这里归类时,TestHostGateCoversHostFields 会失败——
// 不允许「新加的宿主能力默认逃过白名单」。
var hostFieldNamespace = map[string]string{
	"Shell":        "shell",
	"ShellExec":    "shell",
	"ShellSession": "shell",
	"EnvExpand":    "env",
	"FSRead":       "fs", "FSWrite": "fs", "FSEdit": "fs", "FSSearch": "fs", "FSList": "fs",
	"PlanGet": "plan", "PlanSet": "plan", "PlanUpdate": "plan",
	"SessionCurrent": "session", "SessionAppend": "session", "SessionHistory": "session", "SessionRecent": "session",
	"LLMComplete": "llm",
	"HTTPDo":      "net", "DNSLookup": "net", "NetDial": "net", "TLSDial": "net", "NetListen": "net", "TLSListen": "net",
	"Secrets":       "secrets",
	"WorkspaceInfo": "workspace", "WorkspaceList": "workspace",
	"ToolsList": "tools", "ToolsInvoke": "tools",
	"SchedNext":   "sched",
	"SubagentRun": "subagent",
	"JobsRun":     "jobs", "JobsGet": "jobs", "JobsList": "jobs", "JobsWait": "jobs", "JobsCancel": "jobs", "JobsTakeCompleted": "jobs",
	"RPCRead": "host", "RPCWrite": "host", "RPCRun": "host", "RPCCaps": "host", "RPCInvoke": "host",
	"PromptSection": "prompt",
	"Ask":           "ask", "Notify": "ask",
}

// hostAlwaysFields 是插件机制本身(不是资源访问),任何白名单下都保留:
// ctx 的注册/广播能力、工具定义、store、stdin。
var hostAlwaysFields = map[string]bool{
	"Provide": true, "Emit": true, "On": true, "OnBackground": true, "Effect": true,
	// Dispatch 是反转注册的分发口:命名空间门禁在 pluginhost 会话内执行,
	// 字段本身是机制,任何白名单下都保留(直调也不能越过会话门禁)。
	"Dispatch":  true,
	"Waterfall": true, "WaterfallPriority": true, "WaterfallWithOptions": true,
	"Tool":     true,
	"StoreGet": true, "StoreSet": true, "StoreDelete": true, "StoreList": true,
	"SessionStoreGet": true, "SessionStoreSet": true, "SessionStoreDelete": true, "SessionStoreList": true,
	"StdinRead": true,
}

// hostOptInNamespaces 是「旧清单没有声明 host 时也不默认开放」的命名空间。
//
// 它只应包含**本版本新增**的资源访问能力:旧插件从来没有这些通道,默认关掉
// 不会破坏兼容性,却能阻止新能力被所有未声明 host 的插件自动继承。
// env 就是这一类:ada:env.expand 能读到宿主进程的任意环境变量(含密钥),
// 必须由清单显式声明 host: ["env"] 才开放。env 已反转注册,opt-in
// 语义由 pluginhost 的 EnvModule 声明;这里保留 env 是为旧 Host 字段兜底。
var hostOptInNamespaces = map[string]bool{
	"env": true,
}

// hostModuleNamespace 把 bridge 注入的 ada:* 模块映射到命名空间;
// 空串表示核心模块,任何白名单下都保留。未列入表的模块在有空名单时一律裁掉(fail closed)。
// ada:env / ada:sched 已反转注册,不在此表:它们的 shim 由贡献者自带,
// 白名单裁剪在 pluginhost 会话里完成,bridge 不再认识这两个命名空间。
var hostModuleNamespace = map[string]string{
	"ada:shell": "shell", "ada:fs": "fs", "ada:secrets": "secrets",
	"ada:plan": "plan", "ada:session": "session", "ada:workspace": "workspace",
	"ada:tools": "tools", "ada:subagent": "subagent",
	"ada:host": "host", "ada:ask": "ask", "ada:jobs": "jobs",
	"ada:prompt": "prompt", "ada:llm": "llm",
	"ada:store": "",
}

// hostAllowSet 解析白名单:nil 或含 "*" 表示全部开放(返回 all=true)。
func hostAllowSet(allow []string) (set map[string]bool, all bool) {
	if allow == nil {
		return nil, true
	}
	for _, name := range allow {
		if name == "*" {
			return nil, true
		}
	}
	set = make(map[string]bool, len(allow))
	for _, name := range allow {
		set[name] = true
	}
	return set, false
}

// gateHost 按白名单裁剪 jsrt.Host:未授权命名空间的回调置 nil,
// jsrt 因而不会把对应命名空间挂到 __adaHost 上。
func gateHost(h jsrt.Host, allow []string) jsrt.Host {
	set, all := hostAllowSet(allow)
	if all && allow != nil {
		// 显式 "*":清单明确要求全部开放,连 opt-in 命名空间也放行。
		return h
	}
	if all {
		set = legacyHostSet()
	}
	v := reflect.ValueOf(&h).Elem()
	typ := v.Type()
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		if hostAlwaysFields[name] {
			continue
		}
		ns, ok := hostFieldNamespace[name]
		if !ok {
			// 未归类的字段不在这里静默放行;测试保证所有 Host 字段都已归类。
			continue
		}
		if !set[ns] {
			v.Field(i).Set(reflect.Zero(typ.Field(i).Type))
		}
	}
	return h
}

// legacyHostSet 是旧清单(nil)默认开放的命名空间集合:全部资源能力减去 opt-in。
func legacyHostSet() map[string]bool {
	set := map[string]bool{}
	for _, ns := range hostFieldNamespace {
		if !hostOptInNamespaces[ns] {
			set[ns] = true
		}
	}
	return set
}

// gateHostModules 按白名单删除模块表里未授权的 ada:* 模块。
func gateHostModules(modules map[string]*moejs.Module, allow []string) {
	set, all := hostAllowSet(allow)
	if all && allow != nil {
		return
	}
	if all {
		set = legacyHostSet()
	}
	for name := range modules {
		ns, known := hostModuleNamespace[name]
		if !known {
			// 未归类的模块:有白名单时一律裁掉,不能默认放行。
			delete(modules, name)
			continue
		}
		if ns == "" {
			continue
		}
		if !set[ns] {
			delete(modules, name)
		}
	}
}
