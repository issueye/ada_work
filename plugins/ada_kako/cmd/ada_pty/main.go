// ada_pty 是桌面宿主按需启动的独立 PTY 进程：stdin/stdout 上是项目同一套
// control-rpc 行式 RPC，管理多个真实 ConPTY/Unix PTY 会话，不依赖 UI 线程。
package main

import (
	"fmt"
	"os"

	"ada_chat/ada_kako/engine"
)

// Commit/BuildTime 由构建脚本 -ldflags -X main.Commit/main.BuildTime
// 注入，与 ada-chat 同批核对（桌面关于页逐件比对提交）。
var (
	Commit    = ""
	BuildTime = ""
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Printf("ada_pty 0.1.0 %s %s\n", orDash(Commit), orDash(BuildTime))
		return
	}
	if err := engine.RunTerminalWorker(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ada_pty:", err)
		os.Exit(1)
	}
}

// orDash 是 --version 一行口径的缺失占位:字段数恒定,桌面按空格切分核对。
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
