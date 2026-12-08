// 本文件是 mmnode 的产物面:把 Artifact 落盘、给插件清单写草稿。
//
// 边界(设计 §4.12):mmnode 只产出**产物与清单草稿**,不生成 `inject`/`caps`/`ui`/`digest`
// —— 那些只能由作者或 platform/install 决定,猜错会变成 pending 或越权。
package mmnode

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/issueye/ada_jsrt/compile"
)

// ManifestDraft 是 plugin.json 草稿里 mmnode 负责的那几个字段。
//
// 与 platform/plugin.Manifest 保持一致(那边 Decode 用 DisallowUnknownFields,
// 所以草稿里不能出现未知字段);其余字段留给作者。
type ManifestDraft struct {
	// ID 是插件 id,必须 kebab-case。
	ID string
	// Name 是展示名。
	Name string
	// Version 是 semver。
	Version string
	// Artifact 是产物在插件目录里的相对路径。
	Artifact string
}

// WriteArtifact 把产物写成 JSON(可被 compile.ParseArtifact 读回)。
//
// 写盘是原子替换:先写同目录临时文件再 rename,避免半截产物被下一次装配读到。
func WriteArtifact(path string, art *compile.Artifact) error {
	if art == nil {
		return fmt.Errorf("mmnode: 产物为 nil")
	}
	if err := art.Verify(); err != nil {
		return err
	}
	data, err := art.JSON()
	if err != nil {
		return fmt.Errorf("mmnode: 序列化产物失败: %w", err)
	}
	return atomicWrite(path, data)
}

// WriteManifestDraft 写一份 plugin.json 草稿,返回实际写入的路径。
//
// 已有清单时**只补/更新 artifact 字段**,不覆盖作者的其它字段:手写的 inject/caps
// 是作者决定,重跑 build 不该把它们抹掉。
func WriteManifestDraft(path string, draft ManifestDraft) (string, error) {
	if err := validateDraft(draft); err != nil {
		return "", err
	}
	existing, err := readManifestObject(path)
	if err != nil {
		return "", err
	}
	merged := map[string]any{
		"id":      draft.ID,
		"name":    draft.Name,
		"version": draft.Version,
		"kind":    "ts",
	}
	for k, v := range existing {
		merged[k] = v
	}
	// artifact 永远指向本次产物;id/name/version 只在作者没写时才用草稿值。
	merged["artifact"] = draft.Artifact
	merged["kind"] = "ts"
	if _, ok := existing["id"]; !ok {
		merged["id"] = draft.ID
	}
	if _, ok := existing["name"]; !ok {
		merged["name"] = draft.Name
	}
	if _, ok := existing["version"]; !ok {
		merged["version"] = draft.Version
	}
	// 源码入口与 artifact 二选一:留下 entry 会让 loader 不看产物。
	if _, ok := existing["entry"]; ok && existing["artifact"] != nil {
		return "", fmt.Errorf("mmnode: %s 同时写着 entry 与 artifact,请先删掉 entry(kind=ts 二选一)", path)
	}

	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return "", fmt.Errorf("mmnode: 序列化清单失败: %w", err)
	}
	if err := atomicWrite(path, append(data, '\n')); err != nil {
		return "", err
	}
	return path, nil
}

// validateDraft 在写盘前挡掉明显不合规的草稿值。
//
// 它不做完整校验(那是 platform/plugin 的事),只挡「写出去一定装不上」的:
// id 非 kebab-case、version 非 semver、artifact 为空。
func validateDraft(draft ManifestDraft) error {
	if !isPluginID(draft.ID) {
		return fmt.Errorf("mmnode: 插件 id %q 必须是 kebab-case(小写字母/数字,用 - 分隔)", draft.ID)
	}
	if !isSemver(draft.Version) {
		return fmt.Errorf("mmnode: 版本 %q 必须是 semver(例如 0.1.0)", draft.Version)
	}
	if strings.TrimSpace(draft.Artifact) == "" {
		return fmt.Errorf("mmnode: 清单草稿缺少 artifact 路径")
	}
	return nil
}

// isPluginID 判断 kebab-case:与 platform/plugin 的 idPattern 同形。
func isPluginID(s string) bool {
	if s == "" || s != strings.ToLower(s) {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' && i > 0 && i < len(s)-1 && s[i-1] != '-':
		default:
			return false
		}
	}
	return true
}

// isSemver 判断主版本三段:够挡住 0.1 / v1 / 空串。
func isSemver(s string) bool {
	core := s
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// readManifestObject 读已有清单;文件不存在时返回空 map(不是错误)。
func readManifestObject(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, fmt.Errorf("mmnode: 读取清单 %s 失败: %w", path, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		// 坏清单不覆盖:作者手写的内容比草稿值重要,让他自己修。
		return nil, fmt.Errorf("mmnode: 现有清单 %s 不是合法 JSON,拒绝覆盖: %w", path, err)
	}
	return obj, nil
}

// atomicWrite 写临时文件再 rename:半截文件比没有文件更危险。
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mmnode: 建目录 %s 失败: %w", dir, err)
		}
	}
	tmp, err := os.CreateTemp(dir, ".mmnode-*.tmp")
	if err != nil {
		return fmt.Errorf("mmnode: 建临时文件失败: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("mmnode: 写 %s 失败: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("mmnode: 关闭临时文件失败: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("mmnode: 落盘 %s 失败: %w", path, err)
	}
	return nil
}
