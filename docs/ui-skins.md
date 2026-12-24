# Bowel 皮肤功能分析与 A哒适配记录

- 分析对象：`E:\codes\go_projects\bowel`，`HEAD 98c941ba51c1`
- 实施对象：`ada_chat` 桌面宿主（含设置、设计令牌、Onevra 组件、插件主题同步）
- 日期：2026-12-20
- 许可：Bowel 为 MIT；其内置皮肤定义原样保存在 `ada_chat/internal/skins/packs/`，许可全文保存在 `ada_chat/internal/skins/BOWEL-LICENSE.txt`

## 1. Bowel 的皮肤是怎么做的

来源与许可见文首；A哒适配见 §2。Bowel 内部分析原文靠 git。

## 2. A哒如何应用这套功能

### 2.1 已落地能力

A哒原生已有「明暗 × 7 个强调色」，但没有跨调色板、字体与圆角的整套皮肤。本次在保留默认 Onevra 的前提下加入 **Bowel 兼容皮肤层**：

- 新增 `ada_chat/internal/skins`：
  - 内嵌 23 个 Bowel 内置 `skin.json`（`go:embed`），不联网、不执行包内容；
  - 解析并校验 A哒使用的子集：格式/id、多语言名、accent、圆角范围、完整 palette 颜色、Bowel 的 ink/paper、ink2/paper、mute/paper 对比度；alpha 只接受明确十进制 0..1（拒绝 NaN/十六进制浮点），文字/表面/语义色必须不透明，仅装饰性 hair/hair2/hover 可半透明；接受 UTF-8 BOM、拒绝非法 UTF-8；
  - `LoadDir` 先拒绝符号链接/FIFO/设备等非 regular 文件，再以打开句柄的 Stat + `io.LimitReader` 读取 256 KiB+1 上限，避免先 Stat 后无界读取；`LoadInstalled(<config>/skins)` 读取用户安装的 `<id>/skin.json`，目录名必须等于 id；坏包只返回 finding，不影响内置；
  - 解析器不读取图片、不执行脚本；Bowel 的原版 `surfaces/adorn/symbols/colors/motion` 字段被安全忽略。
- 新增 `app.Prefs.Skin`，默认空值归一为 `onevra`，随 `config.json` 持久化；未知/损坏 ID 回落默认。
- 新增 `internal/design/skins.go`：
  - 皮肤目录 `SkinCatalog()`：默认 `A哒 · Onevra` 在前，随后 23 个 Bowel 包，再接按 ID 排序的用户安装包；`Builtins/Lookup` 与注册表均返回深拷贝，调用方改 Names/Notes/Tags/调色板不会污染内嵌或已登记皮肤；
  - `ThemeForSkin / ConfigForSkin` 构建并缓存皮肤主题；
  - `SkinFixedMode`：只提供暗色（如 phosphor、obsidian、neon、machine）的包固定暗色；双色包跟随用户的 Theme/系统，与原 Bowel 语义一致；
  - 皮肤强调色由包决定；默认 Onevra 继续使用用户的 7 色主色调；
  - 插件宿主缓存键加入皮肤，皮肤切换时重新下发扁平令牌；`SkinOf/AccentOf/FlatTokensOf/ControlBorder*` 通过完整 Tokens 值精确反查，不再以四个颜色字段为全局键，色板相近的自定义包、单色包双分支和同 ID 合法重载不会串主题/插件令牌；重载先原子失效该 ID 的旧主题与旧元数据；
  - `RegisterInstalled` 无条件保留原生 `onevra` 与 23 个内置 ID，同批重复 ID 只接受第一份，合法外部 ID 可替换；所有拒绝/静态校验失败/生成主题审计失败都返回 finding。静态校验通过后，外部包还必须通过与内置包相同的完整可读性审计才进入目录，card/sheet 与 ink 同色等“语法合法但派生主题不可读”的包会被拒绝。
- 设置 → 外观与输入新增「界面皮肤」预览网格：24 张卡（默认 + 23 包），迷你色纸使用包的真实 paper/card/ink/accent；默认 Onevra 卡的主色点取当前草稿 Accent，paper/card 取草稿 Theme 或系统真实外观，不被当前 Bowel 原始强调色/固定暗色带偏；RadioBase 提供可读选中态与键盘操作；单色包按模式标注「暗」或「浅」，选中后展示说明。非默认皮肤时主色调项明确提示「强调色由皮肤决定」；单色皮肤时深浅色项为**只读模式说明**，不修改不生效的隐藏 Theme。
- `Reload/applyTheme` 每帧按 `Prefs.Skin` 选配置；固定暗色包在浅色偏好下也渲染暗色。独立设置窗里点选皮肤是**立即生效项**：同一帧写盘、重绘设置窗并请求主窗重绘，不需要全局保存；默认/双色包下主题与主色点选同理，旧内嵌整页兼容路径仍以表单草稿保存。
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
| `ink/ink2/mute/faint` | `Text/Label/Secondary/Description/Tertiary/Quaternary/Disabled` | `ink2` 用作次级文字、`mute` 用作说明文字并在需要时向墨色校准；`faint` 保留作者 alpha 合成到纸面，用于禁用文字；注释用的 `TextQuaternary` 也升到 ≥4.5:1 |
| `signal/good/warn` | `Error/Success/Warning`、状态淡底及命名语法色 | 先在纸面/主色淡底上校准，再对由自身派生的 Bg/BgHover tint 复校到 ≥4.5:1；`Volcano/Geekblue/Purple` 不再沿用外层 Lobe 默认色，而映射到 `warn/good/signal` 可读色 |
| `accent` | `Primary`（原始填充）及 Onevra Accent | 原色只用于按钮/用户气泡/色点等填充、淡底与阴影；`PrimaryForeground` 自动取黑/白达标版本。文字/图标/语法关键字改用 `PrimaryText*`、`Info*` 可读版本 |

关键取舍：

- Bowel 的亮色 accent（如蓝图黄、纸墨荧光黄绿）适合做填充/高亮，但在浅底当小字对比不足。A哒新增 `tk.PrimaryText/Hover/Active`：原始 accent 仍用于实心按钮等填充，文字、图标、焦点边、原生 Onevra 交互组件统一改用可读 accent；`kit.BackButton`、`kit.Select` 勾选、`kit.TextInfo`、侧栏搜索命中文字/摘要及团队、记忆、插件、供应商等全部前景迁移完成。`PrimaryForeground` 在黑白中自动选对比更高者，并验证 raw/hover/pressed 三种填充底。`Info/InfoHover/InfoActive/InfoText*` 指向可读强调色，原材料仅留 `Primary` 与淡底。默认 Onevra 下 `PrimaryText == Primary`，旧外观与测试不变。
- 可读表面不再是短白名单：`skinReadableSurfaces` 枚举纸面、卡片、sheet、paper2、实心 PrimaryBg/PrimaryBgHover，以及 7.5%（hover/quaternary）、14%（头像/强调淡底）、15%（搜索命中，可在选中行上再叠一层）三档 accent 叠层合成后的背景。`PrimaryText*`、正常/标签/次级/说明/占位文字、链接、Info、语义色与代码注释在这些实际组合上均要求 ≥4.5:1；控件边界仍只针对中性表面 ≥3:1，悬停边界必须不同于静息色。
- 语法高亮不再只靠字段名单：测试遍历 `lobe-mygo/pkg/code.Theme(tk)` 实际生成的全部 token，在卡片、paper2 Snippet 底、以及 `FillQuaternary` 透明悬停叠层合成到卡片后的 Filled 代码块底上逐类验算 ≥4.5:1；`RegisterInstalled` 也复用同一运行时审计。
- 控件边界 `ControlBorder/ControlBorderHover` 对皮肤按该 palette 计算 ≥3:1 的静息/悬停色，不再用固定暖灰；装饰性细线仍是皮肤自己的 hair。
- `DisabledActionSurface`、暖色遮罩等宿主派生色由皮肤文字/容器色计算。
- 圆角：基础 8/12/6/4 乘 `look.round`，原生 Radius=8×round。`phosphor` round=0 为直角，`sakura/warm-clay` round=1.6 明显更圆。
- 字体：终端类 mono/plex 映射为 Cascadia Mono/Consolas + 中文回退；serif/didot 映射 Georgia/Cambria + 中文回退；其余映射 Segoe UI + 微软雅黑回退。不同 face 的 display/label/caps 细节未单独实现，统一使用皮肤主字体气质。

### 2.3 本版支持范围（诚实边界）

这是 **A哒主题系统对 Bowel 皮肤数据的适配**，不是 Bowel 整套绘制引擎的移植：

| Bowel 特性 | A哒现状 |
| --- | --- |
| 23 内置包的元数据、完整 palette（含 ink2/faint）、accent、字体预设、圆角 | 已应用；全量对比度与生成主题审计测试 |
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
3. 独立设置窗中点选即立即生效并落盘，无需再点保存；旧内嵌整页兼容入口仍是「保存并返回」。
4. 回到默认：选择「A哒 · Onevra」，原有 7 种主色调继续生效。
5. 想一次清空所有外观试验：点击皮肤网格底部的「恢复默认外观」，独立窗会立即还原为跟随系统 + 赤陶 + Onevra 原生皮肤并落盘，不会改 Enter 发送等非外观偏好；旧内嵌页点击后仍是草稿，需「保存并返回」。

安装额外包（当前为开发者入口）：

- 目录：`<os.UserConfigDir>/ada_chat/skins/<id>/skin.json`（Windows 通常是 `%APPDATA%\ada_chat\skins\<id>\skin.json`）。
- 必须是合法 Bowel format 1 **普通文件**（不接受 `skin.json` 符号链接）、目录名等于 `id`、至少一套 palette、核心色不透明且装饰 alpha 合法；只读取该文件，不执行包中任何内容，也不读取它引用的图片。
- 启动时登记；损坏包、保留 ID（`onevra` 或任一内置 ID）、重复 ID、静态校验通过但生成主题未通过可读性审计的包均只写宿主日志 finding，不影响内置。合法外部 ID 可在下次启动时替换自身旧版。

## 4. 验证与截图

验证记录见 CHANGELOG。

## 5. 后续可扩大范围

1. 把 `surfaces` 的静态层绘制接到根背景/主卡片之上，先支持 grid/lines/dots/glow/vignette，再把动态层接到帧时钟并遵守减少动态。
2. 为 Onevra Button/Switch/Tab 的目标状态接入 `adorn`，或为皮肤提供 A哒原生控件造型。
3. 增加 `skin check/render` CLI 或设置页“从文件夹载入/校验结果”，并在官方库签名模型下扩展远程安装。
4. 若未来允许包内自带字体/图片，继续执行白名单、大小/像素预算与哈希验证，不开放脚本。
