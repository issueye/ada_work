import Foundation

/// Go 侧 ada_tts 插件的 iOS 骨架：在线 TTS 目前在 Go 侧合成后用原生播放器
/// 播放；iOS 尚未实现 AVPlayer/AVAudioEngine 播放封装，Go 侧 Available 只对
/// Android 返回 true，因此入口在 iOS 不展示。骨架仍保留协议形状供后续补齐。
final class AdaTtsPlugin: MyGoPlugin {
    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        switch method {
        case "speak":
            reply(.failure(PluginFailure(
                "Unavailable",
                "iOS 在线朗读播放器尚未实现，当前仅 Android 支持"
            )))
        case "pause", "resume", "stop":
            // 没有句子在播，幂等成功，与 Android 侧语义一致。
            reply(.success(["speaking": false]))
        default:
            reply(.failure(PluginFailure("UnknownMethod", method)))
        }
    }
}
