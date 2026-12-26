package main

// 一体化流水线:拉取 → 更新 → 版本 → 编译 → 打包。
//
// 此前 ada_pack 只管编译+打包,拉代码、更依赖、核版本都要人手工
// 在外面做,换没换新、五件同不同批全靠记性。流水线把五段收成
// 一条:每段有状态(待运行/运行中/完成/跳过/失败)与明细,GUI
// 分步展示、CLI 同口径一键,失败定位到段。
//
// 安全口径:拉取只做 git pull --ff-only,工作区脏或无上游直接
// 失败明示,不 stash、不 rebase、不强推;更新只 go mod download
// (不 tidy 改文件)+插件/preset 就绪核对。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type StageID string

const (
	StagePull    StageID = "pull"
	StageUpdate  StageID = "update"
	StageVersion StageID = "version"
	StageCompile StageID = "compile"
	StagePackage StageID = "package"
)

var stageOrder = []StageID{StagePull, StageUpdate, StageVersion, StageCompile, StagePackage}

func (s StageID) Label() string {
	switch s {
	case StagePull:
		return "拉取"
	case StageUpdate:
		return "更新"
	case StageVersion:
		return "版本"
	case StageCompile:
		return "编译"
	case StagePackage:
		return "打包"
	}
	return string(s)
}

type StageState string

const (
	StagePending StageState = "pending"
	StageRunning StageState = "running"
	StageOK      StageState = "ok"
	StageSkipped StageState = "skipped"
	StageFailed  StageState = "failed"
)

type StageEvent struct {
	ID     StageID    `json:"id"`
	State  StageState `json:"state"`
	Detail string     `json:"detail,omitempty"`
}

// GitInfo 是仓库 git 状态快照(拉取段与 status 命令共用)。
type GitInfo struct {
	Branch   string `json:"branch"`
	Commit   string `json:"commit"`
	Upstream string `json:"upstream,omitempty"`
	Ahead    int    `json:"ahead"`
	Behind   int    `json:"behind"`
	Dirty    int    `json:"dirty"` // 未提交文件数
}

func (g GitInfo) Summary() string {
	s := fmt.Sprintf("%s @ %s", orDash(g.Branch), orDash(g.Commit))
	if g.Upstream != "" {
		s += fmt.Sprintf(" ↑%d ↓%d", g.Ahead, g.Behind)
	} else {
		s += " 无上游"
	}
	if g.Dirty > 0 {
		s += fmt.Sprintf(" 脏 %d", g.Dirty)
	}
	return s
}

func gitOut(root string, args ...string) (string, error) {
	cmd := command("git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// gitStatus 解析 porcelain v2 分支头:分支/上游/ahead/behind/脏文件数。
//
// 只对本次查询关闭 core.untrackedCache:外部工具删除临时文件后,git 的
// 未跟踪缓存可能仍报已不存在的文件,导致流水线误判工作区脏而拒绝拉取
// (实际文件已不存在,ls-files --others 也为空)。不改仓库配置。
func gitStatus(root string) (GitInfo, error) {
	out, err := gitOut(root, "-c", "core.untrackedCache=false", "status", "--porcelain=v2", "--branch")
	if err != nil {
		return GitInfo{}, fmt.Errorf("git status 失败(不是 git 仓库?): %w", err)
	}
	return parseGitStatus(out, gitCommit(root)), nil
}

func parseGitStatus(out, commit string) GitInfo {
	g := GitInfo{Commit: commit}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			g.Branch = strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
		case strings.HasPrefix(line, "# branch.upstream "):
			g.Upstream = strings.TrimSpace(strings.TrimPrefix(line, "# branch.upstream "))
		case strings.HasPrefix(line, "# branch.ab "):
			// +<ahead> -<behind>
			for _, f := range strings.Fields(strings.TrimPrefix(line, "# branch.ab ")) {
				n, _ := strconv.Atoi(strings.TrimLeft(f, "+-"))
				if strings.HasPrefix(f, "+") {
					g.Ahead = n
				} else if strings.HasPrefix(f, "-") {
					g.Behind = n
				}
			}
		case line != "" && !strings.HasPrefix(line, "#"):
			g.Dirty++
		}
	}
	return g
}

// stagePull 拉取段:脏工作区/无上游拒绝,只 ff-only。
func stagePull(cfg Config, log Logger) (string, error) {
	before, err := gitStatus(cfg.Root)
	if err != nil {
		return "", err
	}
	log("拉取前 " + before.Summary())
	if before.Dirty > 0 {
		return "", fmt.Errorf("工作区有 %d 个未提交文件,拒绝拉取(先提交或自行处理,不自动 stash)", before.Dirty)
	}
	if before.Upstream == "" {
		return "", fmt.Errorf("分支 %s 无上游,无法拉取(先 git branch --set-upstream-to)", before.Branch)
	}
	cmd := command("git", "pull", "--ff-only")
	cmd.Dir = cfg.Root
	w := &lineWriter{log: log}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		w.flush()
		return "", fmt.Errorf("git pull --ff-only 失败(可能已分叉,需人工处理): %w", err)
	}
	w.flush()
	after, err := gitStatus(cfg.Root)
	if err != nil {
		return "", err
	}
	log("拉取后 " + after.Summary())
	if after.Commit == before.Commit {
		return "已是最新 " + after.Summary(), nil
	}
	return fmt.Sprintf("%s → %s", before.Commit, after.Commit), nil
}

// moduleDirs 是目标涉及的 Go 模块目录(更新段 download、编译段 vet/test 共用口径)。
func (c *Config) moduleDirs() []string {
	mods := map[string]bool{}
	for _, t := range c.Targets {
		switch t {
		case "desktop":
			mods["ada_go"] = true
			mods["ada_chat"] = true
			mods["plugins/ada_kako"] = true
			mods["plugins/computer_use"] = true
			mods["plugins/ada_index"] = true
		case "runtime", "relay", "server":
			mods["ada_go"] = true
		case "mobile":
			mods["ada_mobile"] = true
		}
	}
	var dirs []string
	for d := range mods {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs
}

// stageUpdate 更新段:依赖 download + 插件/preset 就绪核对。
// 不跑 go mod tidy——那会改 go.mod/go.sum,更新段只补齐本地缓存。
func stageUpdate(cfg Config, log Logger) (string, error) {
	dirs := cfg.moduleDirs()
	for _, d := range dirs {
		log("go mod download " + d)
		cmd := command("go", "mod", "download")
		cmd.Dir = filepath.Join(cfg.Root, d)
		w := &lineWriter{log: log}
		cmd.Stdout, cmd.Stderr = w, w
		if err := cmd.Run(); err != nil {
			w.flush()
			return "", fmt.Errorf("%s 依赖下载失败: %w", d, err)
		}
		w.flush()
	}
	detail := fmt.Sprintf("依赖 %d 个模块已就绪", len(dirs))
	if hasTarget(cfg.Targets, "desktop") {
		plugins, err := discoverDesktopPlugins(cfg.Root)
		if err != nil {
			return "", fmt.Errorf("桌面插件核对失败: %w", err)
		}
		script := filepath.Join(cfg.Root, "ada_go", "scripts", "presets.ps1")
		if _, err := os.Stat(script); err != nil {
			return "", fmt.Errorf("缺 preset 生成器 %s", script)
		}
		detail += fmt.Sprintf(",桌面插件 %d 个,preset 生成器就绪", len(plugins))
		log(detail)
	}
	return detail, nil
}

// fivePieces 是桌面五件套产物名(不含扩展名),版本段核对旧产物用。
var fivePieces = []string{"ada", "ada_chat", "ada_pty", "computer_use", "ada_index"}

// checkExistingPieces 核对产物目录里已有五件的注入提交与当前提交:
// 混批/旧件在编译前就明示,不等装到桌面才被 footer 抓。
func checkExistingPieces(outDir, goos, commit string) []string {
	var notes []string
	for _, name := range fivePieces {
		p := filepath.Join(outDir, "bin", name+ext(goos))
		if _, err := os.Stat(p); err != nil {
			notes = append(notes, name+" 缺失")
			continue
		}
		a, err := inspectArtifact(p, "", commit)
		if err != nil {
			notes = append(notes, name+" 读取失败")
			continue
		}
		if commit != "" && a.Commit != commit {
			notes = append(notes, name+" 旧提交(非 "+commit+")")
		} else {
			notes = append(notes, name+" 同批")
		}
	}
	return notes
}
