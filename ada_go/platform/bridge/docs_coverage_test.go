package bridge

// 对外 API 文档覆盖率门禁(批 H5):核心模块 ada:store / ada:tool
// 的每个 export 名必须出现在技能 ts-api.md 或 SDK 类型参考。
// 贡献者模块(15 命名空间)的同款门禁在 platform/hostmod。

import (
	"os"
	"regexp"
	"testing"
)

func TestCoreModuleExportsDocumented(t *testing.T) {
	const tsAPI = "../../plugins/tool/plugin-helper/skills/plugin-authoring/references/ts-api.md"
	const sdk = "../../sdk/ts/modules.d.ts"
	docs := ""
	for _, p := range []string{tsAPI, sdk} {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", p, err)
		}
		docs += string(raw) + "\n"
	}
	exportRe := regexp.MustCompile(`export (?:async )?function ([A-Za-z_$][A-Za-z0-9_$]*)|export (?:const|let|class) ([A-Za-z_$][A-Za-z0-9_$]*)`)
	for mod, shim := range map[string]string{"ada:store": storeModuleJS, "ada:tool": toolModuleJS} {
		if !regexp.MustCompile(regexp.QuoteMeta(mod) + `\b`).MatchString(docs) {
			t.Errorf("核心模块 %s 未出现在技能 ts-api.md,请在 %s 补一节", mod, tsAPI)
		}
		matches := exportRe.FindAllStringSubmatch(shim, -1)
		if len(matches) == 0 {
			t.Errorf("%s 的 shim 抽不到 export,shim 形态可能已变,请同步更新抽取正则", mod)
			continue
		}
		for _, m := range matches {
			name := m[1]
			if name == "" {
				name = m[2]
			}
			if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(docs) {
				t.Errorf("%s 的导出 %q 未出现在技能 ts-api.md 或 SDK modules.d.ts,请在 %s 补它的签名/用途", mod, name, tsAPI)
			}
		}
	}
}
