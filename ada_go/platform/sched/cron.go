package sched

import (
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/sched/cron"
)

// Cron 是解析后的 5 段 cron 表达式,实现在叶包 platform/sched/cron,
// 与桌面宿主 ada_chat 共用同一份;这里只保留 sched 的错误码包装。
type Cron = cron.Cron

// ParseCron 解析 5 段表达式;非法输入报 EINVALID,不做「尽量理解」。
// 语法与下一次触发语义见 cron.Parse。
func ParseCron(spec string) (*Cron, error) {
	parsed, err := cron.Parse(spec)
	if err != nil {
		return nil, contract.Fail(contract.CodeInvalid, "sched: %s", err)
	}
	return parsed, nil
}
