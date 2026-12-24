package sched_test

import (
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/sched"
)

// sched 侧与宿主侧共用 cron 叶包,唯一差异是这里把解析错误包装成
// 带 EINVALID 错误码的内核错误;语义向量在 cron 包的测试里。
func TestParseCronWrapsInvalidCode(t *testing.T) {
	_, err := sched.ParseCron("bad")
	if !contract.IsCode(err, contract.CodeInvalid) {
		t.Fatalf("期望 EINVALID,实际 %v", err)
	}
	if _, err := sched.ParseCron("0 9 * * mon"); err != nil {
		t.Fatalf("合法表达式不应报错: %v", err)
	}
}
