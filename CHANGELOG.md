# 变更记录

本文件记录每个**发布版本**的变更；版本号来自仓库根的 `VERSION` 文件，
发布包名形如 `ada-<版本>-<goos>-<goarch>`，`ada version` 与桌面「设置」页显示同一个值。

> v0.1.1 是第一次正式标注的版本。更早的开发历史没有打 tag，见 `git log`。

## v0.1.2 — 2026-12-09

### ⚠️ 破坏性变更

- **移除 `host_read_file` / `host_write_file`**（`plugins/tool/host-helper` 整插件退场）：
  这两个工具让宿主替模型读写「宿主视角」的绝对路径，与本机 `text-helper`（`ada:fs` +
  fs 策略）重复，而且在只读工作区与任务副本里语义容易被误解（虚拟根与宿主路径是两套东西）。
  依赖它们的能力改用 `read_file` / `write_file`（走 fs seam，边界与审批照常生效）。
  `seam/host` 契约保留：`bot-helper` / `team-helper` 仍消费 `ada:host.invoke`。

### 其他

- `examples/acp` 与发布包 `acp-release` 不再启用 `host-helper`；文档删除
  `tool-host-helper.md`，`AGENTS.md` 索引与 `packaging.md` 同步，
  `seam-acp.md` / `rpc-control-layers.md` 的历史行标注为已删除。

## v0.1.1 — 2026-12-09

### 新增

- **技能的四个作用域**：`global` / `bot` / `workspace` / `plugin`，技能 id 一律带作用域前缀
  （`workspace/mcp-tool-dev` 这类），同名技能可以在不同作用域并存。
  `skill_list` / `skill_show` 每次调用都重扫磁盘，新建或删除的技能立刻可见。
- **机器人私有技能**：落点是 `<工作区>/.ada/bot-skills/<机器人 id>/`，只对那个机器人生效；
  项目组成员共享基准工作区时，「给他建技能」不再等于「给项目组建技能」。
  `skill_scaffold` 新增 `scope=workspace|bot` 与 `bot=<目标机器人 id>`，
  leader 可以直接替成员建；桌面技能面板与 agent 工具写同一份目录，
  任务副本与机器人包也会带上这份私有技能。
- **运行日志**：宿主日志与每个机器人进程的 stderr 落到 `<配置目录>/logs/`
  （`ada_chat.log`、`bot-<id>.log`，超 8 MiB 滚动保留 3 份）；左下角用户区菜单的
  「运行日志」面板可以选文件、看最近 200 行（2 秒自动刷新）、打开日志目录或清空。
  宿主的进程生命周期（启动/退出/重启/熔断）也记进宿主日志。
- **`ada version`**：打印版本与提交，例如 `ada 0.1.1(提交 abc1234)(windows/amd64)`；
  桌面「设置」页底部显示 `Ada Chat 0.1.1`。

### 修复

- **`ada:fs` 的 Windows 绝对路径**：桥接层把所有不以 `/` 开头的路径都拼成
  `/workspace/…`，于是 `C:\…` 变成 `/workspace/C:\…` 被 provider 判为非法；
  `fs-local` 的只读白名单（技能作用域目录）在 `list` / `search` 上整条失效。
- **技能清单的装配期快照**：进程启动后新建的技能在重启前看不到；
  `skill_scaffold` 的「立刻能看到」当时是假的。现在按作用域目录实时重扫。
- **`fs-local` 白名单目录不存在时误报 `EDENIED`**：`secureTarget` 把「根不存在」
  当成「父目录指向根外」，空作用域每次扫描都会吐一条吓人的噪音。
- **技能列表不打印读不到的宿主路径**：`global` / `plugin` 作用域只给 id，
  避免模型顺着绝对路径去 `ada:fs` 里撞沙箱。
- **桌面技能面板读到的工作区不一致**：面板按 `bin.Workspace` 扫技能、
  刷新却按 `EffectiveWorkspace` 失效缓存，项目组成员会看到旧清单。

### 构建与版本

- 仓库根新增 `VERSION` 文件（当前 `0.1.1`）；`scripts/build.ps1` 与
  `scripts/package.ps1` 默认读它，经 `-ldflags -X` 注入二进制与桌面程序，
  包名随之变成 `ada-0.1.1-<goos>-<goarch>`。不传版本且没有 `VERSION` 时仍是 `dev-<commit>`。
- 插件版本与产品版本分开：本次只升确实改了行为的 `fs-local`、`skill-helper` 到 `0.1.1`，
  其余插件保持 `0.1.0`（`platform/catalog` 里单列版本，一致性测试仍由它守住）。
