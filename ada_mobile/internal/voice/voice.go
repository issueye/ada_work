// Package voice 是移动端语音输入（STT）的 Go 侧：经 mygo 原生插件
// ada_voice 调用 Android SpeechRecognizer / iOS SFSpeechRecognizer，
// 把 partial/final 识别文本以回调交给上层填进输入草稿。
//
// 隐私口径：iOS 在设备支持时开启端侧识别（requiresOnDeviceRecognition）；
// Android 不强制 preferOffline（中文离线包常缺，强制会直接无服务），
// 识别可能由手机厂商的语音服务处理，上层 UI 必须明示。识别结果只进
// 草稿、绝不自动发送，由上层保证。
package voice

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const pluginID = "ada_voice"

// 错误码：原生侧 PluginFailure 与事件 error 共用同一套，上层按 Code 映射文案。
const (
	CodePermissionDenied = "PermissionDenied" // 麦克风/语音识别权限被拒
	CodeNoService        = "NoService"        // 设备没有可用的语音识别服务（或不支持中文）
	CodeUnavailable      = "Unavailable"      // 当前平台没有原生语音插件（桌面预览）
	CodeBusy             = "Busy"             // 已有一次听写在进行（含等待 final）
	CodeCancelled        = "Cancelled"        // 启动途中被 CancelDictation 取消
	CodeTimeout          = "Timeout"          // 没有检测到语音
	CodeNoMatch          = "NoMatch"          // 没有听清
	CodeNetwork          = "Network"          // 识别服务网络不可用
	CodeStartFailed      = "StartFailed"      // 其它启动失败
)

// Error 是带 Code 的语音输入错误；Message 是给人看的说明，可直接拼进提示。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Code == "" {
		return e.Message
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// Handlers 是一次听写的回调。OnPartial 收到的是当前整句的最新识别文本
// （不是增量），上层以听写开始时的草稿为基线整体替换追加；OnFinal /
// OnError 之后本次听写结束。回调在主线程触发（mygo Native.On 语义）。
type Handlers struct {
	OnPartial func(text string)
	OnFinal   func(text string)
	OnError   func(err *Error)
}

// Controller 串行管理一次听写：同一时刻只允许一个会话，事件订阅只订
// 一次、按当前会话分发；final/error 到达或 Cancel 后会话关闭，迟到事件
// 直接丢弃，不会串到下一次听写。
type Controller struct {
	mu         sync.Mutex
	subscribed bool
	active     bool
	gen        int
	handlers   Handlers
}

// New 创建语音输入控制器；桌面预览下 Available 为 false，入口应隐藏。
func New() *Controller { return &Controller{} }

// 测试可注入假的平台与原生调用，验证可用性、事件分发与竞态语义
// （仿 internal/resident 的 currentGOOS/callNative 模式）。
var (
	currentGOOS     = runtime.GOOS
	nativeAvailable = func() bool { return mygo.Native(pluginID).Available() }
	callNative      = func(ctx context.Context, method string, args any) error {
		return mygo.Native(pluginID).Call(ctx, method, args, nil)
	}
	subscribeNative = func(name string, fn func(data []byte)) {
		mygo.Native(pluginID).On(name, fn)
	}
	// start 要等用户在权限弹窗上做决定，给足时间；stop/cancel 是即时调用。
	startTimeout = 2 * time.Minute
	stopTimeout  = 8 * time.Second
)

// Available 报告当前平台能否语音输入：仅 Android/iOS 且原生插件在包内。
// 注意这不保证设备有识别服务——Android 无服务时 StartDictation 回
// CodeNoService，上层据此提示。
func (c *Controller) Available() bool {
	if c == nil {
		return false
	}
	if currentGOOS != "android" && currentGOOS != "ios" {
		return false
	}
	return nativeAvailable()
}

// StartDictation 开始一次听写并等原生侧确认已开始聆听（权限弹窗期间
// 会阻塞，调用方应在 goroutine 里调用）。不可用回 CodeUnavailable、
// 已有听写在进行回 CodeBusy、权限被拒回 CodePermissionDenied、
// 无识别服务回 CodeNoService。成功后 partial/final/error 走 handlers。
func (c *Controller) StartDictation(h Handlers) error {
	if !c.Available() {
		return &Error{Code: CodeUnavailable, Message: "当前平台不支持语音输入"}
	}
	c.mu.Lock()
	if c.active {
		c.mu.Unlock()
		return &Error{Code: CodeBusy, Message: "语音输入已在进行中"}
	}
	c.subscribeLocked()
	c.gen++
	gen := c.gen
	c.active = true
	c.handlers = h
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	if err := callNative(ctx, "start", nil); err != nil {
		// 启动途中被 Cancel（gen 已变）时会话归新状态管，这里不回滚。
		c.mu.Lock()
		if c.gen == gen {
			c.active = false
			c.handlers = Handlers{}
		}
		c.mu.Unlock()
		return asError(err)
	}
	return nil
}

// StopDictation 请求结束聆听并等 final 回来（原生 stopListening /
// endAudio+finish）：handlers 保留，final/error 到达后会话自动关闭。
// 没有听写在进行时是空操作。
func (c *Controller) StopDictation() {
	c.mu.Lock()
	active := c.active
	c.mu.Unlock()
	if !active {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	if err := callNative(ctx, "stop", nil); err != nil {
		log.Printf("[voice] 停止语音输入失败: %v", err)
	}
}

// CancelDictation 立即丢弃本次听写（离开会话/发送/退后台时用）：
// 会话当场关闭，之后到达的 final/error 不再分发，避免迟到结果写回
// 已发送或已离开的草稿。没有听写在进行时是空操作。
func (c *Controller) CancelDictation() {
	c.mu.Lock()
	if !c.active {
		c.mu.Unlock()
		return
	}
	c.gen++
	c.active = false
	c.handlers = Handlers{}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	if err := callNative(ctx, "cancel", nil); err != nil {
		log.Printf("[voice] 取消语音输入失败: %v", err)
	}
}

// subscribeLocked 只订一次 partial/final/error 三个事件，之后按当前
// 会话分发。调用方须持有 c.mu。
func (c *Controller) subscribeLocked() {
	if c.subscribed {
		return
	}
	c.subscribed = true
	subscribeNative("partial", func(data []byte) {
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(data, &p) != nil {
			return
		}
		c.mu.Lock()
		h, active := c.handlers, c.active
		c.mu.Unlock()
		if active && h.OnPartial != nil {
			h.OnPartial(p.Text)
		}
	})
	subscribeNative("final", func(data []byte) {
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(data, &p) != nil {
			return
		}
		if h, ok := c.closeSession(); ok && h.OnFinal != nil {
			h.OnFinal(p.Text)
		}
	})
	subscribeNative("error", func(data []byte) {
		var p struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &p) != nil {
			return
		}
		if h, ok := c.closeSession(); ok && h.OnError != nil {
			h.OnError(&Error{Code: p.Code, Message: p.Message})
		}
	})
}

// closeSession 关闭当前会话并返回其 handlers；没有会话时 ok=false，
// 迟到/重复的 final/error 据此丢弃。
func (c *Controller) closeSession() (Handlers, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active {
		return Handlers{}, false
	}
	c.active = false
	h := c.handlers
	c.handlers = Handlers{}
	return h, true
}

// asError 把原生调用错误归一成 *Error，保留原生 Code 供上层映射文案。
func asError(err error) error {
	var ne *mygo.NativeError
	if errors.As(err, &ne) {
		return &Error{Code: ne.Code, Message: ne.Message}
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return &Error{Code: CodeUnavailable, Message: "当前平台不支持语音输入"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: CodeTimeout, Message: "等待语音输入启动超时"}
	}
	var ve *Error
	if errors.As(err, &ve) {
		return ve
	}
	return &Error{Code: CodeStartFailed, Message: err.Error()}
}
