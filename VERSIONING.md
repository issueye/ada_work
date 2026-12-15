# 版本规则

本文定义整个 Ada 桌面发行物（`ada_go`、`ada_chat` 与同包运行时）的版本号规则。
插件自身的 `plugin.json.version` 是另一条线，只按插件自己的行为变化升级。

## 1. 版本形态

只允许两种产品版本：

| 形态 | 示例 | 用途 |
|---|---|---|
| `MAJOR.MINOR.PATCH` | `0.2.3` | 正式发布版 |
| `MAJOR.MINOR.PATCH-dev.N` | `0.2.3-dev.1` | 基于当前稳定基线的第 N 个开发快照 |

- `MAJOR` / `MINOR` / `PATCH` 是非负整数，不做补零（`0.2.3`，不是 `00.02.03`）。
- `N` 是从 `1` 开始的正整数，不做补零（`-dev.1`，不是 `-dev.01`）。
- `-dev.N` 是**开发构建序号**：同一个基线 `0.2.3` 下从 `-dev.1` 开始，每交付一个新构建
  N 加一。它表示“0.2.3 之后的第 N 个开发快照”，不是声明它比 `0.2.3` 更“新”的
  SemVer 优先级——`0.2.3` 已经发布后，不要把 `0.2.3-dev.1` 当成它的升级版。
- 不要使用 `v0.2.3`（`v` 只用于 git tag）、`0.2.3-dev`（缺 N）、`-dev.0`、`latest`、
  分支名、提交哈希或 `+build` 之类的其他后缀。
- 没有 `VERSION` 时，源码直接 `go build` 的 `dev` 和打包脚本的 `dev-<commit>` 只作
  本地调试标记，不能对外发布，也不参与 `-dev.N` 编号。

## 2. 单一来源

- 仓库根的 `VERSION` 保存当前**稳定基线** `X.Y.Z`，不带 `v`、不带 `-dev.N`。
  当前值是 `0.2.3`。
- 打包时 `ada_go/scripts/package.ps1`（和构建脚本）把同一个版本字符串注入到
  `ada.exe` / `ada_chat.exe`；包名与目录名固定为
  `ada-<version>-<goos>-<goarch>`。提交短哈希另行注入，不写进版本号。
- 正式版打包不要传 `-Version`，直接使用 `VERSION`：

  ```powershell
  pwsh ada_go/scripts/package.ps1 -IncludeChat -OutputDir ../dist
  ```

- 开发快照不改 `VERSION`，用 `-Version` 临时指定；`VERSION` 继续作为基线：

  ```powershell
  $base = (Get-Content .\VERSION -Raw).Trim()
  pwsh ada_go/scripts/package.ps1 -Version "$base-dev.1" -IncludeChat -OutputDir ../dist
  ```

  下一个开发构建把 `-dev.1` 改成 `-dev.2`；不要为每个 dev 构建改 `VERSION`，
  也不要把 `-dev.N` 写进 `VERSION`。

## 3. 什么时候改数字

一个开发快照交付给测试或用户后就是不可变的：**只要代码重新打包，就递增 `-dev.N`；
不要复用一个已经出现过的版本字符串**。版本相同但文件不同会让安装、回滚和日志核对全部失效。

开发快照验证通过并准备转为正式版时，再改 `VERSION`。正式版必须严格大于上一个稳定版：

| 变化 | 1.0 之前（当前） | 1.0 及以后 |
|---|---|---|
| 不兼容变更 | 升 MINOR，重置 PATCH 为 0（如 0.2.3 → 0.3.0） | 升 MAJOR |
| 向后兼容的新能力 | 升 MINOR（0.2.3 → 0.3.0） | 升 MINOR |
| 只修 bug，无兼容性变化 | 升 PATCH（0.2.3 → 0.2.4） | 升 PATCH |

- `0.2.3-dev.1` **不能**去掉后缀直接发布成 `0.2.3`——0.2.3 已经释放，不能重发。
  根据这一批实际最高级别的变化选下一个稳定号，例如只有修复时 `0.2.4`、含新能力时
  `0.3.0`。
- 文档、注释或纯内部整理不单独占版本号；跟下一批发布一起走。
- 不按“每个提交”或个人喜好随意换版本线；一个正式版发布后，下一条开发线从
  `-dev.1` 重新计数。

## 4. 一次发布的标准顺序

1. 改动、测试通过；CHANGELOG 先写在 `## 未发布` 下。
2. 需要给测试/用户快照时用 `-Version "<VERSION>-dev.N"` 打包；包里的 `ada version`
   与桌面设置页显示同一个版本。
3. 准备正式发布：按上表把 `VERSION` 改成新的稳定号，把 CHANGELOG 的 `未发布`
   改成 `## v<version> — YYYY-MM-DD`，提交。
4. 打 tag `v<version>`（例如 `v0.3.0`），再不带 `-Version` 打包：
   `pwsh ada_go/scripts/package.ps1 -IncludeChat -OutputDir ../dist`。
5. 核对 `ada version` 的版本/提交、`package.json`、zip 名与 tag 一致后交付。

开发快照不强制打 tag；如果打，只能是 `v<version>-dev.N`，不能覆盖已经打过的正式 tag。

## 5. 当前示例

当前稳定基线是 `0.2.3`。后续不同批次的开发快照依次是 `0.2.3-dev.1`、
`0.2.3-dev.2`……；它们通过验收后，如果这批包含新能力，下一个正式版是 `0.3.0`，
如果只是修复则是 `0.2.4`，不会把 `0.2.3-dev.N` 直接当作正式版发布。
