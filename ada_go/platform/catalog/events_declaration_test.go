package catalog

// 内置 TS 插件 events 声明覆盖守卫(下沉批0):源码里
// ctx.waterfall/ctx.emit 注册的事件必须在清单 events 段
// 声明——bridge 运行期按声明校验,漏声明内置插件装配即
// 报错,这里静态先拦。反向(声明了没注册)只警告不拦:
// 条件注册(autoInject 关闭时不注册)是合法形态。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	tsWaterfallCall = regexp.MustCompile(`ctx\.waterfall\(\s*(?:"([^"]+)"|(EVENT_[A-Z_]+))`)
	tsEmitCall      = regexp.MustCompile(`ctx\.emit\(\s*(?:"([^"]+)"|(EVENT_[A-Z_]+))`)
	tsEventConst    = regexp.MustCompile(`const (EVENT_[A-Z_]+) = "([^"]+)"`)
)

func TestBuiltinTSPluginsDeclareEvents(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "plugin.ts" {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if strings.Contains(rel, "plugin-helper") {
			return nil // 文档字符串示例,不是注册
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		src := string(raw)
		consts := map[string]string{}
		for _, m := range tsEventConst.FindAllStringSubmatch(src, -1) {
			consts[m[1]] = m[2]
		}
		collect := func(re *regexp.Regexp) []string {
			var out []string
			for _, m := range re.FindAllStringSubmatch(src, -1) {
				ev := m[1]
				if ev == "" {
					ev = consts[m[2]]
				}
				if ev == "" {
					t.Errorf("%s 的事件名无法静态解析(%q):内置插件事件名须为字面量或 EVENT_* 常量", rel, m[0])
					continue
				}
				out = append(out, ev)
			}
			return out
		}
		waterfalls := collect(tsWaterfallCall)
		emits := collect(tsEmitCall)
		if len(waterfalls)+len(emits) == 0 {
			return nil
		}
		mfRaw, merr := os.ReadFile(filepath.Join(filepath.Dir(path), "plugin.json"))
		if merr != nil {
			t.Errorf("%s 注册 waterfall/emit 但读不到 plugin.json: %v", rel, merr)
			return nil
		}
		var mf struct {
			Events *struct {
				Waterfall []string `json:"waterfall"`
				Emit      []string `json:"emit"`
			} `json:"events"`
		}
		if jerr := json.Unmarshal(mfRaw, &mf); jerr != nil {
			t.Errorf("%s 的 plugin.json 解析失败: %v", rel, jerr)
			return nil
		}
		declared := func(list []string, ev string) bool {
			for _, v := range list {
				if v == ev {
					return true
				}
			}
			return false
		}
		for _, ev := range waterfalls {
			if mf.Events == nil || !declared(mf.Events.Waterfall, ev) {
				t.Errorf("%s 注册 waterfall %q 但清单 events.waterfall 未声明:补声明(第三方同口径需 consent)", rel, ev)
			}
		}
		for _, ev := range emits {
			if mf.Events == nil || !declared(mf.Events.Emit, ev) {
				t.Errorf("%s 派发 emit %q 但清单 events.emit 未声明:补声明(第三方同口径需 consent)", rel, ev)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
