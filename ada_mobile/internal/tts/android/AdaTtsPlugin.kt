package dev.mygo

import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack
import android.util.Log
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors
import kotlin.math.max
import kotlin.math.min

/**
 * Go 侧 ada_tts 插件的 Android 入口：sherpa-onnx + Kokoro 本地合成
 * 报告朗读，逐句 generate 后用 AudioTrack 流式播放 16bit PCM，
 * done/error 经 PluginHost.emit 回 Go。
 *
 * 构建缺口：sherpa-onnx Android 官方坐标
 * com.github.k2-fsa.sherpa-onnx:sherpa-onnx:v1.13.5 只在 JitPack，
 * mygo v1.0.0-beta.14 的 Android 模板只有 google()+mavenCentral()、
 * 插件 json 无 repositories 字段，声明该依赖会让构建解析失败。
 * 因此这里全部用反射绑定 com.k2fsa.sherpa.onnx.* 类：编译不依赖
 * 该库，运行时包内有库才可用，缺库时 speak 回 RuntimeMissing，
 * 不假装真机已通。mygo 支持自定义仓库后，在插件 json 加
 * dependencies 坐标即可启用本路径，无需改代码。
 *
 * 反射目标（sherpa-onnx Kotlin API）：
 * OfflineTts(OfflineTtsConfig(model=OfflineTtsModelConfig(
 *   kokoro=OfflineTtsKokoroModelConfig(model, voices, tokens,
 *   dataDir, lexicon, dictDir, lang="zh"), numThreads, provider="cpu"),
 *   ruleFsts="phone-zh.fst,date-zh.fst,number-zh.fst 全路径逗号拼接",
 *   maxNumSentences=1))，generate(text, sid, speed) 返回
 * GeneratedAudio(samples: FloatArray, sampleRate: Int)。
 * 配置类用无参构造（Kotlin 全默认参数生成）+ 反射 setter/字段赋值，
 * 避免写死随版本增减的构造参数表。
 */
class AdaTtsPlugin : MyGoPlugin {
    private val lock = Any()
    private val worker = Executors.newSingleThreadExecutor { r ->
        Thread(r, "ada-tts").apply { isDaemon = true }
    }
    private var generation = 0
    private var speaking = false
    private var paused = false
    private var track: AudioTrack? = null

    // OfflineTts 实例缓存：modelDir 不变时复用（建实例要加载
    // 约 140MB 模型），变化时 release 旧实例再重建。
    private var tts: Any? = null
    private var ttsModelDir: String? = null

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "speak" -> speak(args, reply)
            "pause" -> {
                // 合成尚未出声时先记下暂停，playPcm 建好 track 后立即 pause。
                synchronized(lock) { paused = true; track?.pause() }
                reply.success(mapOf("paused" to true))
            }
            "resume" -> {
                synchronized(lock) { paused = false; track?.play() }
                reply.success(mapOf("paused" to false))
            }
            "stop" -> stop(reply)
            else -> reply.failure(PluginFailure("UnknownMethod", method))
        }
    }

    private fun speak(args: JSONObject, reply: PluginReply) {
        val modelDir = args.optString("modelDir")
        val text = args.optString("text")
        val speed = args.optDouble("speed", 1.0).toFloat()
        val sid = args.optInt("sid", DEFAULT_SID)
        if (modelDir.isEmpty() || text.isBlank()) {
            reply.failure(PluginFailure("SpeakFailed", "缺少模型目录或朗读文本"))
            return
        }
        // 先确认运行时在包内：缺库同步回 RuntimeMissing，
        // 不让上层先进入「朗读中」再异步失败。
        try {
            Class.forName("com.k2fsa.sherpa.onnx.OfflineTts")
        } catch (e: Throwable) {
            reply.failure(
                PluginFailure(
                    "RuntimeMissing",
                    "sherpa-onnx 运行时未随包提供（JitPack 仓库构建缺口），暂不能朗读",
                ),
            )
            return
        }
        for (name in KEY_FILES) {
            if (!File(modelDir, name).isFile) {
                reply.failure(PluginFailure("ModelMissing", "语音模型不完整，缺 $name"))
                return
            }
        }
        val gen: Int
        synchronized(lock) {
            if (speaking) {
                reply.failure(PluginFailure("Busy", "语音朗读已在进行中"))
                return
            }
            gen = ++generation
            speaking = true
            paused = false
        }
        reply.success(mapOf("speaking" to true))
        worker.execute { generateAndPlay(gen, modelDir, text, sid, speed) }
    }

    /** 后台线程：反射构造/复用 OfflineTts，generate 后 AudioTrack 播放。 */
    private fun generateAndPlay(gen: Int, modelDir: String, text: String, sid: Int, speed: Float) {
        try {
            val engine = obtainTts(modelDir)
            val generated = engine.javaClass
                .getMethod("generate", String::class.java, Int::class.javaPrimitiveType, Float::class.javaPrimitiveType)
                .invoke(engine, text, sid, speed)
                ?: throw IllegalStateException("合成结果为空")
            val samples = generated.javaClass.getMethod("getSamples").invoke(generated) as FloatArray
            val sampleRate = (generated.javaClass.getMethod("getSampleRate").invoke(generated) as Number).toInt()
            if (!isCurrent(gen)) return
            playPcm(gen, samples, if (sampleRate > 0) sampleRate else DEFAULT_SAMPLE_RATE)
            if (isCurrent(gen)) {
                finish(gen)
                PluginHost.emit("ada_tts", "done", JSONObject())
            }
        } catch (e: Throwable) {
            val cause = e.cause ?: e
            Log.w(TAG, "speak: ${cause.message}")
            if (isCurrent(gen)) {
                finish(gen)
                PluginHost.emit(
                    "ada_tts", "error",
                    JSONObject().put("code", "SpeakFailed")
                        .put("message", cause.message ?: "语音合成失败"),
                )
            }
        }
    }

    /**
     * Float PCM [-1,1] 转 16bit 后分块写 AudioTrack（Kokoro 输出
     * 24kHz 单声道）。pause/resume 直接作用于 track；stop 时
     * pause+flush+stop 打断阻塞中的 write，本循环按 generation 退出。
     */
    private fun playPcm(gen: Int, samples: FloatArray, sampleRate: Int) {
        val minBuffer = AudioTrack.getMinBufferSize(
            sampleRate, AudioFormat.CHANNEL_OUT_MONO, AudioFormat.ENCODING_PCM_16BIT,
        )
        val audioTrack = AudioTrack.Builder()
            .setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build(),
            )
            .setAudioFormat(
                AudioFormat.Builder()
                    .setSampleRate(sampleRate)
                    .setChannelMask(AudioFormat.CHANNEL_OUT_MONO)
                    .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                    .build(),
            )
            .setBufferSizeInBytes(max(minBuffer, sampleRate / 2))
            .setTransferMode(AudioTrack.MODE_STREAM)
            .build()
        synchronized(lock) {
            if (gen != generation) {
                audioTrack.release()
                return
            }
            track = audioTrack
        }
        try {
            audioTrack.play()
            if (synchronized(lock) { paused }) audioTrack.pause()
            val chunk = ShortArray(CHUNK_SAMPLES)
            var offset = 0
            while (offset < samples.size && isCurrent(gen)) {
                val count = min(CHUNK_SAMPLES, samples.size - offset)
                for (i in 0 until count) {
                    val v = samples[offset + i].coerceIn(-1f, 1f)
                    chunk[i] = (v * 32767f).toInt().toShort()
                }
                val written = audioTrack.write(chunk, 0, count)
                if (written <= 0) break // stop 打断或设备错误
                offset += written
            }
            // 等缓冲播完再报 done：按剩余帧数估算等待，期间 stop 可打断。
            if (isCurrent(gen)) {
                val totalFrames = samples.size.toLong()
                while (isCurrent(gen) &&
                    audioTrack.playbackHeadPosition.toLong() < totalFrames
                ) {
                    Thread.sleep(30)
                }
            }
        } finally {
            synchronized(lock) {
                if (track === audioTrack) track = null
            }
            try {
                audioTrack.stop()
            } catch (e: Exception) {
                Log.w(TAG, "track stop: ${e.message}")
            }
            audioTrack.release()
        }
    }

    /** 立即停播并作废当前句：不发 done/error，迟到结果按 generation 丢弃。 */
    private fun stop(reply: PluginReply) {
        val current: AudioTrack?
        synchronized(lock) {
            generation++
            speaking = false
            paused = false
            current = track
            track = null
        }
        try {
            current?.pause()
            current?.flush()
            current?.stop()
        } catch (e: Exception) {
            Log.w(TAG, "stop: ${e.message}")
        }
        reply.success(mapOf("speaking" to false))
    }

    private fun finish(gen: Int) {
        synchronized(lock) {
            if (gen == generation) speaking = false
        }
    }

    private fun isCurrent(gen: Int): Boolean = synchronized(lock) {
        gen == generation && speaking
    }

    /** 取缓存的 OfflineTts；modelDir 变化时释放旧实例并反射重建。 */
    private fun obtainTts(modelDir: String): Any {
        synchronized(lock) {
            val cached = tts
            if (cached != null && ttsModelDir == modelDir) return cached
            if (cached != null) {
                try {
                    cached.javaClass.getMethod("release").invoke(cached)
                } catch (e: Throwable) {
                    Log.w(TAG, "release old tts: ${e.message}")
                }
                tts = null
                ttsModelDir = null
            }
        }
        val built = buildTts(modelDir)
        synchronized(lock) {
            tts = built
            ttsModelDir = modelDir
        }
        return built
    }

    private fun buildTts(modelDir: String): Any {
        fun path(name: String) = File(modelDir, name).absolutePath

        val kokoroClass = Class.forName("com.k2fsa.sherpa.onnx.OfflineTtsKokoroModelConfig")
        val kokoro = kokoroClass.getDeclaredConstructor().newInstance()
        setField(kokoro, "model", path("model.int8.onnx"))
        setField(kokoro, "voices", path("voices.bin"))
        setField(kokoro, "tokens", path("tokens.txt"))
        setField(kokoro, "dataDir", path("espeak-ng-data"))
        setField(
            kokoro, "lexicon",
            listOf("lexicon-zh.txt", "lexicon-us-en.txt", "lexicon-gb-en.txt")
                .joinToString(",") { path(it) },
        )
        setField(kokoro, "dictDir", path("dict"))
        setField(kokoro, "lang", "zh")

        val modelClass = Class.forName("com.k2fsa.sherpa.onnx.OfflineTtsModelConfig")
        val model = modelClass.getDeclaredConstructor().newInstance()
        setField(model, "kokoro", kokoro)
        setField(model, "numThreads", NUM_THREADS)
        setField(model, "provider", "cpu")

        val configClass = Class.forName("com.k2fsa.sherpa.onnx.OfflineTtsConfig")
        val config = configClass.getDeclaredConstructor().newInstance()
        setField(config, "model", model)
        setField(
            config, "ruleFsts",
            listOf("phone-zh.fst", "date-zh.fst", "number-zh.fst")
                .joinToString(",") { path(it) },
        )
        setField(config, "maxNumSentences", 1)

        val ttsClass = Class.forName("com.k2fsa.sherpa.onnx.OfflineTts")
        return ttsClass.getDeclaredConstructor(configClass).newInstance(config)
    }

    /** 反射赋值：优先 Kotlin var 的 setter，找不到再写字段（含父类）。 */
    private fun setField(target: Any, name: String, value: Any) {
        val setter = "set" + name.replaceFirstChar { it.uppercaseChar() }
        for (method in target.javaClass.methods) {
            if (method.name == setter && method.parameterCount == 1 &&
                method.parameterTypes[0].isAssignableFrom(value.javaClass) ||
                (method.name == setter && method.parameterCount == 1 &&
                    method.parameterTypes[0].isPrimitive)
            ) {
                method.invoke(target, value)
                return
            }
        }
        var cls: Class<*>? = target.javaClass
        while (cls != null) {
            try {
                val field = cls.getDeclaredField(name)
                field.isAccessible = true
                field.set(target, value)
                return
            } catch (e: NoSuchFieldException) {
                cls = cls.superclass
            }
        }
        throw NoSuchFieldException("${target.javaClass.name}.$name")
    }

    private companion object {
        const val TAG = "AdaTts"
        // 中文女声音色 sid（Kokoro v1.1 中文音色在 3 附近），
        // 与 Go 侧 DefaultSpeakerID 一致，待真机试听调整。
        const val DEFAULT_SID = 3
        const val NUM_THREADS = 2
        const val DEFAULT_SAMPLE_RATE = 24000
        const val CHUNK_SAMPLES = 4096
        val KEY_FILES = listOf("model.int8.onnx", "voices.bin", "tokens.txt", "lexicon-zh.txt")
    }
}
