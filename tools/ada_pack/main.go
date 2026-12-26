// ada_pack:ada_work 专用编译打包程序。
//
// 无参数启动 GUI;带子命令走 CLI(同二进制,脚本化):
//
//	ada_pack build --target desktop,runtime --goos windows --goarch amd64 [--zip] [--vet] [--test] [--clean] [--version X.Y.Z] [--root DIR] [--out DIR]
//	ada_pack targets
//	ada_pack version
//
// 退出码:0 成功,1 构建失败,2 用法错误。
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
)

var (
	Version   = "dev"
	Commit    = ""
	BuildTime = ""
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		runGUI()
		return
	}
	// CLI 模式:windowsgui 子系统无控制台,先接回父进程控制台保输出。
	attachParentConsole()
	switch args[0] {
	case "build":
		os.Exit(cmdBuild(args[1:], false))
	case "pipeline":
		// 一体化一键:拉取+更新+版本+编译+打包(zip 默认开)。
		os.Exit(cmdBuild(args[1:], true))
	case "status":
		os.Exit(cmdStatus(args[1:]))
	case "targets":
		fmt.Println(strings.Join(targetNames, "\n"))
	case "version", "--version", "-version":
		fmt.Printf("ada_pack %s %s %s\n", orDash(Version), orDash(Commit), orDash(BuildTime))
	case "screenshot": // 无头渲染截图(验证窄窗布局)
		os.Exit(cmdScreenshot(args[1:]))
	case "help", "--help", "-h":
		fmt.Println(usage)
	default:
		fmt.Fprintf(os.Stderr, "未知命令 %q\n%s\n", args[0], usage)
		os.Exit(2)
	}
}

const usage = `用法:
  ada_pack                      启动 GUI
  ada_pack pipeline [选项]      一体化流水线:拉取→更新→版本→编译→打包
                                (默认 --pull --update --zip,--no-pull/--no-update 可关)
  ada_pack build [选项]         命令行构建(流水线,拉取/更新默认关)
    --target desktop,runtime,relay,server,mobile(默认 desktop)
    --goos/--goarch             目标平台(默认当前平台)
    --version X.Y.Z             覆盖 VERSION
    --root DIR                  ada_work 仓库根(默认自动探测)
    --out DIR                   产物目录(默认 <root>/dist/ada-pack)
    --pull                      拉取段 git pull --ff-only(脏/无上游拒绝)
    --update                    更新段 go mod download + 插件/preset 核对
    --clean --vet --test --zip  清理/vet 前置/test 前置/打 zip
    --no-strip                  保留调试信息
  ada_pack status [--root DIR] [--out DIR] [--goos OS]
                                仓库 git 状态 + 版本 + 已有五件同批核对
  ada_pack targets              列目标
  ada_pack version              版本`

func cmdBuild(args []string, pipeline bool) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	target := fs.String("target", "desktop", "")
	goos := fs.String("goos", runtime.GOOS, "")
	goarch := fs.String("goarch", runtime.GOARCH, "")
	version := fs.String("version", "", "")
	root := fs.String("root", "", "")
	out := fs.String("out", "", "")
	clean := fs.Bool("clean", false, "")
	vet := fs.Bool("vet", false, "")
	test := fs.Bool("test", false, "")
	zip := fs.Bool("zip", pipeline, "")
	pull := fs.Bool("pull", pipeline, "")
	noPull := fs.Bool("no-pull", false, "")
	update := fs.Bool("update", pipeline, "")
	noUpdate := fs.Bool("no-update", false, "")
	noStrip := fs.Bool("no-strip", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg := Config{
		Root: *root, Targets: strings.Split(*target, ","),
		GOOS: *goos, GOARCH: *goarch, Version: *version, OutDir: *out,
		Clean: *clean, Vet: *vet, Test: *test, Zip: *zip, Strip: !*noStrip,
		Pull: *pull && !*noPull, Update: *update && !*noUpdate,
		OnStage: func(ev StageEvent) {
			if ev.State == StageOK || ev.State == StageFailed {
				fmt.Printf("[%s] %s %s\n", ev.ID.Label(), ev.State, ev.Detail)
			}
		},
	}
	res, err := Build(cfg, func(line string) { fmt.Println(line) })
	if err != nil {
		fmt.Fprintln(os.Stderr, "失败:", err)
		return 1
	}
	for _, a := range res.Artifacts {
		fmt.Printf("%s  %.2f MB  sha256:%s  version:%s commit:%s\n",
			a.Name, float64(a.Size)/1e6, a.SHA256[:12], orDash(a.Version), orDash(a.Commit))
	}
	if len(res.Plugins) > 0 {
		fmt.Printf("plugins/ %d 个: %s\n", len(res.Plugins), strings.Join(res.Plugins, ", "))
	}
	if res.ZipPath != "" {
		fmt.Println("zip:", res.ZipPath)
	}
	return 0
}

// cmdStatus 只读核对:git 状态、版本、已有五件是否同批,不构建。
func cmdStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	root := fs.String("root", "", "")
	out := fs.String("out", "", "")
	goos := fs.String("goos", runtime.GOOS, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg := Config{Root: *root, OutDir: *out, GOOS: *goos}
	if err := cfg.normalize(); err != nil {
		fmt.Fprintln(os.Stderr, "失败:", err)
		return 1
	}
	ver, err := resolveVersion(cfg.Root, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "失败:", err)
		return 1
	}
	commit := gitCommit(cfg.Root)
	fmt.Printf("仓库 %s\n版本 %s 提交 %s\n", cfg.Root, ver, orDash(commit))
	if git, err := gitStatus(cfg.Root); err == nil {
		fmt.Println("git", git.Summary())
	} else {
		fmt.Println("git 不可用:", err)
	}
	fmt.Println("已有五件:", strings.Join(checkExistingPieces(cfg.OutDir, cfg.GOOS, commit), " · "))
	return 0
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
