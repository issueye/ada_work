package plugins

// computer.go 是独立进程 computer_use 的宿主适配：client 只负责生命周期与
// 接口清单，Host 把清单里的 computer.* 动态暴露给 UI / agent。

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"ada_chat/procplugin"
)

// computerMinVersion 是宿主接受的 computer_use 最低版本，与
// plugins/computer_use/worker.go 的 hello version 同步；更旧的 sidecar
// 在 hello 阶段明确报错要求重新构建，不静默跑旧协议。
// 0.3.0 起协议 v3（proc.ping 看门狗 + proc.shutdown 优雅停机）。
const computerMinVersion = "0.3.0"

// ComputerMethodNames 是 computer_use 的协议方法表(与进程 hello.methods
// 同一份契约,plugins/computer_use/engine.go Methods)。宿主先按这份表暴露
// host.computer.*,进程 hello 再补充新方法:启动瞬间进程缺失/hello 失败时
// UI 与 agent 拿到的也是「后端不可用」的明确错误,而不是 surface 层
// 「服务 host 没有异步方法」——后者会让操作界面整页误报宿主未声明。
func ComputerMethodNames() []string {
	return []string{
		"computer.displays", "computer.screenshot", "computer.preview",
		"computer.mouse.move", "computer.mouse.click", "computer.mouse.scroll",
		"computer.mouse.down", "computer.mouse.up",
		"computer.keyboard.type", "computer.keyboard.key", "computer.uia.list",
		"computer.window.list", "computer.window.click", "computer.window.type",
		"computer.window.focus", "computer.window.close",
		"computer.script.run", "computer.script.list",
		"computer.history.list", "computer.history.clear",
		"computer.desktop.status", "computer.desktop.reset", "computer.app.launch",
		"computer.app.stop", "computer.takeover.set", "computer.clipboard.set",
	}
}

type computerClient struct {
	process *procplugin.Process
}

func newComputerClient(exe string) *computerClient {
	return &computerClient{process: procplugin.NewProcess(procplugin.ProcessOptions{
		Executable:     exe,
		ExpectProtocol: procplugin.Protocol,
		MinVersion:     computerMinVersion,
		RequestTimeout: 60 * time.Second,
		OnExit: func(err error, restartCount int) {
			log.Printf("[computer_use] 进程意外退出（连续第 %d 次）: %v", restartCount, err)
		},
	})}
}

func (c *computerClient) ensure() error {
	// hello 自带 30s 上限、退避期内快速失败，不再叠一层写死超时。
	return c.process.Ensure(context.Background())
}

func (c *computerClient) Methods() []MethodInfo {
	if err := c.ensure(); err != nil {
		log.Printf("[computer_use] 启动/读取接口失败: %v", err)
		return nil
	}
	return c.process.Methods()
}

func (c *computerClient) Invoke(method string, params json.RawMessage) (json.RawMessage, error) {
	// 请求超时在 ProcessOptions.RequestTimeout 声明，调用处不写死。
	return c.process.Invoke(context.Background(), method, params)
}

func (c *computerClient) Close() {
	if c != nil && c.process != nil {
		c.process.Close()
	}
}

// UseComputerProcess 打开独立 computer_use 进程（桌面入口在装载插件前调用）。
// 接口来自 hello.methods，逐条动态映射；没有可执行文件时只是工具不可用。
func (h *Host) UseComputerProcess(exe string) {
	if h == nil {
		return
	}
	h.computer = newComputerClient(exe)
	h.exposeComputerMethods()
}

func (h *Host) exposeComputerMethods() {
	if h == nil || h.computer == nil || h.adat == nil {
		return
	}
	names := ComputerMethodNames()
	for _, method := range h.computer.Methods() {
		names = append(names, method.Name)
	}
	for _, name := range names {
		if h.computerExposed[name] {
			continue
		}
		if err := h.adat.ExposeHost("host", name, func(args json.RawMessage) (json.RawMessage, error) {
			return h.computer.Invoke(name, args)
		}); err != nil {
			log.Printf("[computer_use] 暴露 %s 失败: %v", name, err)
			continue
		}
		if h.computerExposed == nil {
			h.computerExposed = map[string]bool{}
		}
		h.computerExposed[name] = true
	}
}

// ComputerMethods 是当前 hello.methods 公布的接口清单。
func (h *Host) ComputerMethods() []MethodInfo {
	if h == nil || h.computer == nil {
		return nil
	}
	methods := h.computer.Methods()
	// 进程后来才起来/hello 新增方法时补暴露,UI 不必等宿主重启。
	h.exposeComputerMethods()
	return methods
}

// ComputerInvoke 是 agent 反向 RPC 的统一透传入口。
func (h *Host) ComputerInvoke(method string, params json.RawMessage) (json.RawMessage, error) {
	if h == nil || h.computer == nil {
		return nil, errComputerUnavailable
	}
	return h.computer.Invoke(method, params)
}

// ComputerProcessStatus 返回独立 computer_use 进程的 PID / 是否运行。
func (h *Host) ComputerProcessStatus() (int, bool) {
	if h == nil || h.computer == nil {
		return 0, false
	}
	return h.computer.process.PID()
}

// ComputerHealth 返回 computer_use 的结构化健康状态（运行/退避/
// 最近退出错误/连续崩溃），供健康面与进程管理 Detail 展示；
// 未配置时返回 idle 零值。
func (h *Host) ComputerHealth() procplugin.ProcessStatus {
	if h == nil || h.computer == nil {
		return procplugin.ProcessStatus{State: "idle"}
	}
	return h.computer.process.Status()
}

// StopComputerProcess 优雅关闭计算机操作进程（proc.shutdown 释放
// 虚拟桌面，超时 Kill 兜底）；下一次 UI / agent 调用按需重启。
// 同时清掉崩溃退避，人工停止后可立即重试。
func (h *Host) StopComputerProcess() {
	if h != nil && h.computer != nil {
		h.computer.Close()
	}
}

type computerUnavailableError struct{}

func (computerUnavailableError) Error() string { return "computer_use 独立进程未配置" }

var errComputerUnavailable error = computerUnavailableError{}
