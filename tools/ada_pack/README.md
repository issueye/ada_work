# Ada Pack — ada_work 编译打包程序

Go 单二进制 + mygo 原生 UI(与 ada_chat 同栈,mygo v0.10.0)。
构建口径的单一事实源:替代 build_desktop.bat / ada_chat/build.bat /
ada_go/scripts/build.ps1 里散落的版本注入与 ldflags 拼凑。

## 用法

- 双击/无参数:GUI。仓库根自动探测(向上找 VERSION+ada_go+ada_chat),
  勾目标、选平台、一键构建,实时日志、产物大小/SHA256/注入版本核对。
- CLI(同二进制,退出码 0/1/2 可判):

```
ada_pack build --target desktop,runtime --goos windows --goarch amd64 --zip --clean
ada_pack build --target relay --vet
ada_pack targets
ada_pack version
```

## 目标

| 目标 | 产物 |
|---|---|
| desktop | ada_chat + ada_pty + computer_use + ada_index(同目录配套) |
| runtime | ada + ada-relay + ada-demo + ada-ts-demo |
| relay | ada-relay(单独部署) |
| server | ada |
| mobile | ada_mobile Android APK/AAB(走 `go tool mygo build`,需 Android SDK/NDK/JDK,产物在 ada_mobile/dist/android/) |

## 产物约定

默认 `<仓库根>/dist/ada-pack/`:`bin/` 二进制 + `manifest.json`
(版本/提交/构建时间/目标/产物清单)+ `SHA256SUMS`,可选
`ada-<版本>-<goos>-<goarch>.zip`。

版本注入与既有脚本一致:ada_chat 注入 app.Version/Commit/BuildTime
(界面侧栏据此核对),sidecar 注入 main.Commit,ada_go 命令注入
platform/version.Build/Commit;构建后在二进制内检出注入字符串核对。

## 边界

- 完整发布包组装(plugins 清单导出、TS/UI 插件预编译、presets 生成、
  包内自检)仍在 ada_go/scripts/package.ps1;ada_pack 先接管编译与
  产物核对,组装接管是下一步。
- 移动端只调 mygo 构建链,不代管 SDK/NDK 安装;缺失时看
  `go tool mygo doctor` 诊断。

## 自举构建

```
cd tools/ada_pack
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags mygo_noinspector \
  -ldflags "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1 -X main.Version=<VERSION> -X main.Commit=<commit>" \
  -o ada-pack.exe .
```
