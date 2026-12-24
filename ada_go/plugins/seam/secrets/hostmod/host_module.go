// Package hostmod 是 ada:secrets 的贡献者:shim 与方法实现随
// seam/secrets 一起维护,bridge 不再认识 secrets 命名空间。住 seam
// 的子包是为了守住「seam 包只放类型/错误/事件名」(AGENTS §5.1);
// 实现只经 seam 的 Chain 按名取 secret,不缓存、不写日志,授权与
// 审计由 policy 装饰器负责。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/secrets"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:secrets 的宿主模块贡献。
// 模块始终可导入:没有装 seam/secrets 时调用 get 得到明确错误,
// 脚本可以按「有没有配 key」切换 provider,而不是链接期失败。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS: "secrets",
		ShimJS: `const host = globalThis.__adaHost;
export function get(name) { return JSON.parse(host.dispatch("secrets", "get", JSON.stringify({ name: String(name) }))).value; }
export function has(name) { try { get(name); return true } catch (_err) { return false } }
`,
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(call), nil
		},
	}
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	if method != "get" {
		return nil, fmt.Errorf("ada:secrets 没有方法 %q", method)
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("secrets.get 的参数不是合法 JSON: %w", err)
	}
	// 调用时取服务链(带调用级 ctx,secrets-guard 据此取 principal)。
	var chain *secrets.Chain
	if info.Services != nil {
		if v, ok := info.Services("secrets"); ok {
			chain, _ = v.(*secrets.Chain)
		}
	}
	if chain == nil {
		return nil, fmt.Errorf("secrets 服务不可用:请挂载 seam-secrets 与 secrets-env")
	}
	getter, err := chain.Get()
	if err != nil {
		return nil, err
	}
	value, err := getter.Get(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Value string `json:"value"`
	}{Value: value})
}
