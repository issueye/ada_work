package bridge

// TS 插件的宿主能力白名单:按清单的 `host` 字段裁剪宿主命名空间。
//
// ada:* 模块已全部反转注册:shim 与实现由贡献者自带,白名单裁剪与
// dispatch 门禁在 pluginhost 会话里完成,bridge 不再认识命名空间背后
// 的业务。这里只剩一件事:jsrt.Host 机制回调里仍带资源语义的字段
// (网络出口、子进程出口)按命名空间裁剪,未授权置 nil。
//
// 默认收紧:字段缺省(nil)表示未声明——零命名空间,任何插件不继承
// 任何宿主能力,内置插件也不例外,没有兼容名单;显式空数组同样一个
// 都不开;含 "*" 表示全部开放。

import (
	"reflect"

	"github.com/MoeForge/moejs"
	"github.com/issueye/ada_jsrt/jsrt"
)

// hostFieldNamespace 把 jsrt.Host 里带资源语义的机制回调映射到命名空间。
// 新增 Host 字段而没有在这里或 hostAlwaysFields 归类时,
// TestHostGateCoversHostFields 会失败——不允许新加的宿主能力默认逃过白名单。
var hostFieldNamespace = map[string]string{
	"HTTPDo": "net", "DNSLookup": "net", "NetDial": "net", "TLSDial": "net", "NetListen": "net", "TLSListen": "net",
	"Exec": "shell",
}

// hostAlwaysFields 是插件机制本身(不是资源访问),任何白名单下都保留:
// ctx 的注册/广播能力、工具定义、store、stdin。
var hostAlwaysFields = map[string]bool{
	"Provide": true, "Emit": true, "On": true, "OnBackground": true, "Effect": true,
	// Dispatch/DispatchAsync 是反转注册的分发口:命名空间门禁在
	// pluginhost 会话内执行,字段本身是机制,任何白名单下都保留
	// (直调也不能越过会话门禁)。
	"Dispatch": true, "DispatchAsync": true,
	"Waterfall": true, "WaterfallPriority": true, "WaterfallWithOptions": true,
	"Tool":     true,
	"StoreGet": true, "StoreSet": true, "StoreDelete": true, "StoreList": true,
	"SessionStoreGet": true, "SessionStoreSet": true, "SessionStoreDelete": true, "SessionStoreList": true,
	"StdinRead": true,
}

// hostModuleNamespace 把 bridge 自己注入的 ada:* 模块映射到命名空间;
// 空串表示核心模块,任何白名单下都保留。未列入表的模块在有名单时
// 一律裁掉(fail closed)。贡献者模块不在此表:shim 由贡献者自带,
// 白名单裁剪在 pluginhost 会话里完成。bridge 自己只剩核心
// ada:store(私有 KV)与 ada:tool(纯函数助手,无宿主访问)。
var hostModuleNamespace = map[string]string{
	"ada:store": "",
	"ada:tool":  "",
}

// hostAllowSet 解析白名单:含 "*" 表示全部开放(返回 all=true);
// nil(未声明)与显式空数组一样是空集合——零命名空间。
func hostAllowSet(allow []string) (set map[string]bool, all bool) {
	if allow == nil {
		return map[string]bool{}, false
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
// jsrt 因而不会把对应出口挂到 __adaHost 上。
func gateHost(h jsrt.Host, allow []string) jsrt.Host {
	set, all := hostAllowSet(allow)
	if all {
		// 显式 "*":清单明确要求全部开放。
		return h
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

// gateHostModules 按白名单删除模块表里未授权的 ada:* 模块。
func gateHostModules(modules map[string]*moejs.Module, allow []string) {
	set, all := hostAllowSet(allow)
	if all {
		return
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
