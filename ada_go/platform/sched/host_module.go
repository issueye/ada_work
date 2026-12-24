package sched

// host_module.go 是 ada:sched 的贡献者:宿主模块反转注册的样板之一。
//
// cron 计算与桌面宿主共用本包的 ParseCron/Next 同一份实现,脚本不
// 自己实现 cron:5 段语义、时区与 5 年上限必须与宿主一致,否则
// 「工具算出的下次触发」和「桌面实际触发」会出现漂移。模块实现
// 住在 cron 实现所在的包里,bridge 不再为它加 shim 与 Host 字段。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:sched 的宿主模块贡献。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS: "sched",
		ShimJS: `const host = globalThis.__adaHost;
export function next(cron, from) {
  return JSON.parse(host.dispatch("sched", "next", JSON.stringify({ cron: String(cron), from: from ? String(from) : "" }))).value;
}
`,
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(schedCall), nil
		},
	}
}

func schedCall(_ context.Context, _ pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	if method != "next" {
		return nil, fmt.Errorf("ada:sched 没有方法 %q", method)
	}
	var req struct {
		Cron string `json:"cron"`
		From string `json:"from"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("ada:sched.next 的参数不是合法 JSON: %w", err)
	}
	out, err := NextAfter(req.Cron, req.From)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Value string `json:"value"`
	}{Value: out})
}

// NextAfter 计算 cron 的下一次触发:返回本地时间 "2006-01-02 15:04";
// from 为空表示现在,解析失败返回错误,5 年内无解返回空串。
func NextAfter(cron, from string) (string, error) {
	parsed, err := ParseCron(strings.TrimSpace(cron))
	if err != nil {
		return "", err
	}
	after := time.Now()
	if f := strings.TrimSpace(from); f != "" {
		t, perr := time.Parse(time.RFC3339, f)
		if perr != nil {
			return "", fmt.Errorf("ada:sched.next 的 from 不是 RFC3339: %w", perr)
		}
		after = t
	}
	next, ok := parsed.Next(after)
	if !ok {
		return "", nil
	}
	return next.Format("2006-01-02 15:04"), nil
}
