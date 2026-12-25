package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// skillDetailBodyLimit 是能力明细里展示的 SKILL.md 正文上限。完整读取仍是
// skill-helper 的职责；这里只为界面详情兜底，避免一个超大文件拖慢渲染。
const skillDetailBodyLimit = 128 << 10

// SkillDetail 是能力抽屉里一个技能的完整明细。
type SkillDetail struct {
	SkillInfo
	// Body 是去掉 frontmatter 的 Markdown 正文。
	Body string `json:"body"`
	// Dir 是技能目录的宿主路径，详情里作为“位置”展示。
	Dir       string `json:"dir,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// SkillDetail 按作用域 + 目录名读取一个技能并带回正文。界面必须用 scope+id
// 精确定位：同名技能可以同时存在于工作区、编排目录与机器人私有目录。
func (a *App) SkillDetail(b *Bot, scope, id string) (*SkillDetail, error) {
	if b == nil {
		return nil, fmt.Errorf("当前会话没有绑定机器人")
	}
	id = strings.TrimSpace(id)
	if id == "" || id == "." || id == ".." || filepath.Base(id) != id || strings.ContainsAny(id, `/\`) {
		return nil, fmt.Errorf("技能目录名非法: %q", id)
	}
	for _, root := range a.SkillDirs(a.EffectiveWorkspace(b), b.ID) {
		if root.scope != scope {
			continue
		}
		dir := filepath.Join(root.dir, id)
		info, ok := readSkill(dir, id)
		if !ok {
			continue
		}
		raw, truncated, err := readSkillDetailRaw(dir)
		if err != nil {
			return nil, err
		}
		info.Scope = scope
		if name, desc, version := parseSkillHead(raw); name != "" || desc != "" || version != "" {
			if name != "" {
				info.Name = name
			}
			if desc != "" {
				info.Description = desc
			}
			if version != "" {
				info.Version = version
			}
		}
		return &SkillDetail{
			SkillInfo: info, Body: strings.TrimSpace(skillBodyText(raw)), Dir: dir, Truncated: truncated,
		}, nil
	}
	return nil, fmt.Errorf("技能 %s/%s 不存在或已不可读", scope, id)
}

// readSkillDetailRaw 读取完整 SKILL.md，最多多读 1 字节判断是否截断。
func readSkillDetailRaw(dir string) (string, bool, error) {
	for _, name := range []string{"SKILL.md", "skill.md"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(f, skillDetailBodyLimit+1))
		_ = f.Close()
		if rerr != nil {
			return "", false, fmt.Errorf("读取技能正文失败: %w", rerr)
		}
		truncated := len(data) > skillDetailBodyLimit
		if truncated {
			data = data[:skillDetailBodyLimit]
		}
		return string(data), truncated, nil
	}
	return "", false, fmt.Errorf("技能缺少 SKILL.md")
}

// skillBodyText 去掉 frontmatter 并归一换行；与 skill-helper 的读取结果一致。
func skillBodyText(raw string) string {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	if strings.HasPrefix(text, "---\n") {
		if end := strings.Index(text[4:], "\n---"); end >= 0 {
			text = text[4+end+4:]
		}
	}
	return strings.TrimLeft(text, "\n")
}
