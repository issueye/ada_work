# 环境项：常用工具的绝对路径

常规设置 →「环境」页用于检测并固定本机常用命令的位置：PowerShell、Node、Python 等。
解决的是桌面进程的 PATH 与终端不一致、同名工具装了多个版本、启动器里点开的 Ada Chat
找不到命令的问题。

## 设置内容

每一项是 `命令名 → 绝对路径`，保存在本机 `config.json` 的 `envPaths`：

```json
{
  "envPaths": [
    { "command": "node", "path": "C:\\Program Files\\nodejs\\node.exe" },
    { "command": "python", "path": "C:\\Python313\\python.exe" }
  ]
}
```

- **检测环境**：按顺序查找 `powershell`、`pwsh`、`node`、`npm`、`npx`、`python`、
  `python3`、`py`、`pip`、`pip3`、`git`、`go`、`uv`、`bun`、`deno`；找到且是文件的项
  转成绝对路径填入。若草稿里已有同名命令且已有路径，不覆盖；只填空白路径或追加新命令。
  检测只读本机 PATH 与文件系统，不执行这些程序。
- **手动设置**：每行可直接输入命令名和绝对路径，也可用「选择文件」打开系统文件选择器。
  「添加环境项」可加入任意自定义命令，不限于检测候选。
- **保存**：空行忽略。非空项必须是绝对路径、存在且不是目录；命令名只能包含字母、数字与
  `._+-`；命令名必须与文件名相同（Windows 上可省略 `.exe`/`.cmd`/`.bat`/`.com`），
  且不能有重名命令。校验失败会留在设置弹窗、切到「环境」页并显示原因。
- **取消**：草稿只存在界面里，不改已保存的 `Prefs.EnvPaths`。

命令名必须与文件名相同，是因为宿主通过目录优先级让 PATH 查找命中目标文件，而不是重命名或
包装程序；例如选 `C:\Program Files\PowerShell\7\pwsh.exe` 应填命令 `pwsh`，而不是
`powershell`。Windows 自带 Windows PowerShell 可继续作为 `powershell` 单独配置。

## 生效方式

机器人进程启动时，`Supervisor.baseEnv` 在机器人自己的环境变量之后组装 PATH：

1. 按配置顺序取仍存在的环境项，收集可执行文件所在目录并去重；
2. 放在 PATH 最前面；
3. 接上机器人自己的 PATH（或系统 PATH），再去重。

因此机器人里的 shell、`run_shell`、后台命令以及后续启动的子进程都会优先找到这里指定的版本。
Windows 下会移除 PATH/Path 等大小写不同的旧键，只保留一个 `PATH`，避免环境块里两个值谁生效
不确定。命令级 `env` 仍受 `shell-guard` 的 PATH 拒绝规则约束，这个功能不是绕过命令级环境
策略的入口。

环境路径是进程启动时读入的：保存后对新启动的机器人进程生效；已在运行的机器人要重启对应
进程（最简单是重启应用）才会换用新 PATH。若保存后文件被卸载或移动，后续启动会跳过失效项，
不让不存在的目录进入 PATH；再次打开设置保存时会提示路径不可用。

## 代码与测试

| 位置 | 作用 |
|---|---|
| `internal/app/env_paths.go` | `EnvPath`、候选命令检测、`ValidateEnvPaths`、`EnvPathDirs` |
| `internal/ui/settings_env.go` | 「环境」页的检测、编辑、文件选择、增删行 |
| `internal/ui/settings_pane.go` | 左栏增加「环境」，按当前页渲染 |
| `internal/bot/env_paths.go` | PATH 前置、去重、Windows 大小写归一 |
| `internal/app/env_paths_test.go` | 检测顺序、绝对路径、校验拒绝矩阵、失效项跳过 |
| `internal/ui/settings_env_test.go` | 检测填充/不覆盖、手动选择与保存、错误页归位 |
| `internal/bot/env_paths_test.go` | `baseEnv` 的 PATH 优先级、唯一 PATH、未配置时不变 |

```powershell
cd ada_chat
go test ./internal/app ./internal/bot ./internal/ui -run "EnvPath|SettingsEnv|BaseEnv" -count=1
```
