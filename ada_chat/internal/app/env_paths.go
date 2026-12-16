package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// EnvPath 是「环境」设置里的一个命令到绝对路径的映射。
//
// 保存后宿主把 Path 所在目录放到机器人进程 PATH 的最前面，让 agent 的 shell
// 和后续工具优先找到这个可执行文件；Command 必须与文件名一致（Windows 上可省略
// .exe/.cmd/.bat/.com），因为 PATH 不能替命令改名。
type EnvPath struct {
	Command string `json:"command"`
	Path    string `json:"path"`
}

// detectableEnvCommands 是「检测环境」会查找的常用命令；顺序就是界面里的展示顺序。
// 它只是检测候选，用户仍可添加任意自定义命令，不受这张表限制。
var detectableEnvCommands = []string{
	"powershell", "pwsh",
	"node", "npm", "npx",
	"python", "python3", "py", "pip", "pip3",
	"git", "go", "uv", "bun", "deno",
}

// DetectEnvPaths 在宿主当前 PATH 中查找常用命令，返回可用的绝对路径。
// 找不到的命令不返回；PATH 中相对路径也会转成绝对路径后再校验。
func DetectEnvPaths() []EnvPath {
	return detectEnvPaths(exec.LookPath)
}

// detectEnvPaths 把查找函数作为参数，测试可以注入确定性结果而不依赖本机 PATH。
func detectEnvPaths(lookPath func(string) (string, error)) []EnvPath {
	out := make([]EnvPath, 0, len(detectableEnvCommands))
	for _, command := range detectableEnvCommands {
		found, err := lookPath(command)
		if err != nil || strings.TrimSpace(found) == "" {
			continue
		}
		abs, err := filepath.Abs(found)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		if err := executableFileError(abs); err != nil {
			continue
		}
		out = append(out, EnvPath{Command: command, Path: abs})
	}
	return out
}

// envCommandRe 约束命令名：不允许空白、斜杠和反斜杠，避免把参数或路径混进命令名。
var envCommandRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)

// EnvCommandKey 返回用于判重和匹配文件名的命令键。
// Windows 的 PATH 查找不区分大小写，并会把 PATHEXT 里的扩展名补在无扩展名命令后；
// 其他平台保留大小写，文件名必须与命令完全一致。
func EnvCommandKey(command string) string {
	command = strings.TrimSpace(command)
	if runtime.GOOS != "windows" {
		return command
	}
	key := strings.ToLower(command)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		if strings.HasSuffix(key, ext) {
			return strings.TrimSuffix(key, ext)
		}
	}
	return key
}

// ValidateEnvPaths 清洗并校验表单行：空行忽略，非空项必须是存在的绝对路径文件，
// 命令名与文件名一致且不能重名。返回的行已去空白并 filepath.Clean。
func ValidateEnvPaths(entries []EnvPath) ([]EnvPath, error) {
	out := make([]EnvPath, 0, len(entries))
	seen := make(map[string]string, len(entries))
	for i, entry := range entries {
		command := strings.TrimSpace(entry.Command)
		path := strings.TrimSpace(entry.Path)
		if command == "" && path == "" {
			continue
		}
		if command == "" {
			return nil, fmt.Errorf("第 %d 项缺少命令名", i+1)
		}
		if !envCommandRe.MatchString(command) {
			return nil, fmt.Errorf("命令名 %q 只能包含字母、数字与 . _ + -，且不能包含路径", command)
		}
		if path == "" {
			return nil, fmt.Errorf("命令 %s 缺少绝对路径", command)
		}
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("命令 %s 的路径必须是绝对路径: %s", command, path)
		}
		path = filepath.Clean(path)
		if err := executableFileError(path); err != nil {
			return nil, fmt.Errorf("命令 %s 的路径不可用: %s（%v）", command, path, err)
		}
		fileName := filepath.Base(path)
		if EnvCommandKey(command) != EnvCommandKey(fileName) {
			return nil, fmt.Errorf("命令名 %s 与文件名 %s 不一致（Windows 上可省略 .exe/.cmd/.bat/.com）", command, fileName)
		}
		key := EnvCommandKey(command)
		if previous, ok := seen[key]; ok {
			return nil, fmt.Errorf("命令 %s 重复（与 %s 同名）", command, previous)
		}
		seen[key] = command
		out = append(out, EnvPath{Command: command, Path: path})
	}
	return out, nil
}

// EnvPathDirs 从环境项里取仍然存在的可执行文件所在目录，按配置顺序去重。
// 设置保存后文件可能被卸载或移动；这种失效项跳过，不把不存在的目录塞进 PATH。
func EnvPathDirs(entries []EnvPath) []string {
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		path := strings.TrimSpace(entry.Path)
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		path = filepath.Clean(path)
		if err := executableFileError(path); err != nil {
			continue
		}
		dir := filepath.Dir(path)
		key := dir
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, dir)
	}
	return out
}

// executableFileError 只接受存在的文件；目录、断链和普通读取错误都算不可用。
func executableFileError(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("文件不存在")
		}
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("这是目录而不是可执行文件")
	}
	return nil
}
