package ada_plugin

// 大文件资产(assets)声明:插件包只带声明,本体安装后按声明下载。
//
// 为什么声明要进清单而不是运行时自己下:下载来源、大小与内容哈希必须在
// 安装同意与签名覆盖之内——用户同意的是「从这个域名下这么大的文件」,
// 签名绑定的是「下的必须正是这个哈希」。运行时私自下载两者都绕过。
// 本文件只管声明形状与摘要;下载/落盘/校验本体在安装侧(ada_go install)。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Asset 是一项大文件资产声明:从 URL 下载 Size 字节、sha256 须为 SHA256,
// 落到插件目录内相对路径 Path。Name 是声明内唯一标识(同意页与日志用它指代)。
type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Path   string `json:"path"`
}

const (
	// MaxAssetSize 是单项资产大小硬顶(2GiB):声明超限在校验期拒绝,
	// 不给下载侧留「下到一半才发现」的口子。
	MaxAssetSize = 2 << 30
	// MaxAssetsPerPlugin 是单插件资产项数上限:同意页要逐项展示,
	// 项数失控等于同意失效。
	MaxAssetsPerPlugin = 64
)

// assetReservedNames 是资产落点不许用的文件名(任意层级):清单与签名
// 被下载内容覆盖等于换掉插件身份,UI 产物清单同理。
var assetReservedNames = map[string]bool{
	"plugin.json":      true,
	"plugin.sig.json":  true,
	"ui.manifest.json": true,
}

// validateAssets 是 assets 声明的形状校验(agent/ui 两侧共用):
// 两侧都可能触发下载与同意,规则不许分叉。与插件目录已有文件的重名
// 在这里查不了(校验时未必有目录),由安装侧 VerifyDir 查。
func (m *PluginManifest) validateAssets() error {
	if len(m.Assets) > MaxAssetsPerPlugin {
		return fmt.Errorf("plugin %s: assets 项数 %d 超过上限 %d", m.ID, len(m.Assets), MaxAssetsPerPlugin)
	}
	names := map[string]bool{}
	paths := map[string]string{} // 大小写折叠后路径 → 原路径
	for i, a := range m.Assets {
		where := fmt.Sprintf("plugin %s: assets[%d]", m.ID, i)
		if a.Name == "" || strings.TrimSpace(a.Name) != a.Name || strings.ContainsAny(a.Name, "/\\\x00") {
			return fmt.Errorf("%s name 非法 %q(非空、无首尾空白、不含路径分隔符)", where, a.Name)
		}
		if names[a.Name] {
			return fmt.Errorf("plugin %s: assets name %q 重复", m.ID, a.Name)
		}
		names[a.Name] = true
		where = fmt.Sprintf("plugin %s: assets %q", m.ID, a.Name)

		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" {
			return fmt.Errorf("%s url 必须是 https 绝对地址,得到 %q", where, a.URL)
		}
		if u.User != nil {
			return fmt.Errorf("%s url 不许带用户信息(凭据不进清单,同意页域名也会被误导)", where)
		}
		if u.Fragment != "" {
			return fmt.Errorf("%s url 不许带 fragment(下载不发送 fragment,写了只会误导)", where)
		}
		if !isLowerHex64(a.SHA256) {
			return fmt.Errorf("%s sha256 必须是 64 位小写十六进制,得到 %q", where, a.SHA256)
		}
		if a.Size <= 0 || a.Size > MaxAssetSize {
			return fmt.Errorf("%s size 必须在 1..%d 字节之间,得到 %d", where, int64(MaxAssetSize), a.Size)
		}
		if err := validateAssetPath(a.Path); err != nil {
			return fmt.Errorf("%s %w", where, err)
		}
		if prev, dup := paths[strings.ToLower(a.Path)]; dup {
			return fmt.Errorf("plugin %s: assets path %q 与 %q 重复(大小写折叠后同名)", m.ID, a.Path, prev)
		}
		paths[strings.ToLower(a.Path)] = a.Path
	}
	// 一项的落点不能是另一项落点的父目录:落盘时文件与目录撞名。
	for _, a := range m.Assets {
		for _, b := range m.Assets {
			if a.Name != b.Name && strings.HasPrefix(strings.ToLower(b.Path), strings.ToLower(a.Path)+"/") {
				return fmt.Errorf("plugin %s: assets path %q 是 %q 的父目录,落盘会撞名", m.ID, a.Path, b.Path)
			}
		}
	}
	return nil
}

// validateAssetPath 校验资产落点:插件目录内的规范相对路径。
// 要求 Clean 后与原文一致,一次拒绝 ./、//、a/../b、尾斜杠等全部非规范写法,
// 不给下载侧留第二套归一口径。
func validateAssetPath(p string) error {
	if p == "" {
		return fmt.Errorf("path 不能为空")
	}
	if strings.Contains(p, `\`) {
		return fmt.Errorf("path %q 含反斜杠,跨平台归一会撞名(用正斜杠)", p)
	}
	if path.IsAbs(p) || (len(p) >= 2 && p[1] == ':' && isASCIILetter(p[0])) {
		return fmt.Errorf("path %q 必须是相对路径(落点只在插件目录内)", p)
	}
	if path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("path %q 不是规范相对路径(不许 ./、..、重复斜杠或尾斜杠)", p)
	}
	if assetReservedNames[strings.ToLower(path.Base(p))] {
		return fmt.Errorf("path %q 落在保留名上(plugin.json/plugin.sig.json/ui.manifest.json 不许被资产覆盖)", p)
	}
	return nil
}

func isASCIILetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// isLowerHex64 报告 s 是否恰为 64 位小写十六进制(大写拒绝:同一哈希
// 两种写法会让摘要与比对出现第二口径)。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// AssetCoveredPaths 返回资产落点集(正斜杠相对路径):资产本体已被
// assets 声明分量绑定(哈希在声明里),不许再进附加文件摘要——
// 否则下载前后组合摘要变化,已装插件重验必失败。
func (m *PluginManifest) AssetCoveredPaths() map[string]bool {
	covered := map[string]bool{}
	if m == nil {
		return covered
	}
	for _, a := range m.Assets {
		covered[a.Path] = true
	}
	return covered
}

// AssetsDigest 计算 assets 声明的摘要分量("sha256:<hex>");无声明返回 ""。
//
// 按 name 排序后逐项喂全部五字段:声明顺序不影响摘要(重排清单不算篡改),
// 改任一字段(URL/哈希/大小/路径/名称)摘要必变。调用前应已过 validateAssets。
func AssetsDigest(assets []Asset) string {
	if len(assets) == 0 {
		return ""
	}
	sorted := append([]Asset(nil), assets...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	h := sha256.New()
	h.Write([]byte("ada-plugin-assets-v1\n"))
	for _, a := range sorted {
		h.Write([]byte(a.Name + "\x00" + a.URL + "\x00" + a.SHA256 + "\x00" +
			strconv.FormatInt(a.Size, 10) + "\x00" + a.Path + "\n"))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// PayloadDigestWithAssets 是组合摘要 v2 的四分量形态:后端/UI/附加/assets 声明。
//
// 无 assets(assetsDigest 为 "")时与 PayloadDigest 逐字一致——旧插件的
// 签名、索引与仓库摘要不因引入 assets 机制而全量失效;有 assets 时
// 声明分量作为第四段进摘要,改声明即改组合摘要、验签失败。
func PayloadDigestWithAssets(backendDigest, uiDigest, extrasDigest, assetsDigest string) string {
	if assetsDigest == "" {
		return PayloadDigest(backendDigest, uiDigest, extrasDigest)
	}
	sum := sha256.Sum256([]byte("ada-plugin-payload-v2\n" + backendDigest + "\n" +
		uiDigest + "\n" + extrasDigest + "\n" + assetsDigest))
	return "sha256:" + hex.EncodeToString(sum[:])
}
