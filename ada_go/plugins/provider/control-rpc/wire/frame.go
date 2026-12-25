// package wire 是 ADR 0026 的线格式:一行一条 JSON 的
// request / response / event / cancel 四种帧。
//
// 它只做**帧的编码与校验**,不做调度、不做会话状态、不认识任何具体方法:
// 方法与事件名由 plugins/seam/control 定义,传输(stdio)与宿主入口在别处。
// 特意不带 "jsonrpc":"2.0":那 14 字节会诱导「我们实现了 JSON-RPC」的错误预期,
// 而本协议的差异(字符串错误码、事件独立字段、取消是独立帧)正是要保留的东西。
package wire

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
)

const (
	// Version 是线格式版本;hello 里也报这个值,便于将来做协商。
	Version = 1
	// MaxLine 是单行上限(含 JSON,不含换行);与 RPC 传输沿用的 8 MiB 一致。
	MaxLine = 8 << 20
	// EventUpdate 是控制层更新的线事件名;payload 是 control.Update,零映射。
	EventUpdate = "update"
)

// Message 是四种帧的统一形状;用哪几个字段区分类型,见 IsXxx。
//
// 字段顺序固定,报文可以按字节做 golden 对比:v 在第一位;ev 紧跟其后,
// 这样事件帧是 {"v":1,"ev":...,"p":...},与 ADR 0026 §2.1 的示例一致。
// 取消帧只有 x:{"v":1,"x":"<要取消的请求 id>"},单向、无响应。
type Message struct {
	V  int             `json:"v"`
	EV string          `json:"ev,omitempty"`
	ID string          `json:"id,omitempty"`
	M  string          `json:"m,omitempty"`
	X  string          `json:"x,omitempty"`
	P  json.RawMessage `json:"p,omitempty"`
	R  json.RawMessage `json:"r,omitempty"`
	E  *Error          `json:"e,omitempty"`
}

// Error 是跨进程错误;Code 是 seamerr 的字符串码(EF 系),不是 JSON-RPC 数字码。
type Error struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
}

var methodPattern = regexp.MustCompile(`^[a-z][a-z0-9.]*$`)

// IsRequest 报告是否是请求(有方法名)。
func (m *Message) IsRequest() bool { return m != nil && m.M != "" }

// IsResponse 报告是否是响应(有 id 且带结果或错误)。
func (m *Message) IsResponse() bool {
	return m != nil && m.ID != "" && (len(m.R) > 0 || m.E != nil)
}

// IsEvent 报告是否是事件(有事件名,且没有 id)。
func (m *Message) IsEvent() bool { return m != nil && m.EV != "" }

// IsCancel 报告是否是取消帧(x 是要取消的在途请求 id)。
func (m *Message) IsCancel() bool { return m != nil && m.X != "" }

// Request 构造一条请求帧(不含换行)。
func Request(id, method string, params any) ([]byte, error) {
	m := &Message{V: Version, ID: id, M: method}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("controlrpc: 编码参数失败: %w", err)
		}
		m.P = raw
	}
	return Encode(m)
}

// Response 构造一条成功响应帧(不含换行)。
func Response(id string, result any) ([]byte, error) {
	m := &Message{V: Version, ID: id}
	if result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return nil, fmt.Errorf("controlrpc: 编码结果失败: %w", err)
		}
		m.R = raw
	}
	return Encode(m)
}

// Failure 构造一条错误响应帧(不含换行)。msg 面向人,code 面向程序。
func Failure(id, code, msg string) []byte {
	m := &Message{V: Version, ID: id, E: &Error{Code: code, Msg: msg}}
	b, err := Encode(m)
	if err != nil {
		// Encode 只会因为非法形状失败;这里的形状是自己造的,不可能失败。
		return []byte(`{"v":1}`)
	}
	return b
}

// Event 构造一条事件帧(不含换行);事件没有 id,也不该有响应。
func Event(ev string, payload any) ([]byte, error) {
	m := &Message{V: Version, EV: ev}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("controlrpc: 编码事件失败: %w", err)
		}
		m.P = raw
	}
	return Encode(m)
}

// Cancel 构造一条取消帧(不含换行):请求对端取消 id 对应的在途请求。
// 取消是尽力而为的单向通知,没有响应;对端 handler 是否真的停下取决于它
// 是否尊重 ctx。目标已完成或不存在时对端静默忽略。
func Cancel(id string) ([]byte, error) {
	return Encode(&Message{V: Version, X: id})
}

// Encode 校验形状并编码成一行(调用方负责追加 '\n')。
func Encode(m *Message) ([]byte, error) {
	if m == nil {
		return nil, fmt.Errorf("controlrpc: 帧为 nil")
	}
	m.V = Version
	switch {
	case m.X != "":
		// 取消:只有目标 id,其它字段一律不许带。
		if m.EV != "" || m.ID != "" || m.M != "" || len(m.P) > 0 || m.E != nil || len(m.R) > 0 {
			return nil, fmt.Errorf("controlrpc: 取消帧只能带 x(得到 x=%q)", m.X)
		}
	case m.M != "":
		// 请求:有方法名;响应字段与事件字段都不能出现。
		if m.ID == "" || !methodPattern.MatchString(m.M) {
			return nil, fmt.Errorf("controlrpc: 请求需要 id 与合法方法名(得到 id=%q m=%q)", m.ID, m.M)
		}
		if m.EV != "" || m.E != nil || len(m.R) > 0 {
			return nil, fmt.Errorf("controlrpc: 请求不能带 ev/r/e(得到 m=%q)", m.M)
		}
	case m.EV != "":
		// 事件:单向、没有 id,也不该有结果与错误。
		if m.ID != "" || m.E != nil || len(m.R) > 0 {
			return nil, fmt.Errorf("controlrpc: 事件不许带 id/结果/错误(得到 ev=%q id=%q)", m.EV, m.ID)
		}
	case m.ID != "":
		if !responseShapeOK(m) {
			return nil, fmt.Errorf("controlrpc: 响应 id=%q 必须恰好带 r 或 e", m.ID)
		}
	default:
		return nil, fmt.Errorf("controlrpc: 帧既不是 request(m)、response(id)、event(ev)也不是 cancel(x)")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("controlrpc: 序列化帧失败: %w", err)
	}
	if len(b) > MaxLine {
		return nil, fmt.Errorf("controlrpc: 帧 %d 字节超过上限 %d", len(b), MaxLine)
	}
	return b, nil
}

// Decode 解析一条帧并校验形状;未知字段报错(拼错的字段不能静默生效)。
func Decode(line []byte) (*Message, error) {
	if len(line) > MaxLine {
		return nil, fmt.Errorf("controlrpc: 帧 %d 字节超过上限 %d", len(line), MaxLine)
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	var m Message
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("controlrpc: 帧不是合法 JSON: %w", err)
	}
	if m.V != Version {
		return nil, fmt.Errorf("controlrpc: 协议版本 %d 不支持(当前 %d)", m.V, Version)
	}
	switch {
	case m.IsCancel():
		if m.EV != "" || m.ID != "" || m.M != "" || len(m.P) > 0 || m.E != nil || len(m.R) > 0 {
			return nil, fmt.Errorf("controlrpc: 取消帧只能带 x(得到 x=%q)", m.X)
		}
	case m.IsRequest():
		if m.ID == "" {
			return nil, fmt.Errorf("controlrpc: 请求缺少 id")
		}
		if !methodPattern.MatchString(m.M) {
			return nil, fmt.Errorf("controlrpc: 非法方法名 %q", m.M)
		}
		if m.E != nil || len(m.R) > 0 || m.EV != "" {
			return nil, fmt.Errorf("controlrpc: 请求不能带 r/e/ev(得到 %q)", m.M)
		}
	case m.IsResponse():
		if !responseShapeOK(&m) {
			return nil, fmt.Errorf("controlrpc: 响应 id=%q 必须恰好带 r 或 e", m.ID)
		}
	case m.IsEvent():
		if m.ID != "" {
			return nil, fmt.Errorf("controlrpc: 事件不能带 id(得到 %q)", m.EV)
		}
		if m.E != nil || len(m.R) > 0 {
			return nil, fmt.Errorf("controlrpc: 事件不能带 r/e(得到 %q)", m.EV)
		}
	default:
		return nil, fmt.Errorf("controlrpc: 帧既不是 request、response、event 也不是 cancel")
	}
	return &m, nil
}

func responseShapeOK(m *Message) bool {
	hasR := len(m.R) > 0
	hasE := m.E != nil
	if hasE {
		if m.E.Code == "" {
			return false
		}
	}
	return hasR != hasE
}
