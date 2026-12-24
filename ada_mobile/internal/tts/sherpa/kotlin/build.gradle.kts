// The Kotlin of the native module sherpa: an Android library, which mygo
// build adds to the app's Gradle build. The build sets its SDK levels, Java
// and Kotlin, and its dependency on MyGo's host library (dev.mygo), which
// brings coroutines.
//
// 本模块是 sherpa-onnx 运行时的载体：官方 Maven 坐标只在 JitPack，
// mygo 模板仓库只有 google()+mavenCentral()，故改走官方 GitHub
// Release 的 AAR 本地文件依赖。AAR 约 49MB（四 ABI 的 .so + classes），
// 不入仓：构建期下载到 libs/（已 gitignore）并校验 SHA256，哈希不符
// 直接构建失败。sherpa-onnx 与内含的 ONNX Runtime 分别为 Apache-2.0
// 与 MIT。升级版本时同步改 sherpaVersion 与 sherpaSha256（官方
// release 资产摘要），并复核 ada_tts 反射绑定的类/方法名。
import java.net.URI
import java.security.MessageDigest

plugins {
    id("com.android.library")
    id("org.jetbrains.kotlin.android")
}

val sherpaVersion = "1.13.5"
val sherpaAarName = "sherpa-onnx-$sherpaVersion.aar"
val sherpaAarUrl =
    "https://github.com/k2-fsa/sherpa-onnx/releases/download/v$sherpaVersion/$sherpaAarName"
val sherpaSha256 = "6419cd8bc983e0c4fab06067f0fe0313fdc0f7103818ac1e7a08d50787b7a82b"
val sherpaAar = layout.projectDirectory.file("libs/$sherpaAarName").asFile

fun sha256Of(file: java.io.File): String {
    val digest = MessageDigest.getInstance("SHA-256")
    file.inputStream().use { input ->
        val buffer = ByteArray(64 * 1024)
        while (true) {
            val read = input.read(buffer)
            if (read < 0) break
            digest.update(buffer, 0, read)
        }
    }
    return digest.digest().joinToString("") { "%02x".format(it) }
}

// 下载并校验 AAR：已存在且哈希对则跳过（离线可复用）；下载先落
// .part，校验通过才改名，半截文件不会被当成完整 AAR。
val fetchSherpaOnnx by tasks.registering {
    description = "Downloads the sherpa-onnx $sherpaVersion Android AAR and verifies its SHA256."
    outputs.file(sherpaAar)
    doLast {
        if (sherpaAar.isFile && sha256Of(sherpaAar) == sherpaSha256) {
            return@doLast
        }
        sherpaAar.parentFile.mkdirs()
        val part = java.io.File(sherpaAar.parentFile, "$sherpaAarName.part")
        logger.lifecycle("Downloading $sherpaAarUrl")
        URI(sherpaAarUrl).toURL().openStream().use { input ->
            part.outputStream().use { output -> input.copyTo(output) }
        }
        val actual = sha256Of(part)
        if (actual != sherpaSha256) {
            part.delete()
            throw GradleException(
                "sherpa-onnx AAR SHA256 mismatch: expected $sherpaSha256, got $actual",
            )
        }
        if (sherpaAar.exists()) sherpaAar.delete()
        check(part.renameTo(sherpaAar)) { "cannot move $part to $sherpaAar" }
    }
}

// 编译与打包前确保 AAR 就位（files() 依赖不自带任务依赖）。
tasks.configureEach {
    if (name != "fetchSherpaOnnx" &&
        (name.startsWith("compile") || name.startsWith("merge") ||
            name.startsWith("process") || name == "preBuild")
    ) {
        dependsOn(fetchSherpaOnnx)
    }
}

android {
    namespace = "ada_mobile.internal.tts.sherpa"
    defaultConfig {
        // ada_tts 插件反射绑定 com.k2fsa.sherpa.onnx.*，R8 必须保留。
        consumerProguardFiles("consumer-rules.pro")
    }
}

dependencies {
    // api 而非 implementation：classes 与 jni .so 都要进最终 APK，
    // 且宿主侧反射可见。ABI 由 app 的 abiFilters 裁剪。
    api(files(sherpaAar))
}
