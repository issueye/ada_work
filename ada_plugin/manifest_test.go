package ada_plugin

// 清单契约的 golden:同一份 fixture 由 ada_go 与 ada_t 的测试同时读取
// (ada_go/platform/plugin、ada_t/plugin 各有一条用例指向 testdata/manifest),
// 证明「一份清单、两个运行时」(ADR 0027 §4)。

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// decodeManifest 与两个模块的入口保持一致:同样用 DisallowUnknownFields。
func decodeManifest(t *testing.T, name string) *PluginManifest {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "manifest", name))
	if err != nil {
		t.Fatalf("读取 fixture %s: %v", name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var m PluginManifest
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("解析 fixture %s: %v", name, err)
	}
	return &m
}

func TestFixtureFullStackAcceptedByBoth(t *testing.T) {
	m := decodeManifest(t, "full-stack.json")
	if m.ID != "full-stack-demo" || m.Kind != "ts" || m.UI == nil {
		t.Fatalf("fixture 字段不符: %+v", m)
	}
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("agent 校验应通过: %v", err)
	}
	if err := m.ValidateUI(); err != nil {
		t.Fatalf("桌面校验应通过: %v", err)
	}
	// 两侧共有字段之外,legacy 字段一个都不该出现。
	if len(m.Deps) != 0 || len(m.Capabilities) != 0 || len(m.Slots) != 0 {
		t.Fatalf("全栈 fixture 不应含 legacy 字段: %+v", m)
	}
}

func TestFixtureBackendOnlyAcceptedByBoth(t *testing.T) {
	m := decodeManifest(t, "backend-only.json")
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("没有 ui 段的后端清单也该通过 agent 校验: %v", err)
	}
	// 桌面侧不再要求 ui 段(ADR 0027 §2.4),只要求字段合规。
	if err := m.ValidateUI(); err != nil {
		t.Fatalf("没有 ui 段的后端清单该被桌面接受(由宿主按 UI==nil 跳过): %v", err)
	}
	if m.UI != nil {
		t.Fatalf("backend-only 不该有 ui 段: %+v", m.UI)
	}
}

func TestFixtureUIOnlyAcceptedByBoth(t *testing.T) {
	m := decodeManifest(t, "ui-only.json")
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("纯 UI 清单应通过 agent 校验: %v", err)
	}
	if err := m.ValidateUI(); err != nil {
		t.Fatalf("纯 UI 清单应通过桌面校验: %v", err)
	}
	if !m.IsUIOnly() {
		t.Fatalf("kind=ui 应报告 IsUIOnly")
	}
}

func TestFixtureLegacyOnlyDesktop(t *testing.T) {
	m := decodeManifest(t, "legacy-ui.json")
	if err := m.ValidateUI(); err != nil {
		t.Fatalf("旧清单应被桌面接受(归一化后): %v", err)
	}
	if !m.Legacy || m.UI == nil || m.UIEntry() != "LegacyCard" {
		t.Fatalf("旧清单归一化结果不符: Legacy=%v UI=%+v", m.Legacy, m.UI)
	}
	if err := m.ValidateAgent(); err == nil {
		t.Fatalf("旧清单(legacy 字段 + 无 kind)不该被 agent 接受")
	}
}

// legacy 字段出现在声称是新清单的文件里,agent 侧必须直接拒绝:
// 同一份文件在两个运行时里走两条解释路径,是这个 ADR 要消除的故障面。
func TestAgentRejectsLegacyFieldsInNewManifest(t *testing.T) {
	cases := map[string]func(m *PluginManifest){
		"deps":         func(m *PluginManifest) { m.Deps = []string{"x"} },
		"capabilities": func(m *PluginManifest) { m.Capabilities = []string{"host.x"} },
		"slots":        func(m *PluginManifest) { m.Slots = []Slot{{Slot: "s", Component: "c"}} },
		"sha256":       func(m *PluginManifest) { m.SHA256 = "sha256:" + repeatHex(64) },
		"signature":    func(m *PluginManifest) { m.Signature = "sig" },
	}
	for name, mutate := range cases {
		m := decodeManifest(t, "full-stack.json")
		mutate(m)
		if err := m.ValidateAgent(); err == nil {
			t.Errorf("%s 出现在新清单里应被 agent 拒绝", name)
		}
	}
}

// caps 与 ui 段正交(ADR 0027 §8):界面存在性不再要求把 ui 写进资源授权。
//
// 这条原先断言的是**相反**的事(「带 ui 段 ⇒ caps 含 ui」)。那条耦合让
// 「插件目录里放界面」与「能被 agent preset 装配」互斥:磁盘插件一律 third-party,
// 而 caps 里的 ui 要求 verified。同意页读的是 ui 段本身,不需要这条耦合。
func TestUIAndCapsAreOrthogonal(t *testing.T) {
	m := decodeManifest(t, "full-stack.json")
	m.Caps = []string{"fs.read"}
	if err := m.ValidateUI(); err != nil {
		t.Fatalf("ui 段不该因为 caps 里没有 ui 而被拒绝: %v", err)
	}
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("agent 侧同理: %v", err)
	}
	// 反过来也不能:声明 caps ui 但没有 ui 段,是"声称有界面却没有"——由 install 阶段
	// 的产物校验兜底,清单层不猜。
	m.UI = nil
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("没有 ui 段的后端清单应合法: %v", err)
	}
}

func repeatHex(n int) string {
	return strings.Repeat("a", n)
}

// mechanismFor 形状校验:合法声明通过,未知 kind/重复/无 provide 报错。
func TestMechanismForValidation(t *testing.T) {
	base := func() *PluginManifest {
		return &PluginManifest{ID: "mech", Version: "0.1.0", Kind: "go",
			Provide: []string{"host.modules"}, MechanismFor: []string{"ts"}}
	}
	if err := base().ValidateAgent(); err != nil {
		t.Fatalf("合法 mechanismFor 应通过: %v", err)
	}
	for name, mutate := range map[string]func(*PluginManifest){
		"未知 kind":   func(m *PluginManifest) { m.MechanismFor = []string{"wasm"} },
		"重复":        func(m *PluginManifest) { m.MechanismFor = []string{"ts", "ts"} },
		"无 provide": func(m *PluginManifest) { m.Provide = nil },
	} {
		m := base()
		mutate(m)
		if err := m.ValidateAgent(); err == nil {
			t.Fatalf("%s 应报错", name)
		}
	}
}

// hostMethods:反向方法白名单的形状校验与匹配口径。
// 未声明 = 零反向方法,通配只许尾部 .*,裸 * 不是一种声明。
func TestHostMethodsValidateAndMatch(t *testing.T) {
	base := func() *PluginManifest {
		return &PluginManifest{ID: "demo", Version: "0.1.0", Kind: "ts",
			Entry: "plugin.ts", Host: []string{"host"}}
	}
	ok := base()
	ok.HostMethods = []string{"memory.*", "bot.send", "notify", "bot.task.stopSession"}
	if err := ok.ValidateAgent(); err != nil {
		t.Fatalf("合法 hostMethods 应通过: %v", err)
	}
	for _, bad := range []string{"*", "memory.*.search", "memory.", ".memory", "memory..search", "memory search", "9memory.search", ""} {
		m := base()
		m.HostMethods = []string{bad}
		if err := m.ValidateAgent(); err == nil {
			t.Fatalf("hostMethods %q 应非法", bad)
		}
	}
	dup := base()
	dup.HostMethods = []string{"memory.*", "memory.*"}
	if err := dup.ValidateAgent(); err == nil {
		t.Fatal("hostMethods 重复声明应报错")
	}
	noHost := base()
	noHost.Host = []string{"fs"}
	noHost.HostMethods = []string{"memory.*"}
	if err := noHost.ValidateAgent(); err == nil {
		t.Fatal("声明 hostMethods 但 host 未含 host 命名空间应报错")
	}
	goKind := base()
	goKind.Kind = "go"
	goKind.HostMethods = []string{"memory.*"}
	if err := goKind.ValidateAgent(); err == nil {
		t.Fatal("kind=go 声明 hostMethods 应报错")
	}

	declared := []string{"memory.*", "bot.send"}
	for method, want := range map[string]bool{
		"memory.search": true, "memory.a.b": true, "memory": false,
		"bot.send": true, "bot.list": false, "bot.task.create": false,
		"notify": false,
	} {
		if got := HostMethodAllowed(declared, method); got != want {
			t.Fatalf("HostMethodAllowed(%v, %q) = %v, want %v", declared, method, got, want)
		}
	}
	if HostMethodAllowed(nil, "memory.search") {
		t.Fatal("未声明 hostMethods 应为零反向方法")
	}
}

// degradation 自声明形状:合法通过,group/loss/order 坏形状拒绝;
// 未声明旧清单不受影响。
func TestDegradationValidation(t *testing.T) {
	base := func(d *Degradation) *PluginManifest {
		return &PluginManifest{ID: "extra-policy", Version: "0.1.0", Kind: "ts",
			Entry: "plugin.ts", Degradation: d}
	}
	if err := base(nil).ValidateAgent(); err != nil {
		t.Fatalf("未声明 degradation 应通过: %v", err)
	}
	if err := base(&Degradation{Group: "robot-mode", Name: "额外", Loss: "额外纪律", Order: 40}).ValidateAgent(); err != nil {
		t.Fatalf("合法 degradation 应通过: %v", err)
	}
	for _, d := range []*Degradation{
		{Group: "Robot Mode", Loss: "x"},
		{Group: "robot-mode", Loss: "  "},
		{Group: "robot-mode", Loss: "x", Order: -1},
	} {
		if err := base(d).ValidateAgent(); err == nil {
			t.Fatalf("坏 degradation 应拒绝: %+v", d)
		}
	}
}

// events 声明形状:仅 ts、逐项合法不通配不重复;未声明旧
// 清单不受影响。
func TestEventsValidation(t *testing.T) {
	base := func(kind string, ev *EventDecl) *PluginManifest {
		return &PluginManifest{ID: "extra-policy", Version: "0.1.0", Kind: kind,
			Entry: "plugin.ts", Events: ev}
	}
	if err := base("ts", nil).ValidateAgent(); err != nil {
		t.Fatalf("未声明 events 应通过: %v", err)
	}
	if err := base("ts", &EventDecl{Waterfall: []string{"llm/request"}, Emit: []string{"control/update"}}).ValidateAgent(); err != nil {
		t.Fatalf("合法 events 应通过: %v", err)
	}
	for _, tc := range []struct {
		kind string
		ev   *EventDecl
	}{
		{"go", &EventDecl{Waterfall: []string{"llm/request"}}},
		{"ts", &EventDecl{Waterfall: []string{"llm/*"}}},
		{"ts", &EventDecl{Emit: []string{"control/update", "control/update"}}},
		{"ts", &EventDecl{Emit: []string{""}}},
	} {
		if err := base(tc.kind, tc.ev).ValidateAgent(); err == nil {
			t.Fatalf("坏 events 应拒绝: kind=%s %+v", tc.kind, tc.ev)
		}
	}
}
