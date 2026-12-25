package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"ada_chat/internal/plugins"
)

// sidecarSpec 是一个独立进程插件(sidecar)的登记:进程管理页的一行、
// exe 定位、hello 扩展名、状态/停止/装配全在一处。以前 processes.go
// 逐插件写死两行 + 停止 switch,exe 定位又在 plugin_window.go 逐个
// 写函数;新增 sidecar 现在只加一条登记,列表/停止/装配自动跟上。
type sidecarSpec struct {
	ID   string // 进程管理页的稳定 id,如 pty-worker
	Kind string // ProcessInfo.Kind,与 ID 同值
	Name string // 进程管理页显示名
	// Detail 是进程管理页的说明行,含扩展名(与 Extension 一致)。
	Detail string
	// Extension 是它在 hello 里公布的扩展名(host.pty / host.computer),
	// 与 internal/bot 的 hello 登记表对应。
	Extension string
	// EnvKey/Base/SrcDir 是 exe 定位:env 覆盖键、程序名(不含 .exe)、
	// 仓库 plugins/ 下的源码目录名,见 resolveSidecar。
	EnvKey string
	Base   string
	SrcDir string
	// NotReady 是插件宿主未就绪时停止它报的错。
	NotReady string
	// Use 把定位到的 exe 装配进插件宿主(桌面入口启动时调用)。
	Use func(h *plugins.Host, exe string)
	// Status 返回 PID 与是否运行(不触发启动)。
	Status func(h *plugins.Host) (pid int, running bool)
	// Stop 结束进程;下一次调用按需重启。
	Stop func(h *plugins.Host)
	// Sessions 非空时在 sidecar 运行中追加它的子会话行(PTY 的交互
	// shell);没有子会话概念的 sidecar 留空。
	Sessions func(h *plugins.Host) []plugins.ProcessInfo
	// DetailFunc 非空时动态生成说明行(ada_index 的覆盖率/generation/
	// 模型状态);为空用静态 Detail。
	DetailFunc func(h *plugins.Host) string
}

// executable 按登记定位 exe:env 覆盖优先,其余走候选顺序。
func (s sidecarSpec) executable() string {
	return resolveSidecar(s.EnvKey, s.Base, s.SrcDir, fileExists)
}

// sidecarSpecs 是全部 sidecar 登记,顺序即进程管理页的展示顺序。
var sidecarSpecs = []sidecarSpec{
	{
		ID: "pty-worker", Kind: "pty-worker",
		Name:      "PTY 服务进程 · ada_pty",
		Detail:    "独立进程 · stdin/stdout control-rpc · host.pty.*",
		Extension: "host.pty",
		EnvKey:    "ADA_PTY_EXE", Base: "ada_pty", SrcDir: "ada_kako",
		NotReady: "PTY 进程管理未就绪",
		Use:      func(h *plugins.Host, exe string) { h.UseTerminalProcess(exe) },
		Status:   func(h *plugins.Host) (int, bool) { return h.TerminalProcessStatus() },
		Stop:     func(h *plugins.Host) { h.StopTerminalProcess() },
		Sessions: terminalSessionRows,
	},
	{
		ID: "computer-worker", Kind: "computer-worker",
		Name:      "computer_use 服务进程",
		Detail:    "独立进程 · procplugin · host.computer.*",
		Extension: "host.computer",
		EnvKey:    "ADA_COMPUTER_USE_EXE", Base: "computer_use", SrcDir: "computer_use",
		NotReady: "computer_use 进程管理未就绪",
		Use:      func(h *plugins.Host, exe string) { h.UseComputerProcess(exe) },
		Status:   func(h *plugins.Host) (int, bool) { return h.ComputerProcessStatus() },
		Stop:     func(h *plugins.Host) { h.StopComputerProcess() },
	},
	{
		ID: "index-worker", Kind: "index-worker",
		Name:      "ada_index 索引进程",
		Detail:    "独立进程 · procplugin · index",
		Extension: "index",
		EnvKey:    "ADA_INDEX_EXE", Base: "ada_index", SrcDir: "ada_index",
		NotReady: "ada_index 进程管理未就绪",
		Use:      func(h *plugins.Host, exe string) { h.UseIndexProcess(exe) },
		Status:   func(h *plugins.Host) (int, bool) { return h.IndexProcessStatus() },
		Stop:     func(h *plugins.Host) { h.StopIndexProcess() },
		// Detail 显示覆盖率/generation/模型状态;进程未起时显示未启动,
		// 不为看状态强行拉起(见 Host.IndexDetail)。
		DetailFunc: func(h *plugins.Host) string { return h.IndexDetail() },
	},
}

// sidecarByID 按进程管理 id 查登记。
func sidecarByID(specs []sidecarSpec, id string) (sidecarSpec, bool) {
	for _, s := range specs {
		if s.ID == id {
			return s, true
		}
	}
	return sidecarSpec{}, false
}

// processRow 是这个 sidecar 在进程管理页的一行。
func (s sidecarSpec) processRow(h *plugins.Host) plugins.ProcessInfo {
	pid, running := s.Status(h)
	state := "未启动"
	if running {
		state = "运行中"
	}
	detail := s.Detail
	if s.DetailFunc != nil {
		detail = s.DetailFunc(h)
	}
	return plugins.ProcessInfo{
		ID: s.ID, Kind: s.Kind, Name: s.Name, PID: pid,
		State: state, Detail: detail, Stoppable: running,
	}
}

// terminalSessionRows 是 PTY 服务里的交互 shell 行(sidecar 运行中才有)。
func terminalSessionRows(h *plugins.Host) []plugins.ProcessInfo {
	var out []plugins.ProcessInfo
	for _, se := range h.TerminalSessions() {
		st := "已退出"
		if se.Running {
			st = "运行中"
		} else if se.Error != "" {
			st = "异常"
		}
		out = append(out, plugins.ProcessInfo{
			ID: "pty:" + strconv.Itoa(se.ID), Kind: "pty-shell",
			Name: fmt.Sprintf("PTY 终端 #%d", se.ID), PID: se.PID, State: st,
			Workspace: se.Cwd,
			Detail:    se.Shell, Stoppable: se.Running,
		})
	}
	return out
}

// sidecarCandidates 是独立进程程序（computer_use / ada_pty）的查找顺序。
// 发布版与 ada_chat 同目录；mygo dev / go run 时 os.Executable 在临时目录，
// 同目录必然没有产物，必须再按工作目录找仓库相对位置：
// ada_chat 目录下 bin/（build.bat / package.ps1 产物）、ada_chat 本身、
// 仓库根的 ada_chat/bin 与 plugins/<src>/（在源码目录里 go build 的产物）。
func sidecarCandidates(name, srcDir, exeDir, cwd string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(parts ...string) {
		for _, p := range parts {
			if p == "" {
				continue
			}
			p = filepath.Clean(p)
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	if exeDir != "" {
		add(filepath.Join(exeDir, name), filepath.Join(exeDir, "bin", name))
	}
	if cwd != "" {
		add(
			filepath.Join(cwd, "bin", name),
			filepath.Join(cwd, name),
			filepath.Join(cwd, "ada_chat", "bin", name),
		)
		if srcDir != "" {
			add(
				filepath.Join(cwd, "..", "plugins", srcDir, name),
				filepath.Join(cwd, "plugins", srcDir, name),
			)
		}
	}
	return out
}

// resolveSidecar 按 env 覆盖 → 候选顺序返回第一个存在的文件；
// 都不存在时返回同目录路径（保持发布版错误信息形状）并打一条可操作日志。
func resolveSidecar(envKey, base, srcDir string, exists func(string) bool) string {
	if p := strings.TrimSpace(os.Getenv(envKey)); p != "" {
		return p
	}
	name := base
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	cwd, _ := os.Getwd()
	candidates := sidecarCandidates(name, srcDir, exeDir, cwd)
	for _, c := range candidates {
		if exists(c) {
			return c
		}
	}
	log.Printf("[%s] 未找到独立进程程序，对应工具将不可用。已查找: %s。"+
		"开发模式（mygo dev）请先构建: go -C ../plugins/%s build -o ../../ada_chat/bin/%s ./cmd/%s；"+
		"或用环境变量 %s 指定路径。",
		base, strings.Join(candidates, "; "), srcDir, name, base, envKey)
	if exeDir != "" {
		return filepath.Join(exeDir, name)
	}
	return name
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
