# Bowel 皮肤功能分析与 A哒适配记录

- 分析对象：`E:\codes\go_projects\bowel`，`HEAD 98c941ba51c1`
- 实施对象：`ada_chat` 桌面宿主（含设置、设计令牌、Onevra 组件、插件主题同步）
- 日期：2026-12-20
- 许可：Bowel 为 MIT；其内置皮肤定义原样保存在 `ada_chat/internal/skins/packs/`，许可全文保存在 `ada_chat/internal/skins/BOWEL-LICENSE.txt`

## 1. Bowel 的皮肤是怎么做的

### 1.1 产品层：皮肤是「整套外观」，不是换一个主色

Bowel 有 **23 个内置包**（README 的 17 个是较早口径，当前目录为 23），另有社区皮肤库。一个皮肤会同时改变：

- 浅色/暗色整套调色板（纸面、次要底、卡片、浮层、墨色、弱文字、四种细线/悬停、危险/成功/警告、地图路由色、glow）；
- 字体气质与展示字体（`look.font` / `display` / `label`）；
- 圆角倍率（`look.round`；terminal 类为 0，樱/暖陶为 1.6）；
- 选择标记、标签、地图出口的图形语言（`pick` / `tags` / `marker` / `console`）；
- 窗口与特定区域的纹理/图案（蓝图网格、CRT 扫描线、点阵、辉光、渐变、粒子、季节挂饰等）；
- 少量控件外观覆写（`adorn`：标签轨道、状态胶囊、圆形/主要按钮、开关轨道与旋钮、选中的项等）；
- 动效（twinkle 闪烁、frames 粒子，遵守减少动态偏好与停用开关）。

内置包既有纯调色板型（paper / warm-clay / celadon / shanshui / sakura 等），也有依靠纹理和挂饰形成识别度的（blueprint / phosphor / christmas / gundam / dotmatrix 等）。

### 1.2 数据层：skin.json 是纯声明式数据

`skins/<id>/skin.json` 是唯一入口，结构为：

| 部分 | 作用 |
| --- | --- |
| 元数据 | `format:1`、`id`（同时是文件夹名）、版本、作者、许可、多语言 `names/notes`、`tags`、默认 `accent` |
| `look` | 字体预设或字体族、圆角倍率、caps/pick/tags/marker/console 风格 |
| `light` / `dark` | 完整调色板，可只提供其一（单色皮肤固定 appearance） |
| `colors` | 皮肤自定义颜色变量，可在后续图形值里用 `$name` 引用 |
| `symbols` | 可复用矢量图形与参数 |
| `surfaces` | window/card/map 的静态、twinkle 或 frames 图层；只描述数据，不是脚本或 shader |
| `adorn` | 按固定控件目标绘制的外观，例如 primary-button、switch-track |
| `motion` | twinkle 步进毫秒 |

安全边界：

- 包内没有可执行代码、脚本、网络、私有 shader 或自带字体；由应用引擎解释绘制。
- JSON 最大 256 KiB、整包最大 2 MB、单图最大 1 MB/2048px；静态层/闪烁层有图元数量上限，frames 每表面最多 2 层、最多 30fps。
- Bowel 的 `skin check` 检查 schema、引用、图片、对比度与预算；palette 要求 `ink/paper ≥7:1`、`ink2 ≥4.5:1`、`mute ≥3:1`。
- 静态层按尺寸烘焙位图；运动层单独重绘。皮肤不改变业务行为，装饰不接收输入、对无障碍隐藏。
- 官方皮肤库通过签名索引与逐文件 hash 校验后解压到 `<config>/skins/<id>`；无效/移除后回落内置默认 `paper`。

### 1.3 渲染层：皮肤令牌 → 工具包主题

Bowel 的 `skin.pal()` 按明暗取 Bowel 调色板，`themeOf()` 把 `paper/ink/mute/hair/card/paper2` 映射到 MyGo 主题，再按 `look.round` 缩放圆角、设置字体、glow。`skinPick()` 同时把皮肤默认 accent 设为用户主题色。`applyTheme()` 在每帧/切换时把两套主题安装给工具包。

## 2. A哒如何应用这套功能

### 2.1 已落地能力

A哒原生已有「明暗 × 7 个强调色」，但没有跨调色板、字体与圆角的整套皮肤。本次在保留默认 Onevra 的前提下加入 **Bowel 兼容皮肤层**：

- 新增 `ada_chat/internal/skins`：
  - 内嵌 23 个 Bowel 内置 `skin.json`（`go:embed`），不联网、不执行包内容；
  - 解析并校验 A哒使用的子集：格式/id、多语言名、accent、圆角范围、完整 palette 颜色、Bowel 的 ink/paper、ink2/paper、mute/paper 对比度；
  - `LoadInstalled(<config>/skins)` 读取用户安装的 `<id>/skin.json`，目录名必须等于 id；坏包只返回 finding，不影响内置；
  - 解析器不读取图片、不执行脚本；Bowel 的原版 `surfaces/adorn/symbols/colors/motion` 字段被安全忽略。
- 新增 `app.Prefs.Skin`，默认空值归一为 `onevra`，随 `config.json` 持久化；未知/损坏 ID 回落默认。
- 新增 `internal/design/skins.go`：
  - 皮肤目录 `SkinCatalog()`：默认 `A哒 · Onevra` 在前，随后 23 个 Bowel 包，再接用户安装包；
  - `ThemeForSkin / ConfigForSkin` 构建并缓存皮肤主题；
  - `SkinFixedMode`：只提供暗色（如 phosphor、obsidian、neon、machine）的包固定暗色；双色包跟随用户的 Theme/系统，与原 Bowel 语义一致；
  - 皮肤强调色由包决定；默认 Onevra 继续使用用户的 7 色主色调；
  - 插件宿主缓存键加入皮肤，皮肤切换时重新下发扁平令牌。
- 设置 → 外观与输入新增「界面皮肤」预览网格：24 张卡（默认 + 23 包），迷你色纸使用包的真实 paper/card/ink/accent；RadioBase 提供可读选中态与键盘操作；单色包标注「暗」，选中后展示说明。非默认皮肤时主色调项明确提示「强调色由皮肤决定」，单色皮肤时深浅色项提示以皮肤为准。
- `Reload/applyTheme` 每帧按 `Prefs.Skin` 选配置；固定暗色包在浅色偏好下也渲染暗色；保存前只改 form 草稿，保存并返回后生效并落盘；设置脏状态/放弃逻辑自动覆盖 Skin。
- 桌面入口启动时扫描 `<config>/skins`，非法包只写日志。

### 2.2 令牌映射与无障碍校准

Bowel palette 到 A哒/Onevra 角色的主要映射：

| Bowel | A哒 token | 说明 |
| --- | --- | --- |
| `paper` | `BgLayout` | 页面/侧栏底 |
| `card` | `BgContainer`、`BorderBg` | 主面板、弹窗 |
| `sheet` | `BgElevated`、`BgBase` | 抬升表面 |
| `paper2` | `BgContainerSecondary`、`FillTertiary` 等 | 控件底、次表面 |
| `hair/hair2/hover` | `Border`、`BorderSecondary`、`FillQuaternary` | 保留透明度，用于装饰线/轻悬停 |
| `ink/ink2/mute` | 文字/图标族 | Bowel `mute` 只保证 3:1；A哒对小字要求 4.5:1，因此向墨色校准至达标 |
| `signal/good/warn` | `Error/Success/Warning` 及状态淡底 | 针对 A哒全部表面校准到 ≥4.5:1 |
| `accent` | `Primary`（原始填充）及 Onevra Accent | 原色用于按钮/用户气泡等填充；另算可读版本用于文字/图标 |

关键取舍：

- Bowel 的亮色 accent（如蓝图黄、纸墨荧光黄绿）适合做填充/高亮，但在浅底当小字对比不足。A哒新增 `tk.PrimaryText/Hover/Active`：原始 accent 仍用于实心按钮等填充，文字、图标、焦点边、原生 Onevra 交互组件改用按表面校准到 ≥4.5:1 的可读 accent；`PrimaryForeground` 在黑白中自动选对比更高者。默认 Onevra 下 `PrimaryText == Primary`，旧外观与测试不变。
- 控件边界 `ControlBorder/ControlBorderHover` 对皮肤按该 palette 计算 ≥3:1 的静息/悬停色，不再用固定暖灰；装饰性细线仍是皮肤自己的 hair。
- `DisabledActionSurface`、暖色遮罩等宿主派生色由皮肤文字/容器色计算。
- 圆角：基础 8/12/6/4 乘 `look.round`，原生 Radius=8×round。`phosphor` round=0 为直角，`sakura/warm-clay` round=1.6 明显更圆。
- 字体：终端类 mono/plex 映射为 Cascadia Mono/Consolas + 中文回退；serif/didot 映射 Georgia/Cambria + 中文回退；其余映射 Segoe UI + 微软雅黑回退。不同 face 的 display/label/caps 细节未单独实现，统一使用皮肤主字体气质。

### 2.3 本版支持范围（诚实边界）

这是 **A哒主题系统对 Bowel 皮肤数据的适配**，不是 Bowel 整套绘制引擎的移植：

| Bowel 特性 | A哒现状 |
| --- | --- |
| 23 内置包的元数据、完整 palette、accent、字体预设、圆角 | 已应用；全量对比度校验测试 |
| 单色包固定 appearance、双色跟随 Theme | 已应用 |
| 用户皮肤目录的数据校验与安全加载 | 已应用（只读 skin.json；不安装、不执行） |
| palette-only 皮肤 | 完整可用 |
| `look.console/pick/tags/marker/caps/display/label/glow` | 仅保留数据；未改变控件形状/大写/glow 等专门风格 |
| `surfaces` 纹理、粒子、twinkle、vignette、symbols、image | **未渲染**；这些字段被忽略 |
| `adorn` 控件覆写（雪花按钮、礼物包装等） | **未渲染**；仍使用 Onevra 控件外观 |
| 官方皮肤库签名下载、版本更新、CLI check/render、位图缓存/预算烘焙 | 未移植 |

因此像 phosphor、sakura、blueprint 已能凭调色板/字体/圆角形成清晰不同的整体气质，但不会出现 Bowel 原版的扫描线、雪景或挂饰。需要完整装饰时下一步应将 Bowel `internal/skinpack` 绘制器适配到 A哒的根画布并逐目标接入 adorn；当前不声称像素级等同 Bowel。

## 3. 使用方式

1. 打开 **设置 → 外观与输入 → 界面皮肤**。
2. 在网格中点选皮肤，例如「荧光屏」「樱」「蓝图」「纸墨」；下方说明会显示固定单色/强调色提示与中文简介。
3. 点标题栏「保存并返回」后整窗生效；未保存时按既有脏状态规则可放弃修改。
4. 回到默认：选择「A哒 · Onevra」，原有 7 种主色调继续生效。
5. 想一次清空所有外观试验：点击皮肤网格底部的「恢复默认外观」，草稿会还原为跟随系统 + 赤陶 + Onevra 原生皮肤，不会改 Enter 发送等非外观偏好；点「保存并关闭」后生效，也可放弃。

安装额外包（当前为开发者入口）：

- 目录：`<os.UserConfigDir>/ada_chat/skins/<id>/skin.json`（Windows 通常是 `%APPDATA%\ada_chat\skins\<id>\skin.json`）。
- 必须是合法 Bowel format 1 JSON、目录名等于 `id`、至少一套 palette；只读取该文件。A哒不执行包中任何内容，也不读取它引用的图片。
- 启动时登记，损坏包仅在宿主日志提示。与内置 id 相同的包不会覆盖内置包。

## 4. 验证与截图

- `internal/skins`：内嵌包全部解析/校验通过。
- `internal/design/skins_test.go`：对 23 个包在各自可用明暗模式逐一断言 palette 应用、primary 前景、可读强调色、说明/占位/状态文字在所有表面（含主色淡底）≥4.5:1、控件边界 ≥3:1、原生主题映射、半径/字体、SkinOf/AccentOf/扁平令牌；合法用户包可注册、坏包被拒绝并回落。
- `internal/ui/settings_skins_test.go`：设置网格目录、Radio 选中态、草稿不提前生效、保存后写盘并固定暗色、再次打开仍选中。
- `internal/ui/skins_visual_test.go`：真实工作区以 phosphor（固定暗色）、sakura、blueprint、obsidian、paper（暗色）渲染，断言实际像素背景来自包 palette、内容完整；生成的截图人工核对后保存在本目录 `images/`。

### 视觉对照

| 皮肤目录（设置页） | 荧光屏（固定暗色 / 等宽 / 直角） |
| --- | --- |
| ![皮肤目录](images/settings-skin-catalog.png) | ![荧光屏](images/skin-phosphor-workspace.png) |

| 樱（浅色 / 圆润 / 玫红） | 蓝图（浅色 / 直角 / 金黄强调） |
| --- | --- |
| ![樱](images/skin-sakura-workspace.png) | ![蓝图](images/skin-blueprint-workspace.png) |

| 黑曜（固定暗色） | 默认 Onevra 仍保留 |
| --- | --- |
| ![黑曜](images/skin-obsidian-workspace.png) | 原有浅/暗工作区测试与强调色测试全部保持通过 |

## 5. 后续可扩大范围

1. 把 `surfaces` 的静态层绘制接到根背景/主卡片之上，先支持 grid/lines/dots/glow/vignette，再把动态层接到帧时钟并遵守减少动态。
2. 为 Onevra Button/Switch/Tab 的目标状态接入 `adorn`，或为皮肤提供 A哒原生控件造型。
3. 增加 `skin check/render` CLI 或设置页“从文件夹载入/校验结果”，并在官方库签名模型下扩展远程安装。
4. 若未来允许包内自带字体/图片，继续执行白名单、大小/像素预算与哈希验证，不开放脚本。
