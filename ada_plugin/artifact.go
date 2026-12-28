// Package ada_plugin 的产物契约:ui.manifest.json 的形状、规范化摘要与磁盘校验。
//
// format 3(批2,前端插件 mygo-tsx 重构):产物形态从 ada_t 的
// plan/module/style/i18n 文件集换成 ada_tsx 的单 bundle(ui.moebc,
// moejs 字节码)+ 组件→入口模块表。uiDigest 随之重定义:canonical
// 含 format/compiler/runtime/entry/components/files 全部字段,
// 摘要带域分隔前缀;未知字段在解析期拒绝(DisallowUnknownFields),
// 不许「字段不进摘要却被运行时读」的静默换义。
//
// 旧 format 2 产物与旧签名明示失效:Verify/ParseSignature 直接报
// 「已失效,需重新打包并重新签名」,不做兼容解释、不静默换义。
// ada_t 的旧预编译路径保留自己的 legacy 清单形状(ada_t/internal/
// compile),只服务过渡期源码插件的本地构建,不再是签名对象。
package ada_plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ArtifactFormat 是 ui.manifest.json 的格式版本。format 3 = ada_tsx
// bundle 形态;format 2(ada_t plan/module 形态)已失效。
const ArtifactFormat = 3

// CompilerID / RuntimeID 是 format 3 产物必须声明的编译器/运行时
// 标识(形如 name/major)。它们进 canonical 摘要:换编译器或运行时
// 大版本重打包,uiDigest 必变,旧签名自动失效。宿主只接受同名同
// major;小版本差异由发布方写进标识尾巴(如 ada_tsx/1.2)仍可
// 区分摘要,但不阻断装载。
const (
	CompilerID = "ada_tsx/1"
	RuntimeID  = "ada_tsx-runtime/1"
)

// UIRuntimeSurface 是 consent 权限面里的运行时标识(ui.apiVersion +
// 运行时):同名 ui.capabilities 在不同运行时下权力不同(ada_t 受限
// 表达式 vs ada_tsx 完整 JS),运行时变化必须重新 consent。
const UIRuntimeSurface = "ada_tsx/api2"

// BundleName 是 format 3 产物里唯一的字节码 bundle 文件名。
const BundleName = "ui.moebc"

// CodeArtifact 是产物校验失败的错误码(与 ada_t 的诊断码一致)。
const CodeArtifact = "EUIARTIFACT"

// FileEntry 是产物文件表的一项。
type FileEntry struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// ComponentEntry 是一个组件的入口模块。Module 是 bundle 内的入口
// 模块路径(如 "Hello.tsx"、"panels/Hello.tsx"):宿主按槽位以该
// 模块为入口挂载(ada_tsx App.ViewFunc(module)),组件的 default
// export 即槽位视图。相对导入模块已编进 bundle,不再单独列表。
type ComponentEntry struct {
	Name   string `json:"name"`
	Module string `json:"module"`
}

// Manifest 是 ui.manifest.json(format 3)的内容。
type Manifest struct {
	Format     int              `json:"format"`
	Compiler   string           `json:"compiler"`
	Runtime    string           `json:"runtime"`
	Entry      string           `json:"entry"`
	Components []ComponentEntry `json:"components"`
	Files      []FileEntry      `json:"files"`
	Digest     string           `json:"digest,omitempty"`
}

// canonical 是计算 uiDigest 的规范化视图:不含 digest 本身,字段
// 顺序固定,compiler/runtime 在内。解析侧 DisallowUnknownFields
// 保证清单里没有 canonical 之外的字段。
type canonical struct {
	Format     int              `json:"format"`
	Compiler   string           `json:"compiler"`
	Runtime    string           `json:"runtime"`
	Entry      string           `json:"entry"`
	Components []ComponentEntry `json:"components"`
	Files      []FileEntry      `json:"files"`
}

// ComputeDigest 返回 uiDigest("sha256:<hex>"):域分隔前缀 +
// canonical JSON 的 sha256。format 2 的摘要算法(无前缀、无
// compiler/runtime)已废弃,同产物算出的摘要必然不同。
func (m *Manifest) ComputeDigest() (string, error) {
	if m == nil {
		return "", fmt.Errorf("%s: 产物清单为 nil", CodeArtifact)
	}
	raw, err := json.Marshal(canonical{
		Format: m.Format, Compiler: m.Compiler, Runtime: m.Runtime,
		Entry: m.Entry, Components: m.Components, Files: m.Files,
	})
	if err != nil {
		return "", fmt.Errorf("%s: 清单无法序列化: %w", CodeArtifact, err)
	}
	h := sha256.New()
	h.Write([]byte("ada-ui-artifact-v3\n"))
	h.Write(raw)
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// ParseManifest 严格解析 ui.manifest.json:先探 format 给旧格式
// 明示失效错误,再 DisallowUnknownFields 全量解析并校验自洽
// (不读产物文件;digest 存在时必须与重算一致)。
func ParseManifest(data []byte) (*Manifest, error) {
	var probe struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("%s: 清单不是合法 JSON: %w", CodeArtifact, err)
	}
	if probe.Format != ArtifactFormat {
		return nil, errArtifactFormat(probe.Format)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: 清单含未知字段或形状非法(未知字段不进摘要,一律拒绝): %w", CodeArtifact, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%s: 清单 JSON 后有多余内容", CodeArtifact)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func errArtifactFormat(format int) error {
	if format == 2 {
		return fmt.Errorf("%s: 产物格式 2(ada_t plan/module 形态)已失效:请用 ada_tsx 重新打包(format %d)并重新签名,旧签名不再有效", CodeArtifact, ArtifactFormat)
	}
	return fmt.Errorf("%s: 产物格式 %d 不支持(当前 %d)", CodeArtifact, format, ArtifactFormat)
}

// ProbeArtifactFormat 只读 ui.manifest.json 的 format 字段,供宿主
// 路由(format 3 走 ada_tsx,旧格式走过渡路径或明示失效)。
// 文件不存在返回 (0, nil)。
func ProbeArtifactFormat(dir string) (int, error) {
	b, err := os.ReadFile(filepath.Join(dir, ArtifactName))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("%s: 读取 %s 失败: %w", CodeArtifact, ArtifactName, err)
	}
	var probe struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return 0, fmt.Errorf("%s: 清单不是合法 JSON: %w", CodeArtifact, err)
	}
	return probe.Format, nil
}

// validToolID 校验 compiler/runtime 标识与宿主同名同 major。
func validToolID(got, want, field string) error {
	name, major, ok := strings.Cut(got, "/")
	wantName, wantMajor, _ := strings.Cut(want, "/")
	if !ok || name != wantName {
		return fmt.Errorf("%s: %s %q 不认识(宿主是 %s)", CodeArtifact, field, got, want)
	}
	head, _, _ := strings.Cut(major, ".")
	n, err := strconv.Atoi(head)
	if err != nil || strconv.Itoa(n) != wantMajor {
		return fmt.Errorf("%s: %s %q 与宿主 %s 大版本不兼容,请用当前编译器重新打包", CodeArtifact, field, got, want)
	}
	return nil
}

// Validate 校验清单自洽(不读文件)。digest 存在时必须与重算结果一致。
func (m *Manifest) Validate() error {
	if m == nil {
		return fmt.Errorf("%s: 产物清单为 nil", CodeArtifact)
	}
	if m.Format != ArtifactFormat {
		return errArtifactFormat(m.Format)
	}
	if err := validToolID(m.Compiler, CompilerID, "compiler"); err != nil {
		return err
	}
	if err := validToolID(m.Runtime, RuntimeID, "runtime"); err != nil {
		return err
	}
	if err := validName(m.Entry, "entry"); err != nil {
		return fmt.Errorf("%s: %w", CodeArtifact, err)
	}
	seenFile := map[string]bool{}
	var bundle *FileEntry
	for i := range m.Files {
		f := &m.Files[i]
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
		if f.Name == BundleName {
			bundle = f
		}
	}
	if bundle == nil {
		return fmt.Errorf("%s: 产物缺少 bundle 文件 %s", CodeArtifact, BundleName)
	}
	if bundle.Bytes == 0 {
		return fmt.Errorf("%s: bundle 文件 %s 为空", CodeArtifact, BundleName)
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
		if err := validRelPath(c.Module); err != nil {
			return fmt.Errorf("%s: 组件 %s 的入口模块: %w", CodeArtifact, c.Name, err)
		}
	}
	if len(m.Components) == 0 {
		return fmt.Errorf("%s: 产物没有任何组件", CodeArtifact)
	}
	if _, ok := m.Component(m.Entry); !ok {
		return fmt.Errorf("%s: entry %q 不在组件表里", CodeArtifact, m.Entry)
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

// Component 按名查组件入口模块。
func (m *Manifest) Component(name string) (ComponentEntry, bool) {
	if m == nil {
		return ComponentEntry{}, false
	}
	for _, c := range m.Components {
		if c.Name == name {
			return c, true
		}
	}
	return ComponentEntry{}, false
}

// TotalBytes 是产物文件表声明的总字节数(限额判定用,不读文件)。
func (m *Manifest) TotalBytes() int64 {
	var n int64
	if m != nil {
		for _, f := range m.Files {
			n += int64(f.Bytes)
		}
	}
	return n
}

// Verify 读取并校验一个 UI 产物目录,返回清单与重算摘要。
func Verify(dir string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, ArtifactName))
	if err != nil {
		return nil, fmt.Errorf("%s: 读取 %s 失败: %w", CodeArtifact, ArtifactName, err)
	}
	m, err := ParseManifest(b)
	if err != nil {
		return nil, err
	}
	if m.Digest == "" {
		return nil, fmt.Errorf("%s: 清单缺少 digest", CodeArtifact)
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
	return m, nil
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
