// ada_pty 是桌面宿主按需启动的独立 PTY 进程：stdin/stdout 上是项目同一套
// control-rpc 行式 RPC，管理多个真实 ConPTY/Unix PTY 会话，不依赖 UI 线程。
package main

import (
	"fmt"
	"os"

	"ada_chat/internal/plugins"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Println("ada_pty 0.1.0")
		return
	}
	if err := plugins.RunTerminalWorker(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ada_pty:", err)
		os.Exit(1)
	}
}
