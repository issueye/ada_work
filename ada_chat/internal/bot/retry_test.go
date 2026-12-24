package bot

// RPC 请求失败的重试判据与重发文案。

import (
	"errors"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
)

func TestRetryablePromptError(t *testing.T) {
	cases := map[string]struct {
		err  error
		want bool
	}{
		"超时":    {errors.New("rpc: -32603 EUNAVAILABLE: ETIMEOUT: waterfall 监听器 \"llm/request\" 超时 (2s)"), true},
		"连接中断":  {errors.New("read: connection reset by peer"), true},
		"内部错误":  {errors.New("rpc: -32603 internal error"), true},
		"空错误":   {nil, false},
		"参数错误":  {errors.New("invalid params: sessionId required"), false},
		"会话不存在": {errors.New("session not found"), false},
		"权限":    {errors.New("permission denied"), false},
		"用户取消":  {errors.New("已被用户取消"), false},
		// 外层可能包着 EUNAVAILABLE，但内层 ELIMIT 是确定性保护熔断，不能当传输故障重发。
		"工具连续失败熔断": {
			errors.New("rpc: -32603 EUNAVAILABLE: control-rpc: EUNAVAILABLE: control: prompt 失败: ELIMIT: agent-loop: 工具 broken 连续 3 次同类失败，已熔断"),
			false,
		},
	}
	for name, c := range cases {
		if got := retryablePromptError(c.err); got != c.want {
			t.Fatalf("%s: retryablePromptError = %v, want %v", name, got, c.want)
		}
	}
}

func TestRetryPromptText(t *testing.T) {
	got := retryPromptText("把测试跑一遍", errors.New("connection reset"))
	for _, want := range []string{"传输中被中断", "不要重复已经成功完成的工具调用", "把测试跑一遍", "connection reset"} {
		if !strings.Contains(got, want) {
			t.Fatalf("重发文案缺少 %q: %s", want, got)
		}
	}
}

func TestProtectionStopReasonUnwrapsLimit(t *testing.T) {
	err := errors.New("RPC 请求失败: EUNAVAILABLE: control-rpc: EUNAVAILABLE: control: prompt 失败: ELIMIT: agent-loop: 工具 broken 连续 3 次同类失败，已熔断")
	got, ok := protectionStopReason(err)
	if !ok || !strings.Contains(got, "保护机制触发") || !strings.Contains(got, "agent-loop: 工具 broken 连续 3 次同类失败") {
		t.Fatalf("应从 ELIMIT 提取真实中止原因: ok=%v got=%q", ok, got)
	}
	if strings.Contains(got, "EUNAVAILABLE") || strings.Contains(got, "RPC 请求失败") {
		t.Fatalf("不应把外层传输包装当原因展示: %q", got)
	}
	if _, ok := protectionStopReason(errors.New("RPC 请求失败: EUNAVAILABLE: read: connection reset")); ok {
		t.Fatal("普通连接中断不应识别为保护性中止")
	}
}

func TestPromptRetryDelayGrows(t *testing.T) {
	if promptRetryDelayFor(1) >= promptRetryDelayFor(2) {
		t.Fatalf("第二次重试应等更久: %s vs %s", promptRetryDelayFor(1), promptRetryDelayFor(2))
	}
}

// TestRetryRPCPromptSucceedsAfterRetries 守住重试循环:前两次超时,第三次成功;
// 重发文案带上原任务,进度回调按 1、2 递增。
func TestRetryRPCPromptSucceedsAfterRetries(t *testing.T) {
	calls := 0
	var texts []string
	var progress []int
	res, err, used := retryRPCPrompt("原任务正文", "原任务正文",
		func(text string) (client.TurnResult, error) {
			calls++
			texts = append(texts, text)
			if calls < 3 {
				return client.TurnResult{}, errors.New("ETIMEOUT: waterfall 监听器超时")
			}
			return client.TurnResult{StopReason: "end_turn"}, nil
		},
		func(n int, err error) bool {
			progress = append(progress, n+1)
			return true
		},
		func(int) bool { return true })

	if err != nil || used != 2 || calls != 3 {
		t.Fatalf("重试结果不符: used=%d calls=%d err=%v", used, calls, err)
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("应返回最后一次成功的结果: %+v", res)
	}
	if len(progress) != 2 || progress[0] != 1 || progress[1] != 2 {
		t.Fatalf("进度回调不对: %+v", progress)
	}
	if !strings.Contains(texts[1], "原任务正文") || texts[1] != texts[2] {
		t.Fatalf("重发文案应带原任务: %q", texts[1])
	}
}

// TestRetryRPCPromptStopsAtLimit 一直失败时按上限收手,不再无限重试。
func TestRetryRPCPromptStopsAtLimit(t *testing.T) {
	calls := 0
	_, err, used := retryRPCPrompt("任务", "任务",
		func(string) (client.TurnResult, error) {
			calls++
			return client.TurnResult{}, errors.New("ETIMEOUT")
		},
		func(int, error) bool { return true },
		func(int) bool { return true })
	if err == nil || used != promptAttempts-1 || calls != promptAttempts {
		t.Fatalf("应在 %d 次尝试后收手: used=%d calls=%d err=%v", promptAttempts, used, calls, err)
	}
}

// TestRetryRPCPromptStopsWhenNotRetryable 参数/权限类错误不重试。
func TestRetryRPCPromptStopsWhenNotRetryable(t *testing.T) {
	calls := 0
	_, err, used := retryRPCPrompt("任务", "任务",
		func(string) (client.TurnResult, error) {
			calls++
			return client.TurnResult{}, errors.New("invalid params")
		},
		func(int, error) bool { return retryablePromptError(errors.New("invalid params")) },
		func(int) bool { return true })
	if err == nil || used != 0 || calls != 1 {
		t.Fatalf("不可重试错误应立即返回: used=%d calls=%d err=%v", used, calls, err)
	}
}

// TestRetryRPCPromptStopsWhenInterrupted 退避期间被打断(用户停止/上下文取消)不再重发。
func TestRetryRPCPromptStopsWhenInterrupted(t *testing.T) {
	calls := 0
	_, err, used := retryRPCPrompt("任务", "任务",
		func(string) (client.TurnResult, error) {
			calls++
			return client.TurnResult{}, errors.New("ETIMEOUT")
		},
		func(int, error) bool { return true },
		func(int) bool { return false })
	if err == nil || used != 1 || calls != 1 {
		t.Fatalf("退避被打断后不应再发: used=%d calls=%d err=%v", used, calls, err)
	}
}
