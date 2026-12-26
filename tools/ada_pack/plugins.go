package main

// 桌面目标的 plugins/ 同步拷贝:ada_chat 内置 UI 插件从磁盘装载
// (builtinIDs 15 个),产物旁没有 plugins/ 面板就全缺失且此前只进
// 日志。ada_pack 桌面构建把 ada_go/plugins 下 kind=ui 或带 ui 段
// 的插件平铺拷到 <OutDir>/plugins/<id>/——与发布包 package.ps1
// 同口径(builtin 15 + 可选 token-weather),bin/ada_chat 按
// ../plugins、平铺 exe 按 ./plugins 都能找到。CLI 与 GUI 共用
// Build 引擎,口径天然一致。

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type desktopPlugin struct {
	ID  string
	Src string
}

// discoverDesktopPlugins 扫描 ada_go/plugins/<分类>/<id>/plugin.json,
// 收 kind=ui 或带 ui 段的插件(桌面宿主装载面)。id 必须与目录名
// 一致、不得重复,否则构建失败明示,不静默漏拷。
func discoverDesktopPlugins(root string) ([]desktopPlugin, error) {
	base := filepath.Join(root, "ada_go", "plugins")
	manifests, err := filepath.Glob(filepath.Join(base, "*", "*", "plugin.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(manifests)
	seen := map[string]string{}
	var out []desktopPlugin
	for _, mf := range manifests {
		raw, err := os.ReadFile(mf)
		if err != nil {
			return nil, err
		}
		var m struct {
			ID   string          `json:"id"`
			Kind string          `json:"kind"`
			UI   json.RawMessage `json:"ui"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("解析 %s: %w", mf, err)
		}
		if m.Kind != "ui" && len(m.UI) == 0 {
			continue
		}
		dir := filepath.Dir(mf)
		if m.ID == "" || m.ID != filepath.Base(dir) {
			return nil, fmt.Errorf("插件 %s 的 id(%q)与目录名不一致", mf, m.ID)
		}
		if prev, dup := seen[m.ID]; dup {
			return nil, fmt.Errorf("插件 id 重复 %s: %s 与 %s", m.ID, prev, dir)
		}
		seen[m.ID] = dir
		out = append(out, desktopPlugin{ID: m.ID, Src: dir})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) == 0 {
		return nil, fmt.Errorf("在 %s 下没发现桌面 UI 插件(kind=ui 或带 ui 段)", base)
	}
	return out, nil
}

// copyDesktopPlugins 把桌面插件平铺拷到 <outDir>/plugins/<id>/ 并
// 写 .ada-base 锚点(可选 UI 自动发现与 preset 相对路径都靠它)。
// 先整删旧 plugins/ 再拷:源码删掉的插件不留在产物里冒充齐全。
// 拷完逐个核对 plugin.json 在位,返回 id 清单(排序)。
func copyDesktopPlugins(root, outDir string, log Logger) ([]string, error) {
	plugins, err := discoverDesktopPlugins(root)
	if err != nil {
		return nil, err
	}
	dest := filepath.Join(outDir, "plugins")
	if err := os.RemoveAll(dest); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(plugins))
	for _, p := range plugins {
		if err := copyPluginDir(p.Src, filepath.Join(dest, p.ID)); err != nil {
			return nil, fmt.Errorf("拷贝插件 %s: %w", p.ID, err)
		}
		if _, err := os.Stat(filepath.Join(dest, p.ID, "plugin.json")); err != nil {
			return nil, fmt.Errorf("插件 %s 拷贝后缺 plugin.json: %w", p.ID, err)
		}
		ids = append(ids, p.ID)
	}
	if err := os.WriteFile(filepath.Join(outDir, ".ada-base"), []byte("ada_go_v2 package root\n"), 0o644); err != nil {
		return nil, err
	}
	if log != nil {
		log(fmt.Sprintf("plugins/ 已同步 %d 个桌面插件: %s", len(ids), strings.Join(ids, ", ")))
	}
	return ids, nil
}

func copyPluginDir(src, dest string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dest, rel), 0o755)
		}
		if strings.HasSuffix(info.Name(), "_test.go") {
			return nil // 测试不随包,桌面装载用不到
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(filepath.Join(dest, rel), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

func hasTarget(targets []string, name string) bool {
	for _, t := range targets {
		if t == name {
			return true
		}
	}
	return false
}
