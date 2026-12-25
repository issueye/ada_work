package hostmod_test

// 对外 API 文档覆盖率门禁(批 H5):ada:* 宿主模块的每个命名空间与
// shim export 名必须出现在技能 ts-api.md 或 SDK 类型参考
// (sdk/ts/modules.d.ts)。新增模块/导出先补文档,否则插件作者
// 只能逆向 shim 源码才知道能调什么。核心模块 ada:store/ada:tool
// 的同款门禁在 platform/bridge。

import (
	"os"
	"regexp"
	"testing"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_jsrt/pluginhost"
)

var shimExportRe = regexp.MustCompile(`export (?:async )?function ([A-Za-z_$][A-Za-z0-9_$]*)|export (?:const|let|class) ([A-Za-z_$][A-Za-z0-9_$]*)`)

// shimExports 抽 shim 源码的 export 名。抽不到任何导出视为 shim
// 形态变了,调用方应红而不是静默放行。
func shimExports(shim string) []string {
	var out []string
	for _, m := range shimExportRe.FindAllStringSubmatch(shim, -1) {
		name := m[1]
		if name == "" {
			name = m[2]
		}
		out = append(out, name)
	}
	return out
}

func TestShimExportsDocumented(t *testing.T) {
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
	// 贡献者 14 个 + pluginhost 自带的 ada:env = 注册表 15 命名空间。
	modules := append([]pluginhost.HostModule{pluginhost.EnvModule()}, hostmod.Contributors()...)
	if len(modules) < 15 {
		t.Fatalf("宿主模块抽取异常:只拿到 %d 个,贡献者自注册可能未被链接进测试二进制", len(modules))
	}
	total := 0
	for _, m := range modules {
		ns := m.Namespace()
		if !regexp.MustCompile(`ada:` + regexp.QuoteMeta(ns) + `\b`).MatchString(docs) {
			t.Errorf("宿主模块 ada:%s 未出现在技能 ts-api.md,请在 %s §4 补一行(用途/host 白名单写法)", ns, tsAPI)
		}
		exports := shimExports(m.Shim())
		if len(exports) == 0 {
			t.Errorf("ada:%s 的 shim 抽不到 export,shim 形态可能已变,请同步更新抽取正则", ns)
			continue
		}
		for _, name := range exports {
			total++
			if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(docs) {
				t.Errorf("ada:%s 的导出 %q 未出现在技能 ts-api.md 或 SDK modules.d.ts,请在 %s §4 补它的签名/用途(或先补 %s 类型)",
					ns, name, tsAPI, sdk)
			}
		}
	}
	if total < 40 {
		t.Fatalf("shim export 抽取异常:总共只抽到 %d 个,抽取正则可能已失效", total)
	}
}
