package main

import (
	"fmt"
	"log"
	"os"
	"strings"

	computeruse "ada_chat/computer_use"
)

const version = "0.3.0"

// Commit 由构建脚本 -ldflags -X main.Commit 注入，与 ada-chat 同批核对。
var Commit = ""

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Printf("computer_use %s %s\n", version, Commit)
		return
	}
	mode, err := resolveDesktopMode(os.Args[1:], os.Getenv("ADA_COMPUTER_DESKTOP"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := computeruse.RunWorkerMode(os.Stdin, os.Stdout, mode); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// resolveDesktopMode 解析桌面后端：--desktop 显式覆盖 ADA_COMPUTER_DESKTOP，
// 两者都没有时默认 virtual（机器人使用私有 Desktop，避免抢用户输入）。
// 需要操作真实桌面的旧行为时显式传 interactive。
func resolveDesktopMode(args []string, env string) (string, error) {
	mode := strings.TrimSpace(env)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--desktop" || arg == "-desktop":
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s 需要一个模式：virtual 或 interactive", arg)
			}
			mode = args[i+1]
			i++
		case strings.HasPrefix(arg, "--desktop="):
			mode = strings.TrimPrefix(arg, "--desktop=")
		case strings.HasPrefix(arg, "-desktop="):
			mode = strings.TrimPrefix(arg, "-desktop=")
		default:
			return "", fmt.Errorf("computer_use: 未知参数 %q（可用 --desktop virtual|interactive）", arg)
		}
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "virtual"
	}
	if mode != "virtual" && mode != "interactive" && mode != "real" {
		return "", fmt.Errorf("computer_use: 未知桌面模式 %q（可选 virtual 或 interactive）", mode)
	}
	return mode, nil
}
