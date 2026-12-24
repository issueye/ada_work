package loader

import (
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// 清单版本声明到内核门控的投影:下界 → MinVersion、上界 → MaxVersion、
// provideVersions → 主版本表;无声明时全 nil(旧清单行为不变)。
func TestVersionProjection(t *testing.T) {
	m := &plugin.Manifest{
		ID: "p", Version: "0.1.0", Kind: "ts",
		Inject: plugin.Inject{
			Required: []string{"fs"},
			Optional: []string{"telemetry"},
			Versions: map[string]string{"fs": ">=2.0.0", "telemetry": "<3.0.0"},
		},
		Provide:         []string{"llm"},
		ProvideVersions: map[string]string{"llm": "2.1.0"},
	}
	if got := injectMinVersions(m); got["fs"] != 2 || len(got) != 1 {
		t.Fatalf("MinVersion 投影不正确: %v", got)
	}
	if got := injectMaxVersions(m); got["telemetry"] != 3 || len(got) != 1 {
		t.Fatalf("MaxVersion 投影不正确: %v", got)
	}
	if got := provideMajors(m); got["llm"] != 2 || len(got) != 1 {
		t.Fatalf("provide 主版本投影不正确: %v", got)
	}

	legacy := &plugin.Manifest{ID: "p", Version: "0.1.0", Kind: "ts"}
	if injectMinVersions(legacy) != nil || injectMaxVersions(legacy) != nil || provideMajors(legacy) != nil {
		t.Fatal("旧清单投影应全为 nil")
	}
}
