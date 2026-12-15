// 命令 ts-artifact 为 TS 插件预编译 Artifact。
//
// 用法(在 ada_go 目录):
//
//	go run ./scripts/tools/ts-artifact -dir <插件目录> [<插件目录> ...]
//
// 对每个 kind=ts 插件目录:
//   - 用 loader.CollectSources 收集源码(跳过 ui/、node_modules、隐藏目录),
//     compile.Build 生成 Artifact 并写 artifact.json;
//   - 在 plugin.json 里写入 "artifact": "artifact.json"(entry 保留)。
//
// 之后 loader 读 manifset 的 artifact 字段,直接反序列化 Artifact,不再在启动时
// 现场跑 esbuild。只用于发布打包(scripts/package.ps1 调它);开发模式仍从源码编译。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_jsrt/compile"
)

const artifactFieldFile = "artifact.json"

func main() {
	dir := flag.String("dir", "", "插件目录")
	flag.Parse()
	dirs := flag.Args()
	if *dir != "" {
		dirs = append([]string{*dir}, dirs...)
	}
	if len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "用法: ts-artifact -dir <插件目录> [更多目录...]")
		os.Exit(2)
	}
	for _, dir := range dirs {
		if err := precompile(dir); err != nil {
			fmt.Fprintf(os.Stderr, "ts-artifact: %s: %v\n", dir, err)
			os.Exit(1)
		}
	}
}

// precompile 为一个 kind=ts 的插件目录生成 artifact.json 并回写 plugin.json。
// 非 ts 插件直接跳过(调用方可以整目录遍历)。
func precompile(dir string) error {
	m, err := plugin.Load(dir)
	if err != nil {
		return err
	}
	if m.Kind != "ts" {
		return nil
	}
	if m.Artifact != "" {
		// 已经声明了 artifact:校验现有产物可用就跳过(幂等),不再重新编译。
		path := m.Artifact
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return fmt.Errorf("清单声明了 artifact=%q 但读不到: %w", m.Artifact, rerr)
		}
		if _, perr := compile.ParseArtifact(data); perr != nil {
			return fmt.Errorf("已有 artifact 无效: %w", perr)
		}
		return nil
	}
	if m.Entry == "" {
		return errors.New("ts 插件既没有 entry 也没有 artifact")
	}
	sources, err := loader.CollectSources(dir)
	if err != nil {
		return err
	}
	art, err := compile.Build(m.ID, m.Entry, sources, compile.Options{})
	if err != nil {
		return fmt.Errorf("编译失败: %w", err)
	}
	body, err := art.JSON()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, artifactFieldFile), append(body, '\n'), 0o644); err != nil {
		return fmt.Errorf("写 artifact.json 失败: %w", err)
	}
	// 只改 artifact 字段:保留清单里其它字段(用通用 map,避免 struct 序列化漏字段)。
	rawPath := filepath.Join(dir, "plugin.json")
	raw, err := os.ReadFile(rawPath)
	if err != nil {
		return err
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("plugin.json 不是对象: %w", err)
	}
	obj["artifact"] = artifactFieldFile
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(rawPath, append(out, '\n'), 0o644); err != nil {
		return fmt.Errorf("回写 plugin.json 失败: %w", err)
	}
	fmt.Printf("ts-artifact: %s → %s (digest %s…)\n", m.ID, artifactFieldFile, art.Digest[:12])
	return nil
}
