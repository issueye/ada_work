package main

// sidecar 注册表门禁:登记完整且自洽,processes 列表与停止由表驱动
// (加一条登记就多一行、能停,不改 processes.go)。

import (
	"strings"
	"testing"

	"ada_chat/internal/plugins"
)

// TestSidecarSpecsComplete 守住现行三条登记的形状:顺序、id、扩展名、
// exe 定位字段与进程管理文案。
func TestSidecarSpecsComplete(t *testing.T) {
	if len(sidecarSpecs) != 3 {
		t.Fatalf("sidecar 登记数 = %d, want 3", len(sidecarSpecs))
	}
	want := []struct{ id, name, detail, ext, env, base, src string }{
		{"pty-worker", "PTY 服务进程 · ada_pty", "独立进程 · stdin/stdout control-rpc · host.pty.*", "host.pty", "ADA_PTY_EXE", "ada_pty", "ada_kako"},
		{"computer-worker", "computer_use 服务进程", "独立进程 · procplugin · host.computer.*", "host.computer", "ADA_COMPUTER_USE_EXE", "computer_use", "computer_use"},
		{"index-worker", "ada_index 索引进程", "独立进程 · procplugin · index", "index", "ADA_INDEX_EXE", "ada_index", "ada_index"},
	}
	seen := map[string]bool{}
	for i, w := range want {
		s := sidecarSpecs[i]
		if s.ID != w.id || s.Kind != w.id || s.Name != w.name || s.Detail != w.detail ||
			s.Extension != w.ext || s.EnvKey != w.env || s.Base != w.base || s.SrcDir != w.src {
			t.Fatalf("登记[%d] = %+v, want id=%s name=%s ext=%s", i, s, w.id, w.name, w.ext)
		}
		if seen[s.ID] {
			t.Fatalf("sidecar id 重复: %s", s.ID)
		}
		seen[s.ID] = true
		if !strings.Contains(s.Detail, s.Extension) {
			t.Fatalf("登记 %s 的 Detail 应含扩展名 %s: %s", s.ID, s.Extension, s.Detail)
		}
		if s.Use == nil || s.Status == nil || s.Stop == nil || s.NotReady == "" {
			t.Fatalf("登记 %s 缺 Use/Status/Stop/NotReady", s.ID)
		}
	}
	// exe 定位走登记的 env 键。
	t.Setenv("ADA_PTY_EXE", "/opt/ada_pty-custom")
	if got := sidecarSpecs[0].executable(); got != "/opt/ada_pty-custom" {
		t.Fatalf("executable() = %q, want env 覆盖值", got)
	}
	t.Setenv("ADA_INDEX_EXE", "/opt/ada_index-custom")
	if got := sidecarSpecs[2].executable(); got != "/opt/ada_index-custom" {
		t.Fatalf("ada_index executable() = %q, want env 覆盖值", got)
	}
	// ada_index 行的 Detail 是动态的:进程未起时明示未启动与模型状态,
	// 不为看状态强行拉起。
	if sidecarSpecs[2].DetailFunc == nil {
		t.Fatal("ada_index 登记应有 DetailFunc")
	}
	host := &plugins.Host{}
	sidecarSpecs[2].Use(host, "/nonexistent/ada_index")
	row := sidecarSpecs[2].processRow(host)
	if row.State != "未启动" || !strings.Contains(row.Detail, "未启动") ||
		!strings.Contains(row.Detail, "index") || row.Stoppable {
		t.Fatalf("ada_index 未启动行不对: %+v", row)
	}
}

// TestSidecarRegistryDrivesProcesses 用假登记验证列表/停止完全由表
// 驱动:行顺序与状态来自登记,子会话行只在运行中出现,停止按 id 分发。
func TestSidecarRegistryDrivesProcesses(t *testing.T) {
	stopped := map[string]bool{}
	specs := []sidecarSpec{
		{
			ID: "alpha-worker", Kind: "alpha-worker", Name: "Alpha", Detail: "d1",
			NotReady: "Alpha 未就绪",
			Status:   func(h *plugins.Host) (int, bool) { return 111, true },
			Stop:     func(h *plugins.Host) { stopped["alpha"] = true },
			Sessions: func(h *plugins.Host) []plugins.ProcessInfo {
				return []plugins.ProcessInfo{{ID: "pty:1", Kind: "pty-shell", Name: "PTY 终端 #1"}}
			},
		},
		{
			ID: "beta-worker", Kind: "beta-worker", Name: "Beta", Detail: "d2",
			NotReady: "Beta 未就绪",
			Status:   func(h *plugins.Host) (int, bool) { return 0, false },
			Stop:     func(h *plugins.Host) { stopped["beta"] = true },
			Sessions: func(h *plugins.Host) []plugins.ProcessInfo {
				return []plugins.ProcessInfo{{ID: "pty:2", Kind: "pty-shell", Name: "不应出现"}}
			},
		},
	}
	h := &plugins.Host{}
	rows := listManagedProcessesWithSpecs(nil, h, specs)
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	wantIDs := []string{"self", "alpha-worker", "beta-worker", "pty:1"}
	if strings.Join(ids, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("列表 id 顺序 = %v, want %v", ids, wantIDs)
	}
	if rows[1].State != "运行中" || !rows[1].Stoppable || rows[1].PID != 111 {
		t.Fatalf("运行中行不对: %+v", rows[1])
	}
	if rows[2].State != "未启动" || rows[2].Stoppable {
		t.Fatalf("未启动行不对: %+v", rows[2])
	}
	// 宿主未就绪时不列 sidecar 行(既有口径)。
	if rows := listManagedProcessesWithSpecs(nil, nil, specs); len(rows) != 1 {
		t.Fatalf("宿主 nil 时应只有 self 行,实际 %v", rows)
	}
	// 停止按登记分发;未知 id 与宿主未就绪报错口径不变。
	if err := stopManagedProcessWithSpecs(nil, h, specs, "beta-worker"); err != nil || !stopped["beta"] {
		t.Fatalf("停 beta: err=%v stopped=%v", err, stopped)
	}
	if err := stopManagedProcessWithSpecs(nil, nil, specs, "alpha-worker"); err == nil || err.Error() != "Alpha 未就绪" {
		t.Fatalf("宿主 nil 停 alpha 应报登记的 NotReady,实际 %v", err)
	}
	if err := stopManagedProcessWithSpecs(nil, h, specs, "nope"); err == nil {
		t.Fatal("未知 id 应报错")
	}
	if err := stopManagedProcessWithSpecs(nil, h, specs, "self"); err == nil {
		t.Fatal("self 不可停")
	}
}
