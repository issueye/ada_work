// Package tts 是移动端报告语音输出（TTS）的 Go 侧：经 mygo 原生插件
// ada_tts 调用 sherpa-onnx + Kokoro 本地合成并播放，逐句朗读，上层
// 维护分句队列推进。模型包的下载/校验/解压见 model.go。
//
// 构建缺口（重要，勿假装真机已通）：sherpa-onnx Android 官方坐标
// com.github.k2-fsa.sherpa-onnx:sherpa-onnx:v1.13.5 只在 JitPack，
// mygo v1.0.0-beta.14 的 Android 模板只有 google()+mavenCentral()、
// 插件 json 也无 repositories 字段，直接声明该依赖会让 Android
// 构建解析失败。因此原生层用反射绑定 sherpa-onnx 类（编译不依赖、
// 运行时有库才可用），插件 json 不声明不可解析依赖；运行时缺库时
// speak 回 CodeRuntimeMissing。mygo 支持自定义仓库后，在插件 json
// 加 dependencies 坐标即可启用 Android 反射路径；iOS 需
// sherpa-onnx xcframework 嵌入，同样待 mygo 支持，Swift 侧目前只
// 实现接口骨架并回 RuntimeMissing（见 ios/AdaTtsPlugin.swift）。
package tts

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const pluginID = "ada_tts"

// DefaultSpeakerID 是 Kokoro v1.1 多语言包的中文女声音色 sid（中文
// 音色在 sid 3 附近）；待真机试听后调整，只改这一处。
const DefaultSpeakerID = 3

// 错误码：原生侧 PluginFailure 与事件 error 共用同一套，上层按 Code 映射文案。
const (
	CodeRuntimeMissing = "RuntimeMissing" // sherpa-onnx 运行时未随包提供（构建缺口）
	CodeUnavailable    = "Unavailable"    // 当前平台没有原生 TTS 插件（桌面预览）
	CodeBusy           = "Busy"           // 已有一句在合成/播放
	CodeCancelled      = "Cancelled"      // 播放途中被 Stop 作废
	CodeModelMissing   = "ModelMissing"   // 模型目录缺关键文件
	CodeSpeakFailed    = "SpeakFailed"    // 其它合成/播放失败
)

// Error 是带 Code 的语音输出错误；Message 是给人看的说明。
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

// Controller 串行管理一句朗读：同一时刻只允许一句在合成/播放，
// 事件订阅只订一次、按当前句分发；done/error 到达或 Stop 后会话
// 关闭，迟到事件直接丢弃，不会串到下一句。分句队列由上层维护：
// onDone(nil) 后再 Speak 下一句。
type Controller struct {
	mu         sync.Mutex
	subscribed bool
	active     bool
	gen        int
	onDone     func(error)
}

// New 创建语音输出控制器；桌面预览下 Available 为 false，入口应隐藏。
func New() *Controller { return &Controller{} }

// 测试可注入假的平台与原生调用，验证可用性、事件分发与竞态语义
// （仿 internal/voice 的 currentGOOS/callNative 模式）。
var (
	currentGOOS     = runtime.GOOS
	nativeAvailable = func() bool { return mygo.Native(pluginID).Available() }
	callNative      = func(ctx context.Context, method string, args any) error {
		return mygo.Native(pluginID).Call(ctx, method, args, nil)
	}
	subscribeNative = func(name string, fn func(data []byte)) {
		mygo.Native(pluginID).On(name, fn)
	}
	// speak 的原生 reply 只确认已受理（合成在后台线程），不等待播完，
	// 因此超时只需覆盖反射绑定与建实例；pause/resume/stop 是即时调用。
	speakTimeout = 30 * time.Second
	ctlTimeout   = 8 * time.Second
)

// Available 报告当前平台能否朗读：仅 Android/iOS 且原生插件在包内。
// 注意这不保证 sherpa-onnx 运行时已嵌入——缺库时 Speak 回
// CodeRuntimeMissing，上层据此明示构建缺口。
func (c *Controller) Available() bool {
	if c == nil {
		return false
	}
	if currentGOOS != "android" && currentGOOS != "ios" {
		return false
	}
	return nativeAvailable()
}

type speakArgs struct {
	ModelDir string  `json:"modelDir"`
	Text     string  `json:"text"`
	Speed    float64 `json:"speed"`
	SID      int     `json:"sid"`
}

// Speak 合成并播放一句。原生受理成功后立即返回，播完经 onDone(nil)
// 通知、合成/播放失败经 onDone(err) 通知（回调在主线程触发，mygo
// Native.On 语义）。不可用回 CodeUnavailable、已有一句在播回
// CodeBusy、运行时缺库回 CodeRuntimeMissing——这些同步错误不会再
// 调 onDone。speed 会夹到 [0.5, 2.0]，0 按 1.0。
func (c *Controller) Speak(modelDir, text string, speed float64, onDone func(error)) error {
	if !c.Available() {
		return &Error{Code: CodeUnavailable, Message: "当前平台不支持语音朗读"}
	}
	if strings.TrimSpace(modelDir) == "" {
		return &Error{Code: CodeModelMissing, Message: "语音模型尚未下载"}
	}
	if strings.TrimSpace(text) == "" {
		return &Error{Code: CodeSpeakFailed, Message: "没有可朗读的文本"}
	}
	if speed <= 0 {
		speed = 1
	}
	if speed < 0.5 {
		speed = 0.5
	}
	if speed > 2 {
		speed = 2
	}
	c.mu.Lock()
	if c.active {
		c.mu.Unlock()
		return &Error{Code: CodeBusy, Message: "语音朗读已在进行中"}
	}
	c.subscribeLocked()
	c.gen++
	gen := c.gen
	c.active = true
	c.onDone = onDone
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), speakTimeout)
	defer cancel()
	args := speakArgs{ModelDir: modelDir, Text: text, Speed: speed, SID: DefaultSpeakerID}
	if err := callNative(ctx, "speak", args); err != nil {
		// 受理失败（含 RuntimeMissing）：会话归还，允许上层重试/提示；
		// 途中被 Stop（gen 已变）时会话归新状态管，这里不回滚。
		c.mu.Lock()
		if c.gen == gen {
			c.active = false
			c.onDone = nil
		}
		c.mu.Unlock()
		return asError(err)
	}
	return nil
}

// Pause 暂停当前句播放（原生 AudioTrack.pause）；没有句子在播时空操作。
func (c *Controller) Pause() { c.control("pause") }

// Resume 继续当前句播放（原生 AudioTrack.play）；没有句子在播时空操作。
func (c *Controller) Resume() { c.control("resume") }

func (c *Controller) control(method string) {
	c.mu.Lock()
	active := c.active
	c.mu.Unlock()
	if !active {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), ctlTimeout)
	defer cancel()
	if err := callNative(ctx, method, nil); err != nil {
		log.Printf("[tts] %s 失败: %v", method, err)
	}
}

// Stop 立即停播并作废当前句（新一轮开始/离开会话/审批到达时用）：
// 会话当场关闭且不调 onDone，之后到达的 done/error 不再分发。
// 没有句子在播时是空操作。
func (c *Controller) Stop() {
	c.mu.Lock()
	if !c.active {
		c.mu.Unlock()
		return
	}
	c.gen++
	c.active = false
	c.onDone = nil
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), ctlTimeout)
	defer cancel()
	if err := callNative(ctx, "stop", nil); err != nil {
		log.Printf("[tts] 停止朗读失败: %v", err)
	}
}

// subscribeLocked 只订一次 done/error 两个事件，之后按当前句分发。
// 调用方须持有 c.mu。
func (c *Controller) subscribeLocked() {
	if c.subscribed {
		return
	}
	c.subscribed = true
	subscribeNative("done", func(data []byte) {
		if fn, ok := c.closeSession(); ok && fn != nil {
			fn(nil)
		}
	})
	subscribeNative("error", func(data []byte) {
		var p struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &p) != nil {
			p.Code = CodeSpeakFailed
		}
		if p.Code == "" {
			p.Code = CodeSpeakFailed
		}
		if fn, ok := c.closeSession(); ok && fn != nil {
			fn(&Error{Code: p.Code, Message: p.Message})
		}
	})
}

// closeSession 关闭当前句并返回其 onDone；没有句子时 ok=false，
// 迟到/重复的 done/error 据此丢弃。
func (c *Controller) closeSession() (func(error), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active {
		return nil, false
	}
	c.active = false
	fn := c.onDone
	c.onDone = nil
	return fn, true
}

// asError 把原生调用错误归一成 *Error，保留原生 Code 供上层映射文案。
func asError(err error) error {
	var ne *mygo.NativeError
	if errors.As(err, &ne) {
		return &Error{Code: ne.Code, Message: ne.Message}
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return &Error{Code: CodeUnavailable, Message: "当前平台不支持语音朗读"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: CodeSpeakFailed, Message: "等待语音合成启动超时"}
	}
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	return &Error{Code: CodeSpeakFailed, Message: err.Error()}
}
