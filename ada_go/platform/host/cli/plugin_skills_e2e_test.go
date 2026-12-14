package cli

// 端到端:源码里的 bot-helper 清单声明了技能,展开后能读到真实文件。
// 这条守住「清单写的 ${PLUGIN_PATH} 与磁盘布局对得上」——
// 声明和文件对不上时,前面所有单元测试都不会红。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

func TestBotHelperShipsBotGuideSkill(t *testing.T) {
	m, err := plugin.Load("../../../plugins/tool/bot-helper")
	if err != nil {
		t.Fatalf("读取 bot-helper 清单失败: %v", err)
	}
	if len(m.Skills) == 0 {
		t.Fatal("bot-helper 应声明自带技能")
	}
	var found bool
	for _, s := range m.Skills {
		if !strings.Contains(s.Name, "机器人") {
			continue
		}
		abs, err := s.ResolvePath(m.Dir)
		if err != nil {
			t.Fatalf("展开技能路径失败: %v", err)
		}
		if !filepath.IsAbs(abs) {
			t.Fatalf("展开后应是绝对路径: %q", abs)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			t.Fatalf("技能文件应真实存在(%s): %v", abs, err)
		}
		body := string(data)
		// 说明书必须讲清「先查模板再用 key」这条流程。
		for _, want := range []string{"bot_template_list", "template="} {
			if !strings.Contains(body, want) {
				t.Fatalf("说明书缺少 %q:\n%s", want, body)
			}
		}
		found = true
	}
	if !found {
		t.Fatalf("没找到机器人说明书技能: %+v", m.Skills)
	}
}

// TestPluginHelperShipsAuthoringSkill 守住 plugin-helper 的插件编写技能:
// 分级说明(SKILL.md + references/*)必须都在,而且 SKILL.md 不能什么都自己扛——
// 它得把读者按需求分流到具体的那一份引用上。
func TestPluginHelperShipsAuthoringSkill(t *testing.T) {
	m, err := plugin.Load("../../../plugins/tool/plugin-helper")
	if err != nil {
		t.Fatalf("读取 plugin-helper 清单失败: %v", err)
	}
	if len(m.Skills) != 1 {
		t.Fatalf("plugin-helper 应声明一个自带技能: %+v", m.Skills)
	}
	skill := m.Skills[0]
	abs, err := skill.ResolvePath(m.Dir)
	if err != nil {
		t.Fatalf("展开技能路径失败: %v", err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("技能文件应真实存在(%s): %v", abs, err)
	}
	body := string(data)
	// SKILL.md 是指南:它要给出入口(三类归属 + 接入五步),而不是把 API 全抄进来。
	for _, want := range []string{"plugin_scaffold", "plugin_preset", "references/ts-api.md", "references/ui-plugin.md"} {
		if !strings.Contains(body, want) {
			t.Fatalf("SKILL.md 缺少 %q:\n%s", want, body)
		}
	}

	// 引用的每一份文件都要真的在:写文档最容易漏掉的就是这一步。
	dir := filepath.Dir(abs)
	for _, ref := range []string{
		"references/manifest.md",
		"references/ts-api.md",
		"references/ui-plugin.md",
		"references/aui.md",
		"references/examples.md",
		"references/pitfalls.md",
	} {
		if !strings.Contains(body, ref) {
			t.Fatalf("SKILL.md 没有指向 %s", ref)
		}
		p := filepath.Join(dir, filepath.FromSlash(ref))
		info, serr := os.Stat(p)
		if serr != nil {
			t.Fatalf("%s 应真实存在: %v", ref, serr)
		}
		if info.Size() == 0 {
			t.Fatalf("%s 是空文件", ref)
		}
	}

	// 分级引入:SKILL.md 要明显短于各引用之和,否则等于没有拆分。
	total := int64(len(data))
	for _, ref := range []string{"ts-api.md", "ui-plugin.md", "aui.md"} {
		info, serr := os.Stat(filepath.Join(dir, "references", ref))
		if serr != nil {
			t.Fatalf("%s 应真实存在: %v", ref, serr)
		}
		total += info.Size()
	}
	if int64(len(data))*100/total > 35 {
		t.Fatalf("SKILL.md 占全部文档的 %d%%,超过 35%%:它应该是入口,细节放引用里",
			int64(len(data))*100/total)
	}
}

// TestToolHelperShipsGuideSkill 守住 tool-helper 自带说明:工具索引与
// tool_find / tool_exec 的用法、以及「不能绕过策略、不能自调用」这两条边界
// 必须在正文里,否则模型只能靠猜。
func TestToolHelperShipsGuideSkill(t *testing.T) {
	m, err := plugin.Load("../../../plugins/tool/tool-helper")
	if err != nil {
		t.Fatalf("读取 tool-helper 清单失败: %v", err)
	}
	if len(m.Skills) != 1 {
		t.Fatalf("tool-helper 应声明一个自带技能: %+v", m.Skills)
	}
	abs, err := m.Skills[0].ResolvePath(m.Dir)
	if err != nil {
		t.Fatalf("展开技能路径失败: %v", err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("技能文件应真实存在(%s): %v", abs, err)
	}
	body := string(data)
	for _, want := range []string{"tool_find", "tool_exec", "deny", "tool-result-cap", "上下文注入 · 工具索引"} {
		if !strings.Contains(body, want) {
			t.Fatalf("说明书缺少 %q:\n%s", want, body)
		}
	}
}
