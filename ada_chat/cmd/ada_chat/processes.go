package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ada_chat/internal/app"
	"ada_chat/internal/bot"
	"ada_chat/internal/plugins"
)

// listManagedProcesses 汇总 ada_chat 自己管理的进程：宿主自身、按工作区复用
// 的 agent 进程，以及 sidecar 注册表里的独立进程（见 sidecar.go 的
// sidecarSpecs，含 PTY 服务里的交互 shell）。不是扫系统进程表；来源分别是
// Supervisor.Instances 与各 sidecar 的状态查询。
func listManagedProcesses(s *bot.Supervisor, h *plugins.Host) []plugins.ProcessInfo {
	return listManagedProcessesWithSpecs(s, h, sidecarSpecs)
}

func listManagedProcessesWithSpecs(s *bot.Supervisor, h *plugins.Host, specs []sidecarSpec) []plugins.ProcessInfo {
	out := []plugins.ProcessInfo{{
		ID: "self", Kind: "self", Name: "ada_chat 桌面宿主", PID: os.Getpid(),
		State: "运行中", Detail: "主进程 · 窗口与插件宿主 · " + app.VersionText(),
	}}
	if s != nil {
		for _, info := range s.Instances() {
			name := "Agent 工作区进程"
			if base := filepath.Base(info.Workspace); base != "." && base != string(filepath.Separator) && base != "" {
				name += " · " + base
			}
			state := processBotState(info.State)
			detail := fmt.Sprintf("%d 个机器人 · %s", info.Bots, info.Workspace)
			if info.Err != "" {
				detail += " · " + info.Err
			}
			out = append(out, plugins.ProcessInfo{
				ID: "agent:" + info.Key, Kind: "agent", Name: name, PID: info.PID,
				State: state, Workspace: info.Workspace, Detail: detail, Stoppable: info.Key != "",
			})
		}
	}
	if h == nil {
		return out
	}
	// 先全部 sidecar 行、再子会话行:与表驱动前的展示顺序一致
	// (PTY 行、computer 行、PTY 会话行)。
	running := make([]bool, len(specs))
	for i, spec := range specs {
		row := spec.processRow(h)
		running[i] = row.Stoppable
		out = append(out, row)
	}
	for i, spec := range specs {
		if spec.Sessions != nil && running[i] {
			out = append(out, spec.Sessions(h)...)
		}
	}
	return out
}

func processBotState(s app.BotState) string {
	switch s {
	case app.BotRunning:
		return "运行中"
	case app.BotStarting:
		return "启动中"
	case app.BotError:
		return "异常"
	default:
		return "已停止"
	}
}

func stopManagedProcess(s *bot.Supervisor, h *plugins.Host, id string) error {
	return stopManagedProcessWithSpecs(s, h, sidecarSpecs, id)
}

func stopManagedProcessWithSpecs(s *bot.Supervisor, h *plugins.Host, specs []sidecarSpec, id string) error {
	switch {
	case id == "self":
		return fmt.Errorf("ada_chat 宿主进程不能从进程管理里结束")
	case strings.HasPrefix(id, "agent:"):
		if s == nil {
			return fmt.Errorf("agent 进程管理未就绪")
		}
		return s.StopInstance(strings.TrimPrefix(id, "agent:"))
	case strings.HasPrefix(id, "pty:"):
		n, err := strconv.Atoi(strings.TrimPrefix(id, "pty:"))
		if err != nil {
			return fmt.Errorf("PTY 进程 id 非法: %q", id)
		}
		if h == nil {
			return fmt.Errorf("PTY 进程管理未就绪")
		}
		return h.TerminalClose(n)
	default:
		spec, ok := sidecarByID(specs, id)
		if !ok {
			return fmt.Errorf("未知的受管进程 id: %q", id)
		}
		if h == nil {
			return fmt.Errorf("%s", spec.NotReady)
		}
		spec.Stop(h)
		return nil
	}
}
