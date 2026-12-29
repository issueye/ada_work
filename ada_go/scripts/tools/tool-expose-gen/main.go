// 命令 tool-expose-gen 把工具暴露清单的单一事实源 scripts/tool-expose.json
// 同步进示例 preset 的 tool-exposure.toolsExpose(下沉批D 前为 agent-loop)。用法(在 ada_go 根):
//
//	go run ./scripts/tools/tool-expose-gen          # 重写示例 preset
//	go run ./scripts/tools/tool-expose-gen -check   # 只校验,漂移即非零退出
//
// 为什么需要生成:暴露清单是产品数据(preset),但同一份名单有三个消费者——
// 发布打包(scripts/package.ps1 运行时读 tool-expose.json)、示例 preset
// (静态 JSON,只能生成)、tool-helper(运行时从 llm/request 的 tools 派生
// 隐藏集,不再有自己的副本)。手写多份必然漂移:task-helper 删除后,
// task_* 四个幽灵名就在三份清单里多活了很久。改暴露面只改
// scripts/tool-expose.json,再跑本命令;一致性门禁见同目录 main_test.go。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// presetPaths 是带 toolsExpose 的示例 preset(相对 ada_go 根)。
// 新增带暴露策略的示例 preset 时登记到这里,门禁会一并校验。
var presetPaths = []string{
	"examples/agent/agent.preset.json",
	"examples/rpc/rpc.preset.json",
}

var toolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// loadExpose 读取并校验单一事实源:名字合法、无重复、非空。
func loadExpose(root string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(root, "scripts", "tool-expose.json"))
	if err != nil {
		return nil, err
	}
	var doc struct {
		Expose []string `json:"expose"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("解析 scripts/tool-expose.json 失败: %w", err)
	}
	if len(doc.Expose) == 0 {
		return nil, fmt.Errorf("scripts/tool-expose.json 的 expose 不能为空")
	}
	seen := map[string]bool{}
	for _, name := range doc.Expose {
		if !toolNamePattern.MatchString(name) {
			return nil, fmt.Errorf("暴露工具名 %q 不合法(小写字母开头,后接小写字母/数字/下划线)", name)
		}
		if seen[name] {
			return nil, fmt.Errorf("暴露清单重复声明了 %q", name)
		}
		seen[name] = true
	}
	return doc.Expose, nil
}

var toolsExposePattern = regexp.MustCompile(`(?s)("toolsExpose": \[).*?(\n[ \t]*\])`)

// syncPreset 把 preset 文本里的 toolsExpose 数组替换成 expose 的生成形态,
// 其余字节原样保留(preset 是手写数据,生成只动这一段)。
// 找不到或找到多处都报错:格式漂移必须暴露,不能静默跳过。
func syncPreset(data []byte, expose []string) ([]byte, error) {
	matches := toolsExposePattern.FindAllIndex(data, -1)
	if len(matches) != 1 {
		return nil, fmt.Errorf("toolsExpose 数组应恰好出现 1 次,实际 %d 次", len(matches))
	}
	return toolsExposePattern.ReplaceAll(data, []byte("${1}\n"+formatExpose(expose)+"${2}")), nil
}

// formatExpose 生成数组元素文本:8 空格缩进,按行宽折行,顺序即事实源顺序。
func formatExpose(expose []string) string {
	var lines []string
	line := "        "
	for i, name := range expose {
		item := fmt.Sprintf("%q", name)
		if i < len(expose)-1 {
			item += ","
		}
		if len(line) > 8 && len(line)+1+len(item) > 100 {
			lines = append(lines, line)
			line = "        "
		}
		if len(line) > 8 {
			line += " "
		}
		line += item
	}
	lines = append(lines, line)
	return strings.Join(lines, "\n")
}

func run(root string, check bool) error {
	expose, err := loadExpose(root)
	if err != nil {
		return err
	}
	for _, rel := range presetPaths {
		path := filepath.Join(root, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		synced, err := syncPreset(data, expose)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if bytes.Equal(data, synced) {
			continue
		}
		if check {
			return fmt.Errorf("%s 的 toolsExpose 与 scripts/tool-expose.json 不一致,请跑 go run ./scripts/tools/tool-expose-gen", rel)
		}
		if err := os.WriteFile(path, synced, 0o644); err != nil {
			return err
		}
		fmt.Printf("tool-expose-gen: %s 已同步 %d 个暴露工具\n", rel, len(expose))
	}
	return nil
}

func main() {
	root := flag.String("root", ".", "ada_go 根目录")
	check := flag.Bool("check", false, "只校验不重写")
	flag.Parse()
	if err := run(*root, *check); err != nil {
		fmt.Fprintln(os.Stderr, "tool-expose-gen:", err)
		os.Exit(1)
	}
}
