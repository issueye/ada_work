// 命令 builtins-dump 把当前编译进宿主的 Go 插件注册表导出为 plugin.json。
//
// 两种用法:
//
//	 -out <目录>:按发布包的扁平布局导出(plugins/<id>/plugin.json);
//	 -source <plugins 根>:写回源码目录(plugins/<分类>/<目录>/plugin.json),让仓库里的
//	进程内清单与注册表同步——清单是数据,不能靠手抄。
//
// 清单的 provide/inject 来自 contract.Plugin,生成逻辑在 platform/host/builtins/catalog.go;
// 该包的清单一致性测试会拿同一份逻辑对比仓库里的清单,防止漂移。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/issueye/ada_go_v2/platform/catalog"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

func main() {
	out := flag.String("out", "", "输出扁平 plugins 目录(发布包布局)")
	src := flag.String("source", "", "把清单写回源码目录(plugins/<分类>/<目录>)")
	flag.Parse()
	if *out == "" && *src == "" {
		fmt.Fprintln(os.Stderr, "必须给出 -out <plugins 目录> 或 -source <plugins 根>")
		os.Exit(2)
	}
	ids, err := catalog.BuiltinIDs()
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取内置插件注册表失败:", err)
		os.Exit(1)
	}
	if *out != "" {
		if err := dump(*out, *src, ids); err != nil {
			fmt.Fprintln(os.Stderr, "导出内置插件失败:", err)
			os.Exit(1)
		}
	}
	if *src != "" {
		if err := writeSource(*src, ids); err != nil {
			fmt.Fprintln(os.Stderr, "写回源码清单失败:", err)
			os.Exit(1)
		}
	}
}

// dump 按发布包的扁平布局导出:plugins/<id>/plugin.json。
//
// ui 段与 caps 必须从**源码目录**回读并保留:contract.Plugin 表达不了界面声明,
// 从注册表重新生成会把「这个 Go 插件也带一段界面」抹掉,发布包里的桌面面板
// 就再也找不到它(见 ADR 0027 §7)。
//
// srcRoot 是仓库的 plugins/ 源码根;为空时退回纯注册表生成(调用方没给 -source 时)。
func dump(root, srcRoot string, ids []string) error {
	if srcRoot == "" {
		// 兼容旧调用:按「root 的上一级有没有 plugins/ 源码根」猜一次。
		if cand := filepath.Join(filepath.Dir(filepath.Clean(root)), "plugins"); cand != root {
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				srcRoot = cand
			}
		}
	}
	for _, id := range ids {
		m, err := catalog.BuiltinManifestAt(id, srcRoot)
		if err != nil {
			return err
		}
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := writeManifest(filepath.Join(dir, "plugin.json"), m); err != nil {
			return err
		}
		// 界面产物随清单一起进包:清单声明了 ui 段,产物就必须在,否则装载时
		// 报 EUIARTIFACT(安装端不编译)。
		if m.UI != nil {
			if err := copyUIAssets(srcRoot, dir, id, m); err != nil {
				return err
			}
		}
	}
	fmt.Printf("builtins-dump: %d 个内置 Go 插件 -> %s\n", len(ids), root)
	return nil
}

// copyUIAssets 把源码目录的 ui/ 子目录复制到发布包。
//
// 只复制预编译产物与清单;源码删留由 package.ps1 统一处理,这里只保证
// 「清单说有界面,包内就有部件」。
func copyUIAssets(srcRoot, destDir, id string, m plugin.Manifest) error {
	srcDir, ok := catalog.PluginSourceDir(srcRoot, id)
	if !ok {
		return fmt.Errorf("插件 %s 声明了 ui 段,但找不到源码目录", id)
	}
	uiRel := "ui"
	if m.UI.Dir != "" {
		uiRel = m.UI.Dir
	}
	src := filepath.Join(srcDir, uiRel)
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("插件 %s 的 ui 目录不存在(%s): %w", id, src, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("插件 %s 的 ui.dir 不是目录: %s", id, src)
	}
	dst := filepath.Join(destDir, uiRel)
	return copyTree(src, dst)
}

// copyTree 递归复制目录(只读文件)。
func copyTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// writeSource 把清单写回源码目录;目录必须已存在,找不到就报错——
// 清单不能凭空造出一个没有实现的插件目录。
//
// 这里同样要传 root 回读 ui 段/caps:否则「重生成清单」会把 Go 插件里手写的
// 界面声明删掉(那是唯一一份,删了就没了)。
func writeSource(root string, ids []string) error {
	for _, id := range ids {
		dir, ok := catalog.PluginSourceDir(root, id)
		if !ok {
			return fmt.Errorf("内置插件 %s 没有对应源码目录(%s/<分类>/<目录>)", id, root)
		}
		m, err := catalog.BuiltinManifestAt(id, root)
		if err != nil {
			return err
		}
		if err := writeManifest(filepath.Join(dir, "plugin.json"), m); err != nil {
			return err
		}
	}
	fmt.Printf("builtins-dump: %d 个内置 Go 插件清单已写回 %s\n", len(ids), root)
	return nil
}

func writeManifest(path string, m plugin.Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
