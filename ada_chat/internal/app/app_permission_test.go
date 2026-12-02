package app

import (
	"path/filepath"
	"testing"
)

// TestEffectivePermission 守住默认与兼容:空值/未知值按工作区修改,合法档位原样返回。
func TestEffectivePermission(t *testing.T) {
	for _, p := range []string{PermissionReadOnly, PermissionWorkspace, PermissionFull} {
		if !ValidPermission(p) {
			t.Fatalf("%q 应是合法档位", p)
		}
		if got := EffectivePermission(p); got != p {
			t.Fatalf("合法档位被改写了: %q → %q", p, got)
		}
	}
	for _, p := range []string{"", "readonly", "danger"} {
		if got := EffectivePermission(p); got != PermissionWorkspace {
			t.Fatalf("空值/未知值 %q 应回落到工作区修改,实际 %q", p, got)
		}
	}
}

// TestInstanceKeySeparatesPermissions 守住进程共享判据:同目录但权限不同必须各起一个进程,
// 否则后加入的机器人会沿用前一个的权限。
func TestInstanceKeySeparatesPermissions(t *testing.T) {
	dir := t.TempDir()
	ro := &Bot{Workspace: dir, Permission: PermissionReadOnly}
	ws := &Bot{Workspace: dir, Permission: PermissionWorkspace}
	full := &Bot{Workspace: dir, Permission: PermissionFull}
	empty := &Bot{Workspace: dir}

	if InstanceKey(ro) == InstanceKey(ws) || InstanceKey(ws) == InstanceKey(full) {
		t.Fatalf("不同权限必须分实例")
	}
	if InstanceKey(empty) != InstanceKey(ws) {
		t.Fatalf("空权限等同于工作区修改,应与它共享实例")
	}
}

// TestBotPermissionPersists 权限进 state.json;没选时 AddBot 落成工作区修改。
func TestBotPermissionPersists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)

	app := New()
	bot, err := app.AddBot(Bot{Name: "只读机器人", Workspace: dir, Permission: PermissionReadOnly})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	if bot.Permission != PermissionReadOnly {
		t.Fatalf("权限没有写到机器人: %q", bot.Permission)
	}
	if _, err := app.AddBot(Bot{Name: "默认机器人", Workspace: dir}); err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}

	restored := New()
	if len(restored.Bots) != 2 {
		t.Fatalf("应恢复 2 个机器人,实际 %d", len(restored.Bots))
	}
	if got := restored.Bots[0].Permission; got != PermissionWorkspace {
		t.Fatalf("没选权限的机器人应落成工作区修改,实际 %q", got)
	}
	if got := restored.Bots[1].Permission; got != PermissionReadOnly {
		t.Fatalf("重启后权限丢失: %q", got)
	}
}
