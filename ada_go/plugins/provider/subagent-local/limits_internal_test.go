package subagentlocal

import "testing"

// 默认限额只作防失控兜底:分析类长任务不强限(120 步/1800 秒)。
func TestDefaultLimitsAreRunawayGuards(t *testing.T) {
	var c config
	normalize(&c)
	if c.DefaultMaxSteps != 120 || c.DefaultTimeoutSecond != 1800 {
		t.Fatalf("默认限额应为 120 步/1800 秒: %+v", c)
	}
}
