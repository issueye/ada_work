package ui

// 插件健康合并/空态/ sidecar 行的纯逻辑门禁(页面呈现另有
// plugin_list_test.go 的整页用例)。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/procplugin"
)

func TestMergePluginHealth(t *testing.T) {
	rows := []pluginRow{
		{ID: "fs-local", Source: SourceBot, Enabled: true},
		{ID: "todo-panel", Source: SourceDesktop, Enabled: true},
	}
	health := []app.PluginHealthInfo{
		{ID: "fs-local", State: "active", Reloads: 2},
		{ID: "broken-plugin", State: "failed", Error: "装配失败", Reloads: 1},
	}
	out := mergePluginHealth(rows, health, nil)
	if len(out) != 3 {
		t.Fatalf("健康里独有的失败插件应补一行: %+v", out)
	}
	if out[0].Health == nil || out[0].Health.Reloads != 2 {
		t.Fatalf("同 id 应挂健康: %+v", out[0])
	}
	if out[1].Health != nil {
		t.Fatalf("纯桌面插件不应有机器人健康: %+v", out[1])
	}
	added := out[2]
	if added.ID != "broken-plugin" || !added.Source.Has(SourceBot) || added.Health == nil ||
		added.Health.State != "failed" {
		t.Fatalf("补行不对: %+v", added)
	}
	if got := mergePluginHealth(rows, nil, nil); len(got) != 2 {
		t.Fatalf("空快照不应改行数: %+v", got)
	}
}

func TestResolveHealthPageState(t *testing.T) {
	cases := []struct {
		name                                string
		hasBot, noProcess, loading, hasData bool
		errText                             string
		want                                healthPageState
	}{
		{"无机器人", false, false, false, false, "", healthNoBot},
		{"没在跑", true, true, false, false, "", healthNoProcess},
		{"拉取失败", true, false, false, false, "连接断开", healthFailed},
		{"拉取中", true, false, true, false, "", healthLoading},
		{"有快照", true, false, false, true, "", healthReady},
		{"有快照但刷新失败仍画快照", true, false, false, true, "超时", healthReady},
	}
	for _, tc := range cases {
		if got := resolveHealthPageState(tc.hasBot, tc.noProcess, tc.loading, tc.errText, tc.hasData); got != tc.want {
			t.Fatalf("%s: 得到 %v,期望 %v", tc.name, got, tc.want)
		}
	}
}

func TestPluginHealthDetailLine(t *testing.T) {
	if pluginHealthDetailLine(nil) != "" {
		t.Fatal("无健康数据不应编造详情")
	}
	line := pluginHealthDetailLine(&app.PluginHealthInfo{
		State: "failed", Reloads: 3, Fibers: 2,
		Services: []string{"tools"}, Effects: 4, Error: "缺配置",
	})
	for _, want := range []string{"已失败", "重载 3 次", "实例 2 个", "服务 tools", "最近错误 缺配置"} {
		if !strings.Contains(line, want) {
			t.Fatalf("详情缺少 %q: %s", want, line)
		}
	}
}

func TestSidecarRowBackoff(t *testing.T) {
	row := sidecarRow("ada_index 索引", procplugin.ProcessStatus{
		State: "backoff", InBackoff: true, ConsecutiveCrashes: 2,
		RestartCount: 5, LastExitError: "exit status 1",
		BackoffUntil: time.Now().Add(30 * time.Second), DroppedEvents: 7,
	}, "覆盖率 98% · generation 12")
	if row.State != "退避中" || !row.Bad {
		t.Fatalf("退避行状态不对: %+v", row)
	}
	for _, want := range []string{"连续崩溃 2 次", "丢弃事件 7", "覆盖率 98% · generation 12"} {
		if !strings.Contains(row.Detail, want) {
			t.Fatalf("sidecar 详情缺少 %q: %s", want, row.Detail)
		}
	}
	idle := sidecarRow("computer_use", procplugin.ProcessStatus{State: "idle"}, "")
	if idle.State != "未启动" || idle.Bad || idle.Detail != "" {
		t.Fatalf("未启动行不对: %+v", idle)
	}
}
