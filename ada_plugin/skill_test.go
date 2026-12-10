package ada_plugin

// 插件自带技能的清单契约:名称/描述/路径三个字段,路径必须是绝对路径
// 或用 ${PLUGIN_PATH} 占位(展开后即绝对路径)。

import (
	"path/filepath"
	"strings"
	"testing"
)

// baseSkillManifest 是一份能通过 ValidateAgent 的最小清单。
func baseSkillManifest(skills ...Skill) *PluginManifest {
	return &PluginManifest{
		ID: "demo-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts",
		Skills: skills,
	}
}

// TestSkillScopePlaceholdersAccepted 守住四个作用域占位符:校验放行,
// 真正展开交给宿主(它才知道目录在哪)。
func TestSkillScopePlaceholdersAccepted(t *testing.T) {
	for _, ph := range []string{
		GlobalPathPlaceholder, WorkspacePathPlaceholder,
		BotPathPlaceholder, WorkspaceBotPathPlaceholder,
	} {
		m := baseSkillManifest(Skill{Name: "技能", Path: ph + "/demo/SKILL.md"})
		if err := m.ValidateAgent(); err != nil {
			t.Fatalf("%s 应通过校验: %v", ph, err)
		}
	}
}

// TestSkillUnknownPlaceholderRejected 守住拼错占位符:要报出那个名字,
// 而不是笼统地说「path 必须是绝对路径」——后者看不出是名字写错了。
func TestSkillUnknownPlaceholderRejected(t *testing.T) {
	m := baseSkillManifest(Skill{Name: "技能", Path: "${WORKSPACE_PATHS}/demo/SKILL.md"})
	err := m.ValidateAgent()
	if err == nil {
		t.Fatal("未知占位符应被拒绝")
	}
	if !strings.Contains(err.Error(), "${WORKSPACE_PATHS}") {
		t.Fatalf("错误信息应指出未知占位符,实际: %v", err)
	}
}

// TestSkillPathPlaceholderAccepted 守住主用法。
func TestSkillPathPlaceholderAccepted(t *testing.T) {
	m := baseSkillManifest(Skill{
		Name: "说明书", Description: "讲清楚", Path: PluginPathPlaceholder + "/skills/guide/SKILL.md",
	})
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("占位符路径应通过校验: %v", err)
	}
	pluginDir := t.TempDir()
	abs, err := m.Skills[0].ResolvePath(pluginDir)
	if err != nil {
		t.Fatalf("展开失败: %v", err)
	}
	if !filepath.IsAbs(abs) {
		t.Fatalf("展开后应是绝对路径: %q", abs)
	}
	if !strings.HasSuffix(filepath.ToSlash(abs), "/skills/guide/SKILL.md") {
		t.Fatalf("展开结果不对: %q", abs)
	}
}

// TestSkillPathAbsoluteAccepted 守住直接写绝对路径。
func TestSkillPathAbsoluteAccepted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "SKILL.md")
	m := baseSkillManifest(Skill{Name: "外部", Path: p})
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("绝对路径应通过校验: %v", err)
	}
	got, err := m.Skills[0].ResolvePath(t.TempDir())
	if err != nil {
		t.Fatalf("展开失败: %v", err)
	}
	if got != filepath.Clean(p) {
		t.Fatalf("绝对路径应原样使用: want %q got %q", p, got)
	}
}

// TestSkillPathRelativeRejected 守住裸相对路径被拒:
// 「相对于工作区」与「相对于插件目录」两种直觉指向不同文件,必须逼作者写清楚。
func TestSkillPathRelativeRejected(t *testing.T) {
	m := baseSkillManifest(Skill{Name: "坏", Path: "skills/guide/SKILL.md"})
	err := m.ValidateAgent()
	if err == nil {
		t.Fatal("裸相对路径应被拒绝")
	}
	if !strings.Contains(err.Error(), PluginPathPlaceholder) {
		t.Fatalf("错误信息应提示用占位符: %v", err)
	}
}

// TestSkillNameRequired 守住名称必填与去重。
func TestSkillNameRequired(t *testing.T) {
	if err := baseSkillManifest(Skill{Path: PluginPathPlaceholder + "/a.md"}).ValidateAgent(); err == nil {
		t.Fatal("缺 name 应被拒绝")
	}
	m := baseSkillManifest(
		Skill{Name: "同名", Path: PluginPathPlaceholder + "/a.md"},
		Skill{Name: "同名", Path: PluginPathPlaceholder + "/b.md"},
	)
	if err := m.ValidateAgent(); err == nil {
		t.Fatal("重名技能应被拒绝")
	}
}

// TestSkillPathRequired 守住 path 必填。
func TestSkillPathRequired(t *testing.T) {
	if err := baseSkillManifest(Skill{Name: "缺路径"}).ValidateAgent(); err == nil {
		t.Fatal("缺 path 应被拒绝")
	}
}

// TestSkillPlaceholderWithoutDir 守住「用了占位符但插件目录未知」的报错。
func TestSkillPlaceholderWithoutDir(t *testing.T) {
	s := Skill{Name: "x", Path: PluginPathPlaceholder + "/a.md"}
	if _, err := s.ResolvePath(""); err == nil {
		t.Fatal("插件目录未知时应报错")
	}
}
