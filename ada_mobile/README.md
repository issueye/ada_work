# A哒移动端（ada_mobile）

用 **MyGo** + **MyGoui（UIArc v0.6.0）** 写的原生手机客户端：界面由 Go 自己绘制，没有 WebView、
没有 JavaScript 运行时；Android / iOS / 桌面预览共用同一份代码。它通过 `ada rpc -listen`
连到电脑上运行的 ada agent，复用同一套自研 RPC 控制协议（ADR 0026），不另起协议。

支持两种接入方式：**局域网模式**（手机直连 `ada rpc -listen`）与**中继模式**（手机和电脑都主动连 `ada relay`，适合不在同一局域网）。0.3.0 新增**机器人与项目组抽屉**：从页头左侧入口打开，按项目组归类展示本机保存的机器人（一条连接配置一个机器人），可切换连接、添加/编辑/删除机器人与项目组；0.2.0 按《功能需求分析报告》与《UI 设计稿》完成改版：

- 需求报告：[`docs/feature-research.md`](docs/feature-research.md)（现状诊断、竞品调研、FR-01 ~ FR-14 验收口径）
- UI 设计稿：[`docs/ui-design.html`](docs/ui-design.html)（浏览器直接打开：设计 tokens、页面流、7 个界面高保真稿）

| 对话首页 | 富助手消息（思考 / 计划 / 工具 / 图片） | 权限与提问 |
| --- | --- | --- |
| <img src="docs/mobile-home-connected.png" width="250" alt="对话首页" /> | <img src="docs/mobile-chat-rich.png" width="250" alt="富助手消息" /> | <img src="docs/mobile-permission.png" width="250" alt="权限确认" /> |

| 工具展开与图片 | Agent 提问表单 | 能力（工具 / 插件） |
| --- | --- | --- |
| <img src="docs/mobile-chat-tools.png" width="250" alt="工具卡与图片" /> | <img src="docs/mobile-ask.png" width="250" alt="提问表单" /> | <img src="docs/mobile-caps-tools.png" width="250" alt="能力页" /> |

| 我的（连接 / 外观 / 启动命令） | 中继模式连接设置 | 首页（中继模式） |
| --- | --- | --- |
| <img src="docs/mobile-me.png" width="250" alt="我的" /> | <img src="docs/mobile-me-relay.png" width="250" alt="中继模式设置" /> | <img src="docs/mobile-home-relay.png" width="250" alt="中继模式首页" /> |

| 首页待处理提示 | 深色主题 |
| --- | --- |
| <img src="docs/mobile-home-pending.png" width="250" alt="待处理提示" /> | <img src="docs/mobile-home-dark.png" width="250" alt="深色主题" /> |

| 机器人与项目组抽屉 | 添加机器人（编辑对话框） | 新项目组归类 |
| --- | --- | --- |
| <img src="docs/mobile-drawer.png" width="250" alt="机器人与项目组抽屉" /> | <img src="docs/mobile-drawer-editor.png" width="250" alt="机器人设置" /> | <img src="docs/mobile-drawer-groups.png" width="250" alt="新项目组" /> |

更多截图见 `docs/`（`mobile-chat-preview.png`、`mobile-caps-plugins.png`、`mobile-me-scroll.png` 等）。

## 功能（0.3.0）

### 机器人与项目组抽屉

页头左侧的菜单按钮打开「机器人与项目组」左侧抽屉（首页 / 能力 / 我的三个 Tab 都有入口）：

- **展示结构**：先列「项目组」——每个项目组一行（文件夹图标 + 组名 + 成员数），下面列出组内机器人；
  未分组机器人放在「机器人」一节。每个机器人行显示头像图标、名称、当前标记、连接端点
  （`局域网 · 地址` 或 `中继 · 中继地址 · 房间 房间号`）和编辑按钮。
- **会话目录**：机器人的会话列表缩进显示在机器人行下方。当前已连接机器人的目录随连接/新建刷新；打开抽屉时其余已配置机器人会用一条临时连接预取会话目录，读完即关。点某条会话会切换到对应机器人、连接并刷新后自动打开该会话；当前正在对话的会话带「正在对话」徽标，流式中带「生成中」。首页的会话列表也以当前机器人名作为「会话目录」标题，当前会话同样高亮。
- **切换机器人**：点击机器人行即保存当前表单字段、切换当前机器人并重新连接其配置，回到对话首页刷新会话；
  切换会清空旧会话缓存并作废仍在飞行中的旧拨号结果，不会把旧机器人回复混进新机器人会话。
- **添加 / 编辑机器人**：抽屉顶部「添加机器人」或机器人行右侧的编辑按钮打开「机器人设置」对话框：
  名称、连接模式（局域网直连 / 中继配对）、地址或中继地址+房间号、令牌、所属项目组（填已有组名或新组名）。
  保存时校验名称与连接字段，错误在字段编辑后自动清除；编辑当前机器人且已连接时自动按新配置重连。
- **删除机器人**：编辑对话框底部「删除机器人」；只剩一个机器人时提示「至少保留一个机器人，无法删除」，
  删除当前机器人会自动切到第一个机器人并按需重连。
- **持久化与兼容**：机器人与项目组保存到 `mobile.json` 的 `bots` / `activeBot`（同时保留原 `mode`/`addr` 等
  单连接字段）；旧配置首次加载会自动迁移成默认机器人「本机 Agent」。项目组只是本机归类，不改动电脑端配置。

### 连接模式（局域网 / 中继）

「我的 → 连接模式」用分段控件切换，两种模式共用同一套 RPC 与会话/聊天界面：

- **局域网模式**（默认）：填 `服务器地址`（如 `192.168.1.10:17890`）与 `访问令牌`，手机直连电脑上
  `ada rpc -listen` 的 TCP 端口；适合同一 Wi-Fi/热点/`adb reverse`。
- **中继模式**：填 `中继地址`（如 `relay.example.com:17900`）、`房间号`、`访问令牌`。
  电脑端运行 `ada rpc … --relay 中继地址 --room 房间号 -token 令牌` 主动连到中继并注册房间；
  手机连同一中继、同一房间即可配对，双方都不需要公网入口或端口映射。
- 配置写入 `mobile.json` 的 `mode`（`lan`/`relay`）、`addr`、`relayAddr`、`room`、`token`；
  首页状态条与「我的」页显示当前模式与目标（如 `中继 · 127.0.0.1:17900 · 房间 办公室`），
  「电脑端启动命令」也随模式切换为对应命令。
- 中继模式下手机断开后电脑端保持在线，手机可自动重连（最多 3 次）或用同一房间再次配对；
  同一房间只保留最新的一台电脑与一个手机连接。

### 信息架构

底部三 Tab（固定底栏）+ 全屏聊天页（头部 / 中间滚动内容 / 底部导航）：

- **对话**：连接状态条（已连接 / 连接中 / 未连接，自动重连时显示进度，含当前模式与端点）→ 待处理提示卡 → 会话搜索 →
  新建对话 → 当前机器人名下的「会话目录」（当前会话带「正在对话」、流式中带「生成中」）；右上角齿轮进入「我的」。
- **能力**：只读展示 `hello` 握手带回的 `toolDetails` / `pluginDetails`——工具的名称、说明、来源、
  只读/需授权标记与超时；插件的名称、版本、信任等级、说明、提供的工具与能力；旧服务端无明细时回退为名称列表。
- **我的**：连接模式（局域网 / 中继）切换，局域网地址或中继地址+房间号、访问令牌（可显隐）、
  保存并连接、断开连接、深色外观、电脑端启动命令（可复制，随模式切换）、
  关于（客户端版本 / 控制协议 / 服务端信息）；编辑字段时自动清除旧的连接错误提示；
  页头左侧菜单同样可打开机器人与项目组抽屉。
- **聊天**（全屏）：
  - **富助手消息**：过程注记（`context/injected`、`retrospect/result`）→ 思考折叠卡（`assistant/reasoning`，
    流式显示「思考中…」，完成后显示字数，点开看全文）→ 任务计划卡（`plugin:plan/updated`，完成进度 n/m、
    步骤三态）→ 工具调用卡（`tool/call` / `tool/progress` / `tool/result`，展开看参数与结果）→ 正文
    `MarkdownStream` → 用量行（模型、输入/输出/缓存、上下文占比与进度条）→ 复制 / 重试。
    同一轮同一来源的 `context/injected` 只显示一行（多步工具循环每步 request 都会注入/上报工具索引，与桌面端按同来源合并的口径一致）。
  - **工具图片**：工具结果里的 `image` 块（裸 base64 或 `data:` URL）解码为位图（最多 2 张、单张 ≤1.5 MiB），
    在工具卡内显示缩略图，点击弹出全屏预览。
  - **权限确认**：按 `session.permission.options` 渲染全部选项（允许一次 / 始终允许 / 拒绝 / 始终拒绝），
    主按钮品牌色；无选项时回退为「允许一次 / 拒绝」；多于 1 项待处理时显示「还有 N 项待确认」。
  - **Agent 提问**（`ask.request`）：支持单选、多选、自由文本补充；每题有答案后才能提交；
    回传 `{outcome:"answered", answers:[{id, optionIds, optionId, text}]}`；「跳过」回传 `{outcome:"cancelled"}`；
    超时取服务端值（默认 5 分钟，封顶 15 分钟）。
  - **输入区**：多行输入框（1–4 行自适应）外加圆角边框，**发送 / 停止按钮嵌在输入框内右侧**，
    多行时贴右下角；发送键只显示纸飞机图标，不显示文字（可访问名称仍是「发送」），停止键保留
    图标和文字。空输入时显示快捷指令（「总结当前项目」「列出工作目录」「你能做什么？」），
    点击填入输入框；生成中显示「停止」（`session.cancel`），否则「发送」；
    发送失败消息提供「重试」。
  - **历史回放**：`session.load(history=true)` 复用实时解析器，还原用户/助手消息、工具调用与结果、
    工具图片、计划卡与用量；未完成的工具在历史里标为「未完成」。
  - 每个会话的流式状态按 `sessionId` 独立缓存，切换会话不会丢正在生成的回复。
- **断线自动重连**：非主动断开时按 2s / 4s / 8s 最多重试 3 次，状态条与聊天页副标题同步显示；
  手动断开或已恢复后不再重试。
- **三 Tab 页滚动**：对话 / 能力 / 我的三页都是「头部 + 中间可滚动内容 + 底部导航」；底部
  三按钮固定，不随内容滚动被顶出窗口，聊天页仍按设计全屏隐藏底栏。
- **主题**：MyGoui UIArc 的 `KitProvider` + `ThemeSwitch`；自定义颜色用 `LightDark` 跟随浅色/深色。

## 电脑端：让 ada agent 监听 TCP

```powershell
cd ada_go
go build -o bin\ada.exe .\cmd\ada

# 仅本机调试（回环地址可省略 -token）
.\bin\ada.exe rpc --preset examples\rpc\rpc.preset.json -listen 127.0.0.1:17890

# 手机真机通过局域网连接：建议绑定 0.0.0.0 并必须设置 -token
.\bin\ada.exe rpc --preset presets\rpc-release.preset.json -listen 0.0.0.0:17890 -token 你的令牌
```

- `ada rpc` 默认仍是 stdin/stdout；加 `-listen 地址` 后在同一端口上说同一套 RPC 帧。
- 非本机监听（`0.0.0.0`、局域网 IP 等）**必须**带 `-token`，否则命令直接拒绝启动；
  `hello` 里的 `token` 不匹配会返回 `EAUTH`，认证前其它方法一律拒绝。
- 同一时刻只服务一个客户端连接（`control/update` 订阅、审批绑定与 `seam/host` 反向能力注册共用
  同一个 app）。已有连接时新连接会被直接关闭，客户端自动重连即可。
- `ada_mobile` 的 `internal/ada` 客户端复用 `plugins/provider/control-rpc/wire` 与 `seam/control`
  的类型，没有第二份协议实现。

### 中继模式（跨网络）

中继服务 `ada relay` 只做「注册/配对握手 + 按房间逐行转发 RPC 帧」，不解析控制协议：

```powershell
# 1) 部署中继（可在有公网 IP 的机器上；非本机监听必须带 -token）
.\bin\ada.exe relay -listen 0.0.0.0:17900 -token 你的令牌

# 2) 电脑端 Agent 主动连中继并注册房间（与局域网模式二选一）
.\bin\ada.exe rpc --preset presets\rpc-release.preset.json --relay 中继地址:17900 --room 办公室-电脑 -token 你的令牌
```

手机端在「我的」把连接模式切到「中继」，填同样的中继地址、房间号、令牌后保存并连接。
房间号允许中文（1–64 个字符），同一房间重新启动电脑端会顶掉旧连接；手机断开后电脑端仍在线等待重新配对。
中继当前为明文 TCP（令牌只做访问校验，不做端到端加密），请部署在可信网络，或放在 VPN / SSH 隧道后面。

Android 模拟器访问宿主机可用 `10.0.2.2:17890`，也可以：

```powershell
adb reverse tcp:17890 tcp:17890
# 然后在 App 里连 127.0.0.1:17890
```

## 开发与构建

```powershell
cd ada_mobile
go test ./...            # 不需要窗口、设备和 Android SDK
go run .                 # 桌面窗口预览（390×844，与手机布局一致）
go tool mygo doctor      # 检查 Android SDK / NDK / JDK / 设备
go tool mygo dev -platform android   # 装到设备/模拟器，改代码自动重启
go tool mygo build -platform android/arm64   # dist/android/*.apk 与 *.aab
```

截图由界面测试生成：`ADA_MOBILE_SHOT_DIR=docs go test . -count=1`（PowerShell：
`$env:ADA_MOBILE_SHOT_DIR="docs"; go test . -count=1`）。

推荐联调命令：

```powershell
# 终端 1：真实 ada TCP 服务（示例用 replay preset，无需模型 Key）
cd ada_go
go run .\cmd\ada rpc --preset examples\rpc\rpc.preset.json -listen 127.0.0.1:17891 -token t0ken

# 终端 2：真实客户端联调测试（默认跳过，设置环境变量后执行）
cd ada_mobile
$env:ADA_LIVE_ADDR="127.0.0.1:17891"; $env:ADA_LIVE_TOKEN="t0ken"
go test ./internal/ada -run TestLiveAgent -count=1 -v
```

## 目录

| 文件 | 作用 |
| --- | --- |
| `main.go` | MyGo 应用入口：读取配置、建 390×844 窗口、首帧后自动连接 |
| `app.go` | 状态与业务：三 Tab 导航、局域网/中继连接目标、连接/断开/自动重连（含切换作废旧拨号）、会话、搜索、能力快照、配置持久化 |
| `directory.go` | 机器人与项目组目录：配置结构/归一化、项目组分组行、切换机器人、添加/编辑/删除机器人 |
| `bot_sessions.go` | 每个机器人的会话目录缓存：连接刷新/抽屉临时预取、从目录切机器人并打开会话 |
| `view_drawer.go` | 机器人与项目组左侧抽屉、机器人行与「机器人设置」对话框 |
| `chat.go` | 富消息模型与事件映射：思考/工具/图片/计划/用量/注记、历史回放、发送/重试/复制 |
| `ask.go` | 权限确认（多选项）与 `ask.request` 提问表单的状态与回传 |
| `caps.go` | `hello.caps` 工具/插件明细整理与信任等级文案 |
| `view.go` | 根视图、底部导航、图片预览对话框、通用控件与语义色 |
| `view_home.go` | 对话首页：状态条、待处理卡、搜索、会话列表 |
| `view_chat.go` | 聊天页：头部、权限/提问卡、富消息、工具卡、输入区 |
| `view_caps.go` | 能力页：工具 / 插件分段列表 |
| `view_me.go` | 我的页：连接配置、外观、启动命令、关于 |
| `internal/ada/client.go` | 复用 ada_go wire/control 的 RPC 客户端：`Dial`（局域网直连）/ `DialRelay`（中继配对）（Hello/会话/Prompt/Cancel/反向请求） |
| `internal/ada/relay_test.go` | 经真实中继服务的客户端测试：配对、hello/会话、重连、错误映射 |
| `relay_mode_test.go` | 界面测试：切中继模式、字段校验、配置持久化与重载 |
| `internal/ada/client_test.go` | 假服务端测试：令牌认证、会话方法、流式增量、权限反向请求 |
| `internal/ada/live_test.go` | 可选的真实 ada 联调测试（`ADA_LIVE_ADDR`/`ADA_LIVE_TOKEN` 门控） |
| `app_test.go` / `rich_test.go` | MyGo Tester 无窗口界面测试：连接、搜索、历史回放、富消息、权限、提问、能力/我的、自动重连、深色主题 |
| `directory_test.go` | 目录/分组纯函数测试 + 抽屉界面测试：展示项目组与机器人、切换机器人、添加/删除、校验、持久化与旧配置兼容 |
| `bot_sessions_test.go` | 抽屉预取各机器人会话目录、点会话切连接并打开、当前会话「正在对话」、缓存不重复预取 |
| `mygo.json` | 应用名、包名 `com.issueye.ada.mobile`、版本 0.3.0、图标与启动画面 |
| `resources/` | 应用图标（复用仓库 `assets/logo` 的熊猫标记） |
| `docs/` | 需求报告、UI 设计稿与界面截图 |

电脑端中继实现位于 `ada_go/platform/host/relay/`（握手协议 `proto.go`、房间转发 `server.go`、`RunAgent` 重连循环 `agent.go`），
CLI 入口为 `ada relay -listen 地址 [-token 令牌]` 与 `ada rpc … --relay 地址 --room 房间 [-token 令牌]`。

## 当前边界

- 仅支持文字输入；手机相册选图/拍照发送、语音输入尚未接入（图片输入协议 `PromptRequest.images` 已就绪，见报告 P1 FR-15）。
- 会话无重命名/删除/置顶（需要服务端新增方法或本地策略，见 P1 FR-16）；无推送通知与「需要处理」收件箱（P1 FR-17）。
- 能力页只读展示，不提供插件启用/停用；模型切换与权限档位未暴露控制方法。
- 一个 `ada rpc -listen` 对应一个 agent 工作区（会话列表来自这个 agent）；移动端的机器人与项目组是本地保存的连接归类，
  不是读取电脑端 `ada_chat` 的机器人/项目组列表（两者字段独立：每个移动端机器人指向一个 agent 连接配置）。
- 访问令牌保存在应用私有目录的 `mobile.json`（明文 JSON），与桌面端 `config.json` 的存储方式一致；
  Android 上位于应用沙箱内。正式发布请使用正式 keystore 代替构建脚本的调试签名。
- 中继模式当前为明文 TCP、单中继单房间一对一（一台电脑 + 一部手机）；没有 TLS/端到端加密、
  没有房间列表/鉴权分级与离线消息；手机离线期间电脑端下行的 RPC 响应会被中继丢弃（下一个请求重来即可）。
