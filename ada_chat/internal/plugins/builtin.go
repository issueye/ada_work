package plugins

// 内置 UI 插件:每个插件占用 builtin/<id>/ 目录(plugin.json + 组件 .aui),
// 清单与源码都随二进制嵌入,启动时用**与外部插件相同**的入口解析与编译。
//
// 与磁盘插件的唯一差别是信任来源:它们编译进二进制,不需要安装索引或签名,
// 由 adat.LoadBuiltinPlugin 标成 builtin;清单、槽位与能力白名单照常校验
// (ADR 0027 §4:内置插件不再跳过清单解析,而是同一路径 + 不同信任)。

import (
	"embed"
	"fmt"
	"path"

	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"
)

//go:embed builtin/*/plugin.json builtin/*/*.aui
var builtinFS embed.FS

// builtinManifest 读取并解析内置插件清单:走 plugin.Parse 的 DisallowUnknownFields
// 与 ValidateUI,字段规则与磁盘插件完全一致(不再用 Go 字面量绕过)。
func builtinManifest(id string) (*plugin.Manifest, error) {
	b, err := builtinFS.ReadFile(path.Join("builtin", id, plugin.ManifestName))
	if err != nil {
		return nil, fmt.Errorf("读取内置插件清单 %s: %w", id, err)
	}
	m, err := plugin.Parse(b)
	if err != nil {
		return nil, fmt.Errorf("内置插件清单 %s 非法: %w", id, err)
	}
	return m, nil
}

// builtinSource 读取内置组件源码。编译仍走 adat.CompileSource(内存编译入口):
// 嵌入文件系统不是磁盘目录,compile 的目录入口读不到它。
func builtinSource(id, entry string) (string, error) {
	b, err := builtinFS.ReadFile(path.Join("builtin", id, entry+".aui"))
	if err != nil {
		return "", fmt.Errorf("读取内置组件 %s/%s: %w", id, entry, err)
	}
	return string(b), nil
}

// loadBuiltin 编译并装载一个内置 UI 插件。
func (h *Host) loadBuiltin(id, label string) error {
	m, err := builtinManifest(id)
	if err != nil {
		return fmt.Errorf("%s不可用: %w", label, err)
	}
	src, err := builtinSource(id, m.UIEntry())
	if err != nil {
		return fmt.Errorf("%s不可用: %w", label, err)
	}
	pkg, err := adat.CompileSource(m.UIEntry()+".aui", src)
	if err != nil {
		return fmt.Errorf("编译%s组件: %w", label, err)
	}
	if err := h.checkCapabilities(m); err != nil {
		return err
	}
	if _, err := h.adat.LoadBuiltinPlugin(pkg, m); err != nil {
		return fmt.Errorf("装载%s: %w", label, err)
	}
	return nil
}
