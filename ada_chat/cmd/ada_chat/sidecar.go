package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// sidecarCandidates 是独立进程程序（computer_use / ada_pty）的查找顺序。
// 发布版与 ada_chat 同目录；mygo dev / go run 时 os.Executable 在临时目录，
// 同目录必然没有产物，必须再按工作目录找仓库相对位置：
// ada_chat 目录下 bin/（build.bat / package.ps1 产物）、ada_chat 本身、
// 仓库根的 ada_chat/bin 与 plugins/<src>/（在源码目录里 go build 的产物）。
func sidecarCandidates(name, srcDir, exeDir, cwd string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(parts ...string) {
		for _, p := range parts {
			if p == "" {
				continue
			}
			p = filepath.Clean(p)
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	if exeDir != "" {
		add(filepath.Join(exeDir, name), filepath.Join(exeDir, "bin", name))
	}
	if cwd != "" {
		add(
			filepath.Join(cwd, "bin", name),
			filepath.Join(cwd, name),
			filepath.Join(cwd, "ada_chat", "bin", name),
		)
		if srcDir != "" {
			add(
				filepath.Join(cwd, "..", "plugins", srcDir, name),
				filepath.Join(cwd, "plugins", srcDir, name),
			)
		}
	}
	return out
}

// resolveSidecar 按 env 覆盖 → 候选顺序返回第一个存在的文件；
// 都不存在时返回同目录路径（保持发布版错误信息形状）并打一条可操作日志。
func resolveSidecar(envKey, base, srcDir string, exists func(string) bool) string {
	if p := strings.TrimSpace(os.Getenv(envKey)); p != "" {
		return p
	}
	name := base
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	cwd, _ := os.Getwd()
	candidates := sidecarCandidates(name, srcDir, exeDir, cwd)
	for _, c := range candidates {
		if exists(c) {
			return c
		}
	}
	log.Printf("[%s] 未找到独立进程程序，computer/终端工具将不可用。已查找: %s。"+
		"开发模式（mygo dev）请先构建: go -C ../plugins/%s build -o ../../ada_chat/bin/%s ./cmd/%s；"+
		"或用环境变量 %s 指定路径。",
		base, strings.Join(candidates, "; "), srcDir, name, base, envKey)
	if exeDir != "" {
		return filepath.Join(exeDir, name)
	}
	return name
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
