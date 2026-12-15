package bot

import (
	"fmt"
	"runtime"
	"strings"

	"ada_chat/internal/app"
)

// workspaceTempRule 是每个机器人都会收到的硬性临时文件边界。
//
// 仅在运行说明里提醒还不够：代码里的 os.TempDir()、临时脚本和第三方工具默认会
// 读系统 TEMP/TMP/TMPDIR。因此 baseEnv 还会把这三个环境变量一起指到同一个目录，
// 并在 applyBotEnv 之后强制写回，避免机器人自己的环境变量把它们改走。
func workspaceTempRule(workspace string) string {
	dir := app.WorkspaceTempDir(workspace)
	if dir == "" {
		return ""
	}
	return fmt.Sprintf("【临时文件规则｜必须遵守，优先于上面冲突的写法】所有临时文件（草稿、截图、下载、缓存、日志、中间产物等）只能写入当前工作区的 `.ada_tmp/` 目录。文件工具统一使用 `/tmp/...`（它映射到 `%s`；不要用 `/workspace/.ada_tmp` 路径，它会被工作区写保护拒绝）；shell 和程序里的默认 TEMP/TMP/TMPDIR 也已指向这里。项目组的 copy 任务使用当前任务副本的 `.ada_tmp`；独立机器人的当前工作区就是它自己的目录，同样只使用其中的 `.ada_tmp`。不得写到项目根/源码目录、系统临时目录（TEMP/TMP/TMPDIR）、桌面、下载、用户目录或其他任意位置。最终交付物按任务要求写到目标路径，不要放进 `.ada_tmp`；不要把 `.ada_tmp` 作为交付物提交或汇报。", dir)
}

// workspaceTempInstruction 在保留机器人原系统提示词的前提下追加临时文件规则。
func workspaceTempInstruction(instruction, workspace string) string {
	rule := workspaceTempRule(workspace)
	if rule == "" {
		return instruction
	}
	if strings.TrimSpace(instruction) == "" {
		return rule
	}
	return strings.TrimSpace(instruction) + "\n\n" + rule
}

// setWorkspaceTempEnv 把子进程的默认临时目录锁到工作区 .ada_tmp。
//
// Windows 常见 TEMP/TMP，Unix 常见 TMPDIR；三者都设，Go、PowerShell、Python 与
// cmd 里的临时文件才会落到同一个地方。Windows 环境变量名不区分大小写，必须把
// 原有的大小写写法一并替换，不能留下两个同名项。
func setWorkspaceTempEnv(env []string, workspace string) []string {
	dir := app.WorkspaceTempDir(workspace)
	if dir == "" {
		return env
	}
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		env = setEnvFold(env, key, dir)
	}
	return env
}

func setEnvFold(env []string, key, value string) []string {
	out := env[:0]
	for _, kv := range env {
		name, _, ok := strings.Cut(kv, "=")
		if ok && (name == key || (runtime.GOOS == "windows" && strings.EqualFold(name, key))) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, key+"="+value)
}
