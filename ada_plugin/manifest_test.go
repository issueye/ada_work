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

// 桌面侧仍按 ADR 0019 要求「带 ui 段 ⇒ caps 含 ui」,旧清单豁免。
func TestUIRequiresUICapability(t *testing.T) {
	m := decodeManifest(t, "full-stack.json")
	m.Caps = []string{"fs.read"}
	if err := m.ValidateUI(); err == nil {
		t.Fatalf("带 ui 段却没声明 caps ui 应被拒绝")
	}
}

func repeatHex(n int) string {
	return strings.Repeat("a", n)
}
