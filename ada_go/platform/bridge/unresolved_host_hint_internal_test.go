package bridge

import (
	"errors"
	"strings"
	"testing"
)

// ada:* 解析失败要能区分改清单还是改 preset,不能只报 jsrt 原始错误。
func TestUnresolvedHostHint(t *testing.T) {
	err := errors.New(`jsrt: 链接失败: jsrt: 无法解析 "ada:fs"(来自 plugin.ts);只允许相对导入或宿主注入模块`)
	if got := unresolvedHostHint(err, nil, nil); !strings.Contains(got, "host 未声明") {
		t.Fatalf("未声明 host 应点名清单: %s", got)
	}
	absent := func(string) (any, bool) { return nil, false }
	if got := unresolvedHostHint(err, []string{"fs"}, absent); !strings.Contains(got, "同名服务缺席") {
		t.Fatalf("服务缺席应点名 preset: %s", got)
	}
	present := func(string) (any, bool) { return struct{}{}, true }
	if got := unresolvedHostHint(err, []string{"fs"}, present); !strings.Contains(got, "贡献者未注册") {
		t.Fatalf("服务在场仍不可用应明示: %s", got)
	}
	if got := unresolvedHostHint(errors.New("其它错误"), nil, nil); got != "" {
		t.Fatalf("无关错误不应加提示: %s", got)
	}
}
