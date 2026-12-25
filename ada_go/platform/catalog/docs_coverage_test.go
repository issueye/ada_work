package catalog

// 对外 API 文档覆盖率门禁(批 H5):新增对外 API 而技能文档没写,
// 这里必须红,并指出缺哪个、应补哪个文件。覆盖面:manifest 全字段、
// preset 全字段、inject/provide 服务名全集、plugin-helper 工具名。
// 其余面落在各自模块的同名门禁旁(hostmod/bridge 的 ada:* shim、
// host/cli 与 adat 的子命令、ada_chat 的 hello 方法/槽位/bus 限额)。
//
// 判定口径是「静态抽取 + 文档包含」:只守存在性,不守参数/返回形状
// 的完整性——形状靠评审与技能配方本身。抽取为空/过少也红,防正则
// 腐烂后门禁静默失效。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/preset"
	ap "github.com/issueye/ada_plugin"
)

// skillRef 是技能参考目录(相对本包)。技能是模型照做的操作手册,
// 合法值表以它为单源;docs 侧契约不在本门禁重复断言。
const skillRef = "../../plugins/tool/plugin-helper/skills/plugin-authoring/references"

func readDoc(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", path, err)
	}
	return string(raw)
}

// jsonFields 反射枚举 struct 的 json 字段名(跳过 "-")。
func jsonFields(v any) []string {
	typ := reflect.TypeOf(v)
	var out []string
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name != "" && name != "-" {
			out = append(out, name)
		}
	}
	return out
}

// TestManifestFieldsDocumented:plugin.json 并集 struct 的每个 json
// 字段(含 inject/ui/slots/assets 等嵌套段)必须出现在技能
// manifest.md。新增字段先补字段表(内部/legacy 字段标注口径),
// 再加 struct,否则作者只能逆向源码才知道能写什么。
func TestManifestFieldsDocumented(t *testing.T) {
	doc := readDoc(t, filepath.Join(skillRef, "manifest.md"))
	fields := map[string]bool{}
	for _, v := range []any{
		ap.PluginManifest{}, ap.Inject{}, ap.Skill{}, ap.RuntimeSpec{},
		ap.Spec{}, ap.Slot{}, ap.Asset{},
	} {
		for _, f := range jsonFields(v) {
			fields[f] = true
		}
	}
	if len(fields) < 40 {
		t.Fatalf("manifest 字段抽取异常:只抽到 %d 个,反射枚举可能已失效", len(fields))
	}
	for f := range fields {
		if !strings.Contains(doc, f) {
			t.Errorf("manifest 字段 %q 未出现在技能 manifest.md,请在 %s 的字段表补一行(说明用途/合法值/是否内部字段)",
				f, filepath.Join(skillRef, "manifest.md"))
		}
	}
}

// TestPresetFieldsDocumented:preset struct 的每个 json 字段必须以
// 反引号形式出现在技能 preset.md(preset 未知字段严格拒绝,作者
// 拼错只能靠这张表)。
func TestPresetFieldsDocumented(t *testing.T) {
	doc := readDoc(t, filepath.Join(skillRef, "preset.md"))
	fields := jsonFields(preset.Preset{})
	if len(fields) < 5 {
		t.Fatalf("preset 字段抽取异常:只抽到 %v", fields)
	}
	for _, f := range fields {
		if !strings.Contains(doc, "`"+f+"`") {
			t.Errorf("preset 字段 %q 未出现在技能 preset.md,请在 %s 补字段说明",
				f, filepath.Join(skillRef, "preset.md"))
		}
	}
}

// TestProvideServicesDocumented:各内置插件 plugin.json 的 provide
// 聚合即 inject 合法服务名全集,必须逐个以反引号形式出现在技能
// manifest.md 的服务表。新增服务提供者时同步补表(谁提供/何时需要)。
func TestProvideServicesDocumented(t *testing.T) {
	doc := readDoc(t, filepath.Join(skillRef, "manifest.md"))
	root := filepath.Join("..", "..", "plugins")
	services := map[string]bool{}
	for _, cat := range CatalogCategories {
		entries, err := os.ReadDir(filepath.Join(root, cat))
		if err != nil {
			t.Fatalf("读插件分类目录 %s 失败: %v", cat, err)
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, cat, e.Name(), "plugin.json"))
			if err != nil {
				continue // 无清单的目录由 catalog 一致性测试守,这里只聚合
			}
			var m struct {
				Provide []string `json:"provide"`
			}
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("解析 %s/%s/plugin.json 失败: %v", cat, e.Name(), err)
			}
			for _, s := range m.Provide {
				services[s] = true
			}
		}
	}
	if len(services) < 20 {
		t.Fatalf("provide 服务抽取异常:只聚合到 %d 个,plugin.json 布局可能已变", len(services))
	}
	names := make([]string, 0, len(services))
	for s := range services {
		names = append(names, s)
	}
	sort.Strings(names)
	for _, s := range names {
		if !strings.Contains(doc, "`"+s+"`") {
			t.Errorf("服务 %q 是某内置插件的 provide,但技能 manifest.md 服务表没有它,请在 %s §3.1 补一行(提供者/何时 inject)",
				s, filepath.Join(skillRef, "manifest.md"))
		}
	}
}

// TestPluginHelperToolsDocumented:plugin-helper 注册的每个工具名
// 必须出现在技能 SKILL.md。工具名从 TS 源码静态抽取(行首
// ctx.tool({ name: ... } 形态;技能速览字符串里的示例不算注册)。
func TestPluginHelperToolsDocumented(t *testing.T) {
	skill := readDoc(t, "../../plugins/tool/plugin-helper/skills/plugin-authoring/SKILL.md")
	re := regexp.MustCompile(`(?m)^\s*ctx\.tool\(\s*\n\s*\{\s*\n\s*name:\s*"([a-z_]+)"`)
	tools := map[string]bool{}
	for _, f := range []string{"plugin.ts", "activate.ts"} {
		src := readDoc(t, filepath.Join("../../plugins/tool/plugin-helper", f))
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			tools[m[1]] = true
		}
	}
	if len(tools) < 6 {
		t.Fatalf("plugin-helper 工具抽取异常:只抽到 %v,ctx.tool 注册形态可能已变,请同步更新抽取正则", tools)
	}
	for name := range tools {
		if !strings.Contains(skill, name) {
			t.Errorf("plugin-helper 工具 %q 未出现在技能 SKILL.md,请在技能里补它的用途/参数/何时调",
				name)
		}
	}
}
