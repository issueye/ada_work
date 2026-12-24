package plugin_test

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// 服务版本声明的语义校验:约束/版本语法非法在解析期报错并点名服务,
// 旧清单(无版本字段)不受影响。
func TestServiceVersionManifestParse(t *testing.T) {
	ok := `{"id":"p","version":"0.1.0","kind":"go",
		"inject":{"required":["fs"],"versions":{"fs":">=2.0.0"}},
		"provide":["llm"],"provideVersions":{"llm":"2.1.0"}}`
	m, err := plugin.Parse([]byte(ok), "")
	if err != nil {
		t.Fatalf("合法版本声明应解析通过: %v", err)
	}
	if m.ProvideVersions["llm"] != "2.1.0" || m.Inject.Versions["fs"] != ">=2.0.0" {
		t.Fatalf("版本声明丢失: %+v", m)
	}

	legacy := `{"id":"p","version":"0.1.0","kind":"go","inject":{"required":["fs"]},"provide":["llm"]}`
	if _, err := plugin.Parse([]byte(legacy), ""); err != nil {
		t.Fatalf("旧清单应解析通过: %v", err)
	}

	bad := map[string]string{
		"非法约束": `{"id":"p","version":"0.1.0","kind":"go",
			"inject":{"required":["fs"],"versions":{"fs":"^2.0.0"}}}`,
		"未知服务约束": `{"id":"p","version":"0.1.0","kind":"go",
			"inject":{"required":["fs"],"versions":{"nope":">=1.0.0"}}}`,
		"非法提供版本": `{"id":"p","version":"0.1.0","kind":"go",
			"inject":{},"provide":["llm"],"provideVersions":{"llm":"2"}}`,
		"未知服务版本": `{"id":"p","version":"0.1.0","kind":"go",
			"inject":{},"provide":["llm"],"provideVersions":{"nope":"1.0.0"}}`,
	}
	for name, src := range bad {
		if _, err := plugin.Parse([]byte(src), ""); err == nil {
			t.Fatalf("%s 应解析失败", name)
		} else if !strings.Contains(err.Error(), "EPLUGINMANIFEST") {
			t.Fatalf("%s 错误应带清单错误码: %v", name, err)
		}
	}
}
