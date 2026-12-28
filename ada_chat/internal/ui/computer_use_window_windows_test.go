//go:build windows

package ui_test

import (
	"encoding/json"
	mygoui "github.com/egoist/mygo/ui"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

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

func computerPreviewFrames(t *testing.T, h *plugins.Host) uint64 {
	t.Helper()
	raw, err := h.ComputerInvoke("computer.desktop.status", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("读取 computer_use 预览帧计数失败: %v", err)
	}
	var st struct {
		PreviewFrames uint64 `json:"previewFrames"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("desktop.status 响应非法: %v raw=%s", err, raw)
	}
	return st.PreviewFrames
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
	tt := hostui.NewTester(v.Root(), 1060, 720)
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

	// 在私有桌面启动一个真实 GUI 应用，下一拍预览应拿到无损 PNG 并显示为位图。
	// maximize 让活动窗口覆盖整块屏幕，顺带压测 2560×1440 级整屏无损 PNG 的 200ms 节拍。
	launch, _ := json.Marshal(map[string]any{"path": "notepad.exe", "waitMs": 8000, "maximize": true})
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
			waitUntil(t, tt, "私有桌面无损 PNG 合成")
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
			if !strings.Contains(joined, "目标每 200ms 刷新") {
				t.Fatalf("预览元数据应显示 200ms 目标节拍: %v", tt.Texts())
			}
			// 清晰度：2560 上限 + 无损 PNG。源区域长边超过旧 720 上限时，输出必须
			// 真的高于 720（而不是换了元数据仍按 720 编码），且不超过新的 2560 上限。
			dim := regexp.MustCompile(`输出 (\d+)×(\d+) · 原区域 (\d+)×(\d+)`).FindStringSubmatch(joined)
			if len(dim) != 5 {
				t.Fatalf("预览元数据缺少输出/原区域尺寸: %v", tt.Texts())
			}
			outW, _ := strconv.Atoi(dim[1])
			outH, _ := strconv.Atoi(dim[2])
			srcW, _ := strconv.Atoi(dim[3])
			srcH, _ := strconv.Atoi(dim[4])
			longOut := outW
			if outH > longOut {
				longOut = outH
			}
			longSrc := srcW
			if srcH > longSrc {
				longSrc = srcH
			}
			if longSrc > 720 && longOut <= 720 {
				t.Fatalf("高清预览仍被缩到旧上限: out=%dx%d src=%dx%d", outW, outH, srcW, srcH)
			}
			if longOut > 2560 {
				t.Fatalf("预览输出超过 maxEdge=2560: out=%dx%d", outW, outH)
			}
			t.Logf("预览尺寸: 输出 %dx%d / 原区域 %dx%d（无损 PNG）", outW, outH, srcW, srcH)
			// 200ms 目标节拍：在真实渲染（每次新帧都要解码 PNG）的情况下统计 2.2 秒内
			// 后端成功返回的预览帧数，应远高于旧 1200ms 节拍的约 2 帧。
			beforeFrames := computerPreviewFrames(t, h)
			start := time.Now()
			for time.Since(start) < 2200*time.Millisecond {
				tt.Advance(20 * time.Millisecond)
				tt.Frame()
				time.Sleep(5 * time.Millisecond)
			}
			elapsed := time.Since(start)
			frames := computerPreviewFrames(t, h) - beforeFrames
			t.Logf("高清预览实测: %d 帧 / %.2fs (%.1f fps，目标 200ms/帧=5fps)", frames, elapsed.Seconds(), float64(frames)/elapsed.Seconds())
			if frames < 7 {
				t.Fatalf("200ms 节拍下 2.2s 仅返回 %d 帧，刷新过慢（应接近 5fps）", frames)
			}
			if strings.Contains(strings.Join(tt.Texts(), " "), "图片无法显示") {
				t.Fatalf("高清预览位图解码失败: %v", tt.Texts())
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
		case "history.list", "script.list", "desktop.status", "displays", "preview", "screenshot":
			t.Fatalf("操作界面轮询把只读观察写进了操作历史: %v", methods)
		}
	}

	// 操作记录筛选：不存在的关键词给出明确空态；清空记录先确认、取消不改历史。
	var search mygoui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == mygoui.RoleTextField && strings.Contains(a.Placeholder, "搜索方法") {
			search = a
			break
		}
	}
	if search.Bounds.W == 0 {
		t.Fatalf("操作记录应提供搜索框: %+v", tt.AccessAll())
	}
	tt.ClickAt(search.Bounds.X+search.Bounds.W/2, search.Bounds.Y+search.Bounds.H/2)
	tt.Type("no-such-computer-method")
	waitUntil(t, tt, "没有符合条件的操作记录。")
	if err := tt.Click("清空记录"); err != nil {
		t.Fatalf("点击清空记录失败: %v", err)
	}
	waitUntil(t, tt, "清空操作记录")
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消清空确认失败: %v", err)
	}
	waitUntil(t, tt, "没有符合条件的操作记录。")
	if got := computerHistoryMethods(t, h); len(got) == 0 {
		t.Fatal("取消清空确认不应清掉操作记录")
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
