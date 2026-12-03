# 小样 · 安卓示例

一个用 [MyGo](https://mygo.run/zh/docs/mobile/building) 写的记账小应用：界面由 MyGo 自己绘制（Android 上是 OpenGL ES，桌面上是 Direct3D），Go 代码直接是一个 Android 原生应用，没有 WebView、没有前端构建。

- 三屏：明细（本月预算 + 按天分组的账单）、统计（近 7 天柱状图 + 分类占比）、我的（外观、数据、关于）
- 手势与移动端控件来自 `github.com/egoist/mygo/ui/mobile`：底部标签栏、大标题、从底部升起的表格面板、左滑删除、Material 水波纹、触感反馈
- 「我的」里有一个网络自测：三个 HTTPS 请求并发出去，显示状态码、耗时、出口 IP 和 CNY→USD 汇率，失败时显示原因
- 数据存在应用的用户目录里（`mygo.App.Path(PathUserData)/entries.json`），不会上传
- 外观跟随系统，也可以在“我的”里强制浅色/深色

![明细](docs/ledger.png)
![统计](docs/stats.png)
![我的](docs/me.png)

| 记一笔 | 一条记录 | 深色 |
| --- | --- | --- |
| <img src="docs/sheet.png" width="240" alt="记一笔" /> | <img src="docs/detail.png" width="240" alt="一条记录" /> | <img src="docs/ledger_dark.png" width="240" alt="深色" /> |

网络自测（「我的」里点“测试网络访问”）：

<img src="docs/net.png" width="260" alt="网络自测" />

## 目录

| 文件 | 作用 |
| --- | --- |
| [main.go](main.go) | 应用状态、三个屏幕的框架、窗口与生命周期 |
| [ledger.go](ledger.go) | 记账的数据模型、金额格式化、按天/按周/按月汇总、示例数据与本地存档 |
| [screens.go](screens.go) | 三个屏幕和三个面板（记一笔、详情、确认） |
| [icons.go](icons.go) | 用 `ui.Path` 画的图标 |
| [netcheck.go](netcheck.go) | 网络自测：三个探针、并发发送、超时、JSON 解析与错误整理 |
| [netstate.go](netstate.go) | 网络自测的状态、系统网络状态的变化、后台请求拿结果回主线程 |
| [netcheck_test.go](netcheck_test.go) | 用 `httptest` 测探针（200/404/超时/坏 JSON），以及可选的真实网络测试 |
| [main_test.go](main_test.go) | 用 `ui.Tester` 在没有窗口的情况下点、打字、断言 |
| [mygo.json](mygo.json) | 应用名、包名、图标、启动画面、minSdk |

## 在电脑上跑

```powershell
go test ./...            # 不需要窗口，也不需要 Android SDK
go tool mygo dev         # 桌面窗口，改代码后自动重启并回到原来的页面
```

桌面上同样是原生 UI，所以界面和手机上一致，只是窗口是桌面尺寸（默认 400×820）。

## 在安卓上跑

需要 Android SDK、NDK 和 JDK 17（Android Studio 装好这三样即可，或手动 `sdkmanager` 安装
`platforms;android-36`、`build-tools;36.0.0`、`ndk;28.2.13676358`、`platform-tools`）：

```powershell
$env:ANDROID_HOME = "C:\Android\Sdk"   # 或 Android Studio 的 SDK 位置
go tool mygo doctor                    # 确认 android / adb / ndk / jdk 都是 ✓
go tool mygo devices                   # 已连接的设备或模拟器
go tool mygo dev -platform android     # 装到设备上，改 Go 代码约两秒后重启生效
```

打安装包（正式签名用 `android.keystore` 和 `MYGO_ANDROID_KEYSTORE_PASSWORD`，否则用调试密钥）：

```powershell
go tool mygo build -platform android          # APK + AAB，arm64-v8a / armeabi-v7a / x86_64
go tool mygo build -platform android/arm64    # 只打一个 ABI，出 dist/android 下的 .apk 和 .aab
```

产物在 `dist/android/`，可以直接装到真机：

```powershell
adb install -r dist\android\xiao-yang-0.1.0.apk
```

包名 `com.example.xiaoyang`，minSdk 26，targetSdk 36，三个 ABI 都带上了（arm64-v8a / armeabi-v7a / x86_64），
模拟器和真机都能装。当前这份是用调试密钥签的，发给别人测试够用；上 Google Play 要换成自己的
keystore（`mygo.json` 的 `android.keystore` + 两个环境变量），`xiao-yang-0.1.0.aab` 就是 Play 要的格式。

## 网络访问测试

应用里：进「我的」，点“测试网络访问”。三个请求同时发出，每个都有 10 秒的客户端超时、整组 15 秒的
上限，结果回主线程再上界面（`go func` + `win.Update`）：

| 探针 | 地址 | 能看到 |
| --- | --- | --- |
| `mygo.run` | `https://mygo.run/zh/docs/mobile/building` | 状态码与耗时 |
| `api.ipify.org` | `https://api.ipify.org?format=json` | 出口 IP |
| `api.frankfurter.app` | `https://api.frankfurter.app/latest?from=CNY&to=USD` | CNY→USD 汇率与日期 |

一行显示成功几个、什么时候测的；每个探针一行绿点/红点、状态码、毫秒数，失败时给出原因（超时、
域名解析失败、连接被拒绝、HTTP 4xx/5xx、响应看不懂）。上方的“网络状态”来自 `mygo.Network`：
在线/离线、是否按流量计费，系统网络变化时自动更新。

Android 上不需要额外配置权限：`mygo build` 写出的清单里本来就有 `INTERNET` 和
`ACCESS_NETWORK_STATE`（`mygo.json` 的 `android.permissions` 只用于 CAMERA 之类的危险权限）。

自动化测试分两层，默认跑的是第一层，不依赖外网：

```powershell
go test ./...                                          # httptest：200、404、超时、坏 JSON
$env:DEMO_LIVE_NET=1; go test -run TestLiveNetwork -v  # 真的去请求这三个站点
```

真实测试会打印每个探针的状态和耗时，三个都不通才算失败（一个不通说明那条路被挡了，应用本身没问题）。

## 界面里用到的 MyGo API

- 布局与绘制：`ui.Column` / `Row` / `Box` / `Scroll`、`Element.Draw` 配合 `ui.Painter`（柱状图、进度条）
- 主题：`c.Theme()` 取值，`c.SetTheme(ui.DarkTheme())` 强制深色；颜色用 `ui.Hex` / `RGBA` / `Color.Alpha`
- 动效：`Element.Animate` 让预算条和分类条从 0 长出来，`Element.Gradient` 画摘要卡
- 移动端控件：`mobile.TopBar`（大标题）、`mobile.BottomBar`（带自绘图标的标签栏）、`mobile.Sheet`、
  `mobile.ActionSheet`、`mobile.SwipeRow`、`mobile.ListRow`、`mobile.Section`、`mobile.FloatingButton`
- 输入：`ui.TextInput` 的 `Keyboard(ui.KeyboardDecimal)`、`ReturnKey`、`Placeholder`
- 网络：Go 标准库 `net/http`，结果经 `Window.Update` 回到主线程；`mygo.Network.Status` /
  `mygo.Network.OnChanged` 报告系统的在线状态
- 系统的能力：`mygo.Haptics`（点按/成功/警告触感）、`mygo.KeepState`（开发时热重启保住界面状态）、
  `mygo.App.Path`（用户数据目录）
- 测试：`ui.NewTester` 的 `Click` / `Type` / `HasText` / `Advance`；HTTP 用 `httptest`

## 约定

- `go test ./...` 和 `go vet ./...` 都要能过；面板开合有动画，测试里用 `tt.Advance(time.Second)` 等它落位。
- 金额一律以“分”为单位的 `int64` 保存，只在显示时格式化成 `¥1,234.50`。
