// Package uipack 是前端插件 format 3 打包工具(批3):把 ui 目录的
// 真 TSX 源码一键打成 ui.moebc bundle + ui.manifest.json,并可签名。
//
// 作者面(与技能 plugin-authoring 同口径):
//   - 组件 = ui 目录下 <组件名>.tsx,default export 函数组件;
//   - 元素/原语从 "mygo/ui" 导入,宿主面从 "mygo/go" 导入
//     (host.dispatch("host.x.y", ...) 异步调用,方法名即
//     ui.capabilities 声明的能力名);
//   - 相对导入的 .ts/.tsx 一并编进 bundle。
//
// 打包流程:解析 plugin.json → 定位组件文件 → 作者面扫描(旧
// ada_t 语法/未声明能力/裸 import 直接报错,不产出半成品)→
// BuildBundle(组件表全部入口)→ 写 ui.moebc + ui.manifest.json
// (format 3,digest 规范化摘要)→ 回写 plugin.json 的 ui.digest →
// 可选签名:移除旧签名后用 install.VerifyDir 算组合摘要(与安装
// 验签同一口径),ada_plugin.Sign 写 plugin.sig.json(format 3)。
package uipack

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/platform/check"
	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_plugin"
	tsx "github.com/issueye/ada_tsx"
)

// Options 是 Pack 的开关。
type Options struct {
	// SignKey 非空时打包后签名(plugin.sig.json format 3)。
	SignKey ed25519.PrivateKey
	// KeyID 是签名密钥 id(验签端 keyring 的键);签名时必填。
	KeyID string
	// WriteTypes 时在 ui 目录生成 ada-plugin.d.ts(作者面类型声明:
	// mygo/ui 元素 props + mygo/go 宿主面,dispatch 方法联合类型
	// 来自 ui.capabilities)。
	WriteTypes bool
}

// Result 是打包结果。
type Result struct {
	ID         string
	Version    string
	UIDir      string // 相对插件目录
	Entry      string
	Components []ada_plugin.ComponentEntry
	BundlePath string
	BundleSize int
	Digest     string // uiDigest(sha256:...)
	Signed     bool
	Payload    string // 签名时的组合摘要
	TypesPath  string
	Warnings   []string
}

// Pack 打包 dir 处的插件(必须带 ui 段)。失败不写半成品产物:
// 扫描/编译全过后才落盘。
func Pack(dir string, opts Options) (*Result, error) {
	m, err := plugin.Load(dir)
	if err != nil {
		return nil, err
	}
	if m.UI == nil {
		return nil, fmt.Errorf("uipack: 插件 %s 没有 ui 段,无可打包(纯后端插件不需要 ada pack)", m.ID)
	}
	if m.UI.APIVersion != ada_plugin.APIVersion {
		return nil, fmt.Errorf("uipack: 插件 %s 的 ui.apiVersion=%d,当前 %d:先把清单升到 apiVersion %d(ada_tsx 作者面)再打包",
			m.ID, m.UI.APIVersion, ada_plugin.APIVersion, ada_plugin.APIVersion)
	}
	uiDir := filepath.Join(dir, m.UI.UIDir())
	components, err := ComponentModules(uiDir, m)
	if err != nil {
		return nil, err
	}
	// 作者面扫描:旧语法/未声明能力/裸 import 在打包期就报错,
	// 不等装载期。复用 ada check 的 Diagnose 口径,只取 ui 相关项。
	problems, warnings := check.Diagnose(m)
	var uiProblems []string
	for _, p := range problems {
		if strings.HasPrefix(p, "UI ") {
			uiProblems = append(uiProblems, p)
		}
	}
	if len(uiProblems) > 0 {
		return nil, fmt.Errorf("uipack: 作者面扫描未过:\n  - %s", strings.Join(uiProblems, "\n  - "))
	}

	entries := make([]string, 0, len(components))
	for _, c := range components {
		if c.Name != m.UI.Entry {
			entries = append(entries, c.Module)
		}
	}
	entryModule := ""
	for _, c := range components {
		if c.Name == m.UI.Entry {
			entryModule = c.Module
		}
	}
	bundle, err := tsx.BuildBundle(tsx.BuildOptions{
		Dir:            uiDir,
		Entry:          entryModule,
		Entries:        entries,
		VirtualExports: tsx.PluginVirtualExports(),
	})
	if err != nil {
		return nil, fmt.Errorf("uipack: 编译 %s 的 UI 失败: %w", m.ID, err)
	}
	if len(bundle) == 0 {
		return nil, fmt.Errorf("uipack: 编译 %s 的 UI 产出空 bundle", m.ID)
	}

	sum := sha256.Sum256(bundle)
	artifact := &ada_plugin.Manifest{
		Format:     ada_plugin.ArtifactFormat,
		Compiler:   ada_plugin.CompilerID,
		Runtime:    ada_plugin.RuntimeID,
		Entry:      m.UI.Entry,
		Components: components,
		Files: []ada_plugin.FileEntry{{
			Name:   ada_plugin.BundleName,
			SHA256: hex.EncodeToString(sum[:]),
			Bytes:  len(bundle),
		}},
	}
	digest, err := artifact.ComputeDigest()
	if err != nil {
		return nil, err
	}
	artifact.Digest = digest
	if err := artifact.Validate(); err != nil {
		return nil, err
	}

	res := &Result{
		ID: m.ID, Version: m.Version, UIDir: m.UI.UIDir(),
		Entry: m.UI.Entry, Components: components,
		BundlePath: filepath.Join(uiDir, ada_plugin.BundleName),
		BundleSize: len(bundle), Digest: digest,
		Warnings: warnings,
	}
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(res.BundlePath, bundle, 0o644); err != nil {
		return nil, err
	}
	rawArtifact, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(uiDir, ada_plugin.ArtifactName), append(rawArtifact, '\n'), 0o644); err != nil {
		return nil, err
	}
	// 回写 ui.digest:签名要求清单带产物摘要(见 install.VerifyDir)。
	if err := writeUIDigest(dir, digest); err != nil {
		return nil, err
	}
	if opts.WriteTypes {
		res.TypesPath = filepath.Join(uiDir, TypesName)
		if err := os.WriteFile(res.TypesPath, []byte(Types(m)), 0o644); err != nil {
			return nil, err
		}
	}
	if len(opts.SignKey) > 0 {
		payload, err := sign(dir, opts.SignKey, opts.KeyID)
		if err != nil {
			return nil, err
		}
		res.Signed = true
		res.Payload = payload
	}
	return res, nil
}

// ComponentModules 按清单组件表在 uiDir 里定位每个组件的入口模块:
// 组件名 X 对应文件 X.tsx(递归唯一;同名多处报错请作者改名)。
// 组件表 = ui.entry + ui.components + 槽位引用的组件(去重,entry
// 在首位,其余按名排序,产物可复现)。
func ComponentModules(uiDir string, m *plugin.Manifest) ([]ada_plugin.ComponentEntry, error) {
	names := map[string]bool{}
	if m.UI.Entry != "" {
		names[m.UI.Entry] = true
	}
	for _, c := range m.UI.Components {
		names[c] = true
	}
	for _, s := range m.UI.Slots {
		if s.Component != "" {
			names[s.Component] = true
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("uipack: 插件 %s 的 ui 段没有 entry/components", m.ID)
	}
	found := map[string][]string{}
	err := filepath.WalkDir(uiDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		base := d.Name()
		ext := filepath.Ext(base)
		if ext != ".tsx" && ext != ".jsx" {
			return nil
		}
		name := strings.TrimSuffix(base, ext)
		if !names[name] {
			return nil
		}
		rel, rerr := filepath.Rel(uiDir, path)
		if rerr != nil {
			return rerr
		}
		found[name] = append(found[name], filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []ada_plugin.ComponentEntry
	var missing []string
	for name := range names {
		mods := found[name]
		switch {
		case len(mods) == 0:
			missing = append(missing, name)
		case len(mods) > 1:
			sort.Strings(mods)
			return nil, fmt.Errorf("uipack: 组件 %s 在 ui 目录有多份源码(%s),请保留一份或改名", name, strings.Join(mods, ", "))
		default:
			out = append(out, ada_plugin.ComponentEntry{Name: name, Module: mods[0]})
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("uipack: 组件 %s 的源码不存在:期望 %s 下有 %s.tsx(default export 函数组件)",
			strings.Join(missing, "/"), uiDir, strings.Join(missing, ".tsx / "))
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Name == m.UI.Entry) != (out[j].Name == m.UI.Entry) {
			return out[i].Name == m.UI.Entry
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// writeUIDigest 把 ui.digest 回写进 plugin.json。只动 ui.digest
// 一个键:用有序保留的通用 map 解析,MarshalIndent 重写(键序
// 变化可接受,清单语义不变);其余字段原样保留。
func writeUIDigest(dir, digest string) error {
	path := filepath.Join(dir, "plugin.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("uipack: 解析 plugin.json 失败: %w", err)
	}
	ui, _ := doc["ui"].(map[string]any)
	if ui == nil {
		return fmt.Errorf("uipack: plugin.json 缺少 ui 段")
	}
	if ui["digest"] == digest {
		return nil
	}
	ui["digest"] = digest
	doc["ui"] = ui
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o644)
}

// sign 用私钥签名:先移除旧签名文件,再以 install.VerifyDir
// (不要求签名)的组合摘要为签名对象——与安装验签同一口径,
// 后端编译摘要/extras/assets 分量全在内。返回组合摘要。
func sign(dir string, priv ed25519.PrivateKey, keyID string) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("uipack: 私钥长度非法(需要 ed25519 私钥)")
	}
	if strings.TrimSpace(keyID) == "" {
		return "", fmt.Errorf("uipack: 签名需要 -key-id(验签端 keyring 的键名)")
	}
	sigPath := filepath.Join(dir, ada_plugin.SignatureFile)
	if err := os.Remove(sigPath); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	info, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		return "", fmt.Errorf("uipack: 签名前校验失败: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return "", err
	}
	sig := ada_plugin.Signature{
		Format:    ada_plugin.SignatureFormat,
		KeyID:     keyID,
		Algo:      "ed25519",
		Signature: base64.StdEncoding.EncodeToString(ada_plugin.Sign(priv, raw, info.Digest)),
		Digest:    info.Digest,
	}
	out, err := json.MarshalIndent(sig, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(sigPath, append(out, '\n'), 0o644); err != nil {
		return "", err
	}
	return info.Digest, nil
}

// ParsePrivateKey 解析签名私钥文件内容:base64 的 32 字节 seed 或
// 64 字节私钥,或 PEM PKCS#8。私钥只在本地签名用,不进插件包。
func ParsePrivateKey(data []byte) (ed25519.PrivateKey, error) {
	text := strings.TrimSpace(string(data))
	if strings.HasPrefix(text, "-----BEGIN") {
		return parsePEMPrivateKey(text)
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, fmt.Errorf("uipack: 私钥不是合法 base64/PEM: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("uipack: 私钥长度 %d 非法(需要 base64 的 32 字节 seed 或 64 字节 ed25519 私钥)", len(raw))
	}
}
