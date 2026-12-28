# 插件 API 参考：CLI、登记表与契约指针

> 这篇是**可查参考**：`ada` / `adat` 全部子命令的签名、最小示例、输出判读与
> 错误口径，以及反向方法与桌面 `host.*` 服务的登记机制（原理侧）。
> 分工单源：**怎么做**（配方、合法值表、报错对照）在 plugin-helper 技能
> 「写一个插件」（`plugins/tool/plugin-helper/skills/plugin-authoring/`，
> `SKILL.md` 入口 + `references/*.md`）；**为什么 / 边界**在
> [plugin-authoring.md](plugin-authoring.md)；本篇只补「查得到全集与判读」，
> 不复述配方。同一事实只一处手写，另一处引用——改命令参数先改代码 usage，
> 再同步本篇；改配方先改技能。
>
> 文档缺口审计与覆盖率门禁的覆盖面见附录
> [plugin-docs-audit.md](plugin-docs-audit.md)。
>
> 命令面与代码的对应：`ada` 的开关表在 `platform/host/cli/cli.go`（装配类）
> 与 `platform/install/cli/install.go`（install 家族），`adat` 在
> `ada_t/cmd/adat/`。本篇与 `--help` / usage 不一致时以代码为准并修本篇。

## 1. `ada` CLI 全参考（20 个子命令）

### 1.1 共通约定

- 退出码统一：`0` 成功、`1` 计划不可执行 / 装配或校验失败、`2` 用法错误
  （未知子命令、缺参数、参数冲突都打 usage 到 stderr 并以 2 退出）。
- 装配类命令（`plan` / `up` / `inspect` / `agent` / `rpc` / `caps` /
  `check`）的目标二选一：一个插件目录（集合目录或单插件目录，视命令而定）
  或 `--preset <文件>`（`-preset` 同义）；两者同给是用法错误。
  preset 里的相对路径有两个基准：`plugins[]` 相对 preset 文件所在
  目录；patch 里 config 的资源路径按装配基目录（从 preset 目录向上
  找到 `go.mod` 或 `.ada-base` 的目录，宿主装配前切到该目录）解析。
  格式与双基准单源在技能 `references/preset.md` §1。
- `-json` 的命令把结构化结果打到 stdout、退出码仍按成败；脚本判读用
  `ok` 字段，不要解析中文行。
- 源码仓里在 `ada_go` 目录执行 `go run ./cmd/ada <子命令> …`；发行包里是
  `bin/ada.exe`（参数相同）。启动时读 `.env`（`ADA_ENV_FILE` 可指定别的文件），
  真实环境变量优先；解析失败直接以 2 退出。
- 受众分三类：**作者面**（`check` / `plan` / `inspect` / `caps` / `verify`，
  写插件时用）、**安装面**（`install` 家族 + `repo` / `update`，打包发布时用）、
  **运维面**（`up` / `agent` / `rpc` / `relay` / `serve` / `serve-repo`，
  宿主进程用）。插件作者不要拿运维面自建验证：工具真实调用验证用
  `ada check --smoke`（见 §1.3），不要自建 preset / replay 文件。

### 1.2 作者面与版本

| 命令 | 签名 | 最小示例 | 输出判读 / 错误口径 |
|---|---|---|---|
| `version` | `ada version`（或 `ada --version` / `ada -version`） | `ada --version` | 一行 `ada <版号> <提交> <构建时间> (<os>/<arch>)`，与各 sidecar 的 `--version` 同口径（缺失字段 `-` 占位），桌面 footer/关于页据此核对五件同批；源码直跑版号是 `dev`，发布包版号来自仓库 `VERSION` 构建期注入。恒 0 |
| `plan` | `ada plan <目录\|--preset 文件> [-json]` | `ada plan --preset examples/rpc/rpc.preset.json` | 只算依赖图不挂载：`清单(N)`、`顺序: a → b`、`警告:` / `问题:` 逐行，末行 `结果: 可装配`（0）/ `结果: 不可装配`（1）。`-json` 字段 `ok`/`plugins`/`order`/`warnings`/`problems`。加载失败（清单坏、preset 不存在）打 `加载失败:` 并以 1 退出 |
| `inspect` | `ada inspect <目录\|--preset 文件> [-json] [-chain]` | `ada inspect --preset examples/rpc/rpc.preset.json -chain` | 真挂载 startup 插件（懒插件只列 `懒激活未挂载(N,…)`，不替它付挂载成本）后打印 `顺序` / `fibers`（状态/epoch/parent）/ `services`（provider/dependents）/ `effects` / `events`；`-chain` 另打 fs/shell/workspace 装饰器链优先级（外层到内层）。`-json` 字段 `order`/`fibers`/`services`/`effects`/`events`/`chains`/`deferred`。计划不可执行时同 `plan` 的问题行 + 1 |
| `caps` | `ada caps <目录\|--preset 文件> [-json]` | `ada caps <插件目录>` | 静态授权检查（不挂载）：逐行 `<id>@<版本> trust=<信任> caps=<声明或(无)>`，末行 `结果: 可授权`（0）/ `结果: 不可授权` + stderr `授权失败:`（1）。`-json` 字段 `ok`/`error`/`plugins[{id,version,trust,caps}]`。信任不足（如 third-party 声明 `fs.write`）在这里被拒，原理见 [caps.md](caps.md) |
| `check` | 见 §1.3 | `ada check <插件目录>` | 作者验证主入口，见 §1.3 |
| `pack` | `ada pack <插件目录> [-types] [-key <ed25519 私钥文件> -key-id <密钥名>]` | `ada pack <插件目录> -types` | 前端插件 format 3 打包：作者面扫描（旧 ada_t 模板语法/裸 import/未声明 `ui.capabilities` 直接报错）→ 组件表（`ui.entry`+`ui.components`+槽位组件）全部入口编进 `ui/ui.moebc` bundle + 写 `ui/ui.manifest.json`（format 3，规范化摘要）→ 回写 `plugin.json` 的 `ui.digest`。`-types` 另生成 `ui/ada-plugin.d.ts`（`mygo/ui` 元素 props + `mygo/go` 宿主面，`host.dispatch` 方法联合类型来自 `ui.capabilities`）。`-key`（base64 seed/私钥或 PEM PKCS#8）+ `-key-id` 签名：组合摘要与 `verify`/安装验签同口径，写 `plugin.sig.json`（format 3）；未签名发布按 `third-party` 计。成功行 `已打包: <id>@<版本>(format 3)` + 组件表 + `uiDigest:`；无 ui 段、`ui.apiVersion` 不是 2、组件源码缺失/同名多份都以 1 退出且不产半成品 |
| `verify` | `ada verify <插件目录> [-keys 密钥文件] [-require-signature]` | `ada verify <插件目录>` | 只校验不安装：清单 → 后端/UI/附加文件/assets 组合摘要 → 验签。输出 `插件: <id>@<版本>(<kind>)`、`摘要:`、`信任:`、`已签名:`，再逐类列五类权限面（能力 / 宿主命名空间 / 宿主反向方法 / 界面能力 / 资产下载，空类写 `(无)`）。未签名且未要求签名时信任 `third-party` 照常通过；`-require-signature` 无签名或验签失败以 1 退出。带 ui 段的源码形态（只有 `.tsx`、没 build 产物）在这里严格失败 `EUIARTIFACT`（先 `ada pack <插件目录>` 产出 format 3 产物）；`ada check` 单目录对源码形态只校验 ui 段不验产物，两者口径不同。原理见 [install.md](install.md) §2/§3 |

### 1.3 `ada check` 三种目标与 `--smoke`

```powershell
go run ./cmd/ada check <插件目录>                                  # 单目录:自动拼最小 preset
go run ./cmd/ada check <插件目录> --smoke <工具名> --args '<JSON>' # 再真实装配驱动一次工具调用
go run ./cmd/ada check <插件集合目录>                              # 集合:逐个编译 + 整集计划(打包自检)
go run ./cmd/ada check --preset <preset文件>                       # 整份组合计划/能力,不拼最小集、不能冒烟
# 任一形态可加 -json
```

- **单目录**（根下有 `plugin.json`）：清单 → 声明诊断（`host`/`hostMethods`/
  `ui.capabilities` 漏声明、caps 与信任不符、技能文件缺失一次汇总）→ 编译 →
  按 `inject`/`host` 自动拼最小 preset（必需 seam/provider + `host-modules`）
  做计划/能力校验。输出行判读表在技能 `SKILL.md` §六.2（单源），末行
  `结果: 通过`（0）/ `结果: 失败`（1）。落点不在五级扫描层时给落点警告
  （不改变成败）：**校验通过 ≠ 能被发现**。
- **集合目录**：逐个编译 + 整集计划/能力。含纯 UI / go+ui 插件时整集计划
  可能报 `ui-plugin` 类问题——那是集合口径，作者验证用单目录。
- **`--preset`**：只验整份组合能不能装配，跳过逐插件编译（输出
  `编译: 跳过(preset 目标)`）；不能 `--smoke`（同给是用法错误 2）。
- **`--smoke`**（只限单目录）：前置校验全过后，用回放模型在隔离临时工作区
  真实装配并驱动一次工具调用；`--args` 必须是 JSON 对象（缺省 `{}`，
  传数组/标量以 2 退出）。成功行 `冒烟: OK(工具 x,状态 ok,…)` +
  `工具结果:`（终端截断 500 rune，全文在 `-json`）；工具返回 `error` 状态、
  工具名未注册（会列已注册工具）、纯 UI 插件冒烟都判失败（1）。
  冒烟没有桌面宿主、不装审批等策略插件：bus 发布 `EUNIMPLEMENTED` 降级
  属预期，不是冒烟失败。`--args` 无 `--smoke` 同给是用法错误。
- **`-json` 字段**：`ok`（总判定）/ `mode`（`single`/`collection`/`preset`）/
  `target` / `plugins`（纳入数）/ `presetEnable` + `presetReasons`
  （最小 preset 与每项理由）/ `planOk` / `planErrors` / `capsOk` /
  `capsError` / `compileOk` / `compiled` / `compileError` / `problems` /
  `warnings` / `notes` / `placement`（落点判定）/ `smoke`
  （`{tool,ok,status,result,error,finalText,toolCalls,workspace}`）。
  脚本用 `ok` + 三个 `*Ok` 判读。

### 1.4 安装面（install 家族）

共同参数：`-dest <安装根>`（安装根目录，索引 `index.json` 在其下）、
`-keys <密钥文件>`（`{"keyId":{"public":"<base64>","trust":"official"}}`，
见 [install.md](install.md) §5）、`-require-signature`（无签名即拒）、
`-yes`（安装同意，见下）。安装同意口径：插件声明了任一权限面
（`caps` / `host` / `hostMethods` / `ui.capabilities` / `assets`）时，
没有 `-yes` 先逐类展示全部权限再拒绝（退出码 2，未落盘）；五类全空才免同意。
`-yes` 是一次性整体同意，不是逐项授权。

| 命令 | 签名 | 最小示例 | 输出判读 / 错误口径 |
|---|---|---|---|
| `install` | `ada install <插件目录> -dest <安装根> [-keys …] [-require-signature] [-yes]` | `ada install <目录> -dest data/plugins -yes` | 先 `verify` 同口径校验 + 同意检查，再原子安装到 `<安装根>/<id>@<版本>/` 并写索引；成功行 `已安装: <id>@<版本> → <目录>(信任 …,已签名 …)`。目标版本已存在拒绝覆盖（更新走 `upgrade`）；`-keep` 写到 install 是用法错误（只用于 upgrade） |
| `list` | `ada list -dest <安装根>` | `ada list -dest data/plugins` | 读索引：`已安装插件(N):` + 逐行 `<id>@<版本> trust=… signed=… caps=…`；空索引 `已安装插件: (空)`。缺 `-dest` 用法错误 2；索引读不到 1 |
| `uninstall` | `ada uninstall <插件 id> -dest <安装根>` | `ada uninstall my-helper -dest data/plugins` | 删该 id **全部版本**并清理索引，成功行 `已卸载: <id>(删除 N 个版本)`；只删索引登记且位于安装根之下的目录 |
| `upgrade` | `ada upgrade <新版本目录> -dest <安装根> [-keys …] [-require-signature] [-yes] [-keep]` | `ada upgrade <目录> -dest data/plugins -yes -keep` | 新版本 semver 必须高于已装版本（拒绝降级与同版本重复）；装新版后删旧版、索引收敛单条，成功行 `已升级: <id>@<版本> → <目录>`。`-keep` 保留旧版作回滚点 |
| `rollback` | `ada rollback <插件 id> -dest <安装根>` | `ada rollback my-helper -dest data/plugins` | 删当前最新版、索引回退次新版，成功行 `已回滚: <id> → <版本>`；没有保留的旧版（没 `-keep` 升级过）以 1 退出 |
| `repo` | `ada repo <仓库索引 URL> [-keys …] [-require-repo-signature] [-json]` | `ada repo https://example.com/repo.json` | 只读在线仓库索引（上限 1 MiB/20s），可选验同目录 `repo.sig.json`；输出 `仓库插件(N):` + `<id>@<版本> dir=…`，空为 `仓库: (空)`；`-json` 为 `{ok,entries}`。**不下载插件** |
| `update` | `ada update <插件 id> (-repo <仓库目录> \| -repo-url <索引 URL>) -dest <安装根> [-keys …] [-require-signature] [-require-repo-signature] [-yes]` | `ada update my-helper -repo-url https://example.com/repo.json -dest data/plugins -yes` | 从本地仓库目录或在线仓库取最高版本，校验摘要后复用 `upgrade` 语义；成功行 `已更新: <id>@<版本> → <目录>`。`-repo` 与 `-repo-url` 必须二选一（同给/都不给用法错误 2）；已是最新、降级、摘要不匹配、目录逃逸都拒绝（1）。在线条目可带 `source` zip URL，下载解包有路径逃逸/符号链接与 16 MiB/1000 文件上限 |

### 1.5 运维面（宿主进程，插件作者不要拿来自建验证）

| 命令 | 签名 | 最小示例 | 输出判读 / 错误口径 |
|---|---|---|---|
| `up` | `ada up <目录\|--preset 文件>` | `ada up --preset examples/agent.preset.json` | 挂载 startup 插件后立即停止的装配自检：`装配完成: <顺序>`、懒插件行、fiber/service 列表、`已停止。`。不激活懒插件。计划不可执行 1 |
| `agent` | `ada agent <目录\|--preset 文件> -message <文本> [-workspace <id>] [-json]` | `ada agent --preset <文件> -message "你好"` | 一次性跑一轮对话（轮次前激活懒插件），stdout 打回复文本（空为 `(空回复)`）；`-json` 字段 `ok`/`turnId`/`text`/`steps`/`toolCalls`/`usage`。`-message` 缺失/为空用法错误 2；preset 没启用 `agent-loop`（无 `agent.runner` 服务）1。`-workspace` 只接工作区 id 不接路径。**不是插件验证面**：验证工具用 `check --smoke` |
| `rpc` | `ada rpc <目录\|--preset 文件> [-listen 地址 [-token 令牌] \| -relay 地址 -room 房间 [-token 令牌]]` | `ada rpc --preset <文件>` | 机器人进程本体：缺省在 stdin/stdout 说自研 RPC（stdout 只放协议消息，日志走 stderr）；`-listen` 改 TCP 监听（打 `RPC 服务: tcp://…`），非回环地址无 `-token` 拒绝启动（2）；`-relay` 主动连中继（必须 `-room`，打 `中继连接: …`）；`-listen` 与 `-relay` 同给用法错误。外部插件、consent 启动门禁、动态装配都在这条进程里接线，见 [plugin-authoring.md](plugin-authoring.md) §5.2/§5.3 |
| `relay` | `ada relay -listen 地址 [-token 令牌]` | `ada relay -listen 127.0.0.1:7000` | 中继服务：握手鉴权 + 按房间转发，不解析 RPC；启动行 `中继服务: tcp://…`，Ctrl+C 优雅停止打 `已停止。`。缺 `-listen`、带 `-relay`/`-room`、非回环无 token 都是用法错误 2 |
| `serve-repo` | `ada serve-repo -root <目录> [-addr 地址] [-token …] [-rate-limit N] [-cert 证书 -key 私钥]` | `ada serve-repo -root ./repo -addr 127.0.0.1:8080` | 只读在线仓库服务端（`/repo.json`、`/repo.sig.json`、`/artifacts/*.zip`），启动行 `仓库服务: http://…`。`-root` 必填（缺了用法错误 2），`-addr` 缺省 `127.0.0.1:8080`；`-token` 后要求 `Authorization: Bearer`；`-cert`/`-key` 成对走 TLS。路由与边界见 [host-registry.md](host-registry.md) |
| `serve` | `ada serve -root <目录> [-addr 地址] [-token …] [-rate-limit N] [-cert 证书 -key 私钥]` | `ada serve -root . -addr 127.0.0.1:8080` | 只读 HTTP 适配器（`/api/plan`、`/api/caps`、`/api/list`、`/api/inspect`、`/api/verify`，查询路径必须落在 `-root` 下），启动行 `HTTP 服务: http://…`。参数口径同 `serve-repo`；`/api/inspect` 会临时挂载有副作用，只适合本地。见 [host-server.md](host-server.md) |

## 2. `adat` CLI 全参考（10 个子命令）

`adat` 是 ada_t 的 UI 编译层 CLI，**只在源码仓 `ada_t` 模块里**
（`cd ada_t && go run ./cmd/adat …`），发行包 `bin/` 里没有它，
机器人工作区通常也没有 ada_t 源码。没有源码时不要自建一个 adat：
靠 `plugin_activate` + 桌面重扫按源码形态装载验证，产物预编译是
打包/发布环节的事（技能 `SKILL.md` §六.3 单源）。

共通约定：退出码 `0` 成功、`1` 编译/运行错误、`2` 用法错误；
目标目录的口径分三类——**ui 目录**（含 `.tsx` 组件的目录，如
`<插件目录>/ui`）、**插件目录**（含 `plugin.json`）、组件目录（同 ui 目录）。
多组件目录加 `-entry <入口组件名>` 指定入口（单组件可省）；
flag 与位置参数可混排。编译警告打 `[warn] …` 不改变退出码。

| 命令 | 签名 | 最小示例 | 输出判读 / 错误口径 |
|---|---|---|---|
| `lint` | `adat lint <ui目录> [-entry 组件]` | `adat lint ../ada_go/examples/fullstack-check/ui -entry FullstackCheckPanel` | 只编译不落盘。成功一行 `OK: 入口组件 X,共 N 个组件`。目标传成插件目录会报没有 `.tsx` 组件文件（1）；多组件未给 `-entry` 编译错误（1） |
| `build` | `adat build <ui目录> [-entry 组件] [-o 输出目录]` | `adat build <ui目录> -o dist/ui` | 产物落盘（缺省 `dist/ui`）+ `ui.manifest.json` 摘要，逐文件打大小与 sha256 前缀，末行 `manifest: …` + 立刻自校验 `verify: OK`。这是裸组件目录的构建；插件目录用 `plugin build` |
| `render` | `adat render <ui目录> [-entry 组件] [-locale zh-CN]` | `adat render <ui目录> -entry FullstackCheckPanel` | headless 渲染首帧并打印 widget 树（3 秒无首帧报错 1）。**不注册 `host.*` 服务**：`host.*` 未注册/错误树是预期，不是插件 bug |
| `inspect` | `adat inspect <ui目录> [-entry 组件] [-locale zh-CN] [-wait 1.2s] [-live 间隔]` | `adat inspect <ui目录> -live 2s` | headless 装载后打印 `stats: 实例=… handler=… 事件订阅=… 窗口=…` 与每窗口组件树；`-live` 周期刷新直到 Ctrl+C，缺省一次性。同样无宿主服务 |
| `run` | `adat run <ui目录> [-entry 组件] [-title 标题] [-locale zh-CN] [-width 360] [-height 480] [-inspector]` | `adat run <ui目录>` | 打开 mygo 原生窗口（GPU 绘制），关窗退出。需要真实桌面环境，headless 里不要用它验证 |
| `watch` | `adat watch <ui目录> [同 run 参数] [-interval 600ms]` | `adat watch <ui目录>` | `run` + 文件监听热重载：模板/样式/i18n 变更只换数据保状态，脚本变更重跑 setup，编译失败旧世界继续服务并在终端报错（`[watch] …` 行） |
| `plugin build` | `adat plugin build <插件目录> [-write]` | `adat plugin build <插件目录> -write` | 编译插件 ui 段：产物写回 `<插件目录>/<ui.dir>/`，打印 `plugin: <id> v<版本> (kind …, entry …)`、组件数、槽位贡献、capabilities 与 `digest:`。不带 `-write` 只打印摘要并提示未写回；带 `-write` 把 `ui.digest` 写回 `plugin.json` 并清掉顶层组合摘要/旧签名（清单变了须发布端重算重签），打印 `已写回 …`。改了 `.tsx` 必须重新 build，不要手改产物 |
| `plugin show` | `adat plugin show <插件目录>` | `adat plugin show <插件目录>` | 把清单 JSON 原样格式化打印（旧清单不输出归一化 ui 段）。清单读不到/不合法 1 |
| `plugin verify` | `adat plugin verify <ui目录>` | `adat plugin verify <插件目录>/ui` | 只校验预编译产物：`ui.manifest.json` 摘要与文件表对得上，输出 `ui: <入口> (format …, planVersion …, N 个组件)` + `digest:`。没 build 过报读不到 `ui.manifest.json`（先 build）；**通过只说明摘要对得上，不说明产物是最新源码编的** |
| `version` | `adat version` | `adat version` | 一行 `adat <版号> (planVersion <N>)`。`planVersion` 是产物格式版本，与清单 `ui.apiVersion` 是两件事 |

## 3. 反向方法登记表（原理侧）

agent 侧插件经 `ada:host.invoke(method, params, options?)` 调宿主的
反向方法。操作表（每方法 params/返回、优先用工具面的口径）单源在技能
`references/host-methods.md`；这里只讲登记机制与扩展口径。

- **登记表单一出处**：桌面/网关两侧的静态方法全集登记在
  `ada_chat/internal/bot/hello_registry.go` 的 `helloExtensions`——一条登记
  同时声明 hello 扩展名、声明侧（桌面/网关）、静态方法全集（`Methods`，
  网关侧不同时 `GatewayMethods`）或动态方法族前缀（`Prefix`，
  如 `host.pty.*` / `host.computer.*`，方法表由 sidecar 的
  `hello.methods` 决定），并带两侧 handler 注册函数。hello 扩展声明列表
  从登记表生成，不再手写。
- **门禁在登记表外两层**：① 调用方清单 `hostMethods` 方法级授权
  （精确名或尾部通配，未声明 = 零反向方法，dispatch 前 `EDENIED`，
  见 [seam-host.md](seam-host.md) §3.1）；② 身份由会话绑定注入，
  params 自带 `sessionId` 被拒绝。hello 里的扩展声明只是信息性声明
  （`ada:host.caps()` 的 `extensions` 同理），不是调用门禁。
- **两个不在登记表里的例外**：`plugin.activate` 由机器人进程同进程拦截
  执行（装配状态在 agent 进程，不转发桌面），普通作者用 `plugin_activate`
  工具不要直调（见 [plugin-authoring.md](plugin-authoring.md) §5.2）；
  `session.permission` 是协议核心方法（审批应答），不进登记表。
- **新增反向方法的口径**：在登记表加一条（声明名 + 方法全集 + 两侧注册），
  门禁测试（`validateHelloRegistry` + 注册期核对）保证「声明了必有 handler、
  注册了必在登记内、静态方法全部注册到」；同时在技能
  `references/host-methods.md` 补操作行。只加 handler 不登记、或只声明
  不注册，都会被门禁拒绝。动态前缀族（sidecar 方法）不对普通插件开放：
  方法表随 sidecar 版本变，声明/调用都应走宿主已有工具面。

## 4. 桌面 `host.*` 服务登记（原理侧）

UI 插件经 `ctx.api.call('host', '<方法>', …)` 调桌面宿主服务，
清单 `ui.capabilities` 写 `host.<方法>`。操作表（通用/专用分级、
参数/返回形状）单源在技能 `references/ui-plugin.md` §3；这里讲登记机制。

- **暴露点即登记**：服务由 `ada_chat/internal/plugins/` 各文件用
  `ExposeHost("host", "<方法>", fn)` 注册（`host.go` 主表 +
  `ask.go` / `chat.go` / `schedule.go` / `index_panel.go` / `pet.go` /
  `window.go` / `computer.go` 等分文件），目前**没有中心登记表**——
  全集以 `HostCapabilities()` 运行时枚举为准，装载前置检查用它核对
  `ui.capabilities` 里声明的服务是否存在，声明了未暴露的服务装载被拒。
- **门禁在清单侧**：`ctx.api.call` 先查 `ui.capabilities`（精确名或
  `host.*` 通配），未命中直接抛异常；服务在 JS loop 上同步执行，
  只做内存级快操作，慢任务内部立即返回再用事件推结果。
- **通用 vs 专用**：`host.indexPanel.*` / `host.pet.*` / `host.window.*` /
  `host.rpclink.*` / `host.pty.*` / `host.computer.*` 是内置插件的专用
  通道，登记存在只为声明时能查合法值，新插件不要依赖其形状；
  其余（bots/sessions/chat/bus/schedule/ask/mcp/processes 等）是通用面。
  分级表在技能 §3，新增服务时同步标级。
- **新增 `host.*` 服务的口径**：在 `ada_chat/internal/plugins/` 加
  `ExposeHost` 注册 + 输入校验（同进程无运行时隔离，服务自己校验输入），
  并在技能 `references/ui-plugin.md` §3 补一行（分级/参数/返回）。
  槽位同理：槽位常量在 `ada_t/plugin` 与 `ada_chat/internal/plugins`
  两处定义、宿主注册后才可声明，全集操作表在技能 `references/ui-plugin.md` §1；
  声明未注册槽位装载失败。
- **模式感知只读投影（批 1）**：机器人/AGENT 模式与主/旁聊、任务契约
  以加法字段透出，插件按模式分流不再解析 preamble 文案嗅探。落点：
  UI 侧 `host.sessions.list/current`（`execMode/kind/brief?`）、
  `host.bots.list`（`defaultExecMode`）、`message.renderer` props、
  宿主 `session` 事件；agent 侧 `ada:session.current()`（同形状，
  经 control 层 `session.create`/`session.prompt` 加法字段声明）；
  总线 `sys/bot/<id>/turn-start|turn-end` attrs（`execMode/kind` +
  有契约时的 `briefKind`，可 where 过滤；契约目标内容不进总线广播）。`brief` 形状与
  限长、无契约缺省口径单源在技能 `references/ui-plugin.md` §3.1；
  不进 kernel contract v1，状态真相与呈现骨架留宿主。
- **内容贡献面（批 2/3）**：指令（`command` 槽位）、里程碑
  （`host.inbox.record`/`inbox.record`）、汇报段
  （`host.report.section`/`report.section`，判定字段不开放）、
  preamble 段（`host.preamble.register/set` +
  `preamble.register/set`，顺序带只许内置判定段之后）——插件
  只供内容，归集/限长/顺序/判定留宿主；经 uiCapabilities/
  hostMethods 进 consent 权限面。操作口径单源在技能
  `references/ui-plugin.md` §2.4/§3.2–§3.4 与
  `references/host-methods.md` §5；桌面 turn 层与 agent 层
  `ada:prompt.section` 的两层边界见 ui-plugin §3.4。

## 5. Go 内核契约与 SDK 指针

- **Go 插件作者面**：只对 `platform/kernel/contract` 编程
  （`contract.APIVersion = 1` 冻结面：Plugin/ServiceLookup/Provider/
  Events/Waterfall/Effector/Host/Fiber/Context 与值类型），禁 import
  内核本体。冻结规则、experimental 清单（懒激活/热重载已生产接线但
  未进 v1 冻结）、演进与转正条件见 [kernel-contract.md](kernel-contract.md)；
  M1 API 面见 [kernel-api.md](kernel-api.md)。Go 插件不能运行期新增：
  改代码、注册 `platform/host/builtins`、重新编译宿主（清单由
  builtins-dump 生成，见技能 `references/manifest.md` §5）。
- **seam 服务契约**（fs/shell/llm/session 等 Go 接口）是 provider 作者面，
  不是 TS 插件作者面：契约在 [seam-api.md](seam-api.md) 与各 `seam-*.md`，
  TS 插件只经 `ada:*` 模块消费（技能 `references/ts-api.md` §4）。
- **TS 签名权威源**：`ada_go/sdk/ts/`（`index` / `modules` / `shims` /
  `generated` 四份类型 + `reference.generated.md` 词表生成参考，勿手改）；
  配置 schema 与 typecheck 说明见 `ada_go/sdk/ts/README.md`。
  技能自带常用签名，仓库不可见时照技能写。
