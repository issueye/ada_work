# platform/host/cli(命令行宿主适配器)

> 配套 [plugin-kernel-design.md](plugin-kernel-design.md) §12(宿主)与 AGENTS §2.2(宿主适配器)。

## 1. 范围

```
platform/host/cli/        装配类命令:plan / up / inspect / agent / rpc / caps / check / serve*
platform/install/cli/     install 家族:verify / install / upgrade / uninstall / list / rollback / repo / update
cmd/ada/     只做 os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
```

把它从 `main` 里拆出来的理由:

- **可测试**:`Run(args, out, errOut)` 注入 writer,测试不必启动子进程;
- **可嵌入**:其它宿主(desktop/server)可以复用同一套命令;
- **只做映射**:不做业务,业务仍在内核/插件/基础设施。

**为什么 install 家族单独一个包**:装配类命令要读 preset、起 kernel;install 家族只面对
插件目录与安装根,不碰 kernel。放在一起时 `host/cli` 会随「安装/签名/仓库」这类功能
一起变厚,而 AGENTS §5.3 的 host 预算按**目录整树**统计——子目录也会计入,所以只能真的
移出 `platform/host`。`installcli.Runner` 只持有一个 `printUsage` 回调,参数错误时打出的
仍是同一条总用法表(单一来源留在 `host/cli`);命令的退出码与输出口径不变。

这次拆分把两处预算从那笔欠账里还清(ADR 0022 §3 方案 A):`host/cli` 1731 → 1226,
`host` 合计 2750 → 2245,都在阈值内,不再依赖例外。

## 2. 命令与退出码

| 命令 | 作用 |
|---|---|
| `plan <目录|--preset 文件> [-json]` | 清单 → 依赖图 → 顺序/问题 |
| `up <目录|--preset 文件>` | 挂载、打印 fiber/服务、停止 |
| `inspect <目录|--preset 文件> [-json] [-chain]` | 诊断快照(fiber/服务/effect/事件/装饰器链) |
| `agent <目录|--preset 文件> -message <文本> [-workspace <id>] [-json]` | 挂载 agent 栈并跑一轮;`-workspace` 只接受 preset 中已配置的 ID |
| `verify <目录> [-keys 文件] [-require-signature]` | 清单/摘要/验签/信任 |
| `caps <目录|--preset 文件> [-json]` | 静态能力自检:清单 caps/trust → Broker 授权 |
| `repo <索引 URL> [-keys] [-require-repo-signature] [-json]` | 在线读取仓库索引(可选验签) |
| `check <目录|--preset 文件> [-json]` | 清单 + 依赖图 + caps + 逐插件编译校验 |
| `serve-repo -root <目录> -addr <地址> [-token] [-rate-limit N] [-cert 证书 -key 私钥]` | 只读仓库服务(SIGINT 优雅停止;可 TLS/限流) |
| `serve -root <目录> -addr <地址> [-token] [-rate-limit N] [-cert 证书 -key 私钥]` | 只读 HTTP API 服务(SIGINT 优雅停止;可 TLS) |
| `install <目录> -dest <根> [-keys 文件] [-require-signature]` | 校验后原子安装 |

退出码:`0` 成功 / `1` 计划不可执行或装配/校验失败 / `2` 用法错误。

## 3. 测试

`platform/host/cli.Test*` 直接调用 `Run` 并断言输出与退出码:

- plan 文本顺序、`-json` 合法与 `ok=true`、坏目录 → 1;
- 无参数/未知命令 → 2;
- verify(未签名 ts → third-party);
- inspect(挂载 TS preset 并输出 fibers/services);
- up(挂载后停止);
- install(安装到临时目录并检查文件);
- 内置安全栈 up(seam-fs + fs-local + caps-static + caps-gate)。

**内置 Go 插件注册表**:与 `platform/host/builtins` 共享同一份内置 seam/provider/policy(seam-fs、fs-local、caps-static、caps-gate、observers、redact、seam-secrets/secrets-env 等),因此 `up`/`inspect` 可以直接挂安全/secret 栈;第三方 Go 插件仍需宿主编译时注册。`up`/`inspect` 会在挂载前把清单 caps 灌进提供 `caps` 服务的插件(`applyAutoGrants`),让 `caps-gate` 用同一份授权表。

**顺带修掉一个缺陷**:`install` 曾复用 `verify` 的参数解析,导致 `-dest` 被当成未知参数而失败;
现在有独立的 `parseInstallArgs` 与测试覆盖。

## 4. 偏差与边界

1. **宿主适配器已拆开**:`platform/host/desktop`(视图映射骨架)、`platform/host/server`(只读 HTTP)、`platform/host/registry`(仓库服务)已落地;CLI 仍是最完整的一个。
2. **Go 插件仅限内置**:CLI 注册了仓库内置 Go 插件;第三方 Go 插件需宿主编译注册;CLI 对 ts 插件完整可用。
3. **文本输出是人读契约,不是机器契约**:脚本请用 `-json`(plan/inspect)。
4. **交互式审批已可选**:`provider/approval-cli` 提供 stdin/stdout 审批;默认拒绝人仍是默认策略。
5. **没有 `ada version`**:宿主版本需由调用方提供。
6. **`--preset` 按装配基目录加载**:CLI 从 preset 目录向上找 `go.mod`(源码)或 `.ada-base`(发布包)并切到该目录再装配,
   所以 `ada rpc`/`ada agent` 可以在用户工作区目录里被宿主启动,而 preset 里的 `data/`、`workspace/` 仍按包根解析
   (见 [packaging.md](packaging.md) §6)。
7. **`ada rpc` 以进程 cwd 为工作区根**:控制协议是客户端驱动的,宿主把 agent 启动在用户项目目录里;装配前会把
   `fs-local.workspace`、`shell-local.workspace` 与两者的 `tmp` 绑到该目录(有 `workspace` 服务时 shell 根仍由链解析),
   这样模型读写的是用户项目,而不是发布包自带的 `workspace/`。
8. **`ada rpc` 认宿主的供应商环境变量**:`ADA_LLM_PROVIDER` / `ADA_LLM_ENDPOINT` / `ADA_LLM_MODEL` /
   `ADA_LLM_THINKING`(环境变量解析在 `platform/host/cli`,清单改写只做机械动作,见 `platform/catalog.ApplySwitch`)
   在装配前生效,启停 `llm-openai`/`llm-replay` 并把 `agent-loop` 指到所选模型;不设则跟随 preset(发布 preset 默认回放)。
   `ADA_LLM_THINKING` 写进 `llm-openai.reasoningEffort`,由 provider 作为 `reasoning_effort` 随请求发送;
   没显式选 provider 时,只有 preset 已启用 `llm-openai` 才应用它(不会把一个被禁用的实现打开)。
   回放模式下 `ADA_LLM_MODEL` 只有出现在 preset 的 `models` 列表里才采用,否则回落 preset 默认,
   避免 agent-loop 指向不存在的模型;供应商 id、默认端点与密钥变量名都属于宿主策略,由 host 传入,
   catalog 不读环境变量、也不认识具体 provider。
9. **`ada rpc` 认宿主的机器人权限档位**:`ADA_BOT_PERMISSION`(`read-only` / `workspace-write` /
   `danger-full-access`)在装配前写进 `sandbox-none.mode`,并据此设置
   `fs-local.allowHost` / `shell-local.allowHost`(只有完全权限打开宿主绝对路径与根外工作目录)
   与 `protectHost`(插件目录禁写);
   只读档还会强制启用 `fs-sandbox`
   (否则只读档不挡文件写)并停掉 `shell-helper` / `background-helper` / `command-helper`。
   空值跟随 preset;未知档位报错,「只读档缺沙箱插件」也报错,不静默降级。
   档位语义与边界见 [seam-sandbox.md](seam-sandbox.md) §4。

10. **`ada rpc` 认桌面宿主注入的变量**（编排口径见 `ada_chat/docs/orchestration.md`）：
    - `ADA_RPC_PLUGIN_DIRS`：外部插件目录，每项 `等级=路径`（`global`/`shared`/
      `workspace`/`private`，路径分隔符分隔，最多 32 个；无等级前缀的旧格式
      直接报错）。等级决定同 id 冲突的覆盖权：内置永不被覆盖，低信任的
      `workspace` 不能影子高信任层，同信任层内更具体的来源优先
      （`private` > `shared` > `global`）；冲突逐条写 stderr 并保留清单供
      查询，每份清单登记来源等级。规则实现在 `platform/plugin`（scope.go），
      宿主侧等级模型见 `ada_chat/docs/plugin-levels.md`；单个目录清单非法
      只跳过并打日志，不拖垮整个进程；
    - `ADA_RPC_DISABLE_PLUGINS`：逗号分隔的插件 id，在 Plan 前标记 disabled；引用未知 id 直接报错；
    - `ADA_RPC_MCP_FILE`：覆盖 `mcp-client.file`，指向实际生效的 MCP 配置
      （任务/leader 用编排 `orchestration/mcp.json`，其余用自己家目录那份）；
    - `ADA_RPC_SCHEDULES_FILE`：覆盖 `schedule-helper.file`，指向机器人家目录
      `data/schedules.json`；
    - `ADA_SKILL_GLOBAL` / `ADA_SKILL_BOT` / `ADA_SKILL_LEADER`：技能作用域目录
      （见 [tool-skill-helper.md](tool-skill-helper.md)）。
    这些变量只由宿主写入，机器人自己的 Env 不能覆盖（`reservedBotEnv`）。

11. **`ada rpc` 只跑自研 RPC**（ADR 0026）：命令名 `rpc` 是历史命名，协议没有第二份可选——
    帧是 `{"v":1,"id","m","p"}` / `{"v":1,"id","r"|"e"}` / `{"v":1,"ev","p"}`，
    错误码是 `seamerr` 字符串码（不再抹成 JSON-RPC 数字码），`hello` 取代 `initialize`。
    协议唯一：自研 RPC，不再有协议开关。
    入口实现是 `platform/host/rpc`，协议细节见 [rpc-control-layers.md](rpc-control-layers.md)。

## 5. 下一步

1. `platform/host/desktop`(mygo):窗口、主线程、命令面板映射。
2. `ada version` 与版本注入。
3. `ada agent`:交互跑一轮(当前 `up` 只做一次性挂载)。
4. 安装/升级/回滚/仓库命令补齐文档表格。`ada agent` 已支持单条 `-message`;交互 REPL 未做。

## 6. 验证命令

```powershell
go test -race -count=1 ./platform/host/cli
go test -race -count=1 ./...
pwsh scripts/guard.ps1
```