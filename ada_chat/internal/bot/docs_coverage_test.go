package bot

// 对外 API 文档覆盖率门禁(批 H5):hello 登记表的每个静态反向方法
// 与动态方法族前缀必须出现在技能 host-methods.md。作者声明
// hostMethods 白名单时靠这张表判断合法值;新增方法先补表
// (参数/返回/优先用工具面的标注),再加登记。
//
// plugin.activate 不在登记表(机器人进程同进程拦截),它的门禁
// 在 ada_go/platform/host/rpc,与方法常量同处。

import (
	"os"
	"strings"
	"testing"
)

func TestHelloMethodsDocumented(t *testing.T) {
	const ref = "../../../ada_go/plugins/tool/plugin-helper/skills/plugin-authoring/references/host-methods.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	doc := string(raw)
	methods := map[string]bool{}
	prefixes := map[string]bool{}
	for _, e := range helloExtensions {
		for _, m := range e.Methods {
			methods[m] = true
		}
		for _, m := range e.GatewayMethods {
			methods[m] = true
		}
		if e.Prefix != "" {
			prefixes[e.Prefix] = true
		}
	}
	if len(methods) < 37 || len(prefixes) < 2 {
		t.Fatalf("hello 登记抽取异常:方法 %d 个、前缀 %d 个,登记表形态可能已变", len(methods), len(prefixes))
	}
	for m := range methods {
		if !strings.Contains(doc, m) {
			t.Errorf("反向方法 %q 已登记但未出现在技能 host-methods.md,请在 %s 补一行(参数/返回/优先用哪个工具面)", m, ref)
		}
	}
	for p := range prefixes {
		// 文档里以通配形态写(host.pty.*),登记表里是前缀(host.pty.)。
		if !strings.Contains(doc, p+"*") {
			t.Errorf("动态方法族 %q* 已登记但未出现在技能 host-methods.md,请在 %s 补一节(分级:内部/专用/通用)", p, ref)
		}
	}
}
