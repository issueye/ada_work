package app

// 对外 API 文档覆盖率门禁(批 H5):UI poll 正文截断上限是全栈
// 面板最易踩的坑(超长 JSON 被静默截断后 parse 失败),数值必须
// 出现在技能 fullstack.md 限额表。bus 其余限额的门禁在
// internal/bus。

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestBusUIPollClipDocumented(t *testing.T) {
	const ref = "../../../ada_go/plugins/tool/plugin-helper/skills/plugin-authoring/references/fullstack.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	want := fmt.Sprintf("%d rune", busUIPollTextRunes)
	if !strings.Contains(string(raw), want) {
		t.Errorf("UI poll 正文截断上限 %q 未出现在技能 fullstack.md,请在 %s §1 限额表写明并强调面板正文按此上限设计", want, ref)
	}
}
