//go:build windows

package ui_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func computerHistoryMethods(t *testing.T, h *plugins.Host) []string {
	t.Helper()
	raw, err := h.ComputerInvoke("computer.history.list", json.RawMessage(`{"limit":300}`))
	if err != nil {
		t.Fatalf("读取 computer_use 操作记录失败: %v", err)
	}
	var entries []struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("操作记录响应非法: %v raw=%s", err, raw)
	}
	methods := make([]string, 0, len(entries))
	for _, e := range entries {
		methods = append(methods, e.Method)
	}
	return methods
}

// TestComputerUseConsoleWindowLivePreview 守住 computer_use 的独立操作界面：
// 窗口从插件托盘打开后轮询真实 computer_use.exe 的私有桌面状态/合成截图并画成位图；
// 关闭独立窗口后宿主发 window.close 让轮询停下，重开再次开始。
func TestComputerUseConsoleWindowLivePreview(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "computer_use.exe")
	cmd := exec.Command("go", "-C", "../../../plugins/computer_use", "build", "-o", exe, "./cmd/computer_use")
	cmd.Env = os.Environ()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建 computer_use 失败: %v\n%s", err, out)
	}
	a := baseApp(t)
	h := todoHost(t, a)
	h.UseComputerProcess(exe)
	t.Cleanup(h.StopComputerProcess)
	t.Cleanup(func() {
		_, _ = h.ComputerInvoke("computer.desktop.reset", json.RawMessage(`{}`))
	})

	v := ui.NewPluginWindow(a, "computer-use")
	v.SetPlugins(h)
	h.Publish(a)
	tt := mui.NewTester(v.Root, 1060, 720)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "computer_use 操作界面") {
		t.Fatalf("独立窗口应显示操作界面标题: %v", tt.Texts())
	}
	// 开窗前不轮询：独立窗口组件虽已在插件装载时 setup，但实时预览只在 open 后开始。
	waitUntil(t, tt, "预览已停止")

	if err := h.Open("computer-use"); err != nil {
		t.Fatalf("发送 open 事件失败: %v", err)
	}
	waitUntil(t, tt, "虚拟桌面 · virtual")
	waitUntil(t, tt, "私有虚拟桌面尚未启动应用")
	if !strings.Contains(strings.Join(tt.Texts(), " "), "后端与窗口") {
		t.Fatalf("操作台应显示后端状态卡: %v", tt.Texts())
	}

	// 在私有桌面启动一个真实 GUI 应用，下一拍预览应拿到合成 JPEG 并显示为位图。
	launch, _ := json.Marshal(map[string]any{"path": "notepad.exe", "waitMs": 8000})
	if raw, err := h.ComputerInvoke("computer.app.launch", launch); err != nil {
		t.Logf("当前环境无法启动 notepad.exe，只验证空桌面状态：%v", err)
	} else {
		var launched struct {
			WindowReady bool `json:"windowReady"`
		}
		_ = json.Unmarshal(raw, &launched)
		if !launched.WindowReady {
			t.Logf("记事本未出现可见窗口，只验证空桌面状态：%s", raw)
		} else {
			waitUntil(t, tt, "实时预览中")
			waitUntil(t, tt, "私有桌面合成截图")
			joined := strings.Join(tt.Texts(), " ")
			if strings.Contains(joined, "图片无法显示") {
				t.Fatalf("操作台内联预览位图解码失败: %v", tt.Texts())
			}
			if !strings.Contains(joined, "捕获窗口") {
				t.Fatalf("预览元数据缺少捕获窗口数: %v", tt.Texts())
			}
			if !strings.Contains(joined, "输出 ") || !strings.Contains(joined, "原区域 ") {
				t.Fatalf("预览元数据缺少聚焦裁剪后的尺寸: %v", tt.Texts())
			}
			shot(t, tt, "computer-use-console.png")
		}
	}
	// 轮询绝不能污染操作记录：真正的 app.launch 在，而状态/预览/列表读取都不记账。
	methods := computerHistoryMethods(t, h)
	if !strings.Contains(strings.Join(methods, ","), "app.launch") {
		t.Fatalf("真实启动操作应进入历史: %v", methods)
	}
	for _, m := range methods {
		switch m {
		case "history.list", "script.list", "desktop.status", "preview", "screenshot":
			t.Fatalf("操作界面轮询把只读观察写进了操作历史: %v", methods)
		}
	}

	// 关闭独立窗口：宿主通知 window.close，组件停止定时截图并释放最后一帧。
	h.NotifyWindowClosed("computer-use")
	waitUntil(t, tt, "预览已停止")
	if strings.Contains(strings.Join(tt.Texts(), " "), "实时预览中") {
		t.Fatalf("关窗后不应仍显示实时预览中: %v", tt.Texts())
	}
	// 越过一个轮询周期仍保持停止态：若定时器没被清掉并继续写状态，这里会被重新改成读取中/实时预览。
	time.Sleep(1700 * time.Millisecond)
	tt.Frame()
	if got := strings.Join(tt.Texts(), " "); !strings.Contains(got, "预览已停止") || strings.Contains(got, "实时预览中") {
		t.Fatalf("关窗后轮询定时器应停止: %v", got)
	}

	// 重开同一窗口：再次收到 open，轮询必须恢复（聚焦已有窗口不重复发 open 由宿主处理）。
	if err := h.Open("computer-use"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "虚拟桌面 · virtual")
	waitUntil(t, tt, "实时预览中")
	// 清理计时器，避免测试结束销毁运行时后还有待触发回调。
	h.NotifyWindowClosed("computer-use")
	tt.Frame()
}
