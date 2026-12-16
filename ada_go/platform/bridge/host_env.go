package bridge

// host_env.go 是 ada:env.expand 的宿主实现。
//
// 它只做「文本里的 ${VAR} 展开」,不改变 process.env 白名单;但对**密钥类变量**
// 直接拒绝,避免它成为绕过 seam/secrets 与 secrets-guard 的第二条读取通道。
// 允许清单由清单的 host 字段控制(env 是 opt-in 命名空间,见 hostgate.go)。

import (
	"fmt"
	"os"
	"strings"
)

// deniedHostEnv 判断一个变量名是否属于「不允许经 ada:env 读取」的密钥类变量。
//
// 这些名字由宿主自己写入,不是给插件配置用的普通环境变量:
//   - ADA_LLM_API_KEY 是模型密钥;
//   - ADA_SECRET_* 是 secrets-env 暴露给 seam/secrets 的命名空间。
func deniedHostEnv(name string) bool {
	up := strings.ToUpper(strings.TrimSpace(name))
	if up == "" {
		return false
	}
	if up == "ADA_LLM_API_KEY" {
		return true
	}
	return strings.HasPrefix(up, "ADA_SECRET_")
}

// expandHostEnv 展开文本里的 ${VAR}/$VAR;遇到密钥类变量直接报错,
// 而不是静默替换成空串(否则 MCP server 会拿空 token 启动,错误延迟到 401)。
func expandHostEnv(text string) (string, error) {
	var denied []string
	out := os.Expand(text, func(name string) string {
		if deniedHostEnv(name) {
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
