# ADR 0023:内置 git 客户端采用 go-git(v5.19.4)

> 状态:**提案(待评审)**。日期:2026-12-07。复议日期:**2027-06-30**。
> 关联设计:[git-client.md](../git-client.md)。
>
> 本 ADR 只解决一个决策:**引入 `github.com/go-git/go-git/v5` 作为 ada 内置
> git 能力的实现**。它不是「新增第五类不是插件的东西」;git 能力仍按
> seam/provider/policy 三段式落地。

## 背景

`git_status` / `git_diff` / `git_log` 目前由
`plugins/tool/git-helper/plugin.ts` 通过 `ada:shell` 调系统 `git` 完成。
目标机器没有 git(桌面端、最小容器、被策略限制的 Windows)时,这些工具
直接不可用;对应的宿主测试在 `exec.LookPath("git")` 失败时 Skip,CI
也发现不了。

产品需要一个**进程内、纯 Go、可做策略**的 git 实现,至少覆盖本地读
(`status/diff/log/show/branches`),并为后续本地写与远端操作留出同一
契约。候选方案见下。

## 决策

1. 引入 **`github.com/go-git/go-git/v5` v5.19.4** 作为
   `plugins/provider/git-gogit` 的实现;最低版本不低于 **v5.19.2**
   (修复 CVE-2026-71556 / GO-2026-6213:worktree 操作跟随 symlink 越界)。
2. 新增 `seam/git` 契约(类型/错误/事件/Chain)与 `policy/git-guard`
   装饰器;provider 只做「一次 git 操作」,不做 caps/审批。
3. `git-helper` 从 TS 改为 Go 工具插件,P0 只暴露只读工具;
   工具名与 `dir/path/stat/limit` 参数保持兼容。
4. 明确能力矩阵:三方合并、linked worktree、SHA-256、index v3/v4、
   partial clone、LFS、rebase/cherry-pick/stash/apply 等不支持;
   返回 `EUNSUPPORTED` 并给出下一步。
5. 系统 git 只作为**显式可选**的 `git-exec` provider(P2);
   不做「有 git 就 exec、没 git 就报错」的隐式回退。
6. 不使用 v6 beta;不引入 cgo;不使用 `sha256` build tag。

## 替代方案

1. **继续 shell 调系统 git(现状)**
   - 优点:行为最接近 git,零新依赖。
   - 缺点:没有 git 就不可用;无法做仓库读/写/网络三种语义的授权;
     测试会 Skip。
   - 结论:保留为 `git-exec` 备选,不做默认。

2. **随包带一个 git 二进制**
   - 优点:全功能。
   - 缺点:体积、许可、三平台构建、升级与漏洞面翻倍;仍有 PATH/杀软/
     企业策略问题;与「单二进制、纯 Go」方向冲突。
   - 结论:拒绝。

3. **go-git v6 beta(含 `x/plumbing/worktree`)**
   - 优点:有 linked worktree、repack;未来可能补三方合并。
   - 缺点:beta;API 与 v5 不兼容;worktree 包 experimental,只完整支持
     `add`(lock/move/prune 未完整);merge 仍只 fast-forward,不能解决
     团队合并。
   - 已验证:v6 `xworktree.Add` 能创建 linked worktree;v5 `PlainOpen`
     虽返回成功,但 `Head()`/`Log()` 报 `reference not found`,`Status()`
     误报,不能「v6 创建 + v5 操作」混用。
   - 结论:观察,2027-06-30 复议;不用于当前生产。若产品确认 worktree 是
     P0 必须,先修订本 ADR 整体切 v6,不在 v5 上打补丁。

4. **libgit2 / go-libgit2**
   - 优点:接近 git 的行为。
   - 缺点:cgo;跨平台构建与发布复杂;破坏 `CGO_ENABLED=0` 门禁。
   - 结论:拒绝。

5. **自己实现 loose object/index/pack/协议**
   - 优点:零第三方依赖。
   - 缺点:工作量与风险极高(delta、pack、index、协议、CVE);
     不是本阶段该做的事。
   - 结论:拒绝。

## 影响面

### 依赖与体积

- `go-git/v5 v5.19.4` 为 Apache-2.0;`go 1.26.0`(本仓库 Go 1.27,满足)。
- 在 windows/amd64、Go 1.27.1、`-trimpath -ldflags="-s -w"` 下实测:
  空 main 1,650,688 B;仅 import go-git 6,370,816 B;**增量约 4.72 MiB
  (未压缩)**。发布包压缩后通常 +2 MiB 左右。
- 传递依赖增加 `go-billy/v5`、`go-crypto`、`sergi/go-diff`、
  `emirpasic/gods`、`golang.org/x/crypto`/`net`/`text` 等;许可以
  Apache-2.0/BSD/MIT 为主,发布时更新
  [third-party-licenses.md](../third-party-licenses.md)。
- `pmezard/go-difflib` 已在 go-git 的模块图中;自建 worktree diff 会把它
  从 indirect 变成 direct,不新增一个全新的顶层依赖。

### 行为与能力

- 本地读(P0)与本地写(P1)不依赖系统 git;HTTP(S)/SSH 远端(P2)纯 Go。
- 不支持项(三方合并、worktree、SHA-256、index v3/v4、partial clone、
  LFS、rebase/cherry-pick/stash 等)会显式失败,不会悄悄调用系统 git。
  linked worktree 在 v5 无 API;v6 的 `x/plumbing/worktree` 仍 experimental,
  且只完整支持 `add`,本 ADR 不采用(见替代方案 3)。
- 输出是语义兼容,不保证与 `git` 逐字节一致(short hash、rename、hunk、
  CRLF 处理可能不同)。
- 没有 reflog、不跑 hooks;写操作会写 `refs/ada/undo/*` 作为 ada 自己的
  安全网。
- `file://`/本地路径 clone 在 go-git 里仍会调用外部 git,默认拒绝。

### 安全

- go-git 不执行 hooks、`core.sshCommand`、credential helper,
  减少「恶意仓库执行代码」的面。
- 但 worktree symlink 曾是 CVE;必须锁 ≥5.19.2,并在 CI 跑
  `govulncheck`,同时保留越界 symlink 回归测试。
- 网络默认关闭;URL scheme/host 由 `git-guard` 控制;凭据只从
  `seam/secrets` 取,不写日志/事件/工具结果。
- caps 新增 `git.read` / `git.write` / `git.net`;provider 不查 caps,
  guard 必须在外层。

### 预算

- `seam/git` 目标 ≤400 行;`provider/git-gogit` 目标 ≤800 行;
  `policy/git-guard` ≤800 行;`tool/git-helper` ≤800 行。
- 若 P2 远端让 provider 超过 800 行,必须**另写预算例外 ADR**或拆分;
  本 ADR 不预先授予预算例外。

### 工程

- 新增无 git CI job;新测试不得 Skip。
- 新增 builtins、preset、`ada inspect --chain` 快照。
- 二进制变大,发布包说明需更新。

## 回滚

1. 从 preset/builtins 移除 `seam-git`、`git-gogit`、`git-guard`;
   工具从提交历史恢复旧的 TS `git-helper`(或改用 `git-exec`),`seam/git`
   可以保留。
2. 删除 `plugins/provider/git-gogit`、`plugins/policy/git-guard`、
   `plugins/seam/git` 与 `platform/caps` 的 `git.*` 解析;
   `go mod tidy` 移除 go-git 与新增依赖。
3. 该改动不影响 kernel/seam 的其它契约;旧 preset 最多多一条
   「可选依赖未提供」警告。

## 复议

2027-06-30 前复查:

1. go-git v6 是否 GA;worktree 是否稳定;三方合并是否落地;
2. v5.19.x 是否出现新的安全公告,当前锁定的补丁级别是否仍安全;
3. 无 git 环境的真实使用数据(哪些 op 最常失败、哪些仓库格式被拒绝);
4. 二进制体积是否仍可接受;是否需要 build tag 裁剪写/远端;
5. 是否出现第二个消费者(`ada_chat` 团队编排),需要把引擎抽成
   `ada_git` 独立模块;
6. 性能基线(10k 文件 status、1 MiB diff)是否退化。
