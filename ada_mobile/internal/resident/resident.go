// Package resident 让移动端在用户把 A哒切到后台后仍保持进程与网络连接。
//
// Android 使用应用自带的前台服务（常驻通知 + START_STICKY），解除 MyGo
// Power.KeepRunning 的短时服务约 3 分钟上限；其它平台退回官方 KeepRunning
// （桌面预览防止节流，iOS 只提供系统允许的有限后台时间）。是否应该常驻由
// 上层 App 根据“已配置连接/正在自动重连”决定，本包只负责申请与释放。
package resident

import (
	"context"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const (
	pluginID    = "ada_resident"
	androidGOOS = "android"
)

// Controller 串行管理一份后台常驻申请：Enable 可重复调用（用于回到前台后刷新），
// Disable 必须释放对应的官方 KeepRunning 句柄或停止 Android 前台服务。
type Controller struct {
	title  string
	text   string
	reason string

	mu      sync.Mutex
	enabled bool
	release func()
}

// New 创建后台常驻控制器。title/text 用于 Android 常驻通知，reason 用于
// 桌面预览的 KeepRunning 说明；三者都不包含令牌或消息正文。
func New(title, text, reason string) *Controller {
	return &Controller{title: title, text: text, reason: reason}
}

// 测试可在 Windows 上注入假的平台调用，验证申请、释放和刷新语义。
var (
	currentGOOS    = runtime.GOOS
	callNative     = callAndroid
	holdKeepAwake  = func(reason string) func() { return mygo.Power.KeepRunning(reason) }
	androidTimeout = 8 * time.Second
)

// Enable 申请后台常驻；重复调用是幂等的，Android 上会重新下发 start，
// 因为系统可能在进程仍存活时回收过前台服务。
func (c *Controller) Enable() {
	if c == nil {
		return
	}
	c.mu.Lock()
	already := c.enabled
	c.enabled = true
	c.mu.Unlock()
	if currentGOOS == androidGOOS {
		go c.androidStart()
		return
	}
	if already {
		return
	}
	go c.keepRunningStart()
}

// Disable 释放后台常驻；手动断开或局域网重试耗尽后调用。可重复调用。
func (c *Controller) Disable() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.enabled = false
	release := c.release
	c.release = nil
	c.mu.Unlock()
	if release != nil {
		release()
	}
	if currentGOOS == androidGOOS {
		go c.androidStop()
	}
}

func (c *Controller) isEnabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

func (c *Controller) keepRunningStart() {
	release := holdKeepAwake(c.reason)
	c.mu.Lock()
	if !c.enabled {
		c.mu.Unlock()
		if release != nil {
			release()
		}
		return
	}
	old := c.release
	c.release = release
	c.mu.Unlock()
	if old != nil {
		old()
	}
}

func (c *Controller) androidStart() {
	if !c.isEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), androidTimeout)
	defer cancel()
	if err := callNative(ctx, "start", map[string]string{"title": c.title, "text": c.text}); err != nil {
		log.Printf("[resident] 启动 Android 后台常驻失败: %v", err)
		return
	}
	// start 请求与 Disable 竞态时，停止后到的启动结果，避免服务在用户断开后仍驻留。
	if !c.isEnabled() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), androidTimeout)
		defer stopCancel()
		_ = callNative(stopCtx, "stop", nil)
	}
}

func (c *Controller) androidStop() {
	ctx, cancel := context.WithTimeout(context.Background(), androidTimeout)
	defer cancel()
	if err := callNative(ctx, "stop", nil); err != nil {
		log.Printf("[resident] 停止 Android 后台常驻失败: %v", err)
	}
}

func callAndroid(ctx context.Context, method string, args any) error {
	return mygo.Native(pluginID).Call(ctx, method, args, nil)
}
