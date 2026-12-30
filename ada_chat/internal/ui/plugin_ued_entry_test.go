package ui_test

// 插件页 UED 批4 入口语义回归:列表直达、Esc 返回、列表搜索。

import (
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"
)

// 插件列表行内「打开」直达整页,不止抽屉一条入口;Esc 返回对话。
func TestPluginListDirectOpenAndEscBack(t *testing.T) {
	_, tt := trayApp(t)
	openPluginTray(t, tt)
	if err := tt.Click("插件列表"); err != nil {
		t.Fatalf("点插件列表失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "搜索插件")
	if err := tt.Focus("搜索插件"); err != nil {
		t.Fatalf("聚焦搜索框失败: %v", err)
	}
	tt.Type("schedule-helper")
	tt.Frame()
	if err := tt.Click("打开插件 定时任务"); err != nil {
		t.Fatalf("列表行内打开定时任务失败: %v\n文本: %v", err, tt.Texts())
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "返回对话")
	if tt.HasText("插件列表") && tt.HasText("搜索插件") {
		t.Fatalf("直达后不应停在插件列表: %v", tt.Texts())
	}
	// Esc 返回对话:整页关闭,发送区回来。
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !hasSendButton(tt) {
		t.Fatalf("Esc 后应返回对话: %v", tt.Texts())
	}
}

// 列表搜索按 id/名称过滤,搜不到时明示空态。
func TestPluginListSearch(t *testing.T) {
	_, tt := trayApp(t)
	openPluginTray(t, tt)
	if err := tt.Click("插件列表"); err != nil {
		t.Fatalf("点插件列表失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "搜索插件")
	if err := tt.Focus("搜索插件"); err != nil {
		t.Fatalf("聚焦搜索框失败: %v", err)
	}
	tt.Type("mcp-client")
	tt.Frame()
	if !tt.HasText("#mcp-client") {
		t.Fatalf("搜索后应保留 mcp-client 行: %v", tt.Texts())
	}
	if tt.HasText("#schedule-helper") {
		t.Fatalf("搜索后不应保留 schedule-helper 行: %v", tt.Texts())
	}
}
