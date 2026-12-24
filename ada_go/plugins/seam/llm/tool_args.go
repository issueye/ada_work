package llm

import (
	"encoding/json"
	"strings"
)

// InvalidToolArgsKey 是「模型工具参数无法解析」的安全包装键。
//
// 模型偶尔输出残缺 JSON，或因单次输出上限（finish_reason=length）把参数写到一半截断。
// 如果直接把非法字符串塞进 ToolCall.Args（json.RawMessage），写入会话历史或再次编码
// 模型请求时会导致 json.Marshal 失败；如果强行补全半截字符串再执行，则可能把截断的
// new_string 写进用户文件。
//
// 因此 provider 遇到无法无损还原的参数时，用该键把原因包装成合法 JSON 传给工具层：
// tools.Invoke 识别后直接返回普通工具错误结果给模型自我修正，不执行工具、不触发审批。
const InvalidToolArgsKey = "__ada_invalid_tool_args__"

const defaultInvalidToolArgsReason = "模型生成的工具参数不是合法 JSON，本次未执行该工具；请重新生成完整的 JSON 参数后再次调用。"

// WrapInvalidToolArgs 把解析失败的原因包装成合法 JSON 参数对象。
func WrapInvalidToolArgs(reason string) json.RawMessage {
	if strings.TrimSpace(reason) == "" {
		reason = defaultInvalidToolArgsReason
	}
	b, _ := json.Marshal(map[string]string{InvalidToolArgsKey: reason})
	return json.RawMessage(b)
}

// InvalidToolArgsReason 报告 raw 是否是 WrapInvalidToolArgs 生成的包装参数。
func InvalidToolArgsReason(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return "", false
	}
	v, ok := m[InvalidToolArgsKey]
	if !ok {
		return "", false
	}
	var reason string
	if err := json.Unmarshal(v, &reason); err != nil || strings.TrimSpace(reason) == "" {
		return defaultInvalidToolArgsReason, true
	}
	return reason, true
}
