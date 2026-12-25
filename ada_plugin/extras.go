package ada_plugin

// 插件目录附加文件的摘要:后端 Artifact 与 UI 产物之外的全部文件。
//
// 定义:插件目录递归下所有普通文件,减去已被其它分量覆盖的——
//   - 根 plugin.json(签名原文逐字节覆盖)与根 plugin.sig.json(签名本身,
//     计入会自引用;篡改它验签必失败);
//   - 调用方声明的 covered 集:TS 源码(进 backendDigest)、UI 产物清单
//     与文件表(进 uiDigest),见 UICoveredPaths。
// 其余一律是附加文件:数据/模型/skills/config.schema.json/package.json/
// artifact 文件/README/隐藏文件/node_modules 等,装载或运行时都可能被读,
// 必须进签名。空目录不进摘要(安装复制也不落盘空目录,无完整性语义)。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// 附加文件默认上限,与安装复制上限同口径;超限拒绝而非跳过——
// 大文件走 assets 下载机制,不进插件包。
const (
	DefaultMaxExtraFiles = 1000
	DefaultMaxExtraBytes = int64(16 << 20)
)

// UICoveredPaths 返回 UI 产物已被 uiDigest 覆盖的相对路径集(正斜杠):
// uiDir 下的 ui.manifest.json 与文件表内全部文件。uiDir 为 "." 表示与清单同目录。
// 清单外的文件不在集内,按附加文件计。
func UICoveredPaths(uiDir string, m *Manifest) map[string]bool {
	covered := map[string]bool{}
	if m == nil {
		return covered
	}
	join := func(name string) string {
		if uiDir == "" || uiDir == "." {
			return name
		}
		return path.Join(uiDir, name)
	}
	covered[join(ArtifactName)] = true
	for _, f := range m.Files {
		covered[join(f.Name)] = true
	}
	return covered
}

// ExtrasDigest 计算插件目录附加文件的摘要("sha256:<hex>");无附加文件返回 ""。
//
// covered 是已被后端/UI 分量覆盖的相对路径集(正斜杠);根 plugin.json 与
// plugin.sig.json 恒排除。maxFiles/maxBytes <= 0 时取默认上限,超限拒绝。
// 符号链接与非普通文件拒绝(与安装复制同口径);路径含反斜杠或大小写
// 折叠后重名拒绝(跨平台归一会撞名,摘要与落盘都会含糊)。
// 摘要按路径字节序确定性排序:每项喂「路径\0字节数\0内容 sha256 hex\n」。
func ExtrasDigest(dir string, covered map[string]bool, maxFiles int, maxBytes int64) (string, error) {
	if maxFiles <= 0 {
		maxFiles = DefaultMaxExtraFiles
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxExtraBytes
	}
	type extra struct {
		rel  string
		full string
		size int64
	}
	var extras []extra
	seenFold := map[string]string{}
	var total int64
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("plugin: 插件目录不允许符号链接: %s", rel)
		}
		if d.IsDir() {
			return nil // 空目录不进摘要;非空目录由其文件代表
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("plugin: 插件目录不允许非普通文件: %s", rel)
		}
		if rel == "plugin.json" || rel == SignatureFile || covered[rel] {
			return nil
		}
		if strings.Contains(rel, `\`) {
			return fmt.Errorf("plugin: 附加文件路径含反斜杠,跨平台归一会撞名: %s", rel)
		}
		if prev, dup := seenFold[strings.ToLower(rel)]; dup {
			return fmt.Errorf("plugin: 附加文件路径大小写折叠后重名: %s 与 %s", prev, rel)
		}
		seenFold[strings.ToLower(rel)] = rel
		info, err := d.Info()
		if err != nil {
			return err
		}
		extras = append(extras, extra{rel: rel, full: p, size: info.Size()})
		if len(extras) > maxFiles {
			return fmt.Errorf("plugin: 附加文件数超过上限 %d(大文件请走 assets 机制,不要塞进插件包)", maxFiles)
		}
		total += info.Size()
		if total > maxBytes {
			return fmt.Errorf("plugin: 附加文件总大小超过上限 %d 字节(大文件请走 assets 机制,不要塞进插件包)", maxBytes)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(extras) == 0 {
		return "", nil
	}
	sort.Slice(extras, func(i, j int) bool { return extras[i].rel < extras[j].rel })
	h := sha256.New()
	h.Write([]byte("ada-plugin-extras-v1\n"))
	for _, e := range extras {
		f, err := os.Open(e.full)
		if err != nil {
			return "", fmt.Errorf("plugin: 读取附加文件 %s 失败: %w", e.rel, err)
		}
		fh := sha256.New()
		n, copyErr := io.Copy(fh, f)
		_ = f.Close()
		if copyErr != nil {
			return "", fmt.Errorf("plugin: 读取附加文件 %s 失败: %w", e.rel, copyErr)
		}
		if n != e.size {
			return "", fmt.Errorf("plugin: 附加文件 %s 读取期间大小变化(%d → %d)", e.rel, e.size, n)
		}
		h.Write([]byte(e.rel + "\x00" + strconv.FormatInt(e.size, 10) + "\x00" +
			hex.EncodeToString(fh.Sum(nil)) + "\n"))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
