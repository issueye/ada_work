package bridge_test

// 插件自带技能要出现在模型看到的技能清单里。
//
// 链路:插件清单声明 {name, description, path} → 宿主展开 ${PLUGIN_PATH}、
// 读好正文 → skill-helper 的 pluginSkills 配置 → skill_list / skill_show。
// 后半段在这里验:前半段(宿主读文件)见 platform/host/cli 的测试。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// TestSkillHelperReadsPluginSkillSideFile 守住「渐进引入」的另一半:
// SKILL.md 只说清读哪一份,细节放在 references/*,模型按需用
// skill_show file= 取——那条路径要走 ada:fs 读宿主绝对路径,
// 所以生产的 readRoots 必须包含 <插件目录>/skills。
func TestSkillHelperReadsPluginSkillSideFile(t *testing.T) {
	ws := t.TempDir()
	pluginDir := t.TempDir()
	skillDir := filepath.Join(pluginDir, "skills", "guide")
	refDir := filepath.Join(skillDir, "references")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("# 指南\n\n细节见 references/api.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refPath := filepath.Join(refDir, "api.md")
	if err := os.WriteFile(refPath, []byte("# API\n\n这里是明细\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, reg := mountSkillHelper(t, ws, map[string]any{
		// 生产里 applySkillScopes 会把这些目录塞进 fs-local 的只读白名单。
		"fsReadRoots": []string{filepath.Join(pluginDir, "skills")},
		"pluginSkills": []map[string]any{{
			"name":        "写一个插件",
			"description": "先读这一份",
			"path":        filepath.ToSlash(skillPath),
			"plugin":      "plugin-helper",
			"body":        "# 指南\n\n细节见 references/api.md\n",
			"files":       []string{"references/api.md"},
		}},
	})

	// 清单里要能看到附带文件,否则模型不知道还有别的东西可读。
	res := pluginCall(t, reg, "skill_show", map[string]any{"name": "plugin/guide"})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("skill_show 应成功: %+v", res)
	}
	if got := resultText(res); !strings.Contains(got, "references/api.md") {
		t.Fatalf("正文应列出附带文件:\n%s", got)
	}

	// 按需读那一份。
	res = pluginCall(t, reg, "skill_show", map[string]any{
		"name": "plugin/guide", "file": "references/api.md",
	})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("读附带文件失败: %+v", res)
	}
	if got := resultText(res); !strings.Contains(got, "这里是明细") {
		t.Fatalf("应返回附带文件正文:\n%s", got)
	}
}

// TestSkillHelperSameNameAcrossScopes 守住同名技能在多个作用域下各占一行,
// 且裸名查找时**工作区优先**——用户在工作区改过的那份就是他想要的。
func TestSkillHelperSameNameAcrossScopes(t *testing.T) {
	ws := t.TempDir()
	// 工作区里放一个与插件技能同名(bot-guide)的技能。
	writeFile(t, filepath.Join(ws, ".ada", "skills", "bot-guide", "SKILL.md"),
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
