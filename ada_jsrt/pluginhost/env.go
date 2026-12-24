package pluginhost

// env.go 是 ada:env.expand 的贡献者:纯机制模块,由 pluginhost 自带。
//
// 它只做「文本里的 ${VAR} 展开」,不改变 process.env 白名单;但对
// **密钥类变量**直接拒绝,避免它成为绕过 secrets 链的第二条读取通道。
// env 是 opt-in 命名空间:清单未声明 host 时不开放,显式声明
// host: ["env"](或 "*")才可用——展开能读到宿主进程的任意环境变量,
// 不能让未声明的旧插件自动继承。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// EnvModule 返回 ada:env 的宿主模块贡献。
func EnvModule() HostModule {
	return Module{
		NS:             "env",
		OptInNamespace: true,
		ShimJS: `const host = globalThis.__adaHost;
export function expand(text) {
  return JSON.parse(host.dispatch("env", "expand", JSON.stringify({ text: String(text === undefined || text === null ? "" : text) }))).value;
}
`,
		New: func(Consumer) (Instance, error) {
			return CallFunc(envCall), nil
		},
	}
}

func envCall(_ context.Context, _ CallInfo, method string, payload []byte) ([]byte, error) {
	if method != "expand" {
		return nil, fmt.Errorf("ada:env 没有方法 %q", method)
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("env.expand 的参数不是合法 JSON: %w", err)
	}
	out, err := ExpandEnv(req.Text)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Value string `json:"value"`
	}{Value: out})
}

// deniedEnv 判断一个变量名是否属于「不允许经 ada:env 读取」的密钥类变量。
// 这些名字由宿主自己写入,不是给插件配置用的普通环境变量:
//   - ADA_LLM_API_KEY 是模型密钥;
//   - ADA_SECRET_* 是 secrets 暴露给宿主的命名空间。
func deniedEnv(name string) bool {
	up := strings.ToUpper(strings.TrimSpace(name))
	if up == "" {
		return false
	}
	if up == "ADA_LLM_API_KEY" {
		return true
	}
	return strings.HasPrefix(up, "ADA_SECRET_")
}

// ExpandEnv 展开文本里的 ${VAR}/$VAR;遇到密钥类变量直接报错,
// 而不是静默替换成空串(否则 MCP server 会拿空 token 启动,错误延迟到 401)。
func ExpandEnv(text string) (string, error) {
	var denied []string
	out := os.Expand(text, func(name string) string {
		if deniedEnv(name) {
			denied = append(denied, name)
			return ""
		}
		return os.Getenv(name)
	})
	if len(denied) > 0 {
		return "", fmt.Errorf("env.expand 拒绝展开密钥类变量: %s", strings.Join(denied, ", "))
	}
	return out, nil
}
