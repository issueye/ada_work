package openai

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// normalizeToolArgs 把模型给出的工具参数转成保证合法、且可安全执行的 JSON。
//
// 原则：只做不损失内容的无损修复（剥代码围栏、转义字符串内裸控制字符、在字符串
// 已全部闭合时补齐缺失的闭合括号）；凡是字符串本身不完整或 JSON 已被 max_tokens
// 截断（finish=length）的，不猜内容、不执行半截参数，返回 WrapInvalidToolArgs
// 交给 tools 层作为普通工具错误回给模型重发。
func normalizeToolArgs(toolName, raw string, finish llm.FinishReason) json.RawMessage {
	s := strings.TrimSpace(raw)
	if s == "" {
		if finish == llm.FinishLength {
			return llm.WrapInvalidToolArgs(truncatedArgsReason(toolName))
		}
		return json.RawMessage("{}")
	}
	if json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}

	candidates := []string{s}
	if inner, ok := stripCodeFence(s); ok {
		candidates = append([]string{inner}, candidates...)
	}
	for _, cand := range candidates {
		escaped, inStr, stack := scanControlChars(cand)
		if json.Valid([]byte(escaped)) {
			return json.RawMessage(escaped)
		}
		// 非 length 截断、字符串全部闭合时，缺失的只可能是闭合括号（或尾逗号）：
		// 补上后是完整参数，可以无损还原。
		if finish != llm.FinishLength && !inStr && len(stack) > 0 {
			closed := closeOpenBrackets(escaped, stack)
			if json.Valid([]byte(closed)) {
				return json.RawMessage(closed)
			}
		}
	}

	if finish == llm.FinishLength {
		return llm.WrapInvalidToolArgs(truncatedArgsReason(toolName))
	}
	return llm.WrapInvalidToolArgs(fmt.Sprintf(
		"模型生成的工具 %s 参数不是合法 JSON，本次未执行该工具；请检查字符串转义并重新生成完整、合法的 JSON 参数后再次调用。", toolName))
}

func truncatedArgsReason(toolName string) string {
	return fmt.Sprintf(
		"模型生成的工具 %s 参数因达到单次输出长度上限（max_tokens）被截断，本次未执行该工具；请把修改拆成多次较小的编辑（缩小单次内容长度），再以完整合法的 JSON 参数重新调用。", toolName)
}

// stripCodeFence 剥离模型偶尔多输出的 ```json ... ``` 围栏。
func stripCodeFence(s string) (string, bool) {
	if !strings.HasPrefix(s, "```") {
		return "", false
	}
	firstNL := strings.IndexByte(s, '\n')
	if firstNL < 0 {
		return "", false
	}
	rest := s[firstNL+1:]
	end := strings.LastIndex(rest, "```")
	if end < 0 {
		return "", false
	}
	inner := strings.TrimSpace(rest[:end])
	if inner == "" {
		return "", false
	}
	return inner, true
}

// scanControlChars 把 JSON 字符串内部未转义的换行、回车、制表符与控制字符转义，
// 同时返回字符串是否闭合（inStr）与尚未闭合的括号栈（{ 或 [）。
func scanControlChars(s string) (out string, inStr bool, stack []byte) {
	var b strings.Builder
	b.Grow(len(s) + 8)
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inStr {
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				stack = append(stack, c)
			case '}':
				if len(stack) > 0 && stack[len(stack)-1] == '{' {
					stack = stack[:len(stack)-1]
				}
			case ']':
				if len(stack) > 0 && stack[len(stack)-1] == '[' {
					stack = stack[:len(stack)-1]
				}
			}
			b.WriteByte(c)
			continue
		}
		// 字符串内部
		if esc {
			b.WriteByte(c)
			esc = false
			continue
		}
		switch c {
		case '\\':
			b.WriteByte(c)
			esc = true
		case '"':
			inStr = false
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String(), inStr, stack
}

// closeOpenBrackets 去掉非字符串状态下的尾随空白与尾逗号，再按栈逆序补闭合括号。
func closeOpenBrackets(s string, stack []byte) string {
	t := strings.TrimRight(s, " \t\r\n")
	if strings.HasSuffix(t, ",") {
		t = strings.TrimRight(t[:len(t)-1], " \t\r\n")
	}
	var tail []byte
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == '{' {
			tail = append(tail, '}')
		} else {
			tail = append(tail, ']')
		}
	}
	return t + string(tail)
}
