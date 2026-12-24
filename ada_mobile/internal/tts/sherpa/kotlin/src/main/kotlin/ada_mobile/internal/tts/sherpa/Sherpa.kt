package ada_mobile.internal.tts.sherpa

import com.k2fsa.sherpa.onnx.OfflineTts
import dev.mygo.*

// sherpa-onnx 运行时的载体实现：直引 AAR 的 OfflineTts 做编译期
// 链接校验（AAR 没带进构建会在这里编译失败，而不是真机才发现），
// 实际合成由 ada_tts 插件反射调用同一批类完成。版本号与
// build.gradle.kts 的 sherpaVersion 同步改。

fun makeRuntime(): Runtime = AndroidRuntime()

private class AndroidRuntime : Runtime {
    override fun version(): String {
        // 引用类本身：证明 classes 在包内且未被 R8 裁掉。
        check(OfflineTts::class.java.name == "com.k2fsa.sherpa.onnx.OfflineTts")
        return "1.13.5"
    }
}
