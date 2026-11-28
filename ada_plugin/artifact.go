// Package ada_plugin 的产物契约:ui.manifest.json 的形状、规范化摘要与磁盘校验。
//
// 同一份产物必须能被发布端(ada_t 编译)、安装端(ada_go 验签)、
// 桌面装载端(ada_t 预编译装载)用**同一套字段**读出,否则「安装端不编译」就是空话。
package ada_plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PlanVersion 是 RenderPlan 与 widget 树的版本号;与 widget.PlanVersion 一致。
const PlanVersion = 1

// ArtifactFormat 是 ui.manifest.json 的格式版本(与 planVersion 分开:
// AST 没变,但产物清单从「只有 plan/module」扩到含 style/i18n/模块表)。
const ArtifactFormat = 2

// CodeArtifact 是产物校验失败的错误码(与 ada_t 的诊断码一致)。
const CodeArtifact = "EUIARTIFACT"

// FileEntry 是产物文件表的一项。
type FileEntry struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// ComponentEntry 是一个组件的产物文件。Module 是原始模块名(如 "Hello.aui.js"),
// ModuleFile 是落盘文件名(如 "Hello.module.js"):运行时按模块名挂载,磁盘按
// 内容寻址/可读命名,两者不能混。
type ComponentEntry struct {
	Name       string `json:"name"`
	Plan       string `json:"plan"`
	Module     string `json:"module"`
	ModuleFile string `json:"moduleFile"`
	Style      string `json:"style,omitempty"`
	I18n       string `json:"i18n,omitempty"`
}

// ModuleEntry 是相对导入模块:Path 是原始相对路径,File 是落盘文件名。
type ModuleEntry struct {
	Path string `json:"path"`
	File string `json:"file"`
}

// Manifest 是 ui.manifest.json 的内容。
type Manifest struct {
	Format      int              `json:"format"`
	PlanVersion int              `json:"planVersion"`
	Entry       string           `json:"entry"`
	Components  []ComponentEntry `json:"components"`
	Modules     []ModuleEntry    `json:"modules,omitempty"`
	Files       []FileEntry      `json:"files"`
	Digest      string           `json:"digest,omitempty"`
}

// canonical 是计算摘要的规范化视图:不含 digest 本身,字段顺序固定。
type canonical struct {
	Format      int              `json:"format"`
	PlanVersion int              `json:"planVersion"`
	Entry       string           `json:"entry"`
	Components  []ComponentEntry `json:"components"`
	Modules     []ModuleEntry    `json:"modules,omitempty"`
	Files       []FileEntry      `json:"files"`
}

// ComputeDigest 返回清单的规范化摘要("sha256:<hex>")。
func (m *Manifest) ComputeDigest() (string, error) {
	if m == nil {
		return "", fmt.Errorf("%s: 产物清单为 nil", CodeArtifact)
	}
	raw, err := json.Marshal(canonical{
		Format: m.Format, PlanVersion: m.PlanVersion, Entry: m.Entry,
		Components: m.Components, Modules: m.Modules, Files: m.Files,
	})
	if err != nil {
		return "", fmt.Errorf("%s: 清单无法序列化: %w", CodeArtifact, err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Validate 校验清单自洽(不读文件)。digest 存在时必须与重算结果一致。
func (m *Manifest) Validate() error {
	if m == nil {
		return fmt.Errorf("%s: 产物清单为 nil", CodeArtifact)
	}
	if m.Format != ArtifactFormat {
		return fmt.Errorf("%s: 产物格式 %d 不支持(当前 %d)", CodeArtifact, m.Format, ArtifactFormat)
	}
	if m.PlanVersion != PlanVersion {
		return fmt.Errorf("%s: planVersion %d 不支持(当前 %d)", CodeArtifact, m.PlanVersion, PlanVersion)
	}
	if err := validName(m.Entry, "entry"); err != nil {
		return fmt.Errorf("%s: %w", CodeArtifact, err)
	}
	seenFile := map[string]bool{}
	for _, f := range m.Files {
		if !safeArtifactName(f.Name) {
			return fmt.Errorf("%s: 含非法文件名 %q", CodeArtifact, f.Name)
		}
		if seenFile[f.Name] {
			return fmt.Errorf("%s: 文件名重复 %q", CodeArtifact, f.Name)
		}
		seenFile[f.Name] = true
		if len(f.SHA256) != 64 || !isHex(f.SHA256) {
			return fmt.Errorf("%s: 文件 %s 的 sha256 非法", CodeArtifact, f.Name)
		}
		if f.Bytes < 0 {
			return fmt.Errorf("%s: 文件 %s 的字节数不能为负", CodeArtifact, f.Name)
		}
	}
	seenComp := map[string]bool{}
	for _, c := range m.Components {
		if err := validName(c.Name, "components"); err != nil {
			return fmt.Errorf("%s: 组件名 %q 非法", CodeArtifact, c.Name)
		}
		if seenComp[c.Name] {
			return fmt.Errorf("%s: 组件 %q 重复", CodeArtifact, c.Name)
		}
		seenComp[c.Name] = true
		for field, name := range map[string]string{
			"plan": c.Plan, "moduleFile": c.ModuleFile, "style": c.Style, "i18n": c.I18n,
		} {
			if name != "" && !seenFile[name] {
				return fmt.Errorf("%s: 组件 %s 的 %s 文件 %q 不在 files 表里", CodeArtifact, c.Name, field, name)
			}
		}
		if strings.TrimSpace(c.Module) == "" {
			return fmt.Errorf("%s: 组件 %s 缺少 module 名", CodeArtifact, c.Name)
		}
	}
	if len(m.Components) == 0 {
		return fmt.Errorf("%s: 产物没有任何组件", CodeArtifact)
	}
	entryFound := false
	for _, c := range m.Components {
		if c.Name == m.Entry {
			entryFound = true
			break
		}
	}
	if !entryFound {
		return fmt.Errorf("%s: entry %q 不在组件表里", CodeArtifact, m.Entry)
	}
	seenMod := map[string]bool{}
	for _, mod := range m.Modules {
		if err := validRelPath(mod.Path); err != nil {
			return fmt.Errorf("%s: 模块路径: %w", CodeArtifact, err)
		}
		if seenMod[mod.Path] {
			return fmt.Errorf("%s: 模块路径重复 %q", CodeArtifact, mod.Path)
		}
		seenMod[mod.Path] = true
		if !seenFile[mod.File] {
			return fmt.Errorf("%s: 模块 %s 的文件 %q 不在 files 表里", CodeArtifact, mod.Path, mod.File)
		}
	}
	if m.Digest != "" {
		want, err := m.ComputeDigest()
		if err != nil {
			return err
		}
		if m.Digest != want {
			return fmt.Errorf("%s: manifest 摘要不符", CodeArtifact)
		}
	}
	return nil
}

// Verify 读取并校验一个 UI 产物目录,返回清单与重算摘要。
func Verify(dir string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, ArtifactName))
	if err != nil {
		return nil, fmt.Errorf("%s: 读取 %s 失败: %w", CodeArtifact, ArtifactName, err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: 清单不是合法 JSON: %w", CodeArtifact, err)
	}
	want, err := m.ComputeDigest()
	if err != nil {
		return nil, err
	}
	if m.Digest == "" {
		return nil, fmt.Errorf("%s: 清单缺少 digest", CodeArtifact)
	}
	if m.Digest != want {
		return nil, fmt.Errorf("%s: 清单 digest 不符", CodeArtifact)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	for _, f := range m.Files {
		raw, err := os.ReadFile(filepath.Join(dir, f.Name))
		if err != nil {
			return nil, fmt.Errorf("%s: 产物 %s 缺失: %w", CodeArtifact, f.Name, err)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != f.SHA256 {
			return nil, fmt.Errorf("%s: 产物 %s 摘要不符", CodeArtifact, f.Name)
		}
		if len(raw) != f.Bytes {
			return nil, fmt.Errorf("%s: 产物 %s 字节数不符", CodeArtifact, f.Name)
		}
	}
	return &m, nil
}

// IsDigest 判断字符串是否形如 "sha256:<64 hex>"。
func IsDigest(s string) bool {
	return digestPattern.MatchString(s)
}

func safeArtifactName(name string) bool {
	if name == "" || filepath.IsAbs(name) || strings.ContainsAny(name, `/\:`) {
		return false
	}
	return name != "." && name != ".."
}

func validRelPath(p string) error {
	if p == "" || strings.Contains(p, `\`) || strings.Contains(p, ":") {
		return fmt.Errorf("路径 %q 非法", p)
	}
	if strings.HasPrefix(p, "/") {
		return fmt.Errorf("路径 %q 不能是绝对路径", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("路径 %q 含非法路径段", p)
		}
	}
	return nil
}

func isHex(s string) bool {
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
