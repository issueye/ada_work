# ada_tts 插件（dev.mygo 包）反射绑定 sherpa-onnx 的 OfflineTts 与
# 配置类（Class.forName + 反射构造/setter/generate），release 的 R8
# 不能裁剪或改名这些类与成员，否则真机回 RuntimeMissing 或合成失败。
-keep class com.k2fsa.sherpa.onnx.** { *; }
