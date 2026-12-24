package ada_plugin

import (
	"encoding/json"
	"strings"
	"testing"
)

// 服务版本声明的形状:新字段可选,旧清单解析与校验行为不变。
func TestServiceVersionShape(t *testing.T) {
	// 旧清单:没有 provideVersions/inject.versions,ProvideVersion 回退默认 1.0.0。
	var old PluginManifest
	if err := json.Unmarshal([]byte(`{"id":"p","version":"0.1.0","kind":"go","inject":{"required":["fs"]},"provide":["llm"]}`), &old); err != nil {
		t.Fatal(err)
	}
	if err := old.ValidateAgent(); err != nil {
		t.Fatalf("旧清单应通过校验: %v", err)
	}
	if got := old.ProvideVersion("llm"); got != DefaultServiceVersion {
		t.Fatalf("未声明版本应回退 %s,得到 %s", DefaultServiceVersion, got)
	}

	// 新清单:声明版本与约束,形状合法。
	var m PluginManifest
	src := `{"id":"p","version":"0.1.0","kind":"go",
		"inject":{"required":["fs"],"optional":["telemetry"],"versions":{"fs":">=2.0.0","telemetry":"<3.0.0"}},
		"provide":["llm"],"provideVersions":{"llm":"2.1.0"}}`
	if err := json.Unmarshal([]byte(src), &m); err != nil {
		t.Fatal(err)
	}
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("带版本声明的清单应通过校验: %v", err)
	}
	if got := m.ProvideVersion("llm"); got != "2.1.0" {
		t.Fatalf("声明版本应为 2.1.0,得到 %s", got)
	}
}

func TestServiceVersionShapeRejects(t *testing.T) {
	base := func() *PluginManifest {
		return &PluginManifest{
			ID: "p", Version: "0.1.0", Kind: "go",
			Inject:  Inject{Required: []string{"fs"}},
			Provide: []string{"llm"},
		}
	}
	cases := map[string]func(m *PluginManifest){
		"provideVersions 未知服务": func(m *PluginManifest) { m.ProvideVersions = map[string]string{"nope": "1.0.0"} },
		"provideVersions 非 semver": func(m *PluginManifest) {
			m.ProvideVersions = map[string]string{"llm": "v2"}
		},
		"inject.versions 未知服务": func(m *PluginManifest) {
			m.Inject.Versions = map[string]string{"nope": ">=1.0.0"}
		},
		"inject.versions 空约束": func(m *PluginManifest) {
			m.Inject.Versions = map[string]string{"fs": "  "}
		},
	}
	for name, mutate := range cases {
		m := base()
		mutate(m)
		err := m.ValidateAgent()
		if err == nil {
			t.Fatalf("%s 应报错", name)
		}
		if !strings.Contains(err.Error(), "p") {
			t.Fatalf("%s 错误应点名插件: %v", name, err)
		}
	}

	// kind=ui 不参与 agent 装配:inject.versions 同样必须为空。
	ui := &PluginManifest{ID: "u", Version: "0.1.0", Kind: "ui",
		Inject: Inject{Versions: map[string]string{"fs": ">=1.0.0"}},
		UI:     &Spec{APIVersion: APIVersion, Entry: "E"}}
	if err := ui.ValidateAgent(); err == nil {
		t.Fatal("kind=ui 带 inject.versions 应报错")
	}
}
