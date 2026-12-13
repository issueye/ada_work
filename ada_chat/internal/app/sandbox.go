package app

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// Sandbox 把状态文件和偏好文件都指到一个一次性的临时目录，返回恢复函数。
//
// 给各包的 TestMain 用。测试夹具大多是 &App{} 字面量，建机器人、建项目组都会
// persist()；漏调 SetStatePath 的那一个就会把夹具写进本机真实的 state.json——
// 机器人、对话、项目组全部被测试数据覆盖。整个测试进程先统一挪开，再由个别用例
// 按需要指向自己的路径。
func Sandbox() (restore func()) {
	dir, err := os.MkdirTemp("", "ada_chat_test")
	if err != nil {
		// 临时目录都建不出来，就让两个路径函数直接报错。不能退化成当前目录下的
		// 相对路径：那会把测试数据写进源码目录。
		oldState, oldConfig, oldProbe := statePath, configPath, probeLegacy
		unavailable := func() (string, error) {
			return "", fmt.Errorf("测试沙箱不可用(建不出临时目录): %w", err)
		}
		statePath, configPath, probeLegacy = unavailable, unavailable, false
		return func() { statePath, configPath, probeLegacy = oldState, oldConfig, oldProbe }
	}
	restoreState := SetStatePath(filepath.Join(dir, "state.json"))
	restoreConfig := SetConfigPath(filepath.Join(dir, "config.json"))
	return func() {
		restoreState()
		restoreConfig()
		_ = os.RemoveAll(dir)
	}
}

// inTestBinary 报告当前进程是不是 `go test` 跑起来的测试程序：testing 会注册 test.* 这组参数。
func inTestBinary() bool {
	return flag.Lookup("test.v") != nil
}
