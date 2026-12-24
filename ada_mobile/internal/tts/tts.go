// Package tts 是移动端报告语音输出的 Go 侧：复用 ada_go/platform/tts 的多引擎
// 在线合成能力，并由 Controller 串行管理「后台合成 + 原生 MediaPlayer 播放」。
//
// 架构：Go 侧负责调在线接口把一句/一段合成写成音频文件（WAV/MP3），再交给
// 原生插件 ada_tts 的 MediaPlayer 播放；播完原生发 done、失败发 error 回 Go。
// 上层 readout.go 维护分句队列，onDone(nil) 后继续下一句。语速在 MediaPlayer
// 端统一调节（playbackParams），因此各引擎对语速参数支持不一也不影响体验。
package tts

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	core "github.com/issueye/ada_go_v2/platform/tts"
)

// 引擎核心、配置与错误类型统一由 ada_go/platform/tts 提供，中继服务与移动端共用。
type (
	Config       = core.Config
	Error        = core.Error
	ProviderInfo = core.ProviderInfo
	VoiceOption  = core.VoiceOption
)

const (
	CodeRuntimeMissing  = core.CodeRuntimeMissing
	CodeUnavailable     = core.CodeUnavailable
	CodeBusy            = core.CodeBusy
	CodeConfigMissing   = core.CodeConfigMissing
	CodeCancelled       = core.CodeCancelled
	CodeSpeakFailed     = core.CodeSpeakFailed
	CodeContentRejected = core.CodeContentRejected

	ProviderAda = core.ProviderAda

	// 仅保留历史常量别名以兼容旧测试/内部引用；移动端 UI 只暴露 ProviderAda。
	ProviderEdge     = core.ProviderEdge
	ProviderDeepSeek = core.ProviderDeepSeek
	ProviderStepFun  = core.ProviderStepFun
	ProviderTencent  = core.ProviderTencent
	ProviderOpenAI   = core.ProviderOpenAI

	// 移动端只保留聚合服务这一个朗读引擎：各厂商引擎由中继服务统一托管。
	DefaultTTSProvider = core.ProviderAda
)

const pluginID = "ada_tts"

// Providers 返回移动端唯一可选的朗读引擎（A哒聚合服务）。
func Providers() []core.ProviderInfo {
	return []core.ProviderInfo{*core.ProviderByID(core.ProviderAda)}
}

// ProviderByID 兼容旧配置里保存的其它引擎值：一律映射到聚合服务。
func ProviderByID(id string) *core.ProviderInfo {
	p := *core.ProviderByID(core.ProviderAda)
	return &p
}

// NormalizeConfig 把任何旧引擎配置归一为聚合服务配置（保留令牌与地址/音色）。
func NormalizeConfig(c Config) Config {
	c.Provider = core.ProviderAda
	return core.NormalizeConfig(c)
}

func ValidateConfig(c Config) error {
	return core.ValidateConfig(NormalizeConfig(c))
}

// synthesizeFn 可在测试中替换，避免单测依赖外网。
var synthesizeFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
	return core.Synthesize(ctx, NormalizeConfig(cfg), text, outDir)
}

// Controller 串行管理一句朗读（含后台在线合成与原生播放）：同一时刻只允许
// 一句在合成/播放。事件订阅只订一次、按当前句分发；Stop 会取消正在进行的
// HTTP/WebSocket 请求并释放原生播放器，迟到事件直接丢弃。
type Controller struct {
	mu         sync.Mutex
	subscribed bool
	active     bool
	gen        int
	onDone     func(error)
	cancel     context.CancelFunc
	playPath   string
}

// New 创建语音输出控制器；桌面预览下 Available 为 false，入口隐藏。
func New() *Controller { return &Controller{} }

// 测试可注入假的平台与原生调用。
var (
	currentGOOS     = runtime.GOOS
	nativeAvailable = func() bool { return mygo.Native(pluginID).Available() }
	callNative      = func(ctx context.Context, method string, args any) error {
		return mygo.Native(pluginID).Call(ctx, method, args, nil)
	}
	subscribeNative = func(name string, fn func(data []byte)) {
		mygo.Native(pluginID).On(name, fn)
	}
	ctlTimeout = 8 * time.Second
)

// Available 报告当前平台能否朗读：Android 且原生播放插件在包内。
// 在线引擎在 Go 侧合成，原生只负责 MediaPlayer 播放，无需本地模型/运行时。
func (c *Controller) Available() bool {
	if c == nil {
		return false
	}
	if currentGOOS != "android" {
		return false
	}
	return nativeAvailable()
}

type speakArgs struct {
	Path  string  `json:"path"`
	Speed float64 `json:"speed"`
}

// Speak 开始朗读一段文本：先在后台调用所选在线引擎合成，合成成功后交给原生
// 播放器播放；播完经 onDone(nil)、失败经 onDone(err) 通知（原生事件在主线程，
// 合成失败从后台 goroutine 回调，调用方按需 postRun 回 UI 线程）。参数校验失败、
// 未连接原生或 Busy 同步返回错误且不调 onDone。speed 夹到 [0.5, 2.0]，0 按 1.0。
func (c *Controller) Speak(cfg Config, text string, speed float64, onDone func(error)) error {
	if !c.Available() {
		return &Error{Code: CodeUnavailable, Message: "当前平台不支持语音朗读"}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return &Error{Code: CodeSpeakFailed, Message: "没有可朗读的文本"}
	}
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg); err != nil {
		return err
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
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	c.cancel = cancel
	c.mu.Unlock()

	go func() {
		path, err := synthesizeFn(ctx, cfg, text, os.TempDir())
		cancel() // 合成阶段结束，后续原生播放不再受合成 ctx 约束
		if err != nil {
			c.failIfCurrent(gen, asError(err))
			return
		}
		c.mu.Lock()
		if c.gen != gen || !c.active {
			c.mu.Unlock()
			_ = os.Remove(path)
			return
		}
		c.playPath = path
		c.mu.Unlock()

		sctx, scancel := context.WithTimeout(context.Background(), ctlTimeout)
		err = callNative(sctx, "speak", speakArgs{Path: path, Speed: speed})
		scancel()
		if err != nil {
			_ = os.Remove(path)
			c.failIfCurrent(gen, asError(err))
		}
	}()
	return nil
}

// Pause 暂停当前播放；正在后台合成时也会记下，原生 prepared 后保持暂停。
func (c *Controller) Pause() { c.control("pause") }

// Resume 继续当前播放。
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

// Stop 立即停播并作废当前句（取消在线请求、释放原生播放器）：会话当场关闭且
// 不调 onDone，之后到达的 done/error 不再分发。没有句子在跑时是空操作。
func (c *Controller) Stop() {
	c.mu.Lock()
	if !c.active {
		c.mu.Unlock()
		return
	}
	c.gen++
	c.active = false
	fnCancel := c.cancel
	c.cancel = nil
	path := c.playPath
	c.playPath = ""
	c.onDone = nil
	c.mu.Unlock()

	if fnCancel != nil {
		fnCancel()
	}
	if path != "" {
		_ = os.Remove(path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), ctlTimeout)
	defer cancel()
	if err := callNative(ctx, "stop", nil); err != nil {
		log.Printf("[tts] 停止朗读失败: %v", err)
	}
}

func (c *Controller) failIfCurrent(gen int, err error) {
	if fn, ok := c.closeSessionFor(gen); ok && fn != nil {
		fn(err)
	}
}

func (c *Controller) closeSessionFor(gen int) (func(error), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.gen != gen {
		return nil, false
	}
	return c.closeSessionLocked(), true
}

func (c *Controller) closeSession() (func(error), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active {
		return nil, false
	}
	return c.closeSessionLocked(), true
}

func (c *Controller) closeSessionLocked() func(error) {
	c.active = false
	fn := c.onDone
	c.onDone = nil
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	path := c.playPath
	c.playPath = ""
	if path != "" {
		go func() { _ = os.Remove(path) }()
	}
	return fn
}

// subscribeLocked 只订一次 done/error 两个事件，之后按当前句分发。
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
		if json.Unmarshal(data, &p) != nil || p.Code == "" {
			p.Code = CodeSpeakFailed
		}
		if fn, ok := c.closeSession(); ok && fn != nil {
			fn(&Error{Code: p.Code, Message: p.Message})
		}
	})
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
		return &Error{Code: CodeSpeakFailed, Message: "语音请求超时，请检查网络后重试"}
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Code: CodeCancelled, Message: "朗读已取消"}
	}
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	return &Error{Code: CodeSpeakFailed, Message: err.Error()}
}
