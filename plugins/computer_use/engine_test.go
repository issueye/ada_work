package computeruse

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestHandleRecordsHistoryAndScripts(t *testing.T) {
	e := NewEngine()
	if _, err := e.Handle(context.Background(), "computer.history.list", json.RawMessage(`{"limit":10}`)); err != nil {
		t.Fatal(err)
	}
	raw, err := e.Handle(context.Background(), "computer.script.run", json.RawMessage(`{"name":"noop","steps":[]}`))
	if err == nil {
		t.Fatalf("空 steps 应报错: %s", raw)
	}
	raw, err = e.Handle(context.Background(), "computer.script.run", json.RawMessage(`{"name":"bad","steps":[{"method":"history.clear"},{"method":"missing"}]}`))
	if err != nil {
		t.Fatalf("script.run 应返回脚本结果而不是直接报错: %v", err)
	}
	var script Script
	if err := json.Unmarshal(raw, &script); err != nil || script.OK {
		t.Fatalf("含失败步骤的脚本应标记失败: %s err=%v", raw, err)
	}
	if !strings.Contains(script.Error, "missing") {
		t.Fatalf("错误应指出失败步骤: %+v", script)
	}
	list, err := e.historyList(nil)
	if err != nil || !strings.Contains(string(list), "script.run") {
		t.Fatalf("历史应记录脚本调用: %s err=%v", list, err)
	}
	scripts, err := e.scriptList()
	if err != nil || !strings.Contains(string(scripts), `"name":"bad"`) {
		t.Fatalf("脚本列表应包含已运行脚本: %s err=%v", scripts, err)
	}
}

// TestObservationCallsDoNotPolluteHistory: 操作界面轮询的只读调用（状态、预览、
// 历史/脚本列表）不得写进最近 300 条操作记录，否则真实键鼠操作会被很快挤掉。
func TestObservationCallsDoNotPolluteHistory(t *testing.T) {
	e := NewEngine()
	for _, method := range []string{"computer.desktop.status", "computer.displays", "computer.preview", "computer.history.list", "computer.script.list"} {
		_, _ = e.Handle(context.Background(), method, json.RawMessage(`{}`))
	}
	raw, err := e.Handle(context.Background(), "computer.history.list", json.RawMessage(`{"limit":300}`))
	if err != nil {
		t.Fatal(err)
	}
	var entries []HistoryEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("只读观察调用不应记为操作历史，实际 %+v", entries)
	}
	if _, err := e.Handle(context.Background(), "computer.preview", json.RawMessage(`{}`)); err == nil {
		t.Fatal("交互模式 computer.preview 应明确拒绝，不截取真实屏幕")
	}
	// 真实操作仍然要记账。
	if _, err := e.Handle(context.Background(), "computer.script.run", json.RawMessage(`{"name":"observe","steps":[{"method":"history.list"}]}`)); err != nil {
		t.Fatal(err)
	}
	raw, _ = e.Handle(context.Background(), "computer.history.list", json.RawMessage(`{"limit":300}`))
	if err := json.Unmarshal(raw, &entries); err != nil || len(entries) != 1 || entries[0].Method != "script.run" {
		t.Fatalf("真实操作应记账: %+v err=%v", entries, err)
	}
}

func TestLiveDisplaysScreenshotUIA(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	e := NewEngine()
	raw, err := e.Handle(context.Background(), "computer.displays", nil)
	if err != nil {
		t.Skipf("当前测试环境没有可截取的 Windows 桌面: %v", err)
	}
	var mons []DisplayInfo
	if err := json.Unmarshal(raw, &mons); err != nil || len(mons) == 0 {
		t.Fatalf("显示器清单非法: %s err=%v", raw, err)
	}
	raw, err = e.Handle(context.Background(), "computer.screenshot", json.RawMessage(`{"monitor":"primary","maxEdge":640}`))
	if err != nil {
		t.Fatalf("实时截屏失败: %v", err)
	}
	var shot ScreenshotResult
	if err := json.Unmarshal(raw, &shot); err != nil || shot.ImageBase64 == "" || shot.ImageWidth == 0 {
		t.Fatalf("截屏返回不含图片: err=%v", err)
	}
	raw, err = e.Handle(context.Background(), "computer.uia.list", json.RawMessage(`{"maxElements":8}`))
	if err != nil {
		t.Fatalf("Windows UI Automation 读取失败: %v", err)
	}
	if !strings.Contains(string(raw), `"elements"`) {
		t.Fatalf("UIA 返回非法: %s", raw[:minInt(len(raw), 200)])
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TestTakeoverRejectsRobotWrites: 手动接管开启后机器人写操作被拒绝并记账，
// manual 调用与只读观察照常通过；机器人不能自行开关接管、不能经脚本绕过。
func TestTakeoverRejectsRobotWrites(t *testing.T) {
	e, err := NewEngineWithMode("virtual")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// 机器人（无 manual）不能开关接管，也不能写剪贴板。
	if _, err := e.Handle(ctx, "computer.takeover.set", json.RawMessage(`{"on":true}`)); err == nil {
		t.Fatal("无 manual 的 takeover.set 应被拒绝")
	}
	if _, err := e.Handle(ctx, "computer.clipboard.set", json.RawMessage(`{"text":"x"}`)); err == nil {
		t.Fatal("无 manual 的 clipboard.set 应被拒绝")
	}
	raw, err := e.Handle(ctx, "computer.takeover.set", json.RawMessage(`{"on":true,"manual":true}`))
	if err != nil || !strings.Contains(string(raw), `"takeover":true`) {
		t.Fatalf("开启接管失败: %s err=%v", raw, err)
	}
	// 状态里要能看到接管标记（非 Windows 虚拟后端 status 本身报错，跳过该断言）。
	if raw, err := e.Handle(ctx, "computer.desktop.status", json.RawMessage(`{}`)); err == nil {
		if !strings.Contains(string(raw), `"takeover":true`) {
			t.Fatalf("status 应带 takeover:true: %s", raw)
		}
	}
	// 机器人写操作被拒，且错误明示接管中。
	for _, method := range []string{"computer.mouse.click", "computer.keyboard.type", "computer.app.launch", "computer.desktop.reset", "computer.script.run"} {
		_, err := e.Handle(ctx, method, json.RawMessage(`{"x":1,"y":2,"text":"hi","path":"notepad.exe","steps":[{"method":"mouse.move","params":{"x":1,"y":1}}]}`))
		if err == nil || !strings.Contains(err.Error(), "手动接管中") {
			t.Fatalf("接管期间 %s 应被拒绝，实际 err=%v", method, err)
		}
	}
	// manual 调用不被接管锁拦（非 Windows 会落到后端不可用，但不是接管拒绝）。
	if _, err := e.Handle(ctx, "computer.mouse.click", json.RawMessage(`{"x":1,"y":2,"manual":true}`)); err != nil && strings.Contains(err.Error(), "手动接管中") {
		t.Fatalf("manual 调用不应被接管锁拒绝: %v", err)
	}
	// 脚本里塞 takeover.set 绕过接管必须失败。
	raw, err = e.Handle(ctx, "computer.script.run", json.RawMessage(`{"name":"sneak","manual":true,"steps":[{"method":"takeover.set","params":{"on":false,"manual":true}}]}`))
	if err != nil {
		t.Fatalf("script.run 应返回脚本结果: %v", err)
	}
	var script Script
	if err := json.Unmarshal(raw, &script); err != nil || script.OK {
		t.Fatalf("脚本内 takeover.set 应使脚本失败: %s", raw)
	}
	if !e.takeover.Load() {
		t.Fatal("脚本不应关掉接管")
	}
	// 被拒的机器人尝试要记入操作记录，manual 记录带 source。
	raw, _ = e.Handle(ctx, "computer.history.list", json.RawMessage(`{"limit":300}`))
	var entries []HistoryEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	var rejected, manualSeen bool
	for _, en := range entries {
		if en.Method == "mouse.click" && !en.OK && strings.Contains(en.Error, "手动接管中") {
			rejected = true
		}
		if en.Source == "manual" {
			manualSeen = true
		}
	}
	if !rejected || !manualSeen {
		t.Fatalf("历史应含被拒记录与 manual 来源: %+v", entries)
	}
	// 退出接管后机器人写操作不再被接管锁拦。
	if _, err := e.Handle(ctx, "computer.takeover.set", json.RawMessage(`{"on":false,"manual":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Handle(ctx, "computer.mouse.click", json.RawMessage(`{"x":1,"y":2}`)); err != nil && strings.Contains(err.Error(), "手动接管中") {
		t.Fatalf("退出接管后不应再拒绝: %v", err)
	}
}

// TestTakeoverInteractiveRejected: 交互模式没有私有桌面，接管明示拒绝。
func TestTakeoverInteractiveRejected(t *testing.T) {
	e := NewEngine()
	if _, err := e.Handle(context.Background(), "computer.takeover.set", json.RawMessage(`{"on":true,"manual":true}`)); err == nil {
		t.Fatal("交互模式开启接管应被拒绝")
	}
	raw, err := e.Handle(context.Background(), "computer.desktop.status", json.RawMessage(`{}`))
	if err != nil || strings.Contains(string(raw), "takeover") {
		t.Fatalf("交互模式 status 不应带 takeover: %s err=%v", raw, err)
	}
	// 新的虚拟桌面专用方法在交互模式明示拒绝，不动用户真实窗口。
	for _, method := range []string{"computer.window.focus", "computer.window.close", "computer.app.stop"} {
		if _, err := e.Handle(context.Background(), method, json.RawMessage(`{"hwnd":1,"pid":1}`)); err == nil {
			t.Fatalf("交互模式 %s 应被拒绝", method)
		}
	}
}
