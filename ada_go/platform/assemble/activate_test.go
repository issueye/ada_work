package assemble_test

// 动态装配(批 G1)测试:新插件挂载、已装配热重载与失败回滚、
// 落点不在扫描层拒绝、依赖缺失 pending、权限扩大无 consent
// 时 pending 且不装配。consent 记录本身在 consent_test.go(批 G2)。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_plugin"
)

func writeManifest(t *testing.T, dir string, m map[string]any) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newActivator(t *testing.T, manifests []*plugin.Manifest) (*assemble.Activator, string, *[]string) {
	t.Helper()
	app := newApp(t)
	layer := filepath.Join(t.TempDir(), "plugins")
	if err := os.MkdirAll(layer, 0o755); err != nil {
		t.Fatal(err)
	}
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs:      []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
		Manifests: manifests,
	})
	if err != nil {
		t.Fatal(err)
	}
	notices := &[]string{}
	_ = notices
	return act, layer, notices
}

func notifyRecorder(topics *[]string) func(context.Context, string, string, map[string]string) error {
	return func(_ context.Context, topic, _ string, _ map[string]string) error {
		*topics = append(*topics, topic)
		return nil
	}
}

// 1. 新插件(无权限面)动态挂载 → 服务可见、通知发出、清单集合更新;
// 改版再激活走 Reload;坏版 Reload 失败回滚旧版保留。
func TestActivateNewReloadAndRollback(t *testing.T) {
	app := newApp(t)
	layer := filepath.Join(t.TempDir(), "plugins")
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs: []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := writeManifest(t, filepath.Join(layer, "dev"), map[string]any{
		"id": "dev", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"dev-svc"},
	})
	var topics []string
	res, err := act.Activate(context.Background(), assemble.ActivateRequest{
		Dir: dir, SessionID: "s1", Notify: notifyRecorder(&topics),
	})
	if err != nil {
		t.Fatalf("激活失败: %v", err)
	}
	if res.Status != assemble.ActivateStatusActivated || res.Generation != 1 || !res.Notified {
		t.Fatalf("结果不对: %+v", res)
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.1.0" {
		t.Fatalf("服务应可见,实际 %q", got)
	}
	if len(topics) != 1 || topics[0] != assemble.TopicPluginActivated {
		t.Fatalf("应发激活通知,实际 %v", topics)
	}
	if len(act.Manifests()) != 1 {
		t.Fatalf("清单集合应含新插件: %v", act.Manifests())
	}

	// 改版重载。
	writeManifest(t, dir, map[string]any{
		"id": "dev", "version": "0.2.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"dev-svc"},
	})
	res, err = act.Activate(context.Background(), assemble.ActivateRequest{ID: "dev", Notify: notifyRecorder(&topics)})
	if err != nil || res.Status != assemble.ActivateStatusReloaded || res.Generation != 2 {
		t.Fatalf("重载结果不对: %+v err=%v", res, err)
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.2.0" {
		t.Fatalf("重载后服务应是新版,实际 %q", got)
	}

	// 坏版重载失败:旧版回滚保留。
	writeManifest(t, dir, map[string]any{
		"id": "dev", "version": "0.3.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"dev-svc"}, "config": map[string]any{"fail": true},
	})
	if _, err := act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir}); err == nil ||
		!strings.Contains(err.Error(), "回滚") {
		t.Fatalf("坏版应报错并明示回滚,实际 %v", err)
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.2.0" {
		t.Fatalf("回滚后旧版应保留,实际 %q", got)
	}
}

// 2. 落点不在扫描层:拒绝并给出可操作说明,不装配。
func TestActivateMisplacedRejected(t *testing.T) {
	act, _, _ := newActivator(t, nil)
	outside := writeManifest(t, filepath.Join(t.TempDir(), "plugins", "stray"), map[string]any{
		"id": "stray", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
	})
	_, err := act.Activate(context.Background(), assemble.ActivateRequest{Dir: outside})
	if err == nil || !strings.Contains(err.Error(), "不在四级扫描层") {
		t.Fatalf("误放目录应拒绝,实际 %v", err)
	}
}

// 3. 依赖缺失:pending_dependency 明示,不装配、不请求同意。
func TestActivatePendingDependency(t *testing.T) {
	act, layer, _ := newActivator(t, nil)
	dir := writeManifest(t, filepath.Join(layer, "needy"), map[string]any{
		"id": "needy", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
		"inject": map[string]any{"required": []string{"missing-svc"}},
	})
	res, err := act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil {
		t.Fatalf("pending 不应报错: %v", err)
	}
	if res.Status != assemble.ActivateStatusPendingDependency || len(res.Problems) == 0 {
		t.Fatalf("应 pending_dependency 带问题明细: %+v", res)
	}
}

// 4. 新插件声明权限面且无 consent 检查器:pending_consent,
// 不装配,发待同意通知(agent 不能自己批准)。
func TestActivateExpansionPendingWithoutConsent(t *testing.T) {
	app := newApp(t)
	layer := filepath.Join(t.TempDir(), "plugins")
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs: []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := writeManifest(t, filepath.Join(layer, "full"), map[string]any{
		"id": "full", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"full-svc"}, "host": []string{"host"},
		"hostMethods": []string{"bus.publish"},
	})
	var topics []string
	res, err := act.Activate(context.Background(), assemble.ActivateRequest{
		Dir: dir, Notify: notifyRecorder(&topics),
	})
	if err != nil {
		t.Fatalf("pending_consent 不应报错: %v", err)
	}
	if res.Status != assemble.ActivateStatusPendingConsent || len(res.Expansion) == 0 {
		t.Fatalf("应 pending_consent 带扩大明细: %+v", res)
	}
	if got := svcValue(t, app, "full-svc"); got != "" {
		t.Fatalf("未同意不得装配,服务实际 %q", got)
	}
	if len(topics) != 1 || topics[0] != assemble.TopicPluginConsentPending {
		t.Fatalf("应发待同意通知,实际 %v", topics)
	}
}

// 5. 启动集合里已挂载的插件改版: Adopt + Reload,不重启。
func TestActivateAdoptsMountedPlugin(t *testing.T) {
	app := newApp(t)
	layer := filepath.Join(t.TempDir(), "plugins")
	dir := writeManifest(t, filepath.Join(layer, "dev"), map[string]any{
		"id": "dev", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"dev-svc"},
	})
	old, err := plugin.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	plugin.RegisterSource(old, plugin.ScopePrivate)
	plan := assemble.Plan([]*plugin.Manifest{old})
	if _, _, err := assemble.UpLazy(app, []*plugin.Manifest{old}, plan, versionedLookup); err != nil {
		t.Fatal(err)
	}
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs:      []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
		Manifests: []*plugin.Manifest{old},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeManifest(t, dir, map[string]any{
		"id": "dev", "version": "0.2.0", "kind": "ts", "entry": "plugin.ts",
		"provide": []string{"dev-svc"},
	})
	res, err := act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err != nil || res.Status != assemble.ActivateStatusReloaded {
		t.Fatalf("应热重载: %+v err=%v", res, err)
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.2.0" {
		t.Fatalf("服务应是新版,实际 %q", got)
	}
}

// 6. 用户停用的插件:agent 不能自行重新启用。
func TestActivateDisabledRefused(t *testing.T) {
	layer := filepath.Join(t.TempDir(), "plugins")
	dir := writeManifest(t, filepath.Join(layer, "dev"), map[string]any{
		"id": "dev", "version": "0.1.0", "kind": "ts", "entry": "plugin.ts",
	})
	old, err := plugin.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	old.Disabled = true
	plugin.RegisterSource(old, plugin.ScopePrivate)
	app := newApp(t)
	act, err := assemble.NewActivator(app, versionedLookup, assemble.ActivatorOptions{
		Dirs:      []plugin.ScopedDir{{Scope: plugin.ScopePrivate, Dir: layer}},
		Manifests: []*plugin.Manifest{old},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = act.Activate(context.Background(), assemble.ActivateRequest{Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "已被用户停用") {
		t.Fatalf("停用插件应拒绝,实际 %v", err)
	}
}

// command 指令贡献是权限面(批 2):新增/改标题相对已同意基线
// 算扩大,consent 重新问;不变不扩大。host.inbox.record /
// inbox.record 分别经 uiCapabilities/hostMethods 同口径扩大。
func TestSurfaceCommandsConsentExpansion(t *testing.T) {
	base := &plugin.Manifest{ID: "demo", Version: "0.1.0", Kind: "ui",
		UI: &ada_plugin.Spec{APIVersion: 2, Entry: "E"}}
	withCmd := &plugin.Manifest{ID: "demo", Version: "0.2.0", Kind: "ui",
		UI: &ada_plugin.Spec{APIVersion: 2, Entry: "E",
			Slots:        []ada_plugin.Slot{{Slot: "command", Component: "Cmd", Title: "导出"}},
			Capabilities: []string{"host.inbox.record"}},
		Host: []string{"host"}, HostMethods: []string{"inbox.record"}}
	exp := assemble.SurfaceOf(withCmd).Expansion(assemble.SurfaceOf(base))
	for _, want := range []string{`command:Cmd:"导出":""`, "ui:host.inbox.record", "hostMethods:inbox.record"} {
		found := false
		for _, e := range exp {
			if e == want {
				found = true
			}
		}
		if !found {
			t.Errorf("扩大清单应含 %q,实际 %v", want, exp)
		}
	}
	if assemble.SurfaceOf(withCmd).Empty() {
		t.Error("带指令贡献的权限面不应为空")
	}
	renamed := *withCmd
	renamedUI := *withCmd.UI
	renamedUI.Slots = []ada_plugin.Slot{{Slot: "command", Component: "Cmd", Title: "摘要（压缩当前会话）"}}
	renamed.UI = &renamedUI
	if exp := assemble.SurfaceOf(&renamed).Expansion(assemble.SurfaceOf(withCmd)); len(exp) != 1 {
		t.Errorf("改指令标题应算扩大(防冒充内置指令): %v", exp)
	}
	if exp := assemble.SurfaceOf(withCmd).Expansion(assemble.SurfaceOf(withCmd)); len(exp) != 0 {
		t.Errorf("权限面不变不应扩大: %v", exp)
	}
	// 只改说明(description)同样算扩大:说明行是用户点指令前
	// 看到的文案,换说明冒充内置指令不能绕过重新同意。
	redesc := *withCmd
	redescUI := *withCmd.UI
	redescUI.Slots = []ada_plugin.Slot{{Slot: "command", Component: "Cmd", Title: "导出",
		Description: "摘要（压缩当前会话）"}}
	redesc.UI = &redescUI
	if exp := assemble.SurfaceOf(&redesc).Expansion(assemble.SurfaceOf(withCmd)); len(exp) != 1 ||
		!strings.Contains(exp[0], "摘要（压缩当前会话）") {
		t.Errorf("改指令说明应算扩大: %v", exp)
	}
}

// 批 3 贡献面是权限面:host.report.section/host.preamble.* 经
// uiCapabilities、report.section/preamble.* 经 hostMethods 扩大,
// consent 重新问,agent 不能自批(与批 2 inbox 同口径)。
func TestSurfaceContribConsentExpansion(t *testing.T) {
	base := &plugin.Manifest{ID: "demo", Version: "0.1.0", Kind: "ui",
		UI: &ada_plugin.Spec{APIVersion: 2, Entry: "E"}}
	withContrib := &plugin.Manifest{ID: "demo", Version: "0.2.0", Kind: "ui",
		UI: &ada_plugin.Spec{APIVersion: 2, Entry: "E",
			Capabilities: []string{"host.report.section", "host.preamble.register", "host.preamble.set"}},
		Host:        []string{"host"},
		HostMethods: []string{"report.section", "preamble.register", "preamble.set"}}
	exp := assemble.SurfaceOf(withContrib).Expansion(assemble.SurfaceOf(base))
	for _, want := range []string{
		"ui:host.report.section", "ui:host.preamble.register", "ui:host.preamble.set",
		"hostMethods:report.section", "hostMethods:preamble.register", "hostMethods:preamble.set",
	} {
		found := false
		for _, e := range exp {
			if e == want {
				found = true
			}
		}
		if !found {
			t.Errorf("扩大清单应含 %q,实际 %v", want, exp)
		}
	}
	if exp := assemble.SurfaceOf(withContrib).Expansion(assemble.SurfaceOf(withContrib)); len(exp) != 0 {
		t.Errorf("不变不应扩大: %v", exp)
	}
}

// UI 运行时标识是权限面维度(批2):带 ui 段即有标识;旧 consent
// 记录缺失标识(ada_t 时代同意)相对新面算扩大,同名能力须在
// ada_tsx 运行时下重新 consent;标识不变不扩大;无 ui 段无标识。
func TestSurfaceUIRuntimeConsentExpansion(t *testing.T) {
	ui := &plugin.Manifest{ID: "demo", Version: "0.1.0", Kind: "ui",
		UI: &ada_plugin.Spec{APIVersion: 2, Entry: "E",
			Capabilities: []string{"host.bots.list"}}}
	surf := assemble.SurfaceOf(ui)
	if surf.UIRuntime != ada_plugin.UIRuntimeSurface {
		t.Fatalf("UIRuntime = %q", surf.UIRuntime)
	}
	// 旧记录:同能力、缺运行时标识。
	old := assemble.Surface{UICapabilities: []string{"host.bots.list"}}
	exp := surf.Expansion(old)
	if len(exp) != 1 || exp[0] != "ui-runtime:"+ada_plugin.UIRuntimeSurface {
		t.Fatalf("旧记录缺标识应触发重新 consent: %v", exp)
	}
	if exp := surf.Expansion(surf); len(exp) != 0 {
		t.Fatalf("标识不变不应扩大: %v", exp)
	}
	// Union 不静默覆盖:基线旧标识 + 已同意缺标识,新标识仍扩大。
	union := assemble.Surface{UIRuntime: "ada_t/api1"}.Union(old)
	if exp := surf.Expansion(union); len(exp) != 1 {
		t.Fatalf("Union 不应覆盖新运行时标识: %v", exp)
	}
	noUI := &plugin.Manifest{ID: "demo", Version: "0.1.0", Kind: "ts", Entry: "p.ts"}
	if assemble.SurfaceOf(noUI).UIRuntime != "" || !assemble.SurfaceOf(noUI).Empty() {
		t.Fatal("无 ui 段不应有运行时标识")
	}
	if surf.Empty() {
		t.Fatal("带 ui 段的权限面不应为空")
	}
}

// waterfall/emit 是 consent 维度(下沉批0):第三方新增任一
// 事件相对已同意基线算扩大、重新同意;不变/缩小不扩大;
// 只声明 events 的权限面非空(不能免同意装配)。
func TestSurfaceEventsConsentExpansion(t *testing.T) {
	base := &plugin.Manifest{ID: "demo", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	withEvents := &plugin.Manifest{ID: "demo", Version: "0.2.0", Kind: "ts", Entry: "plugin.ts",
		Events: &ada_plugin.EventDecl{
			Waterfall: []string{"llm/request"},
			Emit:      []string{"control/update"},
		}}
	exp := assemble.SurfaceOf(withEvents).Expansion(assemble.SurfaceOf(base))
	for _, want := range []string{"waterfall:llm/request", "emit:control/update"} {
		found := false
		for _, e := range exp {
			if e == want {
				found = true
			}
		}
		if !found {
			t.Errorf("扩大清单应含 %q,实际 %v", want, exp)
		}
	}
	if assemble.SurfaceOf(withEvents).Empty() {
		t.Error("只声明 events 的权限面不应为空")
	}
	if exp := assemble.SurfaceOf(withEvents).Expansion(assemble.SurfaceOf(withEvents)); len(exp) != 0 {
		t.Errorf("不变不应扩大: %v", exp)
	}
	if exp := assemble.SurfaceOf(base).Expansion(assemble.SurfaceOf(withEvents)); len(exp) != 0 {
		t.Errorf("缩小不应扩大: %v", exp)
	}
	// 再新增一个 waterfall 事件:只报新增那件。
	more := *withEvents
	more.Events = &ada_plugin.EventDecl{
		Waterfall: []string{"llm/request", "tools/pre-execute"},
		Emit:      []string{"control/update"},
	}
	if exp := assemble.SurfaceOf(&more).Expansion(assemble.SurfaceOf(withEvents)); len(exp) != 1 ||
		exp[0] != "waterfall:tools/pre-execute" {
		t.Errorf("新增 waterfall 应只报新增件: %v", exp)
	}
}
