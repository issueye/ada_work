package shelllocal

// 派发修复批4:shell 命令行里的虚拟路径翻译与 cd 预检。
//
// 模型在文件工具里看到的是 /workspace、/tmp 虚拟根,写进
// run_shell 命令行时 shell 里并不存在这两个目录:cd 失败后
// 后续命令在错误目录继续跑(如 git clone 落错位置)且整体
// 退出码误报。prepare 阶段把命令行中的虚拟路径 token 翻译
// 成宿主路径,并预检 cd 目标存在性——不存在整条命令不执行,
// 明示报错,不让后续命令在错目录跑。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

var virtualPathRe = regexp.MustCompile(`(^|[\s;|&("'])(/workspace|/tmp)(/[A-Za-z0-9._\-~]+)*`)

var cdTargetRe = regexp.MustCompile(`(?i)(?:^|[;&|]\s*)(?:cd|set-location|chdir)\s+("[^"]+"|'[^']+'|[^\s;&|]+)`)

// translateVirtualPaths 把命令行里的 /workspace、/tmp token
// 换成单引号包裹的宿主路径。根解析失败时原样保留(后续 cd
// 预检/命令本身会明示),不静默改错。
func (s *Shell) translateVirtualPaths(ctx context.Context, line string) string {
	roots := map[string]string{}
	rootOf := func(mount string) string {
		if r, ok := roots[mount]; ok {
			return r
		}
		r := ""
		if mount == "/tmp" {
			r = s.tm
		} else if s.workspace != "" {
			r = s.workspace
		} else if dir, err := s.resolveDir(ctx, seamshell.Path(mount)); err == nil {
			r = dir
		}
		roots[mount] = r
		return r
	}
	return virtualPathRe.ReplaceAllStringFunc(line, func(m string) string {
		sub := virtualPathRe.FindStringSubmatch(m)
		root := rootOf(sub[2])
		if root == "" {
			return m
		}
		rel := strings.TrimPrefix(m[len(sub[1]):], sub[2])
		host := root
		if rel != "" {
			host = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(rel, "/")))
		}
		if strings.Contains(host, "'") {
			return m
		}
		return sub[1] + "'" + host + "'"
	})
}

// checkCdTargets 预检命令行里 cd 目标:不存在/不是目录时
// 整条命令不执行。相对路径按命令工作目录解析;带变量/通配
// 的目标跳过(运行期才知道,不误拦)。
func checkCdTargets(line, dir string) error {
	for _, m := range cdTargetRe.FindAllStringSubmatch(line, -1) {
		target := strings.Trim(m[1], `"'`)
		if target == "" || strings.ContainsAny(target, "$*?%~") {
			continue
		}
		host := target
		if !filepath.IsAbs(host) {
			host = filepath.Join(dir, host)
		}
		info, err := os.Stat(host)
		if err != nil {
			return seamshell.Invalid(fmt.Sprintf(
				"shell-local: cd 目标不存在: %s(整条命令未执行,避免后续命令在错误目录运行;虚拟路径用 /workspace 或 cwd 参数)", target))
		}
		if !info.IsDir() {
			return seamshell.Invalid(fmt.Sprintf(
				"shell-local: cd 目标不是目录: %s(整条命令未执行)", target))
		}
	}
	return nil
}
