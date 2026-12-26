// ada_index 是项目索引 sidecar：BM25 + Model2Vec 静态向量混合检索，
// base+delta 双层实时增量。宿主经 Args 传 --data-dir / --model-dir，
// stdin/stdout 走 procplugin 协议 v3，stderr 只写日志。
package main

import (
	"fmt"
	"log"
	"os"
	"strings"

	adaindex "ada_chat/ada_index"
)

// Commit/BuildTime 由构建脚本 -ldflags -X main.Commit/main.BuildTime
// 注入，与 ada-chat 同批核对（桌面关于页逐件比对提交）。
var (
	Commit    = ""
	BuildTime = ""
)

func main() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if cfg == nil {
		return // --version 已输出
	}
	if err := adaindex.RunWorker(os.Stdin, os.Stdout, *cfg); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// parseArgs 解析 --data-dir <索引缓存根> --model-dir <模型目录>
// （含 = 形式）。两者都可缺省：data-dir 缺省用临时目录并在 status
// 明示，model-dir 缺省模型缺失降级纯 BM25。--version 打印版本后
// 返回 nil, nil。
func parseArgs(args []string) (*adaindex.Config, error) {
	cfg := &adaindex.Config{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue := arg, "", false
		if eq := strings.Index(arg, "="); eq >= 0 {
			name, value, hasValue = arg[:eq], arg[eq+1:], true
		}
		switch name {
		case "--version", "-version":
			fmt.Printf("ada_index %s %s %s\n", adaindex.Version, orDash(Commit), orDash(BuildTime))
			return nil, nil
		case "--data-dir", "-data-dir", "--model-dir", "-model-dir":
			if !hasValue {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("ada_index: %s 需要一个目录参数", name)
				}
				i++
				value = args[i]
			}
			if strings.Contains(name, "data") {
				cfg.DataDir = value
			} else {
				cfg.ModelDir = value
			}
		default:
			return nil, fmt.Errorf("ada_index: 未知参数 %q（可用 --data-dir <dir> --model-dir <dir>）", arg)
		}
	}
	return cfg, nil
}

// orDash 是 --version 一行口径的缺失占位:字段数恒定,桌面按空格切分核对。
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
