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

const computerRequestTimeout = 60 * time.Second

type computerClient struct {
	process *procplugin.Process
}

func newComputerClient(exe string) *computerClient {
	return &computerClient{process: procplugin.NewProcess(procplugin.ProcessOptions{Executable: exe})}
}

func (c *computerClient) ensure() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.process.Ensure(ctx)
}

func (c *computerClient) Methods() []MethodInfo {
	if err := c.ensure(); err != nil {
		log.Printf("[computer_use] 启动/读取接口失败: %v", err)
		return nil
	}
	return c.process.Methods()
}

func (c *computerClient) Invoke(method string, params json.RawMessage) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), computerRequestTimeout)
	defer cancel()
	return c.process.Invoke(ctx, method, params)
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
	for _, method := range h.computer.Methods() {
		name := method.Name
		if err := h.adat.ExposeHost("host", name, func(args json.RawMessage) (json.RawMessage, error) {
			return h.computer.Invoke(name, args)
		}); err != nil {
			log.Printf("[computer_use] 暴露 %s 失败: %v", name, err)
		}
	}
}

// ComputerMethods 是当前 hello.methods 公布的接口清单。
func (h *Host) ComputerMethods() []MethodInfo {
	if h == nil || h.computer == nil {
		return nil
	}
	return h.computer.Methods()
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

// StopComputerProcess 关闭计算机操作进程；下一次 UI / agent 调用按需重启。
func (h *Host) StopComputerProcess() {
	if h != nil && h.computer != nil {
		h.computer.Close()
	}
}

type computerUnavailableError struct{}

func (computerUnavailableError) Error() string { return "computer_use 独立进程未配置" }

var errComputerUnavailable error = computerUnavailableError{}
