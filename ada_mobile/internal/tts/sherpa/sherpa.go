// Package sherpa 是 sherpa-onnx 运行时的载体 native module：存在的
// 理由是把官方 AAR 带进 Android 构建。sherpa-onnx 的 Maven 坐标只在
// JitPack，mygo 的 Android 模板只有 google()+mavenCentral()、插件
// json 也无 repositories/本地文件字段，ada_tts 插件声明不了该依赖；
// 而 native module 的 kotlin/build.gradle.kts 是自有文件，可以声明
// 本地 AAR（构建期下载、SHA256 锁定，见该文件）。AAR 的 classes 与
// jni .so 随包后，ada_tts 插件的反射绑定（com.k2fsa.sherpa.onnx.*）
// 在真机可达；本包的 Kotlin 实现直引 OfflineTts 做编译期链接校验，
// consumer-rules.pro 保 R8 不裁剪反射目标类。
//
// iOS 无对应实现（sherpa-onnx xcframework 需 Swift native module 的
// binaryTarget 接入，另开一件），NewRuntime 在 iOS/桌面回
// errors.ErrUnsupported，不影响 ada_tts 插件自身的可用性判定。
package sherpa

// Runtime 报告随包的 sherpa-onnx 运行时版本。
//
//mygo:native
type Runtime interface {
	// Version 返回运行时版本，如 "1.13.5"；同时证明 AAR 的
	// OfflineTts 类在包内可达。
	Version() (string, error)
}
