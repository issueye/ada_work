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

// 批 3 贡献面限长数值必须出现在技能 ui-plugin.md §3.3/§3.4
// (超限明示报错,作者按上限设计,数值漂移会让插件白踩)。
func TestContribLimitsDocumented(t *testing.T) {
	const ref = "../../../ada_go/plugins/tool/plugin-helper/skills/plugin-authoring/references/ui-plugin.md"
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("读文档 %s 失败: %v(文档被移动时同步改本门禁的路径)", ref, err)
	}
	doc := string(raw)
	for _, want := range []string{
		fmt.Sprintf("每轮 ≤%d 段", PluginReportMaxSections),
		fmt.Sprintf("每插件 ≤%d 段", PluginReportMaxPerPlugin),
		fmt.Sprintf("标题 ≤%d 字", PluginReportTitleMaxRunes),
		fmt.Sprintf("每段 ≤%d 行", PluginReportMaxLines),
		fmt.Sprintf("每行 ≤%d 字", PluginReportLineMaxRunes),
		fmt.Sprintf("文本 ≤%d 字", PluginPreambleTextMaxRunes),
		fmt.Sprintf("每插件 ≤%d 段", PluginPreambleMaxPerPlugin),
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("贡献限长 %q 未出现在技能 ui-plugin.md,请在 §3.3/§3.4 写明", want)
		}
	}
}

// 批 4 语义声明/单源/结构化结论必须在技能手册可查:作者只读文档
// 就能声明 tags、知道词表单源与条目 Kind,不用读宿主源码猜判定。
func TestBatch4SemanticsDocumented(t *testing.T) {
	base := "../../../ada_go/plugins/tool/plugin-helper/skills/plugin-authoring/references/"
	cases := map[string][]string{
		"ts-api.md":       {`tags: ["write"]`, "未声明不猜", "BotEnvName", "HostReverseMethod", "ADA_BOT_PLANNER_MODEL"},
		"host-methods.md": {"seam/control", "HostReverseMethod"},
		"ui-plugin.md":    {"条目 `kind` 是核对类别", "`custom` 只认关联 plan 步证据"},
	}
	for file, wants := range cases {
		raw, err := os.ReadFile(base + file)
		if err != nil {
			t.Fatalf("读文档 %s 失败: %v", file, err)
		}
		for _, want := range wants {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s 缺少批 4 口径 %q,请同步技能手册", file, want)
			}
		}
	}
}
