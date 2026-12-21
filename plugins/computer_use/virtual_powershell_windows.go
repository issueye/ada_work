//go:build windows

package computeruse

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// vRunPowerShellOnDesktop 在私有 Desktop 上运行一次隐藏窗口的 Windows
// PowerShell 助手并收集 stdout/stderr。UIAutomationClient 只能看见调用线程所在
// 桌面的窗口：在默认桌面 FromHandle 私有 HWND 会得到 ElementNotAvailable，
// 所以助手进程必须真正启动在私有桌面上。
func vRunPowerShellOnDesktop(desktop string, job windows.Handle, script string, timeout time.Duration) ([]byte, []byte, uint32, error) {
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		systemRoot = `C:\Windows`
	}
	app := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(app); err != nil {
		found, lookErr := exec.LookPath("powershell.exe")
		if lookErr != nil {
			return nil, nil, 0, fmt.Errorf("找不到 Windows PowerShell: %w", lookErr)
		}
		app = found
	}
	encoded := base64.StdEncoding.EncodeToString(utf16Bytes(script))
	commandLine := windows.ComposeCommandLine([]string{app, "-NoProfile", "-NonInteractive", "-STA",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", encoded})
	cmdUTF16, err := windows.UTF16FromString(commandLine)
	if err != nil {
		return nil, nil, 0, err
	}
	appPtr, err := windows.UTF16PtrFromString(app)
	if err != nil {
		return nil, nil, 0, err
	}
	deskPtr, err := windows.UTF16PtrFromString(desktop)
	if err != nil {
		return nil, nil, 0, err
	}
	var outR, outW, errR, errW windows.Handle
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		return nil, nil, 0, fmt.Errorf("创建 UIA stdout 管道失败: %w", err)
	}
	if err := windows.CreatePipe(&errR, &errW, nil, 0); err != nil {
		_ = windows.CloseHandle(outR)
		_ = windows.CloseHandle(outW)
		return nil, nil, 0, fmt.Errorf("创建 UIA stderr 管道失败: %w", err)
	}
	// CreatePipe 返回可继承句柄；只让写端被子进程继承，读端必须留在父进程。
	_ = windows.SetHandleInformation(outR, windows.HANDLE_FLAG_INHERIT, 0)
	_ = windows.SetHandleInformation(errR, windows.HANDLE_FLAG_INHERIT, 0)
	_ = windows.SetHandleInformation(outW, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT)
	_ = windows.SetHandleInformation(errW, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT)
	closeHandles := func() {
		for _, h := range []windows.Handle{outR, outW, errR, errW} {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
		}
	}
	si := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Desktop: deskPtr,
		Flags: windows.STARTF_USESTDHANDLES, StdOutput: outW, StdErr: errW}
	flags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(appPtr, &cmdUTF16[0], nil, nil, true, flags, nil, nil, &si, &pi); err != nil {
		closeHandles()
		return nil, nil, 0, fmt.Errorf("在私有桌面启动 UIA 助手失败: %w", err)
	}
	// 父进程关闭写端后，子进程退出即可让读端收到 EOF。
	_ = windows.CloseHandle(outW)
	_ = windows.CloseHandle(errW)
	outW, errW = 0, 0
	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		_ = windows.CloseHandle(outR)
		_ = windows.CloseHandle(errR)
		return nil, nil, 0, fmt.Errorf("UIA 助手加入虚拟桌面作业失败: %w", err)
	}
	outFile := os.NewFile(uintptr(outR), "vdesk-uia-stdout")
	errFile := os.NewFile(uintptr(errR), "vdesk-uia-stderr")
	outCh := make(chan []byte, 1)
	errCh := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(outFile)
		outCh <- b
	}()
	go func() {
		b, _ := io.ReadAll(errFile)
		errCh <- b
	}()
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		_ = outFile.Close()
		_ = errFile.Close()
		return nil, nil, 0, fmt.Errorf("恢复 UIA 助手线程失败: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)
	pi.Thread = 0
	waitMs := uint32(timeout / time.Millisecond)
	event, err := windows.WaitForSingleObject(pi.Process, waitMs)
	timedOut := false
	if err == nil && event == uint32(windows.WAIT_TIMEOUT) {
		timedOut = true
		_ = windows.TerminateProcess(pi.Process, 1)
		_, _ = windows.WaitForSingleObject(pi.Process, 2000)
	}
	var code uint32
	if err == nil {
		err = windows.GetExitCodeProcess(pi.Process, &code)
	}
	_ = windows.CloseHandle(pi.Process)
	readResult := func(ch <-chan []byte, f *os.File) []byte {
		select {
		case b := <-ch:
			_ = f.Close()
			return b
		case <-time.After(2 * time.Second):
			// 极少数子进程可能留下继承的管道写端；关闭读端让读取协程返回。
			_ = f.Close()
			return <-ch
		}
	}
	stdout := readResult(outCh, outFile)
	stderr := readResult(errCh, errFile)
	if timedOut {
		return stdout, stderr, code, fmt.Errorf("读取超时（%s）", timeout)
	}
	if err != nil {
		return stdout, stderr, code, err
	}
	return stdout, stderr, code, nil
}

func (v *virtualDesktop) uiaList(params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		MaxElements int `json:"maxElements"`
	}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("uia.list 参数非法: %w", err)
		}
	}
	if in.MaxElements <= 0 {
		in.MaxElements = 80
	}
	if in.MaxElements > 300 {
		in.MaxElements = 300
	}
	script := strings.Replace(uiaScript, "__MAX__", strconv.Itoa(in.MaxElements), 1)
	v.opMu.Lock()
	defer v.opMu.Unlock()
	if v.desk == 0 {
		return nil, fmt.Errorf("虚拟桌面尚未创建，请先调用 computer_app_launch 在私有桌面启动应用")
	}
	stdout, stderr, code, err := vRunPowerShellOnDesktop(v.name, v.job, script, 25*time.Second)
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = err.Error()
		} else {
			msg = err.Error() + ": " + msg
		}
		return nil, fmt.Errorf("Windows UI Automation 读取失败: %s", msg)
	}
	if code != 0 {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = fmt.Sprintf("PowerShell exit code %d", code)
		}
		return nil, fmt.Errorf("Windows UI Automation 读取失败: %s", msg)
	}
	raw := bytesTrimBOM(stdout)
	if len(raw) == 0 {
		return nil, fmt.Errorf("Windows UI Automation 没有返回元素")
	}
	var check map[string]json.RawMessage
	if err := json.Unmarshal(raw, &check); err != nil {
		return nil, fmt.Errorf("Windows UI Automation 响应非 JSON: %w", err)
	}
	return json.RawMessage(raw), nil
}

func bytesTrimBOM(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\r' || b[0] == '\n' || b[0] == '\t') {
		b = b[1:]
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\r' || b[len(b)-1] == '\n' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	return b
}
