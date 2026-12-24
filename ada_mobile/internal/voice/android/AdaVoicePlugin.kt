package dev.mygo

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import android.util.Log
import org.json.JSONObject

/**
 * Go 侧 ada_voice 插件的 Android 入口：系统 SpeechRecognizer 中文听写，
 * partial/final/error 经 PluginHost.emit 回 Go，识别文本只进输入草稿。
 *
 * 不强制 EXTRA_PREFER_OFFLINE：中文离线包在多数厂商机上缺失，强制会
 * 直接无服务；识别可能由手机厂商的语音服务处理，Go 侧 UI 已明示。
 *
 * SpeechRecognizer 必须在主线程创建/调用：插件 call 本就在 UI 线程，
 * 权限回调与 stop/cancel 仍统一切回主线程再碰 recognizer。状态用
 * generation 区分会话，cancel 后迟到的权限回调/识别回调一律丢弃，
 * 不会串到下一次听写。
 */
class AdaVoicePlugin : MyGoPlugin {
    private val main = Handler(Looper.getMainLooper())
    private val lock = Any()
    private var recognizer: SpeechRecognizer? = null
    private var generation = 0
    private var starting = false
    private var listening = false
    private var stopRequested = false
    private var cancelled = false
    private var lastPartial = ""

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "start" -> start(reply)
            "stop" -> onMain { stop(reply) }
            "cancel" -> onMain { cancel(reply) }
            else -> reply.failure(PluginFailure("UnknownMethod", method))
        }
    }

    private fun onMain(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) block() else main.post(block)
    }

    private fun start(reply: PluginReply) {
        val gen: Int
        synchronized(lock) {
            if (starting || listening) {
                reply.failure(PluginFailure("Busy", "语音输入已在进行中"))
                return
            }
            gen = ++generation
            starting = true
            stopRequested = false
            cancelled = false
            lastPartial = ""
        }
        if (!SpeechRecognizer.isRecognitionAvailable(PluginHost.context)) {
            failStart(gen, reply, PluginFailure("NoService", "当前设备没有可用的语音识别服务"))
            return
        }
        if (PluginHost.context.checkSelfPermission(Manifest.permission.RECORD_AUDIO) ==
            PackageManager.PERMISSION_GRANTED
        ) {
            onMain { begin(gen, reply) }
            return
        }
        PluginHost.requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO)) { granted ->
            onMain {
                if (granted) {
                    begin(gen, reply)
                } else {
                    failStart(gen, reply, PluginFailure("PermissionDenied", "麦克风权限被拒绝"))
                }
            }
        }
    }

    /** 权限就绪后真正开始聆听；主线程执行。 */
    private fun begin(gen: Int, reply: PluginReply) {
        synchronized(lock) {
            if (gen != generation || cancelled) {
                // 启动途中被 cancel：不开始聆听，start 调用以 Cancelled 收尾。
                reply.failure(PluginFailure("Cancelled", "语音输入已取消"))
                return
            }
            if (stopRequested) {
                // 权限弹窗期间用户已点停止：直接以空 final 收尾，不开麦。
                starting = false
                reply.success(mapOf("listening" to false))
                emitFinal("")
                return
            }
        }
        val rec = SpeechRecognizer.createSpeechRecognizer(PluginHost.context)
        rec.setRecognitionListener(listener(gen))
        val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
            putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
            putExtra(RecognizerIntent.EXTRA_LANGUAGE, "zh-CN")
            putExtra(RecognizerIntent.EXTRA_LANGUAGE_PREFERENCE, "zh-CN")
            putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
            putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1)
            // 说完停顿约 2.5 秒自动出 final；部分厂商会忽略这两个 extra，
            // 那时靠用户点麦克风 stopListening 收尾。
            putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_COMPLETE_SILENCE_LENGTH_MILLIS, 2500L)
            putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_POSSIBLY_COMPLETE_SILENCE_LENGTH_MILLIS, 2500L)
        }
        synchronized(lock) {
            recognizer = rec
            starting = false
            listening = true
        }
        try {
            rec.startListening(intent)
            reply.success(mapOf("listening" to true))
        } catch (e: Exception) {
            Log.w(TAG, "startListening: ${e.message}")
            finishSession(gen)
            reply.failure(PluginFailure("StartFailed", e.message ?: "语音识别启动失败"))
        }
    }

    /** stopListening 让服务把 final 回来；4 秒没回音就用最后的 partial 收尾，避免 UI 卡在聆听态。 */
    private fun stop(reply: PluginReply) {
        val rec: SpeechRecognizer?
        val gen: Int
        synchronized(lock) {
            if (starting) {
                stopRequested = true
                reply.success(mapOf("listening" to false))
                return
            }
            if (!listening) {
                reply.success(mapOf("listening" to false))
                return
            }
            rec = recognizer
            gen = generation
        }
        try {
            rec?.stopListening()
        } catch (e: Exception) {
            Log.w(TAG, "stopListening: ${e.message}")
        }
        main.postDelayed({
            val text: String?
            synchronized(lock) {
                text = if (gen == generation && listening) lastPartial else null
            }
            if (text != null) {
                finishSession(gen)
                emitFinal(text)
            }
        }, STOP_FALLBACK_MS)
        reply.success(mapOf("listening" to false))
    }

    /** 立即丢弃本次听写：不发 final/error，迟到回调按 generation 丢弃。 */
    private fun cancel(reply: PluginReply) {
        val rec: SpeechRecognizer?
        synchronized(lock) {
            generation++
            cancelled = true
            starting = false
            listening = false
            stopRequested = false
            rec = recognizer
            recognizer = null
        }
        try {
            rec?.cancel()
        } catch (e: Exception) {
            Log.w(TAG, "cancel: ${e.message}")
        }
        rec?.destroy()
        reply.success(mapOf("listening" to false))
    }

    private fun failStart(gen: Int, reply: PluginReply, failure: PluginFailure) {
        synchronized(lock) {
            if (gen == generation) starting = false
        }
        reply.failure(failure)
    }

    /** 关闭会话并销毁 recognizer；销毁延后到主线程下一拍，避免在识别回调里销毁自身。 */
    private fun finishSession(gen: Int) {
        val rec: SpeechRecognizer?
        synchronized(lock) {
            if (gen != generation) return
            listening = false
            starting = false
            rec = recognizer
            recognizer = null
        }
        if (rec != null) main.post { rec.destroy() }
    }

    private fun isCurrent(gen: Int): Boolean = synchronized(lock) {
        gen == generation && listening && !cancelled
    }

    private fun emitFinal(text: String) {
        PluginHost.emit("ada_voice", "final", JSONObject().put("text", text))
    }

    private fun listener(gen: Int) = object : RecognitionListener {
        override fun onPartialResults(partialResults: Bundle?) {
            if (!isCurrent(gen)) return
            val text = firstResult(partialResults)
            if (text.isEmpty()) return
            synchronized(lock) { lastPartial = text }
            PluginHost.emit("ada_voice", "partial", JSONObject().put("text", text))
        }

        override fun onResults(results: Bundle?) {
            if (!isCurrent(gen)) return
            var text = firstResult(results)
            if (text.isEmpty()) synchronized(lock) { text = lastPartial }
            finishSession(gen)
            emitFinal(text)
        }

        override fun onError(error: Int) {
            if (!isCurrent(gen)) return
            val partial = synchronized(lock) { lastPartial }
            // 已有 partial 时超时/无匹配多半是「说完了但服务没给 final」，
            // 用 partial 当 final 收尾，不让用户白说一遍。
            if ((error == SpeechRecognizer.ERROR_NO_MATCH ||
                    error == SpeechRecognizer.ERROR_SPEECH_TIMEOUT) && partial.isNotEmpty()
            ) {
                finishSession(gen)
                emitFinal(partial)
                return
            }
            val (code, message) = mapError(error)
            finishSession(gen)
            PluginHost.emit(
                "ada_voice", "error",
                JSONObject().put("code", code).put("message", message),
            )
        }

        override fun onReadyForSpeech(params: Bundle?) {}
        override fun onBeginningOfSpeech() {}
        override fun onRmsChanged(rmsdB: Float) {}
        override fun onBufferReceived(buffer: ByteArray?) {}
        override fun onEndOfSpeech() {}
        override fun onEvent(eventType: Int, params: Bundle?) {}
    }

    private fun firstResult(bundle: Bundle?): String =
        bundle?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
            ?.firstOrNull()?.trim().orEmpty()

    private fun mapError(error: Int): Pair<String, String> = when (error) {
        SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS ->
            "PermissionDenied" to "麦克风权限被拒绝"
        SpeechRecognizer.ERROR_NETWORK, SpeechRecognizer.ERROR_NETWORK_TIMEOUT ->
            "Network" to "语音识别网络不可用"
        SpeechRecognizer.ERROR_NO_MATCH ->
            "NoMatch" to "没有听清，请重试"
        SpeechRecognizer.ERROR_SPEECH_TIMEOUT ->
            "Timeout" to "没有检测到语音"
        SpeechRecognizer.ERROR_RECOGNIZER_BUSY ->
            "Busy" to "语音识别服务忙"
        SpeechRecognizer.ERROR_AUDIO ->
            "AudioError" to "录音失败"
        SpeechRecognizer.ERROR_SERVER ->
            "ServerError" to "语音识别服务异常"
        // 以下常量 API 31/33 才加入，用数值避免旧 compileSdk 引用不到：
        // 10 TOO_MANY_REQUESTS、11 SERVER_DISCONNECTED、
        // 12 LANGUAGE_NOT_SUPPORTED、13 LANGUAGE_UNAVAILABLE。
        10 -> "Busy" to "语音识别请求太频繁"
        11 -> "ServerError" to "语音识别服务已断开"
        12, 13 -> "NoService" to "当前设备不支持中文语音识别"
        else -> "RecognitionFailed" to "语音识别失败（$error）"
    }

    private companion object {
        const val TAG = "AdaVoice"
        const val STOP_FALLBACK_MS = 4000L
    }
}
