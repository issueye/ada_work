package contract_test

// 错误码语义表(接口冻结第四批):13 个 Code 的码值字符串是冻结面,
// 只许新增不许改名/复用;本表逐项钉死码值与 Fail/Wrap/IsCode 行为,
// 改码值会先在这里变红,再被 API 快照拦一道。

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

func TestErrorCodeTable(t *testing.T) {
	table := []struct {
		code contract.Code
		want string
	}{
		{contract.CodeInvalid, "EINVALID"},
		{contract.CodeNotInjected, "ENOTINJECTED"},
		{contract.CodeServiceMissing, "ESERVICE"},
		{contract.CodeServiceRegistered, "ESERVICEINUSE"},
		{contract.CodeNotProvider, "ENOTPROVIDER"},
		{contract.CodeEffectDisposed, "EEFFECTDISPOSED"},
		{contract.CodeFiberDisposed, "EFIBERDISPOSED"},
		{contract.CodeFiberFailed, "EFIBERFAILED"},
		{contract.CodePending, "EPENDING"},
		{contract.CodeConfig, "ECONFIG"},
		{contract.CodeTimeout, "ETIMEOUT"},
		{contract.CodePanic, "EPANIC"},
		{contract.CodeCycle, "ECYCLE"},
	}
	if len(table) != 13 {
		t.Fatalf("错误码表应 13 项,实际 %d", len(table))
	}
	seen := map[string]bool{}
	for _, row := range table {
		if string(row.code) != row.want {
			t.Errorf("码值漂移: %q 应为 %q", row.code, row.want)
		}
		if seen[row.want] {
			t.Errorf("码值复用: %q", row.want)
		}
		seen[row.want] = true

		err := contract.Fail(row.code, "示例 %s", "x")
		if !contract.IsCode(err, row.code) {
			t.Errorf("Fail(%s) 后 IsCode 应为真", row.code)
		}
		if !strings.HasPrefix(err.Error(), row.want+": 示例 x") {
			t.Errorf("Error() 形状漂移: %q", err.Error())
		}
		// IsCode 穿透 fmt 包装链。
		wrapped := fmt.Errorf("外层: %w", err)
		if !contract.IsCode(wrapped, row.code) {
			t.Errorf("IsCode 应穿透包装链(%s)", row.code)
		}
		// 不同码不得误报。
		other := contract.CodeInvalid
		if row.code == other {
			other = contract.CodeCycle
		}
		if contract.IsCode(err, other) {
			t.Errorf("IsCode(%s) 不应命中 %s", row.code, other)
		}
	}
}

func TestErrorWrapSemantics(t *testing.T) {
	base := errors.New("底层故障")
	err := contract.Wrap(contract.CodeConfig, base, "配置 %q 非法", "n")
	if !contract.IsCode(err, contract.CodeConfig) {
		t.Fatalf("Wrap 后 IsCode 应为真")
	}
	if !errors.Is(err, base) {
		t.Fatalf("Wrap 应保留 errors.Is 链")
	}
	if got := err.Error(); got != `ECONFIG: 配置 "n" 非法: 底层故障` {
		t.Fatalf("Wrap 的 Error() 形状漂移: %q", got)
	}
	// 非内核错误与 nil 不命中任何码。
	if contract.IsCode(base, contract.CodeConfig) {
		t.Fatalf("裸错误不应命中错误码")
	}
	if contract.IsCode(nil, contract.CodeConfig) {
		t.Fatalf("nil 不应命中错误码")
	}
	// 无 Msg 时只带码与底层错误。
	bare := &contract.Error{Code: contract.CodeTimeout, Err: base}
	if got := bare.Error(); got != "ETIMEOUT: 底层故障" {
		t.Fatalf("无 Msg 的 Error() 形状漂移: %q", got)
	}
}
