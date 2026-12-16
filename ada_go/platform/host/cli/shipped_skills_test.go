package cli

// 随包技能的一致性: ada_go/skills/ 下的每个目录都必须有 SKILL.md,
// 头部能解析出 name 与 description,正文非空,且不超过 skill_show 的 24 KiB 上限。
//
// 这些目录由 scripts/package.ps1 复制到 <包>/workspace/.ada/skills,模型通过
// skill_list / skill_show 读它们;头部写坏了不会报错,只会让技能在清单里退化成
// "没有描述",所以在这里守一道。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 应随包发布的技能 id。少一个就是发布包缺能力,不是"没用到"。
var shippedSkillIDs = []string{"ada-context-injection", "ada-plugin-authoring", "problem-solving"}

// parseSkillHead 按 skill-helper 的规则解析 SKILL.md 头部:
// 以 --- 开头、到下一个 --- 结束;每行是 key: value(值单行)。
func parseSkillHead(t *testing.T, raw string) (map[string]string, string) {
	t.Helper()
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	text = strings.TrimPrefix(text, "\uFEFF")
	meta := map[string]string{}
	if !strings.HasPrefix(text, "---\n") {
		return meta, text
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return meta, text
	}
	head := text[4 : 4+end]
	body := strings.TrimLeft(text[4+end+4:], "\n")
	lineRE := regexp.MustCompile(`^([A-Za-z0-9_.-]+)\s*:\s*(.*)$`)
	for _, line := range strings.Split(head, "\n") {
		m := lineRE.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		value := strings.TrimSpace(m[2])
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		meta[strings.ToLower(m[1])] = value
	}
	return meta, body
}

// TestShippedSkills 守住随包技能的格式与清单:目录 → SKILL.md → 头部/正文。
func TestShippedSkills(t *testing.T) {
	root := filepath.Join("..", "..", "..", "skills")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("读不到随包技能目录 %s: %v", root, err)
	}

	seen := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		seen[id] = true
		raw, err := os.ReadFile(filepath.Join(root, id, "SKILL.md"))
		if err != nil {
			t.Fatalf("技能 %s 缺少 SKILL.md: %v", id, err)
		}
		if len(raw) > 24<<10 {
			t.Fatalf("技能 %s 的 SKILL.md 有 %d 字节,超过 skill_show 的 24 KiB 上限", id, len(raw))
		}
		meta, body := parseSkillHead(t, string(raw))
		if strings.TrimSpace(meta["name"]) == "" {
			t.Fatalf("技能 %s 的头部缺少 name(目录名可作为兜底,但清单里会没有可读名称)", id)
		}
		if strings.TrimSpace(meta["description"]) == "" {
			t.Fatalf("技能 %s 的头部缺少 description(清单里会显示「没有描述」)", id)
		}
		if strings.TrimSpace(meta["version"]) == "" {
			t.Fatalf("技能 %s 的头部缺少 version 元数据", id)
		}
		if strings.TrimSpace(body) == "" {
			t.Fatalf("技能 %s 只有头部没有正文", id)
		}
	}

	for _, id := range shippedSkillIDs {
		if !seen[id] {
			t.Fatalf("随包技能 %s 缺失(应发布: %s)", id, strings.Join(shippedSkillIDs, ", "))
		}
	}
}
