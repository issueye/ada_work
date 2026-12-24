package caps

import (
	"sort"
	"strings"
)

// 词表对齐:caps 与 host 是两套权限词表,管的是同一批宿主资源的
// 两个入口——caps 约束 seam 调用链(fs-sandbox/shell-guard 等装饰器),
// host 约束 TS 脚本能调到哪些宿主命名空间(ada:* 模块与 __adaHost)。
//
// 词表不再中心硬编码:每个命名空间由其贡献者在自己包旁的
// vocab.json 里声明(host 命名空间、caps 形态/自由段语义、
// caps↔host 映射、最低信任等级),scripts/tools/caps-vocab-gen
// 扫描全仓声明生成 vocab_gen.go 入仓。生成而非运行时注册,是
// 因为词表要在清单校验期可用,而校验方不一定链接贡献者包。
// 新增命名空间 = 贡献者加声明 + go generate ./platform/caps/...,
// 门禁测试重跑生成逐字节比对;未知词一律报错,不静默失效。

//go:generate go run ../../scripts/tools/caps-vocab-gen -root ../../.. -out vocab_gen.go

// capDecl 是一条 caps 命名空间声明(生成物 vocabCaps 的元素)。
type capDecl struct {
	Namespace string
	Forms     []string
	// Free 是自由形态(以 .* 结尾)的段数语义:one=恰一段非空,
	// many=一段以上(rpc.call.<method> 可多段),
	// optional-one=可空的一段(ui. 的历史形态)。
	Free map[string]string
	// Host 是该 caps 对应的 host 命名空间;空表示无 host 入口
	// (config 由 kernel 注入、ui 对应 ui.capabilities)。
	Host []string
	// FormHosts 按形态前缀细分映射(如 rpc.call→host、
	// rpc.listen→net),最长前缀命中优先于 Host。
	FormHosts map[string][]string
	MinTrust  Trust
	// FormTrust 按形态前缀覆盖最低信任(如 fs.write、rpc.call)。
	FormTrust map[string]Trust
}

func declFor(namespace string) (capDecl, bool) {
	for _, d := range vocabCaps {
		if d.Namespace == namespace {
			return d, true
		}
	}
	return capDecl{}, false
}

// HostNamespaces 返回 host 白名单的合法命名空间全集(副本,排序)。
func HostNamespaces() []string {
	return append([]string(nil), vocabHostNamespaces...)
}

// ValidHostNamespace 判断 host 命名空间是否在词表内;"*" 是通配,合法。
func ValidHostNamespace(ns string) bool {
	if ns == "*" {
		return true
	}
	for _, known := range vocabHostNamespaces {
		if ns == known {
			return true
		}
	}
	return false
}

// CapForms 返回 caps 的全部合法形态(副本,排序)。
// 末尾 ".*" 表示自由段,段数语义见 capDecl.Free;SDK 生成器据此
// 产出 TS Cap 联合类型。
func CapForms() []string {
	var out []string
	for _, d := range vocabCaps {
		out = append(out, d.Forms...)
	}
	sort.Strings(out)
	return out
}

// CapNamespaces 返回 caps 的全部合法命名空间(排序)。
func CapNamespaces() []string {
	out := make([]string, 0, len(vocabCaps))
	for _, d := range vocabCaps {
		out = append(out, d.Namespace)
	}
	sort.Strings(out)
	return out
}

// longestPrefix 在前缀表里找与 cap 匹配的最长键:
// 键等于 cap,或 cap 以「键.」开头。
func longestPrefix[V any](table map[string]V, cap string) (V, bool) {
	var best V
	bestLen := -1
	for prefix, v := range table {
		if cap == prefix || strings.HasPrefix(cap, prefix+".") {
			if len(prefix) > bestLen {
				best, bestLen = v, len(prefix)
			}
		}
	}
	return best, bestLen >= 0
}

// HostNamespacesForCap 返回某 caps 对应的 host 命名空间;
// 第二个返回值表示该 caps 命名空间是否在词表内。
func HostNamespacesForCap(c Cap) ([]string, bool) {
	d, ok := declFor(c.Namespace())
	if !ok {
		return nil, false
	}
	if hosts, hit := longestPrefix(d.FormHosts, string(c)); hit {
		return append([]string(nil), hosts...), true
	}
	return append([]string(nil), d.Host...), true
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
	for _, d := range vocabCaps {
		hosts := append([]string(nil), d.Host...)
		for _, list := range d.FormHosts {
			hosts = append(hosts, list...)
		}
		for _, h := range hosts {
			if h == ns {
				out = append(out, d.Namespace)
				break
			}
		}
	}
	sort.Strings(out)
	return out, true
}
