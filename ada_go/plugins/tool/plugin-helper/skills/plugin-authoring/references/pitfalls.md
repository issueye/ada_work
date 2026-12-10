# 对不上号的时候看这里

## 1. 症状 → 原因 → 修法

| 症状 | 原因 | 修法 |
|---|---|---|
| `EPRESET: enable 指向不存在的插件` | preset 的 `enable` 引用了不在扫描目录里的 id | 把插件目录加进 preset 的 `plugins`,或修正 id |
| 插件显示 **pending** | `inject.required` 里的服务没有被启用 | 在 preset 里启用对应 provider,或改成 `optional` 并自己降级 |
| `kind=go 插件没有注册实现` | Go 插件没进 builtins | 注册进 `platform/host/builtins`,重新编译宿主 |
| 生成插件后对话里看不到 | 装配只在进程启动时发生 | 接进 preset,并**重启机器人进程** |
| 改了插件代码没生效 | 同上;运行中的进程不热加载 | 重启进程 |
| `kind:"ui"` 被 plan 拒绝(`ui-plugin`) | 纯界面插件不参与 agent 装配 | 装进桌面安装根,不要写进 agent preset |
| 桌面找不到界面 | 没编译 UI 产物,或目录不在插件根 | `adat plugin build <dir> -write`;检查 `ADA_CHAT_PLUGINS` / `ADA_CHAT_INSTALL_ROOT` |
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
- [ ] 带 `ui` 段时:`caps` 里有 `"ui"`;`ui.capabilities` 里每个服务名都能在宿主暴露表里查到;
- [ ] `slots` 里的槽位都是宿主已注册的;
- [ ] 失败路径有测试(不只是 happy path);
- [ ] `ada check <目录>` 通过;UI 另跑 `adat plugin build -write` + `plugin verify`;
- [ ] 单插件代码 ≤ 800 行(**只算 `.go`**,TS/MD 不计;超了要写 ADR);
- [ ] `docs/<插件>.md` 写了范围、配置、事件、错误码、已知边界。

## 3. 三个常见误解

1. **「先不写 inject,等用到再说」** —— 缺服务时插件会停在 pending,`plan` 里看得见但不会跑;
   这不是「跳过」,是装配失败。要就写 required,不要就写 optional 并自己降级。
2. **「事件也能拒绝,为什么还要装饰器」** —— 事件顺序不可靠、监听器可 panic、不可审计。
   门禁只能是装饰器 / guard(AGENTS P7)。
3. **「UI 插件里也能读文件吧」** —— 不能。UI 插件 JS 没有文件/网络 API,
   只能调宿主暴露的服务;想读写文件,要么在 agent 侧做,要么让宿主暴露一个服务。
