package app

// skill_meta.go 是技能来源边车:每个技能目录下的 .ada-skill.json。
//
// 为什么需要它:回顾会自动生成技能,而「自动生成的」和「用户手写的」必须有区别,
// 否则定期自检无法安全地合并/归档。边车不进 SKILL.md 正文,避免污染模型读到的内容;
// contentHash 用来判断用户是否改过文件——改过就不再自动处理。
//
// 没有边车的旧技能按 unknown 处理:只报告,不自动合并/删除。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SkillMetaFile 是技能来源边车的文件名(与 SKILL.md 同目录)。
const SkillMetaFile = ".ada-skill.json"

// 技能来源。unknown 表示旧技能或手工放进目录、没有边车的条目。
const (
	SkillOriginRetrospect = "retrospect"
	SkillOriginRole       = "role"
	SkillOriginUser       = "user"
	SkillOriginImport     = "import"
	SkillOriginUnknown    = "unknown"
)

// SkillMeta 是来源边车的内容。
type SkillMeta struct {
	Version int    `json:"version"`
	Origin  string `json:"origin"`
	// CreatedAt 是首次写入时间;LastUsedAt/UsageCount 由 skill_show 回填。
	CreatedAt   time.Time `json:"createdAt,omitempty"`
	SourceTurns []string  `json:"sourceTurns,omitempty"`
	// ContentHash 是写入时的 SKILL.md 指纹;当前文件不同即视为用户改过。
	ContentHash string    `json:"contentHash,omitempty"`
	LastUsedAt  time.Time `json:"lastUsedAt,omitempty"`
	UsageCount  int       `json:"usageCount,omitempty"`
	// Locked 由用户标记:不再参与自动自检动作。
	Locked bool `json:"locked,omitempty"`
	// MergedFrom 记录合并来源(自检执行器写入,便于回溯)。
	MergedFrom []string `json:"mergedFrom,omitempty"`
	// Curator 是最近一次自检的摘要;失败与跳过也记录,便于诊断。
	Curator SkillCuratorMeta `json:"curator,omitempty"`
}

// SkillCuratorMeta 是自检对该技能留下的最近一次记录。
type SkillCuratorMeta struct {
	LastCheckAt time.Time `json:"lastCheckAt,omitempty"`
	LastAction  string    `json:"lastAction,omitempty"`
	LastReason  string    `json:"lastReason,omitempty"`
}

// ValidSkillOrigin 判断来源值是否合法;空值归一成 unknown。
func ValidSkillOrigin(origin string) bool {
	switch origin {
	case SkillOriginRetrospect, SkillOriginRole, SkillOriginUser, SkillOriginImport, SkillOriginUnknown:
		return true
	}
	return false
}

// normalizeSkillOrigin 把空值/未知值归一到 unknown。
func normalizeSkillOrigin(origin string) string {
	origin = strings.TrimSpace(origin)
	if ValidSkillOrigin(origin) {
		return origin
	}
	return SkillOriginUnknown
}

// SkillContentHash 返回 SKILL.md 内容的 sha256 指纹。
func SkillContentHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ReadSkillMeta 读取技能目录的来源边车;文件不存在返回 found=false。
func ReadSkillMeta(dir string) (SkillMeta, bool, error) {
	if strings.TrimSpace(dir) == "" {
		return SkillMeta{}, false, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, SkillMetaFile))
	if err != nil {
		if os.IsNotExist(err) {
			return SkillMeta{}, false, nil
		}
		return SkillMeta{}, false, fmt.Errorf("读取技能边车失败: %w", err)
	}
	var meta SkillMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		// 边车损坏不阻塞技能使用:按「未知来源/已编辑」处理,只报告。
		return SkillMeta{Origin: SkillOriginUnknown, ContentHash: ""}, false, nil
	}
	meta.Origin = normalizeSkillOrigin(meta.Origin)
	return meta, true, nil
}

// WriteSkillMeta 原子写技能来源边车(同目录临时文件 + rename)。
func WriteSkillMeta(dir string, meta SkillMeta) error {
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("技能目录为空")
	}
	meta.Version = 1
	meta.Origin = normalizeSkillOrigin(meta.Origin)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建技能目录失败: %w", err)
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("编码技能边车失败: %w", err)
	}
	path := filepath.Join(dir, SkillMetaFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("写入技能边车失败: %w", err)
	}
	return os.Rename(tmp, path)
}

// SkillMetaMatches 判断边车记录的指纹与当前文件是否一致。
// 没有记录指纹(旧边车)视为不一致,调用方应按「已编辑」保守处理。
func SkillMetaMatches(meta SkillMeta, currentHash string) bool {
	if strings.TrimSpace(meta.ContentHash) == "" || strings.TrimSpace(currentHash) == "" {
		return false
	}
	return meta.ContentHash == currentHash
}
