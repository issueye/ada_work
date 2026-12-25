# plugin-helper:看插件、生成插件、动态激活、改 preset(TS 实现)

`plugins/tool/plugin-helper` 属于 **tool 插件**,用 **TypeScript** 实现:给模型一组
「管理已有插件 + 生成新插件骨架」的工具。它只做**文件与清单层面**的事:

- 读写全部走 `ada:fs`(fs seam 的装饰器链),因此 `fs-sandbox` / `workspace-guard`
  仍然决定能不能写、写到哪;
- **不做装载与编译校验**——那是 `ada check` / 装配期(`ada plan`)的职责,工具里不重复实现;
- **只生成 TS 插件**。TS 是运行期能从目录装载的唯一形态(生成即可装配);Go 插件要注册进
  `platform/host/builtins` 并重新编译,不在本工具范围。`plugin_list` / `plugin_show`
  仍可**只读**看 Go 插件的清单,但会标注「仅体检」。

发布 preset(`agent-release` / `agent-release-http`)默认启用它。生成/改完插件
调 `plugin_activate` 在运行中的机器人进程内动态装配(批 G1),工具下一轮对话
可见;`plugin_preset` 只是编辑 preset 数据,改动仍是进程级的(重启后生效)。

## 自带的技能:写一个插件(渐进引入)

清单里声明了一个技能,模型侧看得到;细节按需读:

```json
"skills": [{
  "name": "写一个插件",
  "description": "创建插件/做个插件/写个插件/加个面板/加个工具/改插件/插件不生效时必读:先读技能再动手,第一步必须调 plugin_scaffold,禁止手写目录新建、不要读宿主源码;…",
  "path": "${PLUGIN_PATH}/skills/plugin-authoring/SKILL.md"
}]
```

`skills/plugin-authoring/` 是**分级**的:`SKILL.md` 只当入口(6 KB,占全部文档的 14%),
API 与细则拆在 `references/` 里,模型用 `skill_show file=references/<x>.md` 一次取一份:

| 文件 | 内容 |
|---|---|
| `SKILL.md` | 三问定归属、四类「不是插件」的东西、该读哪一份、最小可跑(TS / UI)、接入五步、硬约束、自检清单 |
| `references/manifest.md` | 清单字段全表（含 host/hostMethods/assets）、三种 kind、ui 段、Go 清单的生成与一致性、五级等级落点与信任 |
| `references/ts-api.md` | TS 插件的 ctx 能力、可用模块(`ada:*` / `node:*`)、工具定义、事件、注入与上报 |
| `references/ui-plugin.md` | UI 插件:槽位表、page/drawer 开合协议、`dialog.layer`、能力白名单与宿主服务表（含 host.bus.*）、主题、已知限制 |
| `references/fullstack.md` | 全栈数据通道配方:bus 主题命名/订阅限制、四处声明、pluginId 口径、落点排查（单源，docs 只引用） |
| `references/tsx.md` | `.tsx` 语法:模板指令、表达式、setup 契约、控件、样式、i18n、调试 |
| `references/examples.md` | 五个完整例子:工具插件、右栏卡片、自绘弹窗、整页插件、全栈插件 |
| `references/pitfalls.md` | 症状 → 原因 → 修法（计划不可执行/字段非法/EDENIED/缺服务对照）,以及三个常见误解 |
| `references/host-methods.md` | `hostMethods` 反向方法全集（bus/bot/memory/skill/index 等 params/返回与优先工具面口径） |
| `references/preset.md` | preset 5 字段 schema、相对路径基准、patch → config |

为什么拆:一份 40 KB 的说明书会整份进上下文,而「写个工具插件」只需要其中一节。

原理与边界在 [plugin-authoring.md](plugin-authoring.md)，ada/adat 命令全参考
与登记机制在 [plugin-api-reference.md](plugin-api-reference.md)。

链路:装配时宿主把**正文**与**附带文件清单**一起交给 `skill-helper`(`files` 由宿主列,
因为技能目录在 fs 虚拟根之外);`skill_show file=` 那一步走 fs 的只读白名单,
所以 `platform/host/cli` 注入 `readRoots` 时必须含 `<插件目录>/skills`。

## 工具

| 工具 | 只读 | 作用 |
| --- | --- | --- |
| `plugin_list` | ✅ | 看已有插件:从根目录(缺省 `/workspace/plugins`,这不是新建落点)往下两层找 `plugin.json`,输出 id/kind/版本/依赖/目录 |
| `plugin_show` | ✅ | 读一个插件的清单,并做静态体检:目录名与 id 是否一致、入口文件是否存在、依赖是否为空 |
| `plugin_scaffold` | | 【规范 v3】新建插件第一步必须先调它:生成可直接装配的插件骨架(tool/fullstack/ui/assets 四形态,等级落点),禁止手写目录新建 |
| `plugin_guide` | ✅ | 插件编写规范速览(清单、目录、ctx API、注入上报、接入与验证);**细节在自带技能里** |
| `plugin_preset` | | 改 preset(生成即可装配、不用改 preset;仅把目录写进某份 preset 时用):`add`/`remove` 插件目录,`enable`/`disable` 插件 id(白名单 `enable` 与黑名单 `disable` 两种写法都认) |
| `plugin_activate` | | 动态装配:新插件 adopt 挂载、已装配热重载(失败回滚),工具下一轮可见;权限面扩大返回 pending_consent,须用户在桌面插件列表同意后再调一次。经 ada:host invoke `plugin.activate` 在机器人进程内执行,不写 preset,目录在扫描层内即重启持久化 |


### `plugin_scaffold`

四种形态(`shape`,缺省 `tool`),落点按插件等级(`level`,缺省 `private`
机器人家目录):

| 参数 | 说明 |
|---|---|
| `id` | 必填,小写 kebab-case;与目录名一致 |
| `shape` | `tool` 纯工具;`fullstack` 检查工具 + `panel.right` 面板(bus 通道预接);`ui` 纯界面卡片;`assets` 带大文件资产声明的工具 |
| `level` | `global` 全局 / `shared` 编排共享 / `workspace` 项目 / `private` 机器人家目录(缺省) |
| `name` / `summary` | 展示名与一句话说明,写进清单、注释与 README |
| `tool` | 工具名;缺省由 id 派生(fullstack 为 `<id>_check`,其余 `<id>_run`) |
| `assetName`/`assetUrl`/`assetSha256`/`assetSize`/`assetPath` | assets 形态的资产声明;不给 url/sha256/size 则生成占位声明并明示下不了 |

落点四层的真实路径由宿主注入(`ADA_RPC_PLUGIN_DIRS` →
`platform/host/cli` 的 `applyPluginScaffoldDirs` 写进
`config.scaffoldDirs`,并扩 fs-local 读/写白名单)。某层在本会话
不可用(如编排未开共享)时工具明示报错并列出可选落点,不猜路径。
已存在目录不覆盖(无 overwrite 参数)。生成后自动做清单体检
(复用 `plugin_show` 的检查),编译校验给出确切命令
`ada check "<目录>"`,并回报下一步:调 plugin_activate、面板在哪看。

fullstack 通道预接(agent 侧照 bus-helper、桌面侧照 bus-panel 核对):
工具经 `ada:host` invoke `bus.publish` 发 `topic/<id>/result`
(正文 JSON `{title, items:[{label,status,detail}]}`),面板订阅
`topic/<id>/#`、宿主推 `bus.event` 后 `host.bus.poll` 拉取渲染。
清单预填:`inject:[tools,host]`、`host:["host"]`、
`hostMethods:["bus.publish"]`、`ui.slots:[panel.right]`、
`ui.capabilities:[host.bus.subscribe, host.bus.poll]`;带 ui 段的
TS 插件从磁盘装载是 third-party,不声明要求 verified 的 `caps:["ui"]`
(纯 ui 形态才声明)。桌面宿主搜索根含等级目录的用户自建三层
(机器人/编排/全局),项目层不扫——ui/fullstack 落 `workspace` 时
工具明示面板不会出现。最小全栈示例在 `examples/fullstack-check`,
与 scaffold 生成物同源(桥接测试 diff 门禁)。

### `plugin_preset`

| 参数 | 说明 |
| --- | --- |
| `preset` | preset 文件路径:相对路径按 `/workspace` 解析,也接受 `/workspace/...`;工作区外(含 Windows 盘符路径)直接报错 |
| `action` | `add` / `remove` / `enable` / `disable` |
| `id` | `enable`/`disable` 用;与清单 id 一致 |
| `dir` | `add`/`remove` 用;缺省 `plugins/<id>`。**按原样写进 preset**——preset 里的路径是相对 preset 文件的真实路径,不是 `/workspace` 虚拟路径 |

改完是合法 JSON(2 空格缩进 + 结尾换行);重复动作不会重复写条目。

`enable` / `disable` 按 preset **用的是哪一张名单**来改,两张表互斥:

| 写法 | 含义 | `enable` | `disable` |
|---|---|---|---|
| `enable: [...]`(白名单;`examples/rpc` 与发布包里的 `rpc-release` 都是这种) | 只装这些 | 加进 `enable` | 从 `enable` 里移除 |
| `disable: [...]`(黑名单) | 装这些以外的 | 从 `disable` 里移除 | 加进 `disable` |

只写回动过的那张表:往白名单 preset 里凭空加 `disable: []`,会让「两张表同时存在」
这种歧义进入数据。

**目标文件必须在工作区内**:preset 常放在宿主安装根或配置目录(`data/presets/…`),
那些位置 `ada:fs` 读写不到,工具会直接说明,而不是把 `C:/…` 当成相对路径拼到
`/workspace` 下、再抛一个 `CreateFile ... 文件名语法不正确`。

## 典型流程

```text
plugin_scaffold id=weather-helper shape=fullstack summary="查询当前天气"
ada check "<工具回报的目录>"   # 编译校验
plugin_activate dir="<工具回报的目录>"  # 动态装配;pending_consent 则桌面同意后再调一次;工具下一轮可见,面板由桌面收到通知自动重扫后在右侧信息栏
```

## 安全边界与已知限制

- **写入受 fs 策略约束**:默认装配里 `fs-local` 把根夹在工作区;有 `fs-sandbox`/只读工作区时
  工具会被装饰器拒绝,这是设计如此,不是 bug。
- 生成的文件不写 secret、不写绝对宿主路径;模板注释要求「secret 按名走 `ada:secrets`」。
- **只有 TS**:Go 插件不是运行期从目录装载的,必须先注册 builtins 再重编;本工具不生成 Go。
- 不做 `plugin_remove`(删除插件目录是破坏性操作,留给宿主/CLI);`plugin_preset remove` 只改数据。
- `plugin_list` 只扫两层目录,深层嵌套(如 `plugins/group/sub/id`)需要显式传根目录;
  `node_modules` 与 `.` 开头的目录会跳过。
- 静态体检**不做编译**:TS 语法错误、服务缺失要等 `ada check` / `ada plan`。

## 测试

```powershell
go test ./platform/bridge -run 'TestPluginHelper'
go test ./platform/host/cli -run 'PluginHelper'
```

覆盖:空目录列表、生成三种文件、清单字段、重复生成被拒、**kind=go 被 schema 拒绝**、
体检报告、**生成的插件真的能被 loader 装载并调用它自己的工具**、preset 的 add/enable/disable。
