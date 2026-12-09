package bridge_test

// 插件自带技能要出现在模型看到的技能清单里。
//
// 链路:插件清单声明 {name, description, path} → 宿主展开 ${PLUGIN_PATH}、
// 读好正文 → skill-helper 的 pluginSkills 配置 → skill_list / skill_show。
// 后半段在这里验:前半段(宿主读文件)见 platform/host/cli 的测试。

import (
	"strings"
	"testing"

	"path/filepath"

	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// TestSkillHelperShowsPluginSkills 守住插件技能出现在清单里,且名/描述来自清单。
func TestSkillHelperShowsPluginSkills(t *testing.T) {
	ws := t.TempDir()
	_, reg := mountSkillHelper(t, ws, map[string]any{
		"pluginSkills": []map[string]any{{
			"name":        "机器人使用说明",
			"description": "新建机器人前先读",
			"path":        "/plugin/bot-helper/skills/bot-guide/SKILL.md",
			"plugin":      "bot-helper",
			"body":        "# 机器人使用说明\n\n先查模板。",
		}},
	})

	res := pluginCall(t, reg, "skill_list", map[string]any{})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("skill_list 应成功: %+v", res)
	}
	text := resultText(res)
	for _, want := range []string{"机器人使用说明", "新建机器人前先读"} {
		if !strings.Contains(text, want) {
			t.Fatalf("清单缺少 %q:\n%s", want, text)
		}
	}
}

// TestSkillHelperShowsPluginSkillBody 守住 skill_show 能读到插件技能的正文。
func TestSkillHelperShowsPluginSkillBody(t *testing.T) {
	ws := t.TempDir()
	_, reg := mountSkillHelper(t, ws, map[string]any{
		"pluginSkills": []map[string]any{{
			"name":   "机器人使用说明",
			"path":   "/plugin/bot-helper/skills/bot-guide/SKILL.md",
			"plugin": "bot-helper",
			"body":   "# 机器人使用说明\n\n先查模板再建。",
		}},
	})

	res := pluginCall(t, reg, "skill_show", map[string]any{"name": "机器人使用说明"})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("skill_show 应成功: %+v", res)
	}
	if !strings.Contains(resultText(res), "先查模板再建") {
		t.Fatalf("应返回插件技能正文:\n%s", resultText(res))
	}
}

// TestSkillHelperSameNameAcrossScopes 守住同名技能在多个作用域下各占一行,
// 且裸名查找时**工作区优先**——用户在工作区改过的那份就是他想要的。
func TestSkillHelperSameNameAcrossScopes(t *testing.T) {
	ws := t.TempDir()
	// 工作区里放一个与插件技能同名(bot-guide)的技能。
	writeFile(t, filepath.Join(ws, "skills", "bot-guide", "SKILL.md"),
		"---\nname: 我改过的说明\ndescription: 本机版本\n---\n\n本机正文\n")

	_, reg := mountSkillHelper(t, ws, map[string]any{
		"pluginSkills": []map[string]any{{
			"name":        "机器人使用说明",
			"description": "插件版本",
			"path":        "/plugin/bot-helper/skills/bot-guide/SKILL.md",
			"plugin":      "bot-helper",
			"body":        "插件正文",
		}},
	})

	res := pluginCall(t, reg, "skill_list", map[string]any{})
	text := resultText(res)
	// 两个作用域各一行:同名不等于同 id。
	for _, want := range []string{"workspace/bot-guide", "plugin/bot-guide"} {
		if !strings.Contains(text, want) {
			t.Fatalf("清单应同时列出 %q:\n%s", want, text)
		}
	}
	// 裸名解析到工作区那份。
	show := pluginCall(t, reg, "skill_show", map[string]any{"name": "bot-guide"})
	if got := resultText(show); !strings.Contains(got, "本机正文") {
		t.Fatalf("裸名应解析到工作区版本:\n%s", got)
	}
	// 带作用域时能精确取到插件那份。
	show = pluginCall(t, reg, "skill_show", map[string]any{"name": "plugin/bot-guide"})
	if got := resultText(show); !strings.Contains(got, "插件正文") {
		t.Fatalf("带作用域应取到插件版本:\n%s", got)
	}
}
