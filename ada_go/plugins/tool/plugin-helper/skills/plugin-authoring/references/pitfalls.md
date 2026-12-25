# 对不上号的时候看这里

## 1. 症状 → 原因 → 修法

| 症状 | 原因 | 修法 |
|---|---|---|
| 计划不可执行 / `EASSEMBLEPLAN: [missing-provider] … 需要服务 "x"` | `inject.required` 的服务没人提供(缺服务) | `ada check <目录>` 会点名提供者插件;正式 preset 启用它,或把依赖改 `optional` 并自己降级。不要删 inject 假装没依赖 |
| `EASSEMBLEPLAN: [duplicate-id]` / `[duplicate-provider]` | 同 id 两份,或两个插件提供同一服务 | 删/改名其中一份;等级目录同 id 冲突看启动日志的保留/丢弃说明(见 `references/manifest.md` §6) |
| `EASSEMBLEPLAN: [cycle]` | inject 依赖成环 | 打破环:一侧改 optional、或抽服务到第三个插件 |
| `EASSEMBLEPLAN: [version-mismatch]` / `[invalid-version]` | `inject.versions` 约束与提供版本不符,或版本声明本身非法 | 对齐 `provideVersions` 与约束;键必须在 `provide`/`inject` 里 |
| `unknown field "xxx"`(字段非法) | 清单拼错字段,严格解析拒绝 | `ada check <目录>` 输出合法字段表,照着改;legacy 字段(`deps`/`capabilities`/`slots` 等)agent 清单不许写 |
| 清单校验:host 命名空间非法 / `hostMethods` 却没开 `host` | `host` 拼错,或声明了反向方法没开放入口 | `host` 只写合法命名空间;用 `ada:host.invoke` 必须 `host:["host"]` + `hostMethods` 两件套 |
| `EDENIED: … hostMethods 未覆盖/未声明` | invoke 的方法不在 `hostMethods` 白名单 | 在清单补精确名或同域尾部通配(`bus.*`);未声明 = 零反向方法,内置也不例外 |
| `EDENIED` 发布/订阅 bus 主题 | 主题越界:发 `sys/*`、订别人的 `bot/<id>/inbox`、`bot/#`/`sys/#` 大通配、任务事件通配 | 插件通道只用 `topic/<id>/*`(见 `references/fullstack.md`);机器人通信走 `bot_send`/总线工具的合法主题 |
| `EUNIMPLEMENTED: host: 没有控制连接` | headless/冒烟环境没有桌面宿主,反向方法无处可调 | 预期行为:工具 try/catch 降级、结论照常返回;不要为它改声明或反复重试 |
| import `ada:fs` 等失败 / 模块不存在 | 清单 `host` 没声明该命名空间,模块被裁掉 | 补 `host:["fs",…]`(只补实际用的);`ada check` 会逐项点名 |
| caps 声明被拒:需要更高信任 | 磁盘 TS 插件是 third-party,声明了 verified 级 caps(如全栈误写 `caps:["ui"]`) | 删掉该 caps 或经签名安装提升;`trust` 不能在清单里自述。纯 `kind:"ui"` 的 `caps:["ui"]` 不要删,发布靠签名提升 |
| `EPRESET: enable 指向不存在的插件` | preset 的 `enable` 引用了不在扫描目录里的 id | 把插件目录加进 preset 的 `plugins`,或修正 id |
| 插件显示 **pending** | `inject.required` 里的服务没有被启用 | 在 preset 里启用对应 provider,或改成 `optional` 并自己降级 |
| `kind=go 插件没有注册实现` | Go 插件没进 builtins | 注册进 `platform/host/builtins`,重新编译宿主 |
| 生成插件后对话里看不到 | 还没调 plugin_activate;或落点选了不可用/没人装配的层;或 pending_consent 未同意 | scaffold 后调 **plugin_activate**(不用改 preset),下一轮对话可见;pending_consent 等用户在桌面插件列表同意后再调一次 |
| 改了插件代码没生效 | 保存不自动热载(无文件监听) | 再调一次 plugin_activate 热重载 |
| 工具能跑、面板不出现 | 落了 `workspace` 层(桌面不扫),或激活通知未达桌面未重扫 | 改落 `global`/`private` 重新生成;插件列表手动刷新或重启桌面。排查序见 `references/fullstack.md` §4 |
| 面板在、结果不更新 | `pluginId`/主题两侧不一致,或 `ui.capabilities`/`hostMethods` 漏声明 | 逐字对齐 `pluginId` 与 `topic/<id>/#`;补 `host.bus.subscribe`/`host.bus.poll` 与 `bus.publish` |
| `kind:"ui"` 被 plan 拒绝(`ui-plugin`) | 纯界面插件不参与 agent 装配 | 装桌面侧(等级三层/安装根),不要写进 agent preset;单独 `ada check` 它的目录只校验清单/ui 段 |
| 桌面找不到界面 | 没编译 UI 产物,或目录不在插件根 | `adat plugin build <dir> -write`;检查 `ADA_CHAT_PLUGINS` / `ADA_CHAT_INSTALL_ROOT` 与等级落点 |
| `EUIARTIFACT` | 产物摘要与清单里的 `ui.digest` 不符(改过产物或改过清单) | 重新 `adat plugin build -write`;开了 `RequireSignature` 还要重签 |
| 装载失败:`声明了宿主未暴露的服务能力` | `ui.capabilities` 里有拼错的服务名 | 对照宿主暴露的服务表改名字(见 `references/ui-plugin.md` §3) |
| `无能力调用 host.xxx` | 没在 `ui.capabilities` 声明 | 加上精确名或 `host.*` |
| 点插件图标没反应 | 插件是弹窗类,但没监听 `open` 事件 | `ctx.on("open", () => state.open = true)` |
| 整页/抽屉打不开 | 没发 `page.open` / `drawer.open`,或已被别的插件占用 | `ctx.emitHost('page.open')`;占用冲突时宿主会拒(只打日志) |
| 右侧卡片换行/参差不齐 | 卡片没填满宿主给的宽度 | 根节点 `fill`,不要自定 `width` |
| 空卡片一直显示 | 宿主不会替你判断该不该显示 | 组件里按数据自己决定整卡渲染或不渲染 |
| 写工作区被拒绝 | fs 策略 / workspace 只读 | 让用户打开写权限,或改写到允许目录 |
| 注入了内容但界面没有「上下文注入」行 | 只改了请求,没上报 | agent 侧 `ctx.emit('control/update', …)`;桌面侧 `host.context.insert` |
| 注入行重复 / 每步多一行 | 多步循环每步都上报且 `source` 不同 | 同一轮用固定 `source`,宿主会就地更新 |
| 组名冲突:`EUITEMPLATE` 找不到组件 | 组件名不匹配/没在 `components` 里 | 标签名 = 编译后组件名(`<meta>` name 或文件名) |
| `EUISECURITY` | 用了 `a-html`、`on*` 或非法导入 | 去掉;组件只能经 `ctx.api` 访问宿主 |
| `EUIIMPORT` | 导入了裸包名 | 只允许 `ada:surface`、`ada:*`、相对路径模块 |

## 2. 自检清单(提交前逐条过)

- [ ] 目录名 = `plugin.json` 的 `id`,kebab-case;
- [ ] `version` 是 semver;`kind` 写了;`ts` 有 `entry`;
- [ ] `inject.required` 的每个服务都确实会被启用(否则 pending);
- [ ] Go 插件:清单由 `go run ./scripts/tools/builtins-dump -source plugins` 生成,没有手改;
- [ ] `host` 只声明实际 import 的命名空间;用 `ada:host.invoke` 的,`hostMethods` 覆盖每个方法且无冗余;
- [ ] 带 `ui` 段时:纯 ui 写 `caps:["ui"]`、TS 全栈不写;`ui.capabilities` 里每个服务名都能在宿主暴露表里查到;
- [ ] `slots` 里的槽位都是宿主已注册的;全栈的 `pluginId`/主题两侧逐字一致;
- [ ] 失败路径有测试(不只是 happy path);
- [ ] `ada check <目录>` 通过,有工具的跑过 `--smoke`;UI 另跑 `adat plugin build -write` + `plugin verify`;
- [ ] 单插件代码 ≤ 800 行(**只算 `.go`**,TS/MD 不计;超了要写 ADR);
- [ ] `docs/<插件>.md` 写了范围、配置、事件、错误码、已知边界。

## 3. 三个常见误解

1. **「先不写 inject,等用到再说」** —— 缺服务时插件会停在 pending,`plan` 里看得见但不会跑;
   这不是「跳过」,是装配失败。要就写 required,不要就写 optional 并自己降级。
2. **「事件也能拒绝,为什么还要装饰器」** —— 事件顺序不可靠、监听器可 panic、不可审计。
   门禁只能是装饰器 / guard(AGENTS P7)。
3. **「UI 插件里也能读文件吧」** —— 不能。UI 插件 JS 没有文件/网络 API,
   只能调宿主暴露的服务;想读写文件,要么在 agent 侧做,要么让宿主暴露一个服务。
