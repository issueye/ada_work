// 命令 caps-vocab-gen 把贡献者 vocab.json 声明聚合生成
// platform/caps/vocab_gen.go。用法(在 ada_go 根):
//
//	go generate ./platform/caps/...
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/issueye/ada_go_v2/platform/caps/vocabgen"
)

func main() {
	root := flag.String("root", "../..", "仓库根(扫描 vocab.json)")
	out := flag.String("out", "platform/caps/vocab_gen.go", "生成物路径")
	flag.Parse()
	data, err := vocabgen.Generate(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("caps-vocab-gen: -> %s\n", *out)
}
