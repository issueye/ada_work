import AVFoundation
import Foundation

/// Go 侧 ada_tts 插件的 iOS 入口：报告朗读（Kokoro + sherpa-onnx）。
///
/// 构建缺口（勿假装真机已通）：iOS 侧 sherpa-onnx 是 C 桥形状
/// （SherpaOnnxOfflineTtsWrapper 等），需要把 sherpa-onnx
/// xcframework 嵌入包内才能引用；mygo v1.0.0-beta.14 的插件 json
/// 无 xcframework/仓库声明字段，当前无法嵌入。因此这里只实现
/// 接口骨架：speak 回 PluginFailure("RuntimeMissing", 说明)，
/// pause/resume/stop 为空操作成功，Go 侧据此向用户明示。
///
/// 接入步骤（mygo 支持嵌入 xcframework 后）：
/// 1. 插件 json 的 ios 段声明 sherpa-onnx xcframework 与
///    AVFoundation 框架；
/// 2. 用条件编译守卫真实实现，例如 `#if canImport(SherpaOnnx)`
///    包住 wrapper 引用，无库时仍回 RuntimeMissing，动态查找
///    （NSClassFromString）对 C 桥 wrapper 不适用，不要走那条路；
/// 3. 按 Android 同口径构造 OfflineTts 配置（model.int8.onnx /
///    voices.bin / tokens.txt / espeak-ng-data / lexicon-*.txt /
///    dict / lang="zh"，ruleFsts 为 phone/date/number-zh.fst），
///    generate(text, sid, speed) 得到 Float PCM 与采样率（24kHz）；
/// 4. 用 AVAudioEngine + AVAudioPlayerNode 播放 PCM，pause/resume
///    对应 playerNode.pause()/play()，stop 停播并作废当前句；
///    合成放后台队列，播完经 PluginHost.emit("ada_tts", "done")
///    回 Go，失败 emit "error" 带 code/message。
final class AdaTtsPlugin: MyGoPlugin {
    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        switch method {
        case "speak":
            reply(.failure(PluginFailure(
                "RuntimeMissing",
                "iOS 版 sherpa-onnx 运行时尚未嵌入（待 mygo 支持 xcframework），暂不能朗读"
            )))
        case "pause", "resume", "stop":
            // 没有句子在播，幂等成功，与 Android 侧语义一致。
            reply(.success(["speaking": false]))
        default:
            reply(.failure(PluginFailure("UnknownMethod", method)))
        }
    }
}
