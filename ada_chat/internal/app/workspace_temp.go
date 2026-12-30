package app

import (
	"path/filepath"
	"strings"
)

// WorkspaceTempDirName 是工作区里唯一的临时文件目录名。
//
// 只在工作区的 .ada_tmp 下放临时产物，不能落到工作区根、
// 系统临时目录或用户目录。
const WorkspaceTempDirName = ".ada_tmp"

// WorkspaceTempDir 返回工作区的临时目录；没有工作区时返回空串。
func WorkspaceTempDir(workspace string) string {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return ""
	}
	return filepath.Join(workspace, WorkspaceTempDirName)
}
