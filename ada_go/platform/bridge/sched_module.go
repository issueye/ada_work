package bridge

// ada:sched 的宿主实现:用与桌面宿主相同的 platform/sched 计算 cron 的下一次触发。
//
// 脚本不自己实现 cron:5 段语义、时区与 5 年上限都必须与宿主一致,
// 否则「工具算出的下次触发」和「桌面实际触发」会出现漂移。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/sched"
)

// hostSchedNext 实现 ada:sched.next(cron, from):
// 返回本地时间 "2006-01-02 15:04";from 为空表示现在,解析失败返回错误,
// 5 年内无解返回空串。
func hostSchedNext(_ context.Context, cron, from string) (string, error) {
	parsed, err := sched.ParseCron(strings.TrimSpace(cron))
	if err != nil {
		return "", err
	}
	after := time.Now()
	if f := strings.TrimSpace(from); f != "" {
		t, perr := time.Parse(time.RFC3339, f)
		if perr != nil {
			return "", fmt.Errorf("ada:sched.next 的 from 不是 RFC3339: %w", perr)
		}
		after = t
	}
	next, ok := parsed.Next(after)
	if !ok {
		return "", nil
	}
	return next.Format("2006-01-02 15:04"), nil
}
