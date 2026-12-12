package bot

// 启动参数与审批选项的纯逻辑测试;事件载荷映射见 update_map_test.go。

import (
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
)

func TestRPCArgs(t *testing.T) {
	s := &Supervisor{app: &app.App{Prefs: app.Prefs{AgentPreset: `C:\preset.json`}}}
	got := s.rpcArgs()
	if len(got) != 3 || got[0] != "rpc" || got[1] != "--preset" || got[2] != `C:\preset.json` {
		t.Fatalf("默认启动参数不符: %+v", got)
	}

	s.args = []string{"rpc", "--preset", "custom.json"}
	got = s.rpcArgs()
	if len(got) != 3 || got[2] != "custom.json" {
		t.Fatalf("ADA_BOT_RUNTIME_ARGS 应覆盖默认参数: %+v", got)
	}

	s.args = nil
	s.app.Prefs.AgentPreset = ""
	if got := s.rpcArgs(); got != nil {
		t.Fatalf("没有 preset/args 时应返回 nil: %+v", got)
	}
}

func TestPermissionOption(t *testing.T) {
	options := []control.PermissionOption{
		{ID: "allow_once", Kind: control.OptionAllowOnce},
		{ID: "reject_once", Kind: control.OptionRejectOnce},
	}
	if got := permissionOption(options, true); got != "allow_once" {
		t.Fatalf("放行选项不符: %q", got)
	}
	if got := permissionOption(options, false); got != "reject_once" {
		t.Fatalf("拒绝选项不符: %q", got)
	}
	if got := permissionOption([]control.PermissionOption{{ID: "allow_once", Kind: "allow"}}, false); got != "" {
		t.Fatalf("没有拒绝项时应返回空: %q", got)
	}
}
