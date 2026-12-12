# M5 安全(第三刀:seam/sandbox)

> 契约来源:[seam-api-security.md](seam-api-security.md) §2。本页记录**已实现子集**、偏差与边界。

## 1. 范围

```
plugins/seam/sandbox/           契约:Mode / Op / Request / Decision / Facts / BackendInfo / Registry / seam 插件
plugins/provider/sandbox-none/  后端:policy-only(只在策略层限制,Enforced=false)
```

装配关系:`seam-sandbox` 提供 `*sandbox.Registry`;provider 注册后端;消费者 `Get(name)` 取默认(名字排序第一个)。

## 2. 契约要点

| 类型 | 说明 |
|---|---|
| `Mode` | `read-only` / `workspace-write` / `danger-full-access` |
| `Op` | `fs.read` / `fs.write` / `fs.edit` / `fs.list` / `shell.exec` |
| `Request` | 会话 id + 操作 + 虚拟路径 + 程序/参数 + Write/Network |
| `Decision` | `Allow` + `Mode` + **可展示的 Reasons** + `Escalatable`(可否走审批升级) |
| `Facts` | `Backend` / `Mode` / `Roots` / **`Enforced`** |
| `BackendInfo` | 名字 + `Probe` + `Kind`(`os-level` / `policy-only`) |

`Resolve` 是唯一判定入口;后端只负责执行时约束,不能自行放行。

> `OpNetFetch` 已随 ADR 0012 删除:网络不再有受控 seam,沙箱不参与网络判定。

## 3. `sandbox-none` 的判定规则

| 模式 | fs.read/list | fs.write/edit | shell.exec |
|---|---|---|---|
| read-only | 放行 | 拒绝(`Escalatable=true`) | 放行(交由 shell 策略判定) |
| workspace-write | 放行 | 仅 `/workspace` `/tmp`,否则拒绝(`Escalatable=true`) | 放行 |
| danger-full-access | 放行 | 放行 | 放行 |

拒绝一定带 `Reasons`(可直接展示),`Escalatable` 标记用于未来的审批升级。

**Facts 如实**:`Enforced=false`、`Backend="sandbox-none"`、`Kind="policy-only"`。
假装隔离比不隔离更危险。

## 4. 宿主按机器人设置模式(`ADA_BOT_PERMISSION`)

桌面宿主(ada_chat)给每个机器人选一档权限,以环境变量 `ADA_BOT_PERMISSION` 传给 `ada rpc`:

| 档位 | 模式 | 实际约束 |
|---|---|---|
| `read-only`(仅可查看) | `read-only` | 强制启用 `fs-sandbox`:写/编辑被拒绝(`Escalatable=true`,有审批人时可逐次升级);`node:fs` 随策略链关闭;停掉 `shell-helper` / `background-helper` / `command-helper`;`shell-guard` 的白名单照旧生效 |
| `workspace-write`(工作区修改,默认) | `workspace-write` | `fs-local` 只暴露 `/workspace` 与 `/tmp`;根外的 `/host` 绝对路径明确拒绝。命令只要 preset 允许就执行 |
| `danger-full-access`(完全权限) | `danger-full-access` | 文件、命令与网络全开;`fs-local.allowHost` / `shell-local.allowHost` 打开,`/host` 可读写任意宿主路径、命令可在根外目录执行,但 `protectHost`(插件/运行时目录)只可读。`fs-sandbox` 已启用时 `/plugin` 写入仍被拒绝,未启用时这条保护不生效 |

装配规则(`platform/host/cli` 的 `permissionOverride`):模式写进 `sandbox-none`(有 shell 能力或
只读档有 fs 能力时强制启用 `seam-sandbox` / `sandbox-none`);只有只读档强制启用 `fs-sandbox`,
另外两档保持 preset 原状——启用策略装饰器会连带关闭 `node:fs`(见
`platform/bridge.nodePermissions`),没必要为没有额外约束的档位付这个代价。
`fs-local.allowHost` / `shell-local.allowHost` 按档位写成「完全权限 = true,其它 = false」,
并把清单里的插件目录写进 `fs-local.protectHost`(完全权限也不许改插件代码)。空值跟随 preset,
未知档位报错。没有 `fs`/`shell` 能力的 preset(例如只挂 `tool-helper` 的示例)不改动任何清单。

**边界(如实说明)**:

1. 仍是 policy-only。`workspace-write` 只约束文件工具;命令一旦允许,就能借当前用户权限写到
   工作区以外(命令内容不在策略层解析)。
2. 网络不参与判定(ADR 0012),三档都不限制网络。
3. `read-only` 的写入升级走 `approval`:桌面端会弹一次「允许一次」;没有审批人时 fail-closed。
4. 停用命令工具是**工具级**约束,不是 shell 策略;模型拿不到工具就无法执行命令,
   但其它插件若自己调用 shell 服务,仍由 `shell-guard` / 沙箱判定。

## 5. 偏差与边界

1. **没有 OS 级后端**:bwrap / landlock / seatbelt / Windows ACL 均未实现;
   当前只有 policy-only。
2. **probe 失败 → fail-closed 的装配闸未实现**:没有可选后端,也没有 preset 装配期的探测拒绝。
3. **三闸已串联**:`fs-sandbox`、`shell-guard` 现在在每次调用前调用 `sandbox.Resolve`,
   后端不可用时 fail-closed;模式仍来自 sandbox 后端的 config,而不是 session 事件。
4. **模式不来自 session 事件**:`Mode(ctx, sessionID)` 返回单模式,未接 session 变更与回放。
5. **没有 `sandbox/request` / `sandbox/denied` 事件**:审计面缺口。
6. **approval 已接、caps broker 未接**:`fs-sandbox` / `shell-guard` 会把 `Escalatable` 的拒绝
   转成 `approval.Ask`(需宿主注册审批人);caps 授权链仍未接到这里。
7. **默认后端按名字排序**:存在多个后端时默认选择与注册顺序无关,但还没有「按功能探测挑最优」的策略。
8. **`node:fs` 是策略链的连带开关**:启用 `fs-sandbox` 会让 `node:fs` 整体关闭(必须走
   `ada:fs`);内置 TS 工具都走 `ada:fs`,第三方用 `node:fs` 的插件在只读档会整体不可用。
9. **`/plugin` 保护只在 `fs-sandbox` 启用时生效**:shell 命令不解析路径,OS 级隔离落地前,
   完全权限仍可能经命令写到插件目录——这是 policy-only 的已知缺口。

## 6. 测试矩阵

| 场景 | 用例 |
|---|---|
| 三模式 × 操作/路径判定矩阵 | `sandboxnone.TestResolveMatrix` |
| Facts 如实报告未隔离 + Backends | `sandboxnone.TestFacts` |
| 非法模式拒绝 | `sandboxnone.TestInvalidMode` |
| 经内核装配(seam + provider) | `sandboxnone.TestKernelIntegration` |
| 无后端时 `EUNIMPLEMENTED` | `sandboxnone.TestRegistryWithoutProvider` |
| 宿主权限档位 → 模式/策略 | `cli.TestPermissionOverrideModes` |
| 只读档停命令工具 | `cli.TestPermissionOverrideModes` |
| 没有 fs/shell 能力不改清单 | `cli.TestPermissionOverrideNoCapabilities` |
| 没有 shell-guard 时不要求沙箱栈 | `cli.TestPermissionOverrideWithoutShellGuard` |
| 打开沙箱栈后仍可装配 | `cli.TestPermissionOverrideSandboxStackPlans` |
| 装配后只读档拒绝写入、另外两档放行 | `cli.TestPermissionOverrideWriteByMode` |
| 空值/未知档位/缺插件 | `cli.TestPermissionOverrideEmptyAndInvalid` |

## 7. 下一步

1. 让 `fs-sandbox` / `shell-guard` **调用 `sandbox.Resolve`**,把 config mode 换成沙箱判定
   (同时删除重复的模式逻辑)。
2. 实现第一个 OS 级后端(按平台选 landlock/seatbelt/Windows ACL),并把 probe 失败接到装配期。
3. `sandbox/request` / `sandbox/denied` 事件与审计。
4. 模式变更写 session 事件,`Mode` 按会话回放。
5. approval-gate:消费 `Escalatable` 走审批,fail-closed。

## 8. 验证命令

```powershell
go test -race -count=1 ./plugins/...
go test -race -count=1 ./...
pwsh scripts/guard.ps1
```