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
