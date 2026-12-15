package app

import (
	"path/filepath"
	"strings"
)

// WorkspaceTempDirName 是工作区里唯一的临时文件目录名。
//
// 项目组任务的工作区可能是一份任务副本；独立机器人的工作区就是它自己的目录。
// 两种情况都只在该工作区的 .ada_tmp 下放临时产物，不能再落到工作区根、
// 系统临时目录或用户目录。这个常量由宿主生成路径和任务副本排除列表共用。
const WorkspaceTempDirName = ".ada_tmp"

// WorkspaceTempDir 返回工作区的临时目录；没有工作区时返回空串。
func WorkspaceTempDir(workspace string) string {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return ""
	}
	return filepath.Join(workspace, WorkspaceTempDirName)
}
