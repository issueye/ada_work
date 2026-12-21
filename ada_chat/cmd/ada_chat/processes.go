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
// 的 agent 进程、按需启动的独立 ada_pty 服务，以及 PTY 服务里的交互 shell。
// 不是扫系统进程表；来源分别是 Supervisor.Instances 与 PTY client 的 RPC。
func listManagedProcesses(s *bot.Supervisor, h *plugins.Host) []plugins.ProcessInfo {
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
	pid, running := h.TerminalProcessStatus()
	state := "未启动"
	if running {
		state = "运行中"
	}
	out = append(out, plugins.ProcessInfo{
		ID: "pty-worker", Kind: "pty-worker", Name: "PTY 服务进程 · ada_pty", PID: pid,
		State: state, Detail: "独立进程 · stdin/stdout control-rpc · host.pty.*",
		Stoppable: running,
	})
	cpid, crunning := h.ComputerProcessStatus()
	cstate := "未启动"
	if crunning {
		cstate = "运行中"
	}
	out = append(out, plugins.ProcessInfo{
		ID: "computer-worker", Kind: "computer-worker", Name: "computer_use 服务进程", PID: cpid,
		State: cstate, Detail: "独立进程 · procplugin · host.computer.*",
		Stoppable: crunning,
	})
	if running {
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
	switch {
	case id == "self":
		return fmt.Errorf("ada_chat 宿主进程不能从进程管理里结束")
	case strings.HasPrefix(id, "agent:"):
		if s == nil {
			return fmt.Errorf("agent 进程管理未就绪")
		}
		return s.StopInstance(strings.TrimPrefix(id, "agent:"))
	case id == "pty-worker":
		if h == nil {
			return fmt.Errorf("PTY 进程管理未就绪")
		}
		h.StopTerminalProcess()
		return nil
	case id == "computer-worker":
		if h == nil {
			return fmt.Errorf("computer_use 进程管理未就绪")
		}
		h.StopComputerProcess()
		return nil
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
		return fmt.Errorf("未知的受管进程 id: %q", id)
	}
}
