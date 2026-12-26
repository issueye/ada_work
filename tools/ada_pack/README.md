# Ada Pack — ada_work 编译打包程序

Go 单二进制 + mygo 原生 UI(与 ada_chat 同栈,mygo v0.10.0)。
构建口径的单一事实源:替代 build_desktop.bat / ada_chat/build.bat /
ada_go/scripts/build.ps1 里散落的版本注入与 ldflags 拼凑。

## 用法

- 双击/无参数:GUI(侧栏导航+浅灰底白卡片,参考 PagePack 风格)。
  仓库根自动探测(向上找 VERSION+ada_go+ada_chat),一条流水线
  分步状态+实时日志、产物大小/SHA256/注入版本核对。
- CLI(同二进制,退出码 0/1/2 可判):

```
ada_pack pipeline --goos windows --goarch amd64   # 拉取→更新→版本→编译→打包一键
ada_pack build --target desktop,runtime --goos windows --goarch amd64 --zip --clean
ada_pack build --target relay --vet
ada_pack status --goos windows   # git 状态+版本+已有五件同批核对
ada_pack targets
ada_pack version
```

## 流水线五段

| 段 | 做什么 | 开关 |
|---|---|---|
| 拉取 | `git pull --ff-only`;工作区脏/无上游直接拒绝,不 stash 不 rebase | `--pull`(pipeline 默认开) |
| 更新 | 相关模块 `go mod download`(不 tidy 改文件)+桌面插件/preset 生成器核对 | `--update`(pipeline 默认开) |
| 版本 | 解析 VERSION/提交、git 快照(脏/落后警告)、已有五件混批核对 | 恒开 |
| 编译 | vet/test 前置(可选)+五件套编译,逐件检注入版本/提交 | 恒开 |
| 打包 | plugins/ 同步+presets/ 生成+manifest.json+SHA256SUMS+zip(可选) | 恒开(zip 可选) |

每段状态(待运行/运行中/完成/跳过/失败+明细)GUI 分步展示、
CLI 逐段打印、manifest.json 的 `stages`/`git` 字段留档;
失败定位到段与步骤。

## 目标

| 目标 | 产物 |
|---|---|
| desktop | ada_chat + ada_pty + computer_use + ada_index(同目录配套)+ `plugins/` 桌面插件同步拷贝 + `presets/` 发布 preset |
| runtime | ada + ada-relay + ada-demo + ada-ts-demo |
| relay | ada-relay(单独部署) |
| server | ada |
| mobile | ada_mobile Android APK/AAB(走 `go tool mygo build`,需 Android SDK/NDK/JDK,产物在 ada_mobile/dist/android/) |

## 产物约定

默认 `<仓库根>/dist/ada-pack/`:`bin/` 二进制 + `plugins/`(桌面目标:
ada_go/plugins 下 kind=ui 或带 ui 段的插件平铺拷贝,含 index-panel
等 builtin 14 个与可选 token-weather,另写 `.ada-base` 锚点)+
`presets/`(桌面目标调用 `ada_go/scripts/presets.ps1` 生成 rpc-release 等
4 个发布 preset,与 `package.ps1` 共用同一生成器,桌面 Agent preset 可直接指向
`<产物根>/presets/rpc-release.preset.json`)+
`manifest.json`(版本/提交/构建时间/目标/产物与 plugins 清单)+
`SHA256SUMS`,可选 `ada-<版本>-<goos>-<goarch>.zip`(含 plugins/ 与 presets/)。
ada_chat 内置面板从磁盘装载,bin/ 布局找 `../plugins`、平铺布局找
exe 旁 `plugins/`,缺失时设置「关于」页明示期望/实际/缺失 id。

版本注入与既有脚本一致:ada_chat 注入 app.Version/Commit/BuildTime
(界面侧栏据此核对),sidecar 注入 main.Commit,ada_go 命令注入
platform/version.Build/Commit;构建后在二进制内检出注入字符串核对。

## 边界

- 完整发布包组装(builtins 清单导出、TS/UI 插件预编译剥源码、包内自检)
  仍在 ada_go/scripts/package.ps1;ada_pack 的 plugins/ 是源码平铺拷贝
  (桌面端现场编译装载),不做预编译;presets/ 由两端共用的
  ada_go/scripts/presets.ps1 生成,随包与 zip 一起发布。
- 移动端只调 mygo 构建链,不代管 SDK/NDK 安装;缺失时看
  `go tool mygo doctor` 诊断。

## 自举构建

```
cd tools/ada_pack
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags mygo_noinspector \
  -ldflags "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1 -X main.Version=<VERSION> -X main.Commit=<commit>" \
  -o ada-pack.exe .
```
