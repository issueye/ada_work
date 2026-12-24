package kernel

import "github.com/issueye/ada_go_v2/platform/kernel/contract"

// Plugin 契约与 Func 构造器已迁入 contract 契约包;
// 内核只保留依赖声明的内部判定。
func injectHas(i contract.Inject, name string) bool {
	for _, n := range i.Names {
		if n == name {
			return true
		}
	}
	for _, n := range i.Optional {
		if n == name {
			return true
		}
	}
	return false
}

func injectMinVersion(i contract.Inject, name string) int {
	if i.MinVersion == nil {
		return 0
	}
	return i.MinVersion[name]
}

func injectMaxVersion(i contract.Inject, name string) int {
	if i.MaxVersion == nil {
		return 0
	}
	return i.MaxVersion[name]
}

// versionSatisfied 判断注册主版本是否落在 [MinVersion, MaxVersion) 内。
func versionSatisfied(i contract.Inject, name string, major int) bool {
	if major < injectMinVersion(i, name) {
		return false
	}
	if max := injectMaxVersion(i, name); max > 0 && major >= max {
		return false
	}
	return true
}
