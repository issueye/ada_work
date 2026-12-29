package catalog

// llm/request 优先级登记表守卫(下沉批0):seam/llm
// RequestPriorities 是单一登记处。TS 插件引用不了 Go 常量,
// 写同名常量 LLM_REQUEST_PRIORITY,本测试逐件对账数值;
// 任一内置插件在 llm/request 注册处写裸数字优先级、或新
// 插件注册 llm/request 却没进登记表,这里直接红——插队必须
// 先登记并写清相对理由。

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

var (
	tsPriorityDecl = regexp.MustCompile(`const LLM_REQUEST_PRIORITY = (-?\d+)`)
	tsBarePriority = regexp.MustCompile(`priority:\s*-?\d+`)
	goBarePriority = regexp.MustCompile(`llmRequestPriority\s*=\s*-?\d+`)
	pluginJSONID   = regexp.MustCompile(`"id"\s*:\s*"([^"]+)"`)
)

func TestRequestPriorityRegistry(t *testing.T) {
	// 登记表自身:降序、插件不重复、职责非空。
	seen := map[string]bool{}
	for i, e := range llm.RequestPriorities {
		if seen[e.Plugin] || e.Role == "" {
			t.Fatalf("登记表条目重复或缺职责: %+v", e)
		}
		seen[e.Plugin] = true
		if i > 0 && llm.RequestPriorities[i-1].Priority < e.Priority {
			t.Fatalf("登记表应按优先级降序: %+v 在 %+v 之后", e, llm.RequestPriorities[i-1])
		}
	}
	// 历史数值逐一等价(下沉批0 不改顺序行为)。
	for plugin, want := range map[string]int{
		"bus-helper": 260, "context-inject": 200, "robot-tool-face": 200,
		"background-helper": 150, "robot-dispatch": 130, "memory-helper": 120,
		"skill-helper": 100, "tool-helper": 90, "reasoning-budget": 0,
	} {
		if got, ok := llm.RequestPriorityOf(plugin); !ok || got != want {
			t.Fatalf("%s 登记优先级应为 %d,实际 %d(ok=%v)", plugin, want, got, ok)
		}
	}

	root, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if d.Name() != "plugin.ts" && !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		src := string(raw)
		rel, _ := filepath.Rel(root, path)
		if d.Name() == "plugin.ts" {
			if !strings.Contains(src, `"llm/request"`) && !strings.Contains(src, `EVENT_REQUEST = "llm/request"`) {
				return nil
			}
			// plugin-helper 的文档字符串示例不算注册。
			if strings.Contains(rel, "plugin-helper") {
				return nil
			}
			mf, merr := os.ReadFile(filepath.Join(filepath.Dir(path), "plugin.json"))
			if merr != nil {
				t.Errorf("%s 注册 llm/request 但读不到 plugin.json: %v", rel, merr)
				return nil
			}
			idm := pluginJSONID.FindSubmatch(mf)
			if idm == nil {
				t.Errorf("%s 的 plugin.json 缺 id", rel)
				return nil
			}
			id := string(idm[1])
			want, ok := llm.RequestPriorityOf(id)
			if !ok {
				t.Errorf("插件 %s 注册 llm/request 但未进 seam/llm 登记表(%s):先登记再引用", id, rel)
				return nil
			}
			dm := tsPriorityDecl.FindStringSubmatch(src)
			if dm == nil {
				t.Errorf("插件 %s 缺 LLM_REQUEST_PRIORITY 常量声明(%s)", id, rel)
				return nil
			}
			if got, _ := strconv.Atoi(dm[1]); got != want {
				t.Errorf("插件 %s 的 LLM_REQUEST_PRIORITY=%d 与登记表 %d 不一致(%s)", id, got, want, rel)
			}
			if tsBarePriority.MatchString(src) {
				t.Errorf("插件 %s 在注册处写了裸数字优先级(%s):引用 LLM_REQUEST_PRIORITY", id, rel)
			}
			return nil
		}
		if strings.Contains(src, "llm.EventRequest") && goBarePriority.MatchString(src) {
			t.Errorf("%s 写了裸 llmRequestPriority 魔法数:引用 seam/llm 登记表常量", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
