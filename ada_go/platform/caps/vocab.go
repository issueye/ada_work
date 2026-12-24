package caps

import (
	"sort"
	"strings"
)

// 词表对齐:caps 与 host 是两套权限词表,管的是同一批宿主资源的
// 两个入口——caps 约束 seam 调用链(fs-sandbox/shell-guard 等装饰器),
// host 约束 TS 脚本能调到哪些宿主命名空间(ada:* 模块与 __adaHost)。
// 两套词表在此统一登记并给出对应关系,避免各写一份、拼错静默失效:
// 清单校验对未知 caps 命名空间与未知 host 命名空间一律报错。

// hostNamespaces 是 host 白名单的全部合法命名空间(排序)。
// 新增宿主命名空间必须先在这里登记,再接贡献者/bridge 字段——
// 门禁测试会核对 bridge 字段归类与 pluginhost 注册表都落在这张表内。
var hostNamespaces = []string{
	"ask", "env", "fs", "host", "jobs", "llm", "net", "plan",
	"prompt", "sched", "secrets", "session", "shell", "subagent",
	"tools", "workspace",
}

// HostNamespaces 返回 host 白名单的合法命名空间全集(副本,排序)。
func HostNamespaces() []string {
	return append([]string(nil), hostNamespaces...)
}

// ValidHostNamespace 判断 host 命名空间是否在词表内;"*" 是通配,合法。
func ValidHostNamespace(ns string) bool {
	if ns == "*" {
		return true
	}
	for _, known := range hostNamespaces {
		if ns == known {
			return true
		}
	}
	return false
}

// capHostMapping 是 caps 命名空间 → 对应的 host 命名空间。
// 空列表表示该 caps 没有 host 对应入口(config 由 kernel 注入、
// ui 对应 ui.capabilities 而不是 host),不是遗漏。
var capHostMapping = map[string][]string{
	"fs":      {"fs"},
	"exec":    {"shell", "jobs"},
	"process": {"shell", "jobs"},
	"secrets": {"secrets"},
	"config":  {},
	"ui":      {},
	"rpc":     {"host", "net"},
}

// capForms 是 caps 的全部合法形态(排序),与 Parse 的语法一一对应:
// 末尾 ".*" 表示该段是自由名(config.<name>、secrets.<name>、
// ui.<name>、rpc.call.<method>),其余是字面能力名。
// 它是可枚举的词表:SDK 生成器据此产出 TS Cap 联合类型,
// 门禁测试校验每个形态代入自由段后都能被 Parse 接受、
// 且每个 caps 命名空间至少有一个形态——Parse 改语法时必须同步这里,
// 否则 SDK 类型会与运行时校验分叉。
var capForms = []string{
	"config.*",
	"exec",
	"fs.read",
	"fs.write",
	"process",
	"process.isolated",
	"rpc.call",
	"rpc.call.*",
	"rpc.listen.pipe",
	"rpc.listen.tcp",
	"rpc.listen.tls",
	"rpc.listen.unix",
	"secrets.*",
	"ui",
	"ui.*",
}

// CapForms 返回 caps 的全部合法形态(副本,排序);形态语义见 capForms。
func CapForms() []string {
	return append([]string(nil), capForms...)
}

// CapNamespaces 返回 caps 的全部合法命名空间(排序)。
func CapNamespaces() []string {
	out := make([]string, 0, len(capHostMapping))
	for ns := range capHostMapping {
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

// HostNamespacesForCap 返回某 caps 对应的 host 命名空间;
// 第二个返回值表示该 caps 命名空间是否在词表内。
// rpc 按子项细分:rpc.call 对应 host(ada:host 反向调用),
// rpc.listen 对应 net(网络监听出口)。
func HostNamespacesForCap(c Cap) ([]string, bool) {
	ns := c.Namespace()
	mapped, ok := capHostMapping[ns]
	if !ok {
		return nil, false
	}
	if ns == "rpc" {
		if strings.HasPrefix(string(c), "rpc.listen") {
			return []string{"net"}, true
		}
		return []string{"host"}, true
	}
	return append([]string(nil), mapped...), true
}

// CapsForHostNamespace 返回与某 host 命名空间对应的 caps 命名空间;
// 没有对应 caps 的宿主入口(ask/env/llm/plan/prompt/sched/session/
// subagent/tools/workspace)返回空——它们只受 host 白名单与各自
// seam 策略约束,不进 caps 授权表。第二个返回值表示 host 命名空间
// 是否在词表内。
func CapsForHostNamespace(ns string) ([]string, bool) {
	if !ValidHostNamespace(ns) || ns == "*" {
		return nil, false
	}
	var out []string
	for capNS, hosts := range capHostMapping {
		for _, h := range hosts {
			if h == ns {
				out = append(out, capNS)
			}
		}
	}
	sort.Strings(out)
	return out, true
}
