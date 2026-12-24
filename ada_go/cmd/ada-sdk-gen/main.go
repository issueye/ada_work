// Command ada-sdk-gen 从 Go 侧契约与词表生成 @ada/sdk 的类型与参考文档。
//
// 用法(在 ada_go 目录):
//
//	go generate ./sdk/sdkgen/          # 等价于下面一行
//	go run ./cmd/ada-sdk-gen -out sdk/ts
//	go run ./cmd/ada-sdk-gen -out sdk/ts -check   # 只比对,漂移退出码 1
//
// 生成物入仓;日常门禁由 sdk/sdkgen 的测试逐字节比对,不依赖本命令被手动跑。
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/issueye/ada_go_v2/sdk/sdkgen"
)

func main() {
	out := flag.String("out", "sdk/ts", "生成物输出目录(相对当前工作目录)")
	check := flag.Bool("check", false, "只校验生成物与源一致,不写文件;漂移时退出码 1")
	flag.Parse()

	files, err := sdkgen.Generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "ada-sdk-gen:", err)
		os.Exit(1)
	}
	drift := false
	for _, f := range files {
		path := filepath.Join(*out, f.Name)
		if *check {
			current, err := os.ReadFile(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ada-sdk-gen: %s 缺失或不可读: %v\n", path, err)
				drift = true
				continue
			}
			if !bytes.Equal(current, f.Content) {
				fmt.Fprintf(os.Stderr, "ada-sdk-gen: %s 与源不一致,请重跑生成\n", path)
				drift = true
			}
			continue
		}
		if err := os.MkdirAll(*out, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "ada-sdk-gen:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, f.Content, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "ada-sdk-gen:", err)
			os.Exit(1)
		}
		fmt.Println("wrote", path)
	}
	if drift {
		os.Exit(1)
	}
}
