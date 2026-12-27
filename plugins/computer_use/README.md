# computer_use

独立进程 `computer_use.exe`（Windows 桌面自动化），通过公共 `ada_chat/procplugin`
双向 RPC 与 `ada_chat` 通讯。入口：`cmd/computer_use`。

## 两种桌面后端

| 模式 | 作用范围 | 输入方式 |
|---|---|---|
| `virtual`（**默认**） | 进程在当前 Window Station 里用 `CreateDesktopW` 创建的私有 Desktop `AdaVirtual-<pid>-…`，只操作由 `computer.app.launch` 启动到该桌面的 GUI 应用 | UIA、定向 `PostMessage`/`WM_CHAR`、`PrintWindow` 合成截图；**不调用** `SendInput`/`SetCursorPos`/`mouse_event`/`keybd_event`/`SwitchDesktop` |
| `interactive`（旧行为，显式开启） | 用户真实桌面的屏幕、鼠标、键盘、UIA 与顶层窗口 | `SetCursorPos`、`mouse_event`、`SendInput`、真实桌面 UIA |

选择优先级：命令行 `--desktop virtual|interactive` > 环境变量 `ADA_COMPUTER_DESKTOP`
（`real` 是 `interactive` 别名）> 默认 `virtual`。桌面宿主 `ada_chat` 启动
`computer_use.exe` 时不带参数，所以机器人默认用私有虚拟桌面；需要操作真实桌面时设
`ADA_COMPUTER_DESKTOP=interactive` 后重启宿主即可。启动日志/进程状态仍只显示一个
`computer_use` 服务进程。

## 接口（hello.methods 公布的 `computer.*`）

模型工具名是 `computer_*`，脚本步骤和 RPC 端点是去掉 `computer.` 前缀的点号名。

| 端点 | 作用 |
|---|---|
| `desktop.status` | 当前模式 `mode`（virtual/interactive）、`backend`（private-desktop/user-desktop）、`isolated`、`created`、`desktopName`、`activeHwnd`、虚拟 `pointer`、`apps[]`（pid/路径/参数/工作目录/启动时间/窗口/是否运行中）、`windows[]` |
| `desktop.reset` | 终止私有 Desktop 的 Job 中全部进程并换一个新 Job，清空 apps/活动窗口/虚拟指针；**复用同一个 Desktop 对象**（避开 Windows 销毁桌面后立即重建的异步清理抖动），返回带 `ok:true` 的状态。交互模式报错 |
| `app.launch` | **仅 virtual**：`{path,args?,cwd?,waitMs?,maximize?}`。把 GUI 应用启动到私有 Desktop，默认等待 `4000ms` 出现可见应用窗口并返回 `{ok,pid,launcherPid?,hwnd,title,class,desktopName,windowReady,waitedMs}`；超时未出窗口返回 `ok:true,windowReady:false`，进程非零退出报错。`waitMs=0` 只启动不等待。交互模式明确报错 |
| `displays` | 列出显示器物理像素布局与缩放（两种模式共用；虚拟桌面不是独立显示器设备） |
| `screenshot` | `{monitor?,region?,maxEdge?,format?}`。virtual 合成私有 Desktop 应用窗口，额外返回 `backend:"virtual"`、`capturedWindows`；interactive 截用户真实屏幕 |
| `preview` | 操作界面专用实时预览：仅 virtual，返回聚焦活动窗口的无损 PNG（界面传 `maxEdge:2560,format:"png"`，编码用 `png.BestSpeed` 降低 5Hz 延迟）；成功帧计入 status 的 `previewFrames` 诊断计数；不写入操作历史，interactive 明确拒绝自动截取真实屏幕 |
| `mouse.move` / `mouse.click` / `mouse.scroll` / `mouse.down` / `mouse.up` | virtual 只更新虚拟指针并向私有桌面窗口定向投递消息（down/up 是拖拽两端，期间 move 带 MK_* 标志）；interactive 才是真实鼠标 |
| `keyboard.type` / `keyboard.key` | virtual 向私有 Desktop 活动窗口的输入控件发 `WM_CHAR`/按键消息；interactive 才是 `SendInput` |
| `uia.list` | Windows UI Automation 控件树（名称/类型/AutomationId/类名/坐标/可用/离屏）。virtual 的助手只看见私有 Desktop；interactive 读用户桌面 |
| `window.list` / `window.click` / `window.type` | virtual 只枚举/接受私有 Desktop 中的应用窗口及其子控件；foreign HWND 被拒绝；interactive 保留旧的真实桌面 PostMessage 行为 |
| `window.focus` / `window.close` / `app.stop` | 仅 virtual：focus 只改定向输入的活动窗口记录（不抢用户焦点）；close 投递 `WM_CLOSE` 让应用自己走关闭流程；stop 按 pid 强杀已登记应用（只接受 `app.launch` 登记过的 pid）。interactive 明示拒绝，不动用户真实窗口 |
| `takeover.set` / `clipboard.set` | 仅操作界面（须带 `manual:true`，机器人工具会剥掉该标记、脚本里出现直接失败）：takeover 开启后机器人写操作（键鼠/启动/停止/重置/脚本等）被拒绝并记入操作记录，只读观察与 manual 调用照常；`desktop.status` 带 `takeover:true`。clipboard 把记录文本写入用户会话剪贴板（Window Station 级，私有桌面与用户桌面共享） |
| `script.run` / `script.list` / `history.list` / `history.clear` | 脚本顺序执行（1–100 步，沿用当前后端）与进程内操作/脚本记录。`history.list`、`script.list`、`desktop.status`、`displays`、`preview` 是只读观察，不写入历史，避免轮询把真实操作挤出环形记录 |

`hello.methods` 仍动态公布；host 侧映射为 `host.computer.*`，`ada_go` 的
`computer-use` 插件提供对应工具并新增 `computer_desktop_status`、
`computer_app_launch`、`computer_desktop_reset`。

## 独立操作界面

`ada_go/plugins/ui/computer-use` 的 `ComputerUse.tsx` 注册在 `window.main`：桌面宿主
插件托盘里的「computer_use 操作界面」会打开一个**独立原生窗口**（系统标题栏，不占
对话区/抽屉/整页），窗口里只画该插件的操作台。因为私有 Desktop 不投到用户物理屏幕，
操作台用实时画面让用户看到机器人正在做什么：

- **打开才轮询**：组件在插件装载时只读取历史列表，不启动定时器；宿主打开独立窗口发
  `open` 后才按 **`200ms` 目标节拍（5Hz）**异步调用 `host.computer.desktop.status` 与
  `host.computer.preview`；历史/脚本列表降到约 1 秒刷新。节拍按两次抓取**开始时间**计算，
  截图/JS 处理耗时计入 200ms 周期（剩余时间才等待），机器较慢时完成即下一帧。关闭独立
  窗口时宿主发 `window.close`（`EventWindowClose`），
  组件清除定时器、丢弃在途响应并释放最后一帧内存；重开重新开始。插件停用/卸载的
  `onUnmount` 同样清理。
- **画面**：只对 `virtual` 且已有可见应用窗口的私有 Desktop 抓预览；`interactive`
  模式只显示操作记录，绝不自动截取用户真实屏幕。界面按状态里的活动窗口矩形选所在
  显示器，取窗口并外扩 `24px` 并裁剪到显示器内作为 `region`，以 **`maxEdge=2560` 无损 PNG**
  返回（多数 1080p/2K 桌面活动窗口保持原生像素；4K 仅等比缩到长边 2560，仍远高于
  显示面板的约千像素宽度）；`png.BestSpeed` 让整屏 `2560×1424` 编码更快，只牺牲压缩率
  不损失像素。`data:image/png;base64,…` 交给 `ada_t` 原生 `<Image>` 控件按比例 contain 显示。
- **布局**：页头一行（状态点 + 私有桌面/输入隔离 + 暂停预览/刷新/… 菜单）；预览上方是
  窗口切换 chips 与「+ 启动应用」（展开应用名/路径输入框）；右栏（或 … 菜单切「底部页签」
  后预览占满、页签在下方——插件框架不提供窗口宽度，无法按窄窗自动切换）依次是应用与窗口
  行式列表（切换/关闭窗口、停止应用、启动应用、重置桌面）、操作记录、脚本（高级）折叠区。
  颜色全走主题令牌，去卡片化、圆角 ≤6。预览档位在 … 菜单：清晰 5fps·2560 PNG /
  均衡 2fps·1600 PNG / 流畅 1fps·1024 JPEG（节拍前端控制，分辨率/格式走后端 preview 参数）。
- **手动接管**：预览下方接管条开关 `takeover.set`；接管期间机器人写操作被后端拒绝并记入
  操作记录，关窗/卸载自动释放接管锁。插件 UI 框架只有 click/input/change/submit 事件，
  没有指针坐标、拖拽、滚轮手势与逐键键盘事件，**预览画面不能直接点按**；接管后用指针
  控制垫操作：步长/坐标定位虚拟指针（私有桌面物理像素）、点击/双击/右键、按下-移动-释放
  拖拽、滚轮、整段发送文本、常用键按钮。Ctrl+C 等组合键虚拟后端本身不支持，界面明示。
- **操作记录/脚本**：记录人话化（「点击 (420, 310)」「输入文本「…」」+ 成功/失败·耗时·
  时间，手动操作标「手动」），可展开看原始 method/参数并复制到剪贴板；搜索与「仅失败」
  过滤保留。脚本收进「脚本（高级）」折叠区，运行前本地校验 JSON 形状、步数与方法名
  （端点名白名单），接管中运行脚本会被拦下并提示先退出接管。清空记录/重置桌面/停止应用
  共用一个确认弹窗（深度 1），入口在 … 菜单与应用区。
- **控件能力**：`ada_t` 受限 TSX 新增 `Image` 原生控件（只接受白名单图片 MIME 的 base64
  `data:` URL，拒绝文件/网络 URL；单图原始字节 ≤8MiB、解码边 ≤2560；渲染线程按窗口缓存
  最近 16 张且**解码位图总字节 ≤32MiB**，2560×1424 一帧约 14.6MB、只保留最近约 2 帧，
  预览换帧按字节预算淘汰旧位图并 `ReleasePixels`，5Hz 连续播放内存不增长）。

## 私有 Desktop 后端怎么工作

1. **桌面与作业**：`app.launch` 首次调用时创建 Job Object（`KILL_ON_JOB_CLOSE`）和
   私有 Desktop。Win32 在 desktop 堆清理瞬间可能短暂返回 `ERROR_REVISION_MISMATCH`
   或 `ERROR_NOACCESS`，后端用唯一名称有界重试（最多 140 次、线性退避封顶 200ms，
   累计约 26 秒；通常第一次或前几次即成功）。
2. **只启动到私有桌面**：`CreateProcessW` 以 `CREATE_SUSPENDED` 启动，`STARTUPINFO.lpDesktop`
   指向私有 Desktop 名；先 `AssignProcessToJobObject` 再 `ResumeThread`，让子进程
   默认继承同一个 Job 与桌面。使用 `CREATE_NO_WINDOW`，不为控制台程序弹黑框。
   Win11 记事本这类由执行别名转交的子进程及其窗口仍在同一 Job/桌面上。
3. **窗口归属**：`EnumDesktopWindows(私有 HDESK)` + `GetWindowRect` 等物理像素坐标；
   过滤不可见/最小化/1×1/`WS_EX_TOOLWINDOW` 及 IME、输入指示器、`UAC Input Indicator`、
   Shell 等辅助窗口类，只保留真实应用顶层窗口，保持 Z 序（上层在前）。
4. **虚拟指针与命中测试**：mouse.move 仅更新虚拟坐标并投递 `WM_MOUSEMOVE`。
   click/scroll 在当前 Z 序顶层应用窗口内，从 `EnumChildWindows` 逐层选点：取包含
   屏幕坐标的最深、可见、未禁用、非 `WS_EX_TRANSPARENT` 的子控件；`ScreenToClient`
   换成客户区坐标，再 `PostMessage` `WM_LBUTTONDOWN/UP` 等（支持 left/right/middle、
   count 1–10，第 2 次起用 DBLCLK 消息）。不调用全局输入 API，所以不会移动真实光标。
5. **键盘路由**：活动顶层窗口由 launch/click 更新。`keyboard.type` 优先发到最近点中的
   输入型子控件；否则在子树里按控件类打分选真正接收 `WM_CHAR` 的一层（RichEdit/Edit
   最高，Win11 记事本的 `NotepadTextBox` 外壳较低，实际命中其下的 `RichEditD2DPT`）。
   `\r\n`/`\n` 归一为 `WM_CHAR '\r'`；Unicode 按 UTF-16 code unit 投递。`keyboard.key`
   支持 enter/tab/space、backspace/delete/esc、方向键、home/end/pageup/pagedown、
   f1–f12 及单个字符。**带 Ctrl/Shift/Alt/Win 修饰键的组合明确返回不支持错误**：
   PostMessage 不会改变目标线程的修饰键状态，后端不做假成功。
6. **window.click / window.type**：先确认 HWND 是私有 Desktop 上可见应用窗口或其子控件。
   `window.click` 的 x/y 按顶层客户区坐标换算成屏幕坐标并命中子控件；`window.type`
   给顶层 HWND 时路由到该窗口的输入子控件，给子控件 HWND 时直投。后台输入都不是
   真实键盘/鼠标注入。
7. **截图**：对所选显示器/区域建立 RGBA 画布（未覆盖背景 `rgb(28,31,36)`），按 Z 序
   从底向上对每个可见应用窗口 `PrintWindow(PW_RENDERFULLCONTENT)`，失败回退 flags=0；
   把 DIB 位图裁到目标区域合成，再按 `maxEdge` 做盒滤波缩小、PNG/JPEG 编码。
   不调用真实屏幕 BitBlt，所以不截用户桌面，也不会把私有桌面“切”到用户屏幕上。
8. **UIA 助手**：`UIAutomationClient` 只能枚举调用线程所在桌面的窗口；在默认桌面用
   `AutomationElement.FromHandle` 读私有 HWND 会得到 `ElementNotAvailable`。因此后端
   用 `CreateProcessW`+`lpDesktop` 启动隐藏的 Windows PowerShell 5.1 STA 进程到私有
   Desktop 上执行同一份 UIA 遍历脚本，独立 stdout/stderr 管道收集 JSON，25 秒超时；
   助手也先挂起→加入当前 Job→恢复。它随 Job 一起被终止。
9. **清理**：`desktop.reset` 先 `TerminateJobObject` 并关闭旧 Job，随后为同一 Desktop
   建新 Job，清空会话状态；worker 正常退出时 `Engine.Close` 再关闭 Job 与 Desktop 句柄。
   worker 被强杀时 Windows 关闭 Job 句柄触发 `KILL_ON_JOB_CLOSE`，作业内进程随之终止。

## 安全边界（诚实记录）

- **不是安全沙箱**：私有 Desktop 与用户同登录会话、同 Window Station(`WinSta0`)。
  其中应用仍以当前用户令牌运行，能访问用户文件、注册表、网络；同一 Window Station
  共享剪贴板等对象。它是**输入/窗口隔离的轻量桌面后端**，不是权限或数据隔离。
  不可信程序、需要剪贴板/全局钩子/DirectComposition 完整隔离时应使用独立 RDP 会话、
  Windows Sandbox 或虚拟机后端（未在本仓库实现）。
- **只操作本后端启动的应用**：不会接管用户已经在真实桌面打开的窗口；`window.click/type`
  的 HWND 必须属于私有 Desktop 可见应用，否则报错。不提供跨桌面激活或切换。
- **没有真实显示器隔离**：私有 Desktop 复用同一显示器几何/DPI；应用坐标系是屏幕物理
  像素，但非活动 Desktop 不被 DWM 投到物理屏幕，用户看不到它，也不会收到其焦点/输入。
  多个应用窗口按私有 Desktop 自己的 Z 序与焦点运行。
- **轻量后端依赖应用响应定向消息/PrintWindow**：普通 Win32 控件、标准 Edit/RichEdit、
  常见 Win11 记事本（`RichEditD2DPT`）可工作；游戏、部分 GPU/DirectComposition/WinUI/UWP
  自绘控件可能忽略 `WM_CHAR`/点击消息，或 `PrintWindow` 返回空白/缺少阴影/弹出菜单/
  分层窗口。失败时工具会返回 error 或截图 `capturedWindows` 偏少，不会用真实输入兜底。
- **组合键不支持**（见上）；没有剪贴板复制/粘贴工具，也没有拖拽、滚轮精确像素滚动保证。
- **UIA 是进程外 PowerShell 助手**：依赖系统自带 Windows PowerShell 5.1；首次启动约
  数百毫秒，超时 25 秒；管理员权限应用受 UIPI 影响时 UIA 可能只读或操作失败。
- **操作记录/脚本记录只在 worker 进程内**（最近 300 条/100 条），重启清空；虚拟桌面
  应用随 worker 退出/`reset` 终止，不做跨进程持久化。
- **操作台预览不是视频流编码**：目标是每 `200ms` 抓取并显示一帧无损合成图（5fps），
  实际节拍受当前截图/编码/界面渲染速度限制；更高速动画可能丢帧。极小/快速消失的菜单或
  动画帧可能没被采样到，以操作记录和最终状态为准。预览轮询只通过独立窗口异步调用，
  不阻塞模型工具；关闭窗口后停止。

## 验证

```powershell
# 在 plugins/computer_use 模块下
go vet ./...
go test ./... -count=1
# 只跑私有 Desktop 端到端：夹具 Win32 窗口 + 截图/UIA/键入/Enter/鼠标/滚轮/后台输入/reset
go test -run TestVirtualPrivateDesktopEndToEnd -v -count=1
# 跨平台编译检查（非 Windows 上 virtual 方法返回“仅支持 Windows”）
$env:GOOS='linux'; go test -c -o $env:TEMP\computer_use_linux.test .
```

`virtual_windows_test.go` 的夹具进程在私有桌面创建标准 Win32 父窗口 + 多行 `Edit` +
`Button`（点击改标题计数），覆盖：私有 Desktop 启动与 Job 清理、状态/窗口清单隔离、
PrintWindow 合成截图像素与缩放、私有桌面内 PowerShell UIA、`keyboard.type` 中英文、
Enter 换行、修饰键组合明确报错、虚拟指针对齐、Button 点击
计数、顶层 `window.type` 路由/子 HWND 直投、顶层 `window.click` 客户区坐标命中、
滚轮、foreign HWND 拒绝、reset 杀进程并复用 Desktop 重新启动；同时记录真实
`GetCursorPos`/`GetForegroundWindow` 诊断采样（外部用户或系统活动、线程 DPI 取整都
可能让它变化，不能当隔离断言）。隔离的硬守卫是静态检查：虚拟后端生产源码不得出现
真实输入/切桌面 API；真实光标是否被抢不依赖测试机当时安静。

`ada_chat/internal/ui` 的 `TestComputerUseConsoleWindowLivePreview`（Windows）构建真实
`computer_use.exe`，从插件宿主打开独立窗口、在私有桌面启动记事本、等待
`实时预览中`/`私有桌面无损 PNG 合成` 并确认没有位图解码失败，校验输出分辨率不再被旧
720 上限压缩；以最大化记事本做 2560×1424 整屏压测，在每次新帧都实际解码渲染的情况下
2.2 秒返回 10–11 帧（约 4.5–5fps，目标 200ms/帧），并验证轮询不写入操作历史、宿主
`window.close` 后停止、重开恢复。`ada_t` 的 `TestImageWidgetRenders` /
`TestImageBitmapCacheAndEviction` / `TestImageBitmapMemoryBudgetEvictsOldFrames` /
`TestDecodeInlineImageGuards` 与
`templatec.TestImage` 覆盖 Image 控件像素渲染、缓存淘汰、输入拒绝和模板白名单。
