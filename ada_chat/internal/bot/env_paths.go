package bot

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"ada_chat/internal/app"
)

// applyConfiguredEnvPaths 把「环境」设置中仍然有效的可执行文件目录放到 PATH 最前面。
//
// 机器人自己的环境变量在 baseEnv 里先写入，这里再覆盖一次：全局工具路径是用户
// 明确指定的本机位置，应优先于机器人自己的 PATH 和系统 PATH，但不是别名机制——
// 它只能让同名命令找到指定目录里的可执行文件（命令名与文件名的匹配由保存前校验保证）。
func applyConfiguredEnvPaths(env []string, entries []app.EnvPath) []string {
	dirs := app.EnvPathDirs(entries)
	if len(dirs) == 0 {
		return env
	}
	current, _ := envValueFold(env, "PATH")
	separator := string(os.PathListSeparator)

	items := make([]string, 0, len(dirs)+8)
	seen := make(map[string]bool, len(dirs)+8)
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		// PATH 里偶尔会把带空格的目录整段带引号；去掉后再输出统一格式。
		dir = strings.Trim(dir, `"`)
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		key := dir
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		items = append(items, dir)
	}
	for _, dir := range dirs {
		add(dir)
	}
	for _, dir := range filepath.SplitList(current) {
		add(dir)
	}
	if len(items) == 0 {
		return env
	}
	return setEnvFold(env, "PATH", strings.Join(items, separator))
}

// envValueFold 从 KEY=VALUE 列表读取一个变量，返回最后一次写入的值。
//
// baseEnv 用追加覆盖的方式写变量，所以最后一项才是覆盖后的值；Windows 的
// os.Environ 又常把 PATH 写成 Path，必须忽略大小写，否则会绕过机器人自己的值。
func envValueFold(env []string, key string) (string, bool) {
	value, found := "", false
	for _, item := range env {
		name, v, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if name == key || (runtime.GOOS == "windows" && strings.EqualFold(name, key)) {
			value, found = v, true
		}
	}
	return value, found
}
