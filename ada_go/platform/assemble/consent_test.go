package assemble_test

// consent 持久化(批 G2)测试:pending 落盘、桌面同意后再次
// 激活续跑、拒绝持久化且同面不重复请求、权限不变/缩小免问、
// 扩大重新 pending、启动 gate 防重启绕过、记录损坏 fail-closed。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// desktopDecide 模拟桌面行内确认:按 G3 契约改记录文件。
func desktopDecide(t *testing.T, path, id, status string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Version int              `json:"version"`
		Records []map[string]any `json:"records"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range f.Records {
		if r["pluginId"] == id {
			found = true
			r["status"] = status
			r["decidedAt"] = "2026-12-25T17:00:00+08:00"
			r["decidedBy"] = "desktop"
			if status == assemble.ConsentStatusApproved {
				r["approvedSurface"] = r["surface"]
				delete(r, "expansion")
			}
		}
	}
	if !found {
		t.Fatalf("记录里没有插件 %s: %s", id, raw)
	}
	out, err := json.MarshalIndent(map[string]any{"version": f.Version, "records": f.Records}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// 1. 三路:pending 落盘不装配 → 同意后再次激活装配 → 权限
// 不变免问、缩小免问、扩大重新 pending 且旧版继续运行。
func TestConsentPendingApproveExpand(t *testing.T) {
	app := newApp(t)
	layer := filepath.Join(t.TempDir(), "plugins")
	consentPath := filepath.Join(t.TempDir(), "data", "plugin-consent.json")
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs:    []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
		Consent: assemble.NewConsentStore(consentPath),
	})
	if err != nil {
		t.Fatal(err)
	}
	manifest := func(version string, hostMethods []string) map[string]any {
		return map[string]any{
			"id": "full", "version": version, "kind": "ts", "entry": "plugin.ts",
			"provide": []string{"full-svc"}, "host": []string{"host"},
			"hostMethods": hostMethods,
		}
	}
	dir := writeManifest(t, filepath.Join(layer, "full"), manifest("0.1.0", []string{"bus.publish"}))

	res, err := act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusPendingConsent {
		t.Fatalf("应 pending_consent: %+v err=%v", res, err)
	}
	if res.ConsentPath != consentPath || len(res.Expansion) == 0 {
		t.Fatalf("应带记录路径与扩大明细: %+v", res)
	}
	if got := svcValue(t, app, "full-svc"); got != "" {
		t.Fatalf("未同意不得装配,实际 %q", got)
	}
	raw, err := os.ReadFile(consentPath)
	if err != nil || !strings.Contains(string(raw), `"status": "pending"`) ||
		!strings.Contains(string(raw), "bus.publish") {
		t.Fatalf("pending 记录应落盘: %v %s", err, raw)
	}

	// 桌面同意 → 再次激活完成装配。
	desktopDecide(t, consentPath, "full", assemble.ConsentStatusApproved)
	res, err = act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusActivated {
		t.Fatalf("同意后应装配: %+v err=%v", res, err)
	}
	if got := svcValue(t, app, "full-svc"); got != "full@0.1.0" {
		t.Fatalf("服务应可见,实际 %q", got)
	}

	// 权限不变改版:免问直接热重载。
	writeManifest(t, dir, manifest("0.2.0", []string{"bus.publish"}))
	res, err = act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusReloaded {
		t.Fatalf("权限不变应免问重载: %+v err=%v", res, err)
	}

	// 扩大 hostMethods:重新 pending,旧版继续运行。
	writeManifest(t, dir, manifest("0.3.0", []string{"bus.publish", "bot.list"}))
	res, err = act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusPendingConsent {
		t.Fatalf("扩大应重新 pending: %+v err=%v", res, err)
	}
	if got := svcValue(t, app, "full-svc"); got != "full@0.2.0" {
		t.Fatalf("pending 时旧版应继续运行,实际 %q", got)
	}
	// 同意扩大后装配新版。
	desktopDecide(t, consentPath, "full", assemble.ConsentStatusApproved)
	res, err = act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusReloaded {
		t.Fatalf("同意扩大后应重载: %+v err=%v", res, err)
	}
	if got := svcValue(t, app, "full-svc"); got != "full@0.3.0" {
		t.Fatalf("服务应是新版,实际 %q", got)
	}
}

// 2. 拒绝持久化:同面再请求直接 rejected;权限面变化后可
// 重新 pending。
func TestConsentRejectedPersisted(t *testing.T) {
	app := newApp(t)
	layer := filepath.Join(t.TempDir(), "plugins")
	consentPath := filepath.Join(t.TempDir(), "plugin-consent.json")
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs:    []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
		Consent: assemble.NewConsentStore(consentPath),
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := writeManifest(t, filepath.Join(layer, "full"), map[string]any{
		"id": "full", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"full-svc"}, "host": []string{"host"},
		"hostMethods": []string{"bus.publish"},
	})
	res, _ := act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if res.Status != assemble.ActivateStatusPendingConsent {
		t.Fatalf("应先 pending: %+v", res)
	}
	desktopDecide(t, consentPath, "full", assemble.ConsentStatusRejected)
	res, err = act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusRejected {
		t.Fatalf("拒绝后应 rejected: %+v err=%v", res, err)
	}
	if got := svcValue(t, app, "full-svc"); got != "" {
		t.Fatalf("拒绝不得装配,实际 %q", got)
	}
	// 权限面变化(缩小到只剩 host):可重新请求。
	writeManifest(t, dir, map[string]any{
		"id": "full", "version": "0.1.1", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"full-svc"}, "host": []string{"host"},
	})
	res, err = act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusPendingConsent {
		t.Fatalf("权限面变化后应重新 pending: %+v err=%v", res, err)
	}
}

// 3. 启动 gate:pending/rejected 重启禁用;approved 放行;
// 无记录存量首见面捕获基线放行;approved 后扩大重启禁用并
// 刷新 pending。无记录 brief 与基线后扩大见 3b。
func TestConsentStartupGate(t *testing.T) {
	layer := filepath.Join(t.TempDir(), "plugins")
	consentPath := filepath.Join(t.TempDir(), "plugin-consent.json")
	store := assemble.NewConsentStore(consentPath)
	mk := func(id string, hostMethods []string) *plugin.Manifest {
		dir := writeManifest(t, filepath.Join(layer, id), map[string]any{
			"id": id, "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
			"host": []string{"host"}, "hostMethods": hostMethods,
		})
		m, err := plugin.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		plugin.ApplySourceTrust(m)
		plugin.RegisterSource(m, plugin.ScopePrivate)
		return m
	}
	// 先经激活请求产生 pending 记录。
	app := newApp(t)
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs:    []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
		Consent: store,
	})
	if err != nil {
		t.Fatal(err)
	}
	pending := mk("pending-one", []string{"bus.publish"})
	if res, _ := act.Activate(context.Background(), assemble.ActivateRequest{Dir: pending.Dir}); res.Status != assemble.ActivateStatusPendingConsent {
		t.Fatalf("应 pending: %+v", res)
	}
	legacy := mk("legacy", []string{"bus.publish"}) // 无记录存量,首见面捕获基线

	// 重启:pending 禁用,存量首见面捕获基线放行。
	restart := []*plugin.Manifest{mk("pending-one", []string{"bus.publish"}), legacy}
	disabled, err := store.ApplyStartupGate(restart, nil)
	if err != nil || len(disabled) != 1 || disabled[0] != "pending-one" || !restart[0].Disabled || restart[1].Disabled {
		t.Fatalf("启动 gate 结果不对: disabled=%v err=%v", disabled, err)
	}

	// 同意后重启放行;再扩大权限重启禁用并刷新 pending。
	desktopDecide(t, consentPath, "pending-one", assemble.ConsentStatusApproved)
	restart = []*plugin.Manifest{mk("pending-one", []string{"bus.publish"})}
	if disabled, err = store.ApplyStartupGate(restart, nil); err != nil || len(disabled) != 0 || restart[0].Disabled {
		t.Fatalf("已同意应放行: disabled=%v err=%v", disabled, err)
	}
	restart = []*plugin.Manifest{mk("pending-one", []string{"bus.publish", "bot.list"})}
	if disabled, err = store.ApplyStartupGate(restart, nil); err != nil || len(disabled) != 1 || !restart[0].Disabled {
		t.Fatalf("同意后扩大应禁用: disabled=%v err=%v", disabled, err)
	}
	raw, _ := os.ReadFile(consentPath)
	if !strings.Contains(string(raw), `"status": "pending"`) || !strings.Contains(string(raw), "bot.list") {
		t.Fatalf("扩大应刷新 pending 记录: %s", raw)
	}
}

// 4. 记录损坏 fail-closed:判定报错,不放行、不覆盖文件。
func TestConsentCorruptFailClosed(t *testing.T) {
	consentPath := filepath.Join(t.TempDir(), "plugin-consent.json")
	if err := os.WriteFile(consentPath, []byte("{坏了"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t)
	layer := filepath.Join(t.TempDir(), "plugins")
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs:    []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
		Consent: assemble.NewConsentStore(consentPath),
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := writeManifest(t, filepath.Join(layer, "full"), map[string]any{
		"id": "full", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"full-svc"}, "host": []string{"host"},
	})
	if _, err := act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir}); err == nil ||
		!strings.Contains(err.Error(), "损坏") {
		t.Fatalf("记录损坏应 fail-closed 报错,实际 %v", err)
	}
	if got := svcValue(t, app, "full-svc"); got != "" {
		t.Fatalf("损坏时不得装配,实际 %q", got)
	}
	raw, _ := os.ReadFile(consentPath)
	if string(raw) != "{坏了" {
		t.Fatalf("损坏文件不应被静默覆盖: %s", raw)
	}
}

// 5. 记录位置推导口径。
func TestConsentPathFor(t *testing.T) {
	env := map[string]string{"ADA_RPC_PLUGIN_CONSENT_FILE": "/abs/consent.json"}
	path, err := assemble.ConsentPathFor(func(k string) string { return env[k] }, nil)
	if err != nil || path != "/abs/consent.json" {
		t.Fatalf("显式路径: %q %v", path, err)
	}
	env = map[string]string{"ADA_RPC_PLUGIN_CONSENT_FILE": "相对.json"}
	if _, err := assemble.ConsentPathFor(func(k string) string { return env[k] }, nil); err == nil {
		t.Fatal("相对路径应报错")
	}
	env = map[string]string{"ADA_RPC_SCHEDULES_FILE": "/bots/b1/data/schedules.json"}
	path, err = assemble.ConsentPathFor(func(k string) string { return env[k] }, nil)
	if err != nil || path != filepath.Join("/bots/b1/data", "plugin-consent.json") {
		t.Fatalf("schedules 同目录: %q %v", path, err)
	}
	path, err = assemble.ConsentPathFor(func(string) string { return "" },
		[]plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: "/bots/b1/plugins"}})
	if err != nil || path != filepath.Join("/bots/b1/data", "plugin-consent.json") {
		t.Fatalf("private 层推导: %q %v", path, err)
	}
	path, err = assemble.ConsentPathFor(func(string) string { return "" },
		[]plugin.ScopedDir{{Scope: plugin.ScopeWorkspace, Dir: "/ws/.ada/plugins"}})
	if err != nil || path != filepath.Join("/ws/.ada", "plugin-consent.json") {
		t.Fatalf("workspace 层推导: %q %v", path, err)
	}
}

// 3b. 启动 gate 无记录口径(赵云复核残余批 1):存量手动放置
// 首见面捕获基线照常装配、此后扩大(含新声明 brief)pending
// 禁用;无记录直接声明 brief 永不 grandfather,建 pending
// 禁用,桌面同意后重启放行。
func TestConsentStartupGateBriefAndBaseline(t *testing.T) {
	layer := filepath.Join(t.TempDir(), "plugins")
	consentPath := filepath.Join(t.TempDir(), "plugin-consent.json")
	store := assemble.NewConsentStore(consentPath)
	mk := func(id string, host []string) *plugin.Manifest {
		dir := writeManifest(t, filepath.Join(layer, id), map[string]any{
			"id": id, "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
			"host": host,
		})
		m, err := plugin.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		plugin.ApplySourceTrust(m)
		plugin.RegisterSource(m, plugin.ScopePrivate)
		return m
	}

	// 无记录声明 brief:禁用 + pending 落盘,不靠重启生效。
	briefy := mk("briefy", []string{"session", "brief"})
	disabled, err := store.ApplyStartupGate([]*plugin.Manifest{briefy}, nil)
	if err != nil || len(disabled) != 1 || disabled[0] != "briefy" || !briefy.Disabled {
		t.Fatalf("无记录 brief 应禁用: disabled=%v err=%v", disabled, err)
	}
	raw, _ := os.ReadFile(consentPath)
	if !strings.Contains(string(raw), `"status": "pending"`) || !strings.Contains(string(raw), "host:brief") {
		t.Fatalf("brief pending 记录应落盘: %s", raw)
	}
	// 未同意重启仍禁用;同意后重启放行。
	briefy = mk("briefy", []string{"session", "brief"})
	if disabled, err = store.ApplyStartupGate([]*plugin.Manifest{briefy}, nil); err != nil ||
		len(disabled) != 1 || !briefy.Disabled {
		t.Fatalf("未同意 brief 重启应仍禁用: disabled=%v err=%v", disabled, err)
	}
	desktopDecide(t, consentPath, "briefy", assemble.ConsentStatusApproved)
	briefy = mk("briefy", []string{"session", "brief"})
	if disabled, err = store.ApplyStartupGate([]*plugin.Manifest{briefy}, nil); err != nil ||
		len(disabled) != 0 || briefy.Disabled {
		t.Fatalf("同意后 brief 应放行: disabled=%v err=%v", disabled, err)
	}

	// 存量无记录(无 brief):首见面捕获基线,照常装配。
	legacy := mk("legacy2", []string{"session"})
	if disabled, err = store.ApplyStartupGate([]*plugin.Manifest{legacy}, nil); err != nil ||
		len(disabled) != 0 || legacy.Disabled {
		t.Fatalf("存量首见应照常装配: disabled=%v err=%v", disabled, err)
	}
	raw, _ = os.ReadFile(consentPath)
	if !strings.Contains(string(raw), `"decidedBy": "startup-baseline"`) {
		t.Fatalf("首见面应捕获基线记录: %s", raw)
	}
	// 基线后新声明 brief:扩大 pending 禁用,不经同意不生效。
	legacy = mk("legacy2", []string{"session", "brief"})
	if disabled, err = store.ApplyStartupGate([]*plugin.Manifest{legacy}, nil); err != nil ||
		len(disabled) != 1 || !legacy.Disabled {
		t.Fatalf("基线后新声明 brief 应禁用待同意: disabled=%v err=%v", disabled, err)
	}
	raw, _ = os.ReadFile(consentPath)
	if !strings.Contains(string(raw), "host:brief") {
		t.Fatalf("扩大 pending 应带 host:brief 明细: %s", raw)
	}
}

// waterfall/emit 启动 gate(下沉批0):外部插件无记录新声明
// 事件改写/广播永不 grandfather——pending 禁用,同意后放行;
// 内置来源(preset/builtin)豁免本 gate。
func TestConsentStartupGateEvents(t *testing.T) {
	layer := filepath.Join(t.TempDir(), "plugins")
	consentPath := filepath.Join(t.TempDir(), "plugin-consent.json")
	store := assemble.NewConsentStore(consentPath)
	mk := func(scope plugin.Scope) *plugin.Manifest {
		dir := writeManifest(t, filepath.Join(layer, "rewriter"), map[string]any{
			"id": "rewriter", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
			"events": map[string]any{
				"waterfall": []string{"llm/request"},
				"emit":      []string{"control/update"},
			},
		})
		m, err := plugin.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		plugin.ApplySourceTrust(m)
		plugin.RegisterSource(m, scope)
		return m
	}
	m := mk(plugin.ScopePrivate)
	disabled, err := store.ApplyStartupGate([]*plugin.Manifest{m}, nil)
	if err != nil || len(disabled) != 1 || !m.Disabled {
		t.Fatalf("无记录声明 waterfall/emit 应禁用待同意: disabled=%v err=%v", disabled, err)
	}
	raw, _ := os.ReadFile(consentPath)
	if !strings.Contains(string(raw), "waterfall:llm/request") ||
		!strings.Contains(string(raw), "emit:control/update") {
		t.Fatalf("pending 记录应带 waterfall/emit 明细: %s", raw)
	}
	desktopDecide(t, consentPath, "rewriter", assemble.ConsentStatusApproved)
	m = mk(plugin.ScopePrivate)
	if disabled, err = store.ApplyStartupGate([]*plugin.Manifest{m}, nil); err != nil ||
		len(disabled) != 0 || m.Disabled {
		t.Fatalf("同意后应放行: disabled=%v err=%v", disabled, err)
	}
	// 内置来源豁免:不走 gate、不禁用(随宿主发布,preset 分档决定)。
	m = mk(plugin.ScopeBuiltin)
	if disabled, err = store.ApplyStartupGate([]*plugin.Manifest{m}, nil); err != nil ||
		len(disabled) != 0 || m.Disabled {
		t.Fatalf("内置来源应豁免启动 gate: disabled=%v err=%v", disabled, err)
	}
}
