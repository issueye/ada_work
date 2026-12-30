package plugins

// 对外 API 文档覆盖率门禁(批 H5):宿主注册的每个 UI 槽位必须以
// 全名出现在技能 ui-plugin.md §1 全集表(缩写如 `.center` 不算,
// 作者照抄缩写会装载失败)。新增槽位先补表(位置/形态/打开方式),
// 再加 registeredSlots。

import (
	"os"

	"github.com/issueye/ada_plugin"
	"strings"
	"testing"
)

func TestSlotsDocumented(t *testing.T) {
	const ref = "../../../ada_go/plugins/tool/plugin-helper/skills/plugin-authoring/references/ui-plugin.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	doc := string(raw)
	// 18 = 现行槽位全集(composer.stats 已随输入区去重整删)。
	if len(registeredSlots) < 18 {
		t.Fatalf("槽位抽取异常:registeredSlots 只有 %d 个,清单可能被拆散,请收敛回可枚举清单", len(registeredSlots))
	}
	seen := map[string]bool{}
	for _, slot := range registeredSlots {
		if seen[slot] {
			t.Errorf("槽位 %q 在 registeredSlots 里重复登记", slot)
		}
		seen[slot] = true
		if !strings.Contains(doc, "`"+slot+"`") {
			t.Errorf("槽位 %q 已注册但未以全名出现在技能 ui-plugin.md,请在 %s §1 全集表补一行(位置/形态/打开方式)", slot, ref)
		}
	}
}

// 批 3 贡献面 host.* 服务必须出现在技能 ui-plugin.md(作者靠
// 服务表声明 ui.capabilities,拼错会被宿主拒绝装载)。
func TestContribHostServicesDocumented(t *testing.T) {
	const ref = "../../../ada_go/plugins/tool/plugin-helper/skills/plugin-authoring/references/ui-plugin.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v", ref, err)
	}
	doc := string(raw)
	for _, svc := range contribHostServices {
		if !strings.Contains(doc, "`"+svc+"`") {
			t.Errorf("贡献服务 %q 未出现在技能 ui-plugin.md,请补服务表与 §3.3/§3.4", svc)
		}
	}
}

// check 槽位门禁全集(ada_plugin.KnownSlots)与宿主注册表同源:
// 两边任一增删槽位而另一边没跟,此测试先红。
func TestKnownSlotsMatchRegistered(t *testing.T) {
	if len(ada_plugin.KnownSlots) != len(registeredSlots) {
		t.Fatalf("KnownSlots %d 个 vs registeredSlots %d 个", len(ada_plugin.KnownSlots), len(registeredSlots))
	}
	for _, slot := range registeredSlots {
		if !ada_plugin.IsKnownSlot(slot) {
			t.Errorf("宿主槽位 %q 不在 ada_plugin.KnownSlots(check 会误拦)", slot)
		}
	}
}
