package dev.mygo

import android.media.AudioAttributes
import android.media.MediaPlayer
import android.os.Handler
import android.os.Looper
import android.util.Log
import org.json.JSONObject
import java.io.File

/**
 * Go 侧 ada_tts 插件的 Android 播放入口：纯 MediaPlayer 播放器。
 *
 * 在线 TTS 合成在 Go 侧完成（Edge / DeepSeek / 阶跃 / 腾讯云 / OpenAI 兼容接口），
 * 合成结果落盘成 WAV 或 MP3 文件后把路径交给本插件播放；语速通过 playbackParams
 * 统一调节（DeepSeek 等不支持语速参数的接口也能变速）。播完发 done、出错发 error。
 */
class AdaTtsPlugin : MyGoPlugin {
    private val lock = Any()
    private val mainHandler = Handler(Looper.getMainLooper())
    private var generation = 0
    private var speaking = false
    private var paused = false
    private var player: MediaPlayer? = null

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "speak" -> mainHandler.post { speak(args, reply) }
            "pause" -> {
                mainHandler.post {
                    synchronized(lock) {
                        paused = true
                        try {
                            val mp = player
                            if (mp != null && mp.isPlaying) mp.pause()
                        } catch (e: IllegalStateException) {
                            Log.w(TAG, "pause: ${e.message}")
                        }
                    }
                }
                reply.success(mapOf("paused" to true))
            }
            "resume" -> {
                mainHandler.post {
                    synchronized(lock) {
                        paused = false
                        try {
                            val mp = player
                            if (mp != null && !mp.isPlaying) mp.start()
                        } catch (e: IllegalStateException) {
                            // 仍在 prepare 中：OnPrepared 会按 paused 标记启动。
                            Log.w(TAG, "resume before prepared: ${e.message}")
                        }
                    }
                }
                reply.success(mapOf("paused" to false))
            }
            "stop" -> {
                mainHandler.post { stop() }
                reply.success(mapOf("speaking" to false))
            }
            else -> reply.failure(PluginFailure("UnknownMethod", method))
        }
    }

    private fun speak(args: JSONObject, reply: PluginReply) {
        val path = args.optString("path")
        val speed = args.optDouble("speed", 1.0).toFloat().coerceIn(0.5f, 2.0f)
        if (path.isBlank() || !File(path).isFile) {
            reply.failure(PluginFailure("SpeakFailed", "音频文件不存在或已被清理，请重新朗读"))
            return
        }
        val gen: Int
        val mp = MediaPlayer()
        synchronized(lock) {
            releaseLocked()
            generation++
            gen = generation
            speaking = true
            paused = false
            player = mp
        }
        try {
            mp.setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build(),
            )
            mp.setDataSource(path)
            mp.setOnPreparedListener { m ->
                synchronized(lock) {
                    if (player !== m || generation != gen) return@setOnPreparedListener
                    try {
                        val params = m.playbackParams
                        m.playbackParams = params.setSpeed(speed)
                    } catch (e: Throwable) {
                        Log.w(TAG, "set playback speed failed: ${e.message}")
                    }
                    try {
                        if (!paused) m.start()
                    } catch (e: Throwable) {
                        Log.w(TAG, "start on prepared failed: ${e.message}")
                    }
                }
            }
            mp.setOnCompletionListener { m ->
                val shouldEmit = synchronized(lock) {
                    if (player !== m) false
                    else {
                        releaseLocked()
                        true
                    }
                }
                if (shouldEmit) PluginHost.emit("ada_tts", "done", JSONObject())
            }
            mp.setOnErrorListener { m, what, extra ->
                val shouldEmit = synchronized(lock) {
                    if (player !== m) false
                    else {
                        releaseLocked()
                        true
                    }
                }
                if (shouldEmit) {
                    PluginHost.emit(
                        "ada_tts", "error",
                        JSONObject().put("code", "SpeakFailed")
                            .put("message", "音频播放失败（MediaPlayer $what/$extra）"),
                    )
                }
                true
            }
            mp.prepareAsync()
            reply.success(mapOf("speaking" to true))
        } catch (e: Throwable) {
            synchronized(lock) {
                if (player === mp) releaseLocked()
            }
            reply.failure(PluginFailure("SpeakFailed", e.message ?: "无法初始化音频播放器"))
        }
    }

    /** 释放当前 MediaPlayer（内部须持有 lock）；不递增 generation 也不发 done。 */
    private fun releaseLocked() {
        val mp = player
        player = null
        speaking = false
        if (mp != null) {
            try {
                mp.setOnCompletionListener(null)
                mp.setOnErrorListener(null)
                mp.setOnPreparedListener(null)
                mp.reset()
                mp.release()
            } catch (e: Throwable) {
                Log.w(TAG, "release player: ${e.message}")
            }
        }
    }

    private fun stop() {
        synchronized(lock) {
            generation++
            paused = false
            releaseLocked()
        }
    }

    private companion object {
        const val TAG = "AdaTts"
    }
}
