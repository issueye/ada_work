import AVFoundation
import Foundation
import Speech

/// Go 侧 ada_voice 插件的 iOS 入口：SFSpeechRecognizer 中文听写，
/// partial/final/error 经 PluginHost.emit 回 Go，识别文本只进输入草稿。
///
/// 设备支持端侧识别时开启 requiresOnDeviceRecognition，音频不出设备；
/// 不支持时走系统语音识别服务。全部状态串行在一条队列上，generation
/// 区分会话，cancel 后迟到的授权/识别回调一律丢弃，不串到下一次听写。
final class AdaVoicePlugin: MyGoPlugin {
    private let queue = DispatchQueue(label: "dev.mygo.ada_voice")
    private var generation = 0
    private var starting = false
    private var listening = false
    private var stopRequested = false
    private var recognizer: SFSpeechRecognizer?
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var task: SFSpeechRecognitionTask?
    private var engine: AVAudioEngine?
    private var lastText = ""
    private var silenceTimer: DispatchWorkItem?
    private var stopFallback: DispatchWorkItem?

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        queue.async {
            switch method {
            case "start":
                self.start(reply)
            case "stop":
                self.stop(reply)
            case "cancel":
                self.cancel(reply)
            default:
                reply(.failure(PluginFailure("UnknownMethod", method)))
            }
        }
    }

    // MARK: - start

    private func start(_ reply: @escaping PluginReply) {
        if starting || listening {
            reply(.failure(PluginFailure("Busy", "语音输入已在进行中")))
            return
        }
        generation += 1
        let gen = generation
        starting = true
        stopRequested = false
        lastText = ""
        guard let recognizer = SFSpeechRecognizer(locale: Locale(identifier: "zh-CN")),
              recognizer.isAvailable else {
            starting = false
            reply(.failure(PluginFailure("NoService", "当前设备没有可用的语音识别服务")))
            return
        }
        self.recognizer = recognizer
        SFSpeechRecognizer.requestAuthorization { status in
            self.queue.async {
                guard gen == self.generation else {
                    reply(.failure(PluginFailure("Cancelled", "语音输入已取消")))
                    return
                }
                guard status == .authorized else {
                    self.starting = false
                    reply(.failure(PluginFailure("PermissionDenied", "语音识别权限被拒绝")))
                    return
                }
                self.requestMicrophone(gen, reply)
            }
        }
    }

    private func requestMicrophone(_ gen: Int, _ reply: @escaping PluginReply) {
        let session = AVAudioSession.sharedInstance()
        switch session.recordPermission {
        case .granted:
            begin(gen, reply)
        case .denied:
            starting = false
            reply(.failure(PluginFailure("PermissionDenied", "麦克风权限被拒绝")))
        case .undetermined:
            session.requestRecordPermission { granted in
                self.queue.async {
                    guard gen == self.generation else {
                        reply(.failure(PluginFailure("Cancelled", "语音输入已取消")))
                        return
                    }
                    if granted {
                        self.begin(gen, reply)
                    } else {
                        self.starting = false
                        reply(.failure(PluginFailure("PermissionDenied", "麦克风权限被拒绝")))
                    }
                }
            }
        @unknown default:
            starting = false
            reply(.failure(PluginFailure("PermissionDenied", "麦克风权限被拒绝")))
        }
    }

    /// 权限就绪后真正开始聆听；在 queue 上执行。
    private func begin(_ gen: Int, _ reply: @escaping PluginReply) {
        guard gen == generation, let recognizer else {
            reply(.failure(PluginFailure("Cancelled", "语音输入已取消")))
            return
        }
        if stopRequested {
            // 授权弹窗期间用户已点停止：直接以空 final 收尾，不开麦。
            starting = false
            reply(.success(["listening": false]))
            emitFinal("")
            return
        }
        do {
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.record, mode: .measurement, options: [.duckOthers])
            try session.setActive(true)

            let request = SFSpeechAudioBufferRecognitionRequest()
            request.shouldReportPartialResults = true
            request.taskHint = .dictation
            if recognizer.supportsOnDeviceRecognition {
                request.requiresOnDeviceRecognition = true
            }
            self.request = request

            let engine = AVAudioEngine()
            self.engine = engine
            let input = engine.inputNode
            let format = input.outputFormat(forBus: 0)
            guard format.sampleRate > 0, format.channelCount > 0 else {
                throw PluginFailure("NoService", "没有可用的音频输入")
            }
            // tap 在音频线程回调，只捕获 request 本身，不碰插件状态。
            input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
                request.append(buffer)
            }
            engine.prepare()
            try engine.start()

            task = recognizer.recognitionTask(with: request) { [weak self] result, error in
                self?.queue.async {
                    self?.handle(gen, result: result, error: error)
                }
            }
            starting = false
            listening = true
            // 还没开口先给 5 秒；之后每次 partial 更新都把静音超时重置为约 2.5 秒。
            armSilenceTimer(gen, after: 5.0)
            reply(.success(["listening": true]))
        } catch let failure as PluginFailure {
            teardown()
            starting = false
            reply(.failure(failure))
        } catch {
            teardown()
            starting = false
            reply(.failure(PluginFailure("StartFailed", error.localizedDescription)))
        }
    }

    // MARK: - stop / cancel

    /// endAudio + finish 让系统把 final 回来；3 秒没回音就用最后的
    /// partial 当 final 收尾，避免 UI 卡在聆听态。
    private func stop(_ reply: @escaping PluginReply) {
        if starting {
            stopRequested = true
            reply(.success(["listening": false]))
            return
        }
        guard listening else {
            reply(.success(["listening": false]))
            return
        }
        let gen = generation
        silenceTimer?.cancel()
        silenceTimer = nil
        request?.endAudio()
        task?.finish()
        let fallback = DispatchWorkItem { [weak self] in
            guard let self, gen == self.generation, self.listening else { return }
            let text = self.lastText
            self.finishSession()
            self.emitFinal(text)
        }
        stopFallback = fallback
        queue.asyncAfter(deadline: .now() + 3.0, execute: fallback)
        reply(.success(["listening": false]))
    }

    /// 立即丢弃本次听写：不发 final/error，迟到回调按 generation 丢弃。
    private func cancel(_ reply: @escaping PluginReply) {
        generation += 1
        starting = false
        listening = false
        stopRequested = false
        task?.cancel()
        teardown()
        reply(.success(["listening": false]))
    }

    // MARK: - 识别回调

    private func handle(_ gen: Int, result: SFSpeechRecognitionResult?, error: Error?) {
        guard gen == generation, listening else { return }
        if let result {
            let text = result.bestTranscription.formattedString
            if result.isFinal {
                let final = text.isEmpty ? lastText : text
                finishSession()
                emitFinal(final)
                return
            }
            if !text.isEmpty, text != lastText {
                lastText = text
                PluginHost.emit("ada_voice", "partial", ["text": text])
                armSilenceTimer(gen, after: 2.5)
            }
        }
        if let error {
            // 已有识别文本时出错多半是「说完了但没给 final」，用已有文本收尾，
            // 不让用户白说一遍；一个字都没有才报错误。
            if !lastText.isEmpty {
                let text = lastText
                finishSession()
                emitFinal(text)
                return
            }
            let (code, message) = mapError(error)
            finishSession()
            PluginHost.emit("ada_voice", "error", ["code": code, "message": message])
        }
    }

    /// partial 约 2.5 秒无更新视为说完：endAudio + finish 等 final，
    /// 再给 2 秒兜底直接用已有文本收尾。
    private func armSilenceTimer(_ gen: Int, after seconds: Double) {
        silenceTimer?.cancel()
        let item = DispatchWorkItem { [weak self] in
            guard let self, gen == self.generation, self.listening else { return }
            self.request?.endAudio()
            self.task?.finish()
            let fallback = DispatchWorkItem { [weak self] in
                guard let self, gen == self.generation, self.listening else { return }
                let text = self.lastText
                self.finishSession()
                self.emitFinal(text)
            }
            self.stopFallback = fallback
            self.queue.asyncAfter(deadline: .now() + 2.0, execute: fallback)
        }
        silenceTimer = item
        queue.asyncAfter(deadline: .now() + seconds, execute: item)
    }

    // MARK: - 收尾

    private func finishSession() {
        listening = false
        starting = false
        teardown()
    }

    /// 释放引擎/请求/任务与音频会话；在 queue 上执行，可重复调用。
    private func teardown() {
        silenceTimer?.cancel()
        silenceTimer = nil
        stopFallback?.cancel()
        stopFallback = nil
        if let engine {
            engine.inputNode.removeTap(onBus: 0)
            engine.stop()
            self.engine = nil
        }
        request?.endAudio()
        request = nil
        task = nil
        recognizer = nil
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private func emitFinal(_ text: String) {
        PluginHost.emit("ada_voice", "final", ["text": text])
    }

    private func mapError(_ error: Error) -> (String, String) {
        let ns = error as NSError
        // kAFAssistantErrorDomain 203 是「没有检测到语音」的超时。
        if ns.domain == "kAFAssistantErrorDomain", ns.code == 203 {
            return ("Timeout", "没有检测到语音")
        }
        if ns.domain == "kAFAssistantErrorDomain", ns.code == 216 {
            return ("NoMatch", "没有听清，请重试")
        }
        return ("RecognitionFailed", error.localizedDescription)
    }
}
