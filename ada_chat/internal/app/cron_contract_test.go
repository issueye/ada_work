package app

// 与 ada_go/platform/sched/cron_test.go 同源的契约向量:
// ada_chat 的 cron 解析是 platform/sched 的独立副本(模块边界不跨依赖),
// 这里用同一批表达式确保两份实现在语义上不漂移。改动任一侧时同步改本文件。

import (
	"testing"
	"time"
)

func TestCronContractNext(t *testing.T) {
	base := time.Date(2026, 1, 1, 10, 0, 30, 0, time.UTC) // 2026-01-01 是周四
	cases := []struct {
		name  string
		spec  string
		after time.Time
		want  time.Time
	}{
		{"每分钟", "* * * * *", base, time.Date(2026, 1, 1, 10, 1, 0, 0, time.UTC)},
		{"步长", "*/15 * * * *", time.Date(2026, 1, 1, 10, 7, 0, 0, time.UTC), time.Date(2026, 1, 1, 10, 15, 0, 0, time.UTC)},
		{"范围步长", "10-30/5 * * * *", time.Date(2026, 1, 1, 10, 11, 0, 0, time.UTC), time.Date(2026, 1, 1, 10, 15, 0, 0, time.UTC)},
		{"列表", "0 9,18 * * *", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 18, 0, 0, 0, time.UTC)},
		{"工作日", "0 9 * * mon-fri", time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC), time.Date(2026, 1, 6, 9, 0, 0, 0, time.UTC)},
		{"月份缩写", "0 0 1 jan *", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"星期缩写与 7=周日", "0 0 * * sun", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)},
		{"闰日", "0 0 29 2 *", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := ParseCron(tc.spec)
			if err != nil {
				t.Fatalf("解析 %q 失败: %v", tc.spec, err)
			}
			got, ok := c.Next(tc.after)
			if !ok || !got.Equal(tc.want) {
				t.Fatalf("%q: 期望 %s,实际 %s(ok=%v)", tc.spec, tc.want, got, ok)
			}
		})
	}
}

func TestCronContractDOMOrDOW(t *testing.T) {
	c, err := ParseCron("0 0 13 * 5")
	if err != nil {
		t.Fatal(err)
	}
	after := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	got, ok := c.Next(after)
	want := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if !ok || !got.Equal(want) {
		t.Fatalf("dom/dow 应取先到的那个: 期望 %s,实际 %s", want, got)
	}
}

func TestCronContractRejectsBadSpecs(t *testing.T) {
	cases := []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *",
		"* * 0 * *", "* * 32 * *", "* * * 13 *", "* * * * 8",
		"*/0 * * * *", "5-1 * * * *", "a * * * *", "* * * * *,,*",
	}
	for _, spec := range cases {
		if _, err := ParseCron(spec); err == nil {
			t.Fatalf("非法表达式应被拒绝: %q", spec)
		}
	}
}
