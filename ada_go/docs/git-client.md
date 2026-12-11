# ada 内置 git 客户端设计(seam/git + go-git)

> 状态:**设计提案(2026-12-07),未实现**。先评审本文与
> [ADR 0023](adr/0023-git-client-gogit.md),再按 §16 的切片落地。
>
> 一句话:**用 go-git 在进程内实现 ada 自己的 git 能力**,让 `git_status` /
> `git_diff` / `git_log` 等工具在没有系统 `git` 的机器上仍然可用;做不到的操作
> 明确返回 `EUNSUPPORTED`,不静默降级、不偷偷调用 `git`。

## 1. 决策摘要

| 问题 | 决定 |
|---|---|
| 用什么实现 | `github.com/go-git/go-git/v5` **v5.19.4**(纯 Go,Apache-2.0) |
| 放在哪一层 | `plugins/seam/git`(契约)+ `plugins/provider/git-gogit`(实现)+ `plugins/policy/git-guard`(门禁) |
| 工具怎么改 | `plugins/tool/git-helper` 从 TS 改为 **Go 工具插件**,经 `seam/git` 调实现 |
| 脚本怎么用 | P1 增加 `ada:git` 注入模块;P0 不碰 `ada_jsrt` |
| 没有 git 时 | 本地读操作(P0)、本地写操作(P1)可用;远端 HTTP(S)/SSH 可用 |
| 不支持的 | 三方合并、linked worktree(v5;v6 仅有 experimental `x/plumbing/worktree`,见 §6.4)、SHA-256、index v3/v4、partial clone、LFS、rebase/cherry-pick/stash 等 |
| 失败姿态 | 返回 `EUNSUPPORTED` + 可执行的下一步;不做「有 git 就 exec、没 git 就报错」的隐式回退 |
| 系统 git 还要不要 | 可选 `git-exec` provider(P2)做对等/兜底,由 preset 显式选择;不是默认路径 |

## 2. 现状与问题

### 2.1 现在怎么用 git

`git-helper` 是一个 TypeScript 插件,实际执行靠宿主注入的 `ada:shell`:

```ts
// plugins/tool/git-helper/plugin.ts
return run("git", ["status", "--porcelain=v1", "--branch"], dir)
```

也就是说:

1. 工具本身不实现 git,只拼 argv;
2. 真正的 git 由 `shell-local` 拉起系统 `git` 进程;
3. 没有 `git` 时,工具直接失败;`platform/bridge/tool_git_host_test.go`
   在 `exec.LookPath("git")` 失败时 **Skip**,CI 不会暴露这个缺口;
4. 命令白名单、工作区、审批都落在 shell 策略上,**没有 git 语义的授权**
   (仓库读、仓库写、远端网络是三种不同风险);
5. 桌面端打包后不保证目标机器有 `git`;Windows 上还可能是
   「应用商店占位 alias」、PATH 不完整或企业策略禁用。

### 2.2 目标场景

| 场景 | 期望 |
|---|---|
| 用户机器没有 git | `git_status` / `git_diff` / `git_log` 仍可用 |
| 只有 HTTP(S)/SSH 网络,没有 git | 后续 `git_clone` / `git_fetch` 可用 |
| 仓库在 workspace 内 | 不需要 `/host` 权限 |
| 仓库在 workspace 外 | 只有显式 `allowHost` 才可用,且走同一套策略 |
| 团队/编排需要隔离工作区 | 明确知道 go-git 的能力边界,不假装支持 worktree |
| 仓库格式 go-git 读不了 | 立即得到 `EUNSUPPORTED` 和下一步,而不是 exit 128 |

### 2.3 不是「把 git 命令换成 go-git 函数」这么简单

`git status/diff/log` 看起来只有三个命令,但背后涉及:

- 仓库格式(index 版本、SHA-1/256、bare、linked worktree、partial clone);
- 工作区语义(.gitignore、CRLF、.gitattributes、symlink、submodule);
- diff 的基准(worktree vs index vs HEAD vs commit-to-commit);
- 并发写(index 没有锁时两个进程会互相覆盖);
- 网络凭据(HTTPS token / SSH key)与 SSRF;
- 安全(恶意仓库的 symlink、hook、config、超大文件)。

本设计把这些逐项写清楚,而不是只列一个 `git.Status()` 调用。

## 3. 目标与非目标

### 3.1 目标

| # | 目标 | 可检验判据 |
|---|---|---|
| G1 | P0 本地读操作不依赖系统 git | 在 `PATH` 为空的环境跑 `git_status/diff/log` 全绿 |
| G2 | P1 本地写操作不依赖系统 git | `add/commit/reset/clean/checkout/branch/merge(FF)` 在无 git 环境全绿 |
| G3 | 不通过 `os/exec` 调 git | `grep -rn 'exec.Command.*git\|LookPath("git")' plugins/provider/git-gogit` 无输出 |
| G4 | 能力边界显式 | 每个不支持项有 `EUNSUPPORTED` 与错误说明;`Capabilities()` 可查询 |
| G5 | 工具契约稳定 | 现有 `git_status/diff/log` 的名字、`dir/path/stat/limit` 参数不变 |
| G6 | 跨平台纯 Go | `CGO_ENABLED=0 GOOS=linux/darwin/windows go build` 通过 |
| G7 | 安全可审计 | 路径、网络、写操作均有独立策略;事件可被 `audit-log` 记录 |
| G8 | 可替换 | 同一 seam 可换 `git-exec` / 未来的 v6 实现,工具不改 |

### 3.2 非目标(明确不做)

1. **不做完整 git CLI 兼容**。输出是「语义等价、人类/模型可读」,不保证与
   `git` 逐字节一致(short hash 长度、rename 展示、hunk 切分都可能不同)。
2. **不实现 hooks**。go-git 不执行 `.git/hooks/*`;这是安全优势,也是行为差异。
3. **不实现三方合并**。v5 的 merge 只支持 fast-forward;非快进合并返回
   `EUNSUPPORTED`(或由 P2 的 `git-exec` 承担)。
4. **P0/P1 不支持 linked worktree**(`git worktree add`)。v5 没有
   `x/plumbing/worktree`;v6 有,但仍是 beta + experimental,且只完整支持
   `add`,详见 §6.4。不在 v5 上做「能打开就假装支持」的补丁。
5. **不支持 SHA-256 仓库**(v5 默认构建只支持 SHA-1;需要 `sha256` build tag,
   且 fetch/pull/push 不支持)。
6. **不支持 index v3/v4**。只读 v2;v3/v4 仓库返回 `EUNSUPPORTED`。
7. **不支持 partial clone / promisor / LFS / dumb HTTP / pack protocol v2**。
8. **不支持 rebase / cherry-pick / revert / stash / apply / format-patch**。
9. **不做 GPG 签名**。v5 可用 openpgp key 签 commit,但没有 `gpg` 进程;
   P0/P1 不暴露签名参数。
10. **不替代用户的 git**。不写全局配置、不装 hook、不改 `.git/config` 的
    remote/credential 配置(除非显式 clone)。
11. **不在 P0 做 `ada_chat` 团队编排的 worktree 合并**;见 §14。

## 4. 归属判定(按 AGENTS §3)

| 问题 | 判定 | 位置 |
|---|---|---|
| 它定义「git 仓库操作」的接口吗? | 是 → seam(只有类型/错误/事件/Chain) | `plugins/seam/git` |
| 它实现一个 git 后端吗? | 是 → provider | `plugins/provider/git-gogit` |
| 它确定性拒绝一次 git 调用吗? | 是 → policy(装饰器) | `plugins/policy/git-guard` |
| 它给模型提供工具吗? | 是 → tool | `plugins/tool/git-helper`(Go) |
| 脚本插件要调 git 吗? | 是 → 注入模块 | `platform/bridge` 的 `ada:git`(P1) |
| 能力位怎么表达? | `platform/caps` 增加 `git.read/write/net` | `platform/caps` + `docs/caps.md` |

**为什么不是 `platform/gitx`**:git 是可选能力,不是所有产品都要装;放进
`platform/` 会让所有宿主背 go-git 依赖,也绕开「能力 = 插件」的准入测试。

**为什么不是 `core/git`**:core 是 agent 循环;git 是宿主能力。放 core 会让
tools 反过来依赖 core。

**为什么不是继续用 `shell`**:shell 只懂「程序 + argv」,无法表达
「仓库读 / 仓库写 / 远端网络」,也无法在 provider 层做仓库格式与路径检查。
继续用 shell 只能继续依赖系统 git。

## 5. 方案对比

| 方案 | 优点 | 缺点 | 结论 |
|---|---|---|---|
| 继续 shell git(现状) | 行为最接近 git | 没 git 就不可用;无法做 git 语义授权;测试会 Skip | 保留为 `git-exec` 备选,不做默认 |
| 随包带一个 git 二进制 | 全功能 | 体积、许可、平台矩阵、升级/漏洞面都翻倍;仍有 PATH/杀软问题 | 拒绝 |
| **go-git v5.19.4** | 纯 Go、无 cgo、API 覆盖本地读/写与 HTTP(S)/SSH;可做进程内策略 | 有明确能力缺口;性能/格式边界要自己兜 | **采用** |
| go-git v6 beta | 有 linked worktree、repack 等 | beta;merge 仍只 FF;API 与 v5 不兼容;worktree 包 experimental | 观察,不用于生产;见 §17 |
| libgit2 / go-libgit2 | 接近 git | cgo,跨平台构建与发布复杂,与「纯 Go 单二进制」冲突 | 拒绝 |
| 自己实现 loose object + index + pack | 无依赖 | 工作量与风险极高(delta、pack、index、协议) | 拒绝 |
| 只实现只读 `status/log/diff` 的最小解析器 | 体积小 | 不能提交/克隆;仍要处理 index/pack;维护成本不低 | 拒绝 |

## 6. 依赖决策

### 6.1 版本与许可

| 项 | 值 |
|---|---|
| 模块 | `github.com/go-git/go-git/v5` |
| 版本 | **v5.19.4**(最低不低于 v5.19.2) |
| 许可 | Apache-2.0 |
| Go 要求 | `go 1.26.0`(本仓库 Go 1.27,满足) |
| 传输 | HTTP(S)/SSH/`git://` 纯 Go;`file://` 会调用外部 `git`(见 §9.5) |
| 构建 | 默认无 cgo;不使用 `sha256` build tag |
| 漏洞底线 | v5.19.2 修复 **CVE-2026-71556 / GO-2026-6213**(worktree 跟随 symlink);锁定 ≥5.19.2,实际用 5.19.4,并在 CI 跑 `govulncheck` |

### 6.2 体积与传递依赖

在 windows/amd64、Go 1.27.1、`-trimpath -ldflags="-s -w"` 下实测:

| 程序 | 大小 |
|---|---|
| 空 main(仅 fmt) | 1,650,688 B |
| 仅 import go-git 并引用一个符号 | 6,370,816 B |
| **增量** | **约 +4.72 MiB(未压缩)** |

发布包压缩后通常增加 2 MiB 左右。这个代价换「无 git 环境可用」是值得的,但
必须在 ADR 里记录;如果最终只想要读能力,可用 build tag 把写/远端裁掉(见 §17)。

主要传递依赖:`go-billy/v5`、`go-crypto`、`sergi/go-diff`、`emirpasic/gods`、
`golang.org/x/crypto` / `x/net` / `x/sys` / `x/text`、`pjbgf/sha1cd` 等。
许可以 Apache-2.0 / BSD / MIT 为主,发布时更新
[third-party-licenses.md](third-party-licenses.md)。

### 6.3 为什么不用 v6

v6 beta 已经能用 `x/plumbing/worktree` 创建 linked worktree,但:

- 仍是 beta(`v6.0.0-beta.2`),API 会变;
- merge 仍只支持 fast-forward,不能解决团队三方合并;
- 迁移成本与 v5 不兼容(v6 的 `Open`/storage 形态不同);
- v5.19.4 已经包含 symlink 修复,生产风险更低。

**结论**:P0/P1 用 v5.19.4;把 v6 作为 2027 年复议项(见 ADR)。

### 6.4 linked worktree 的版本事实(为什么 P0/P1 不用)

go-git 官方教程 [Working with Linked Worktrees](https://go-git.github.io/docs/tutorials/worktrees/)
确实提供了创建/打开 linked worktree 的能力,但要看清楚它属于哪个版本:

| 事实 | v5.19.4 | v6.0.0-beta.2 |
|---|---|---|
| `x/plumbing/worktree` 包 | **不存在**(没有 `x/` 目录) | 存在 |
| `COMPATIBILITY.md` 的 `git-worktree` | ❌ | ⚠️(仅 `add` 完整支持) |
| 创建 linked worktree | 无 API | `xworktree.New(store)` + `Add(osfs.New(path), name, WithCommit(...))` |
| 打开 linked worktree | `PlainOpen` 可能成功,但 `Head()`/`Log()` 不可靠 | `PlainOpen` + `Head()`/`Status()` 正常 |
| lock / move / prune / remove | ❌ | 文档只承诺 `add`;其余未完整实现 |
| 稳定性 | 稳定版 | beta;`x/` 明确标注 experimental,API 可能变 |

本机用 v6 创建 linked worktree、再用 v5 打开做了最小验证:

- v6 `xworktree.Add` 成功,linked 目录有 `.git` 文件与工作区文件;
- v6 `PlainOpen(linked)` 的 `Head()` / `Status()` 正常;
- v5 `PlainOpen(linked)` 返回成功,但 `Head()` 报 `reference not found`,
  `Log()` 同样失败,`Status()` 把已检出的 `a.txt` 报成 `A a.txt`。

所以「用 v6 创建 worktree、用 v5 操作」的混合方案**不可行**;v5 的
「能打开」只是误报,不能当作支持。要 linked worktree,只能整体采用 v6,
并接受 beta + experimental API + 仍无三方合并。

**本设计的选择**:P0/P1 不采用 v6,也不做 worktree;团队 `worktree` 模式
在 go-git 路径上不支持,需要系统 git 或退化为 `copy` 模式。若产品确认
worktree 是 P0 必须,应先修订 ADR 0023,把 provider 整体切到 v6 并重新
评估 beta 风险,而不是在 v5 上打补丁。

切 v6 的代价与收益:

| 项 | 说明 |
|---|---|
| 收益 | linked worktree 的 `add`/open;repack;`pack-*.rev`;更接近 git 的 HTTP/重定向处理 |
| 代价 | provider 按 v6 的 `Open(storage, worktree)`/API 重写;beta + `x/` experimental;仍无三方合并、index v4、SHA-256、LFS、reflog |
| 隔离 | seam 与工具契约不变,迁移面只在 `provider/git-gogit`;但 v5/v6 不能在同一 provider 内混用 |
| 建议 | 先在独立分支做 S11 评估,确认 worktree 的 add/open/commit/remove 与并发行为,再决定是否整体切换 |

如果 S11 结论是「必须切 v6」,worktree 的落法也要先定清楚:

- 打开仓库用 v6 的 `PlainOpen`(普通仓库)或
  `filesystem.NewStorageWithOptions` + `git.Open(store, worktreeFS)`(linked worktree);
- `worktree add` 用 `xworktree.New(store)` +
  `Add(osfs.New(hostPath), name, WithCommit(hash))`;
- `list` / `remove` 走 `xworktree` 的 `List`/`Remove`;`lock`/`move`/`prune`
  v6 未完整支持,ada 侧不提供,或自己实现并单独评审;
- 路径仍必须经 workspace 根内校验;worktree 名只允许 `[a-zA-Z0-9-]+`;
  失败要清理 admin 目录与半成品工作区;
- 即使有 worktree,三方合并仍要单独解决(go-git v6 仍只 FF),
  不能把 worktree 当成团队合并的完整答案。

## 7. 架构

```text
                 模型 / 脚本
                      │
        ┌─────────────┴──────────────┐
        │                            │
  git-helper (Go tool)         ada:git (P1, 注入模块)
        │                            │
        └─────────────┬──────────────┘
                      ▼
              seam/git (Chain)
                      │  Decorate(priority)
                      ▼
              policy/git-guard
        caps / 路径 / 网络 / destructive
                      │
                      ▼
            provider/git-gogit
          │            │             │
          ▼            ▼             ▼
       go-git      workspace       secrets
     (v5.19.4)    (ResolveHost)   (token/key)
          │
          ▼
       .git / worktree
```

依赖方向(与其它 seam 一致):

```text
seam/git              ✗→ provider/policy/tool
provider/git-gogit    ✓→ seam/git + seam/workspace + seam/secrets + kernel
policy/git-guard      ✓→ seam/git + platform/caps
tool/git-helper       ✓→ seam/git + seam/tools
platform/bridge       ✓→ seam/git(只给 ada:git)
```

provider **不得 import 另一个 provider**(`git-exec` 若要复用,走 seam 或独立实现),
policy 不得直接 `os/exec`/`net/http`。

## 8. 契约(草案)

> 目标:seam 包 ≤400 行(AGENTS §5.3);实现前按
> [seam-api.md](seam-api.md) 的流程补契约测试。

### 8.1 基础类型

```go
package git

type Path string   // 虚拟路径:/workspace/...、/host/...(与 fs/shell 同一路径空间)
type Ref string    // HEAD、main、refs/heads/main、tag、40/64 hex
type Hash string   // 16 进制对象名;P0 只接受 40 位 SHA-1
type Op string

const (
    OpRead    Op = "read"    // status/diff/log/show/branches/capabilities
    OpWrite   Op = "write"   // add/commit/reset/clean/checkout/branch/merge
    OpNetwork Op = "network" // clone/fetch/pull/push
)
```

### 8.2 结果类型

```go
type Capabilities struct {
    LocalRead   bool `json:"localRead"`
    LocalWrite  bool `json:"localWrite"`
    Network     bool `json:"network"`
    MergeFF     bool `json:"mergeFF"`
    Merge3Way   bool `json:"merge3Way"`   // P0/P1 恒 false
    Worktree    bool `json:"worktree"`    // P0/P1 恒 false
    LFS         bool `json:"lfs"`
    SHA256      bool `json:"sha256"`
    IndexMax    int  `json:"indexMax"`    // 2
    Bare        bool `json:"bare"`
    PartialClone bool `json:"partialClone"`
    Shallow     bool `json:"shallow"`
    CRLF        bool `json:"crlf"`        // 检测到 autocrlf/eol 属性;写操作可能拒绝
}

type FileStatus struct {
    Path     string `json:"path"`
    OrigPath string `json:"origPath,omitempty"`
    Index    string `json:"index"`    // ' ', 'M', 'A', 'D', 'R', '?', '!'
    Worktree string `json:"worktree"`
}

type Status struct {
    Branch    string       `json:"branch"`
    Upstream  string       `json:"upstream,omitempty"`
    Detached  bool         `json:"detached"`
    Unborn    bool         `json:"unborn"`
    Clean     bool         `json:"clean"`
    Ahead     int          `json:"ahead"`
    Behind    int          `json:"behind"`
    Entries   []FileStatus `json:"entries"`
    Truncated bool         `json:"truncated,omitempty"`
}

type Stat struct {
    Path    string `json:"path"`
    Added   int    `json:"added"`
    Deleted int    `json:"deleted"`
    Binary  bool   `json:"binary,omitempty"`
}

type Diff struct {
    Text      string `json:"text"`
    Stats     []Stat `json:"stats"`
    Truncated bool   `json:"truncated"`
}

type Commit struct {
    Hash    Hash     `json:"hash"`
    Short   string   `json:"short"`
    Parents []Hash   `json:"parents"`
    Author  string   `json:"author"`
    Email   string   `json:"email"`
    When    string   `json:"when"` // RFC3339
    Subject string   `json:"subject"`
    Body    string   `json:"body,omitempty"`
}

type Branch struct {
    Name    string `json:"name"`
    Hash    Hash   `json:"hash"`
    Current bool   `json:"current"`
    Remote  bool   `json:"remote,omitempty"`
}
```

### 8.3 请求类型(只列关键字段)

```go
type OpenRequest struct {
    Dir          Path `json:"dir"`
    DetectDotGit bool `json:"detectDotGit"` // 默认 true;发现结果必须仍在授权根内
}

type StatusRequest struct {
    Dir      Path   `json:"dir"`
    Pathspec string `json:"path,omitempty"` // 只过滤结果,不改变扫描范围
}

type DiffRequest struct {
    Dir       Path   `json:"dir"`
    Base      string `json:"base,omitempty"`   // "HEAD~1"、"main..HEAD";空 = worktree vs index
    Cached    bool   `json:"cached,omitempty"` // index vs HEAD
    Pathspec  string `json:"path,omitempty"`
    StatOnly  bool   `json:"stat,omitempty"`
    Context   int    `json:"context,omitempty"` // 默认 3
}

type LogRequest struct {
    Dir      Path   `json:"dir"`
    Rev      string `json:"rev,omitempty"`  // 默认 HEAD
    Pathspec string `json:"path,omitempty"`
    Limit    int    `json:"limit,omitempty"` // 默认 10,上限 200
    Since    string `json:"since,omitempty"`
    Until    string `json:"until,omitempty"`
}
```

写操作与远端请求(P1/P2)同理,每个 op 一个 request/result;不把 argv
透传给 provider。完整定义在实现时补,但字段语义先定:

| 请求 | 关键字段 | 语义 |
|---|---|---|
| `AddRequest` | `All`, `Path`, `Glob` | 对齐 `git add -A` / path / glob |
| `CommitRequest` | `Message`, `Author`, `Email`, `AllowEmpty` | 作者缺省读 repo config,再退 provider config |
| `ResetRequest` | `Rev`, `Mode`(soft/mixed/hard), `Paths` | hard 前写 `refs/ada/undo/*` |
| `CleanRequest` | `Dirs`, `Force` | 只清 untracked;不承诺 `-x` |
| `CheckoutRequest` | `Rev`, `Create`, `Force` | 分支/提交;非干净工作区默认拒绝 |
| `MergeRequest` | `Rev` | 只接受 FF;非 FF 返回 `EUNSUPPORTED` |
| `CloneRequest` | `URL`, `Dir`, `Depth`, `SingleBranch`, `Ref`, `Submodules` | 默认不递归 submodule |
| `FetchRequest`/`PullRequest`/`PushRequest` | `Remote`, `Refspec`, `Force` | Force 走 guard |
| `RemotesRequest` | `Dir` | 只读本地 remote 配置 |

### 8.4 服务接口

```go
// 下面是目标形态。P0 只定义/实现 Capabilities + Status/Diff/Log/Show/Branches;
// P1 追加写方法;P2 追加远端方法。不要为了「接口完整」先放一堆返回
// EUNSUPPORTED 的空方法——那会让契约测试失去意义。
type Service interface {
    // P0
    Capabilities(ctx context.Context, dir Path) (Capabilities, error)
    Status(ctx context.Context, req StatusRequest) (Status, error)
    Diff(ctx context.Context, req DiffRequest) (Diff, error)
    Log(ctx context.Context, req LogRequest) ([]Commit, error)
    Show(ctx context.Context, dir Path, rev string, pathspec string) (Diff, error)
    Branches(ctx context.Context, dir Path) ([]Branch, error)

    // P1
    Add(ctx context.Context, req AddRequest) error
    Commit(ctx context.Context, req CommitRequest) (Commit, error)
    Reset(ctx context.Context, req ResetRequest) (ResetResult, error)
    Clean(ctx context.Context, req CleanRequest) (CleanResult, error)
    Checkout(ctx context.Context, req CheckoutRequest) error
    Merge(ctx context.Context, req MergeRequest) (MergeResult, error)
    CreateBranch(ctx context.Context, dir Path, name string, at string) (Branch, error)
    DeleteBranch(ctx context.Context, dir Path, name string, force bool) (DeleteResult, error)

    // P2
    Clone(ctx context.Context, req CloneRequest) (RepoInfo, error)
    Fetch(ctx context.Context, req FetchRequest) (FetchResult, error)
    Pull(ctx context.Context, req PullRequest) (PullResult, error)
    Push(ctx context.Context, req PushRequest) (PushResult, error)
    Remotes(ctx context.Context, dir Path) ([]Remote, error)
}
```

P0 只实现前 6 个;P1/P2 再扩接口。这样 seam 的首个版本可以控制在 400 行内,
也不会出现「接口有方法、provider 全返回 EUNSUPPORTED」的假完整。

### 8.5 Chain 与服务名

与 `seam/shell`、`seam/workspace` 相同:

```go
const (
    ServiceName = "git"
    PluginID    = "seam-git"
)

type Chain struct { /* base + decorations */ }
func (c *Chain) Install(base Service) (kernel.Dispose, error)
func (c *Chain) Decorate(fn func(Service) Service, priority int) (kernel.Dispose, error)
func (c *Chain) Get() (Service, error) // 无 provider -> EUNIMPLEMENTED
func (c *Chain) Applied() []int       // inspect --chain
```

同一时刻只能安装一个 base(与 shell/fs 一致);`git-gogit` 与 `git-exec`
由 preset 二选一,不允许同时装。

### 8.6 错误码

| 码 | 含义 | 典型触发 |
|---|---|---|
| `EUNIMPLEMENTED` | seam 在位、无 provider | preset 没装 `git-gogit` |
| `EUNSUPPORTED` | 能力/仓库格式不支持 | 三方合并、worktree、index v4、SHA-256、LFS |
| `ENOTREPO` | 目录不是 git 仓库 | `dir` 指错 |
| `EDENIED` | 策略拒绝 | caps、路径、网络、destructive |
| `EINVALID` | 参数非法 | 空 ref、非法 mode、空 message |
| `ENOENT` | 文件/ref 不存在 | show 不存在的 commit |
| `ECONFLICT` | 工作区不干净/状态冲突 | 非干净 checkout、merge 前有改动 |
| `ETOOLARGE` | 输出/仓库超限 | diff 超过上限且无法截断 |
| `ETIMEOUT` | 超时 | 大仓库 status、网络慢 |
| `EAUTH` | 凭据失败 | token/key 无效 |

`EUNSUPPORTED` 建议先作为 `seam/git` 的本地码(与 `workspace.ENOWORKSPACE`
同法);如果第二个 seam 也需要,再上移到 `seamerr`。错误 `Details` 带
`op`、虚拟 `repo`、`reason`、`next`(下一步建议),不带宿主绝对路径与凭据。

### 8.7 事件

| 事件 | 类型 | payload | 说明 |
|---|---|---|---|
| `git/observe` | emit | `{"op":"status","repo":"/workspace","read":true,"write":false,"network":false,"bytes":1234,"ms":12,"ok":true}` | 由 guard 发;供 `audit-log`/UI;不含路径细节与 secret |
| `git/denied` | emit | `{"op":"push","repo":"/workspace","source":"cap","reason":"..."}` | 可选,只观察;门禁仍是返回值 |

## 9. provider/git-gogit 语义

### 9.1 打开仓库与路径

1. `Dir` 是虚拟路径:
   - `/workspace` → `workspace.ResolveHost(ctx, OpRead/OpWrite/OpExec, p)`;
   - `/host/<abs>` → 只有 `allowHost=true` 时把 `<abs>` 当宿主路径,并做
     `filepath.Abs` + `EvalSymlinks` + 根内校验;
   - 其他绝对路径 / `..` / NUL / 反斜杠 → `EDENIED`。
2. 独立模式(没有 workspace seam):provider 自己配置 `workspace` 根,行为与
   `shell-local` 兼容;托管模式必须与 workspace 根一致,否则 `ECONFLICT`。
3. 用 `git.PlainOpenWithOptions(root, &git.PlainOpenOptions{DetectDotGit: true})`
   打开;`DetectDotGit` 找到的仓库根必须仍在授权根内,否则 `EDENIED`。
4. 仓库根是 bare:只允许 `Log/Show/Diff/Branches/Capabilities`;`Status` 等
   需要工作区的操作返回 `EUNSUPPORTED`。
5. 空仓库(unborn HEAD):`Status` 返回 `Unborn=true`,列出 untracked;
   写操作允许(第一次 commit)。
6. `/host` 与 `/workspace` 的仓库都只向工具返回虚拟 `repo`,不返回宿主路径。

### 9.2 provider 配置

```json
{
  "id": "git-gogit",
  "kind": "go",
  "inject": { "required": ["git"], "optional": ["workspace", "secrets"] },
  "config": {
    "workspace": "",
    "allowHost": false,
    "allowNetwork": false,
    "httpsTokenSecret": "ADA_GIT_TOKEN",
    "sshKeySecret": "ADA_GIT_SSH_KEY",
    "authorName": "",
    "authorEmail": "",
    "timeoutMs": 30000,
    "cloneTimeoutMs": 600000,
    "maxDiffBytes": 1048576,
    "maxFileBytes": 2097152,
    "maxStatusEntries": 20000,
    "maxLogEntries": 200,
    "lockDir": ""
  }
}
```

| 字段 | 默认 | 语义 |
|---|---|---|
| `workspace` | 空 | 独立模式的 `/workspace` 根;托管模式下必须为空或与 workspace 根一致,否则 `ECONFLICT` |
| `allowHost` | false | 允许 `/host/<宿主绝对路径>` 作为仓库目录(完全权限才开) |
| `allowNetwork` | false | 允许网络传输的总开关;具体 host 由 `git-guard` 的 `allowedHosts` 控制,两处都通过才放行 |
| `httpsTokenSecret` | `ADA_GIT_TOKEN` | 从 `seam/secrets` 取 HTTPS token 的名字;空表示不提供 |
| `sshKeySecret` | `ADA_GIT_SSH_KEY` | 从 `seam/secrets` 取 SSH 私钥的名字;空表示不提供 |
| `authorName` / `authorEmail` | 空 | repo config 缺 `user.name/email` 时的兜底;仍为空则 commit 返回 `EINVALID` |
| `timeoutMs` | 30000 | 本地操作预算;阶段之间检查 ctx |
| `cloneTimeoutMs` | 600000 | clone/fetch/pull/push 预算 |
| `maxDiffBytes` | 1 MiB | 总 diff 上限 |
| `maxFileBytes` | 2 MiB | 单文件 diff 上限 |
| `maxStatusEntries` | 20000 | status 条目上限,超出截断 |
| `maxLogEntries` | 200 | log 上限;工具层再收紧到 50 |
| `lockDir` | 空 | 跨进程锁目录;空 = `os.TempDir()/ada-git-locks` |

装配期校验:`workspace` 存在且是目录、`lockDir` 可创建;任一失败 → `EINVALID`,
不半启动。

网络与 `file://` 的归属:**host 允许列表只属于 `git-guard`**,provider 只保留
`allowNetwork` 总开关,避免「同一事实两处配置」。`file://`/本地路径在
`git-gogit` 中**恒拒绝**(它会调用外部 git);`allowFileTransport` 只属于
可选的 `git-exec` provider。

provider 不主动读取全局 `.gitconfig` 的 credential/ssh 配置来执行命令;
repo 的 `user.name/email` 只用于 commit 签名,其中的命令不会被运行。

### 9.3 只读操作

#### status

- `Worktree.Status()` 拿到 `map[string]*FileStatus`;按 path 排序后映射成
  porcelain 风格的 `Index/Worktree` 两列:
  - `??` untracked、` M` worktree modified、`M ` staged、`MM` both、
    `A ` added、` D` deleted、`R ` rename(若 go-git 能给出)等。
- 分支头:`## main...origin/main [ahead 1]`;detached:`## HEAD (no branch)`;
  unborn:`## No commits yet on main`。
- ahead/behind P0 可先不计算(避免遍历全历史),P1 用 merge-base + 双端遍历补;
  没有 upstream 时不输出中括号。
- `Pathspec` 只在结果上过滤(`status` 仍然扫描整个工作区);如果条目数超过
  `maxStatusEntries`,截断并置 `Truncated=true`,不静默。
- 空仓库 / 只有 `.git` 的目录要给出可读结果,而不是 `reference not found`。

#### diff

这是 go-git 最大的坑:**v5 没有导出 `Worktree.Diff()`**。`worktree_status.go`
里的 `diffStagingWithWorktree` 是未导出的。因此:

| 场景 | 实现 |
|---|---|
| `base..HEAD` / `HEAD~1..HEAD` | `fromCommit.Patch(toCommit)` + `plumbing/format/diff.UnifiedEncoder`,go-git 原生支持 |
| 默认(worktree vs index) | 自己按文件生成:index 侧取 `repo.Storer.Index()` 的 blob,worktree 侧读文件,用 `pmezard/go-difflib` 生成 unified diff |
| `cached`(index vs HEAD) | HEAD tree vs index blob,同上 |
| `HEAD`(worktree vs HEAD) | HEAD tree vs worktree,同上 |

自己生成 diff 的规则:

1. 只处理 `Status` 里变化的路径 + pathspec 过滤;
2. 二进制(前 8000 字节含 NUL)输出 `Binary files a/x and b/x differ`;
3. 新文件 `--- /dev/null`、删除 `+++ /dev/null`,加 `diff --git a/x b/x`;
4. 超 `maxFileBytes` 的文件跳过并标记;总输出超 `maxDiffBytes` 截断;
5. hunk 上下文默认 3 行(`context` 可调 0–10);
6. 不做 rename 检测(worktree 侧没有可靠 rename 信息);tree-to-tree 可用
   `object.DiffTreeWithOptions` 的 rename 检测,但输出格式要单独处理;
7. **不应用 `.gitattributes` 的 eol/filter 转换**;见 §9.9。

`--stat` 由同一份 per-file 统计生成;二进制文件 added/deleted 记 0 并标
`Binary=true`。输出不保证与 `git diff` 逐字节一致,但 hunk 头和 `+/-` 行语义一致。

#### log

- `repo.Log(&git.LogOptions{From, Order: LogOrderCommitterTime, Since, Until})`;
  `PathFilter` 实现 `-- <path>`;`Limit` 到达即停(迭代器 `Close`)。
- `--oneline` 格式:`<7位短hash> <subject>`;7 位是固定值,不随仓库规模变化,
  与 git 的自动缩写可能不同(文档写明)。
- merge commit 默认按时间顺序列出;不做 `--graph`。

#### show

- `repo.CommitObject(rev)`;对 tag 先 peel;
- 与第一个 parent 做 patch(`root commit` 对空 tree);merge commit 只展示
  第一 parent 的差异(与 `git show` 默认的 combined diff 不同,文档写明);
- 输出 commit header(author/date/subject)+ diff。

#### branches

- `repo.Branches()` + `repo.References()`;本地/远端分开,当前分支标记;
- 排序按名字,保证确定性。

#### capabilities

打开仓库前先做轻量格式探测,返回 `Capabilities`:

1. `.git` 是文件且指向 `worktrees/` → `Worktree=false`(并让所有操作
   `EUNSUPPORTED`;v5 不能可靠打开,见 §6.4);
2. `.git/config` 的 `extensions.objectformat=sha256` → `SHA256=false`;
3. `.git/index` 头 8 字节:`DIRC` + version;>2 → `IndexMax=2` 并让写/status
   返回 `EUNSUPPORTED`;
4. `remote.*.promisor=true` 或 `objects/pack/*.promisor` → `PartialClone=true`;
5. `.gitattributes` 含 `filter=lfs` → `LFS=false`;
6. bare → `Bare=true`;
7. 否则 `LocalRead/LocalWrite=true`;`Network` 由 provider 配置与 guard 决定。

### 9.4 写操作(P1)

| 操作 | go-git | 语义/限制 |
|---|---|---|
| add | `Worktree.AddWithOptions` | `All` / `Path` / `Glob`;`SkipStatus` 不用;`.gitignore` 由 go-git 处理 |
| commit | `Worktree.Commit` | 作者/committer 从 repo config 读,缺省用 provider `authorName/Email`;空 commit 默认拒绝,`AllowEmpty` 显式开;不跑 hook、不写 reflog |
| reset | `Worktree.Reset` | soft/mixed/hard;hard 前写 `refs/ada/undo/<ts>`;`Paths` 只支持 index 重置 |
| clean | `Worktree.Clean` | 只清 untracked(`Dir` 控制目录);**不支持 `-x` 清 ignored**;`Force` 必须显式 true |
| checkout | `Worktree.Checkout` | 分支/commit/create/force;工作区不干净默认 `ECONFLICT`;force 前写 undo ref |
| merge | `Repository.Merge` | **只 FF**;非 FF → `EUNSUPPORTED`;merge 后必须 `Reset(hard)` 同步工作区(见下) |
| branch | `Repository.CreateBranch` / `DeleteBranch` | 删除前写 undo ref;当前分支禁止删 |

**merge 的坑**:`Repository.Merge` 只把当前分支 ref 指到目标 commit,
**不会更新 index / worktree**(v5 源码只 `SetReference`)。所以 FF 合并后必须:

```go
if err := wt.Reset(&git.ResetOptions{Commit: targetHash, Mode: git.HardReset}); err != nil {
    // 报 EINTERNAL,并提示工作区可能处于「ref 已前进、文件未更新」状态
}
```

合并前要求 `Status().Clean == true`;否则 `ECONFLICT`,不替用户 stash。

**没有 reflog**:v5 不写 reflog,`reset --hard`/`branch -D` 后无法用 `git reflog`
找回。provider 在 destructive 操作前写:

```text
refs/ada/undo/<unix>-<op> -> 操作前 HEAD / 被删分支
```

响应里返回 `undoRef`;P1 可用 `git_reset`/`git_branch` 从该 ref 恢复。
这是 ada 自己的安全网,不冒充 git reflog。

### 9.5 远端操作(P2)

| 操作 | API | 限制 |
|---|---|---|
| clone | `git.PlainCloneContext` | 目标目录必须在授权根内且为空;`file://`/本地路径 **不支持**(走外部 git,见下) |
| fetch | `Remote.FetchContext` | 支持 depth/single-branch/tags;默认不递归 submodule |
| pull | `Worktree.PullContext` | **只 FF**;非 FF 返回 `EUNSUPPORTED` |
| push | `Repository.PushContext` | refspec;force 必须带 `+` 且 guard 放行 |
| remotes | `Repository.Remotes` | 只读本地配置,不联网 |

传输矩阵:

| scheme | 纯 Go? | 处理 |
|---|---|---|
| `https://` | 是 | 允许(需 guard 允许 host) |
| `http://`(smart) | 是 | 默认拒绝;仅当 `allowedSchemes` 显式加入 `http` 才允许(明文传输) |
| `ssh://` | 是 | 允许(需 key/agent + host 允许) |
| `git://` | 是 | 默认拒绝(明文协议),配置显式开才允许 |
| `file://` / 本地路径 | **否**(调用 `git-upload-pack`) | 默认拒绝;`allowFileTransport` 只对 `git-exec` 有意义 |
| dumb HTTP | 否 | 拒绝 |

认证:

- HTTPS:从 `seam/secrets` 按名取 token,构造 `http.BasicAuth`;
  GitHub 用 `x-access-token` 作为用户名;不把 token 拼进 URL;
- SSH:从 `seam/secrets` 取私钥,或使用 ssh-agent;host key 用
  `knownhosts`;默认不做 `InsecureIgnoreHostKey`;
- 凭据不写日志/事件/工具结果;错误信息由 `redact` 处理。

网络策略:

- `allowNetwork` 默认 **false**;`allowedHosts` 默认空(全拒);
- 只允许精确 host 或显式 `*.example.com`;
- HTTP 重定向:安装带 `CheckRedirect` 的 client,跨 host 的跳转拒绝;
  不能只依赖 go-git 默认的「跨源去凭据」(它不校验你的 allowlist);
- 代理:默认不读环境代理;如需代理,显式配置并纳入 allowlist 文档。

### 9.6 并发与锁

go-git **不会创建 `.git/index.lock`**;两个进程同时写 index 会互相覆盖。因此:

1. 进程内:按 canonical repo root 维护 `RWMutex`;读共享、写独占;
2. 跨进程:`lockDir/<sha256(root)>.lock`,用 `O_CREATE|O_EXCL` 获取,
   写入 PID/时间;拿不到按 ctx 重试;超过 stale(默认 10 分钟)且 PID 不存活
   才清理;
3. 写操作前把 `.git/index` 快照到 `lockDir/snapshots/<hash>/`(P1),
   provider 内部失败时可诊断;不把宿主路径回给模型;
4. 外部 git 不遵守这个锁;文档明确「ada 进程之间」的保证,不宣称与 git
   并发安全;
5. clone 对目标目录加锁,避免两个 clone 写同一目录。

### 9.7 上限、超时与取消

| 项 | 默认 | 说明 |
|---|---|---|
| `timeoutMs` | 30s | 本地操作;在文件/commit 之间检查 ctx |
| `cloneTimeoutMs` | 10min | 网络克隆 |
| `maxDiffBytes` | 1 MiB | 超出截断,`Truncated=true` |
| `maxFileBytes` | 2 MiB | 单文件 diff 上限 |
| `maxLogEntries` | 200 | 工具层默认 10、上限 50 |
| `maxStatusEntries` | 20k | 超出截断并标记 |
| `maxOutputBytes` | 1 MiB | 工具返回值硬上限 |

诚实边界:go-git 的本地 `Status/Log/Reset` 大多不接受 `context.Context`,
单次大文件读取/大 pack 解码无法在库内中断。provider 只能在阶段之间检查
`ctx.Err()`,并靠上限把单次工作压小;网络操作使用 `*Context` 变体。
不把「超时」伪装成「已取消」。

### 9.8 不支持检测的顺序

打开仓库前按以下顺序快速判断,避免把 go-git 的底层错误直接抛给模型:

1. `.git` 文件指向 linked worktree → `EUNSUPPORTED`。v5 的 `PlainOpen`
   可能返回成功,但 `Head()`/`Log()` 会失败(实测 `reference not found`),
   `Status()` 也会误报;不要被「能打开」骗到。提示用主工作区、系统 git,
   或整体切到 v6(见 §6.4);
2. SHA-256 → `EUNSUPPORTED`;
3. index version > 2 → `EUNSUPPORTED`(提示 `git update-index --index-version 2`,
   或启用 `git-exec`);
4. partial clone → 只读可尝试;写/远端 `EUNSUPPORTED`;
5. LFS 路径 → 读 status/diff 可显示指针;写这些路径 `EUNSUPPORTED`;
6. bare + 需要工作区 → `EUNSUPPORTED`;
7. 其他错误映射到 `ENOTREPO` / `EINVALID` / `EINTERNAL`。

### 9.9 CRLF 与 `.gitattributes`(Windows 重点)

go-git **解析** `.gitattributes`,但 status/add/checkout 不执行 git 的
clean/smudge 过滤器;也没有看到 `core.autocrlf` 的转换逻辑。后果:

- `core.autocrlf=true` 或 `* text=auto` 的仓库,worktree 是 CRLF、index 是 LF,
  `Status` 可能把文件误报为 modified;
- JSON/HTML 文件尤其常见;
- 写操作可能把 CRLF 原样 hash 进 blob,与 git 的行为不同。

设计:

1. **读操作**:对 `Status` 报告的 modified 条目做二次确认——按
   `core.autocrlf` + `.gitattributes` 的 `text`/`eol` 规则把 worktree 内容
   规范化后与 index blob 比较;相等则从结果里剔除(避免假阳性)。
   无法判定的情况保留原状并在 `Capabilities` 标 `CRLF=true`。
2. **写操作**:检测到 `core.autocrlf=true`、`text=auto` 或 `eol=*` 时,
   P1 默认 `EUNSUPPORTED`,提示「该仓库依赖 git 的换行转换,请用 git-exec
   或在仓库里固定 eol」。不冒险写出与 git 不一致的 blob。
3. 测试:Windows/Linux 各一组 CRLF fixture,断言 status 不误报、diff 不产生
   全文件替换、写操作按配置拒绝。
4. 这是 P1 的明确风险项;如果实测 go-git 已处理(版本差异),再放宽。

### 9.10 安全不变量

1. **路径先授权再打开**:`workspace.ResolveHost` 与 provider 的根内校验同时
   完成;不接受「先 open 再检查」。
2. **不执行仓库里的代码**:不跑 hooks、不跑 `core.sshCommand`、
   `credential.helper`、`.gitattributes` filter;这些只读配置即使存在也不执行。
3. **symlink 不越界**:依赖 go-git ≥5.19.2 的修复;额外在工作区层面做
   `EvalSymlinks` 校验;测试恶意仓库(symlink 指向根外)。
4. **不泄露宿主路径**:工具/事件/错误只用虚拟路径;`Target.Host` 不进 seam。
5. **凭据只从 secrets 取**:不读全局 `.git-credentials`,不打印 URL 中的
   userinfo;日志走 `redact`。
6. **网络默认关闭**:`allowNetwork=false`、`allowedHosts=[]`;打开是 preset
   的显式选择。
7. **destructive 有安全网**:caps + guard + `refs/ada/undo`;三者缺一不可
   (P1)。
8. **不信任仓库内容**:diff/status 有大小上限;不把整 pack 读进内存;
   大文件跳过。

## 10. 工具层(git-helper,Go)

### 10.1 为什么改成 Go

- 工具逻辑只是参数校验 + 调 seam + 格式化,不需要 JS 的灵活性;
- 避免为 P0 改 `ada_jsrt` 的 Host 接口(跨模块、跨语言边界);
- 符合 AGENTS「JS 是选项不是默认;能 Go 实现就 Go 实现」;
- 旧 TS 插件不再作为内置工具;P1 的 `ada:git` 用法写进文档与测试,
  不在 `examples/` 下新增插件目录(AGENTS 规定示例只放 preset 与数据)。

P0 迁移:

```text
plugins/tool/git-helper/
  plugin.json   kind=go, inject.required=["tools","git"]
  git_helper.go
  git_helper_test.go
```

删除 `plugin.ts`;更新 `examples/git-ts`、`platform/host/cli` 的
`TestAgentGitScriptPlugin`(改为 Go 工具链路或保留一个独立 TS 示例)、
`docs/tool-git-helper.md`。

### 10.2 P0 工具

| 工具 | 参数 | readOnly | 返回 |
|---|---|---|---|
| `git_status` | `dir?`, `path?` | true | porcelain 风格文本;`details` 带 `Status` |
| `git_diff` | `dir?`, `path?`, `stat?`, `base?`, `cached?` | true | unified diff / `--stat`;`details` 带 stats/truncated |
| `git_log` | `dir?`, `path?`, `limit?`, `rev?` | true | oneline;`details` 带 commits |
| `git_show` | `dir?`, `rev`, `path?` | true | commit + diff |
| `git_branches` | `dir?` | true | 本地/远端分支列表 |

`dir` 解析保持现有规则:相对路径按 `/workspace`,虚拟路径原样,宿主绝对路径
编成 `/host`(仅完全权限)。`path` 仍是 pathspec,不是工作目录。

### 10.3 P1/P2 工具

| 工具 | 阶段 | 说明 |
|---|---|---|
| `git_add` / `git_commit` | P1 | commit 需要 `message`;作者缺省取 repo config |
| `git_reset` / `git_clean` / `git_checkout` | P1 | destructive 需 guard;返回 `undoRef` |
| `git_branch_create` / `git_branch_delete` | P1 | 删除当前分支拒绝 |
| `git_merge` | P1 | 只 FF;非 FF 明确报错 |
| `git_clone` / `git_fetch` / `git_pull` / `git_push` | P2 | 需网络授权;默认关闭 |
| `git_remote_list` | P2 | 只读配置 |

### 10.4 输出约定

- 不输出宿主绝对路径;仓库统一显示虚拟路径;
- 文本上限 1 MiB;超出截断并加 `[truncated]`;
- 错误文本以错误码开头,例如:
  `EUNSUPPORTED: 该仓库 index 版本为 4;go-git 只支持 v2。下一步:用 git update-index --index-version 2,或启用 git-exec provider。`
- `details` 只放结构化、可序列化、无 secret 的字段;
- 读工具声明 `readOnly:true`,让审批/并行判定正确;写工具 `readOnly:false`。

## 11. 脚本边界 `ada:git`(P1)

P0 不碰 `ada_jsrt`。P1 增加一个注入模块,保持 Host 面尽量小:

```go
// ada_jsrt/jsrt/runtime.go
// GitCall 是 ada:git 的唯一宿主入口:method 是 op 名,req 是 JSON,resp 也是 JSON。
GitCall func(ctx context.Context, method string, req string) (string, error)
```

```ts
// platform/bridge 注入的 ada:git
const host = globalThis.__adaHost
export function call(method, req) { return host.gitCall(String(method), JSON.stringify(req || {})) }
export function status(dir, path) { return call("status", { dir, path }) }
export function diff(dir, options) { return call("diff", { dir, ...(options || {}) }) }
export function log(dir, options) { return call("log", { dir, ...(options || {}) }) }
export function show(dir, rev, path) { return call("show", { dir, rev, path }) }
export function branches(dir) { return call("branches", { dir }) }
export function capabilities(dir) { return call("capabilities", { dir }) }
```

- 返回 JSON 字符串;脚本自己 `JSON.parse`(与 `ada:tools` 等一致);
- 只有 `seam/git` 已安装且 `git` 服务可用时才注入;没有时模块不存在,
  插件依赖按 `inject` 处理(不静默返回空);
- `ada:git` 调用同样经过 guard;脚本不能绕过 caps/网络/路径;
- 不把 `Target.Host`、token、host 绝对路径带进 JSON。

为什么 P1 才做:内置工具用 Go 就能满足「无 git 环境可用」;`ada:git` 是
第三方脚本的便利,不是目标的前置条件。它需要同时改 `ada_jsrt` 与
`platform/bridge`,单独切片、单独评审。

## 12. 能力位与策略

### 12.1 caps

在 `platform/caps` 增加:

| 能力 | 含义 | 最低信任 |
|---|---|---|
| `git.read` | 读仓库(status/diff/log/show/branches) | third-party |
| `git.write` | 改 index/ref/worktree | verified |
| `git.net` | clone/fetch/pull/push | official |

`caps.Parse` 增加 `git.<sub>` 语法;`Requirement` 按上表。`git-gogit` 不直接
查 caps(provider 不依赖 caps);`git-guard` 用 `caps.Broker` 判定。没有
`caps` 服务时,`git-guard` 可退回自己的 `grants` 配置(与 `caps-gate` 同法),
但默认 fail-closed。

### 12.2 git-guard

`plugins/policy/git-guard`(priority 200,外层):

| 检查 | 规则 |
|---|---|
| 调用者身份 | `kernel.Principal(ctx)` 缺失 → `EDENIED` |
| 读/写/网络 | 分别要求 `git.read` / `git.write` / `git.net` |
| 路径 | 只允许 `/workspace` 与已授权 `/host`;`.git` 内部路径不出现在工具参数 |
| 网络 URL | scheme 允许列表 + host 允许列表;`file://`/`git://` 默认拒绝 |
| destructive | `reset --hard`、`clean`、force checkout、force push、branch -D 记录并可选走 approval |
| 观察 | 发 `git/observe`;拒绝发 `git/denied` |

配置示例:

```json
{
  "id": "git-guard",
  "kind": "go",
  "inject": { "required": ["git"], "optional": ["caps", "approval"] },
  "config": {
    "allowedSchemes": ["https", "ssh"],
    "allowedHosts": [],
    "denyRead": [".git"],
    "confirmDestructive": true
  }
}
```

## 13. 兼容矩阵

### 13.1 操作

| 操作 | go-git v5.19.4 | ada 方案 | 说明 |
|---|---|---|---|
| `init` | ✅ | P2 | 可做;P0 不做 |
| `clone` HTTP(S)/SSH | ✅ | P2 | 纯 Go |
| `clone` 本地/`file://` | ⚠️ 调外部 git | **不支持** | 无 git 环境不可用;拒绝 |
| `status` | ✅ | P0 | index v2、SHA-1 |
| `add` / `commit` | ✅ | P1 | 不跑 hook、不写 reflog |
| `reset` | ✅ | P1 | 无 reflog;写 undo ref |
| `rm` / `mv` | ✅ | P2 | 暂不需要 |
| `checkout` | ✅ 基本用法 | P1 | 复杂 pathspec/merge 不支持 |
| `branch` / `tag` | ✅ | P1/P2 | tag 可 P2 |
| `merge` | ⚠️ 仅 FF | P1 | 非 FF `EUNSUPPORTED` |
| `pull` | ⚠️ 仅 FF | P2 | 非 FF 报错 |
| `fetch` / `push` | ✅ | P2 | 凭据/网络策略 |
| `diff` | ✅ 对象树;worktree diff 需自建 | P0 | 见 §9.3 |
| `log` / `show` / `blame` / `grep` | ✅ | P0/P2 | blame/grep 可选 |
| `worktree` | ❌(v5);v6 有 `x/plumbing/worktree` ⚠️ | **不支持** | v6 仅 experimental + 主要支持 `add`;不要混合 v5/v6;见 §6.4 |
| `stash` | ❌ | 不支持 | 用分支/commit 替代 |
| `rebase` / `cherry-pick` / `revert` / `apply` | ❌ | 不支持 | 提示用 git-exec |
| `reflog` | ❌ | 不支持 | 用 `refs/ada/undo` 自建安全网 |
| `gc` / `fsck` / `prune` / `repack` | ❌(v5) | 不支持 | v6 有 repack;仍不做 |
| `describe` / `rev-parse` | ❌ | 不支持 | API 可解析的用 API |
| `submodule` | ✅(deinit ❌) | P2 | 默认不递归 |
| `sparse-checkout` | ✅ | P2 | 可选 |
| `blame` | ✅ | P2 | 可选 |
| `bisect` | ❌(v5) | 不支持 | |
| GPG verify | ✅ | P2 | 签名不提供 |
| dumb HTTP | ❌ | 不支持 | |
| pack protocol v2 | ❌ | 不支持 | 服务器回退 v0/v1 |
| SHA-256 | ⚠️ 需 build tag;网络不支持 | 不支持 | 默认 SHA-1 |
| index v3/v4 | ❌ | 不支持 | 只 v2 |
| partial clone / promisor | ❌ | 不支持 | 写/远端拒绝 |
| LFS | ❌ | 不支持 | 读指针;写 LFS 路径拒绝 |
| multi-pack-index / .rev / .mtimes | ❌ | 可读但无优化 | 大仓库性能风险 |
| hooks | 不执行 | 不执行 | 安全优势;行为差异 |
| `.gitattributes` eol/filter | 解析但不应用 | 部分支持 | 见 §9.9;写操作可能拒绝 |
| `core.autocrlf` | 未见转换 | 二次校验/写拒绝 | 见 §9.9 |

### 13.2 仓库形态

| 形态 | 读取 | 写入 | 处理 |
|---|---|---|---|
| 普通 SHA-1、index v2 | ✅ | ✅ | 主路径 |
| 空仓库(unborn) | ✅ status | ✅ 首 commit | 单独处理 |
| bare | ✅ log/show/diff | ❌ | 需要工作区的操作拒绝 |
| shallow | ✅(历史到边界) | ✅(受限) | 文档说明 |
| partial clone | ⚠️ 已有对象可读 | ❌ | 检测 + 拒绝写/远端 |
| linked worktree | ❌ v5(能打开但 Head/Log 不可靠) | ❌ | `EUNSUPPORTED`;v6 的 `x/plumbing/worktree` 另议;不要混合 v5/v6 |
| SHA-256 | ❌ 默认 | ❌ | `EUNSUPPORTED` |
| index v3/v4 | ❌ | ❌ | `EUNSUPPORTED` |
| LFS | 指针 | ❌ | 写 LFS 路径拒绝 |
| 子模块 | ✅ 状态 | ⚠️ | 默认不递归;写子模块路径拒绝 |

### 13.3 团队/编排(ada_chat `docs/team.md`)

| 团队需要 | go-git v5 | 结论 |
|---|---|---|
| `status --porcelain`、HEAD、diff | ✅ | 可用 |
| 成员分支、commit | ✅ | 可用 |
| worktree 隔离 | ❌ v5;v6 `x/plumbing/worktree` 可 `add`(experimental) | **v5 路径不能做**;要纯 Go 只能整体切 v6,否则用系统 git 或退化为 `copy` 模式 |
| 合并成员分支 | ⚠️ 仅 FF | 非 FF 不能自动合;标 `needs-human` 或交给 git-exec |
| 冲突检测 | 仅状态级 | 三方冲突标记不支持 |

**明确要求**:编排层在装配/运行前调用 `Capabilities()`;需要 `worktree=true`
或 `merge3Way=true` 的模式,如果没有 `git-exec`,应在计划期报
`EUNSUPPORTED`,而不是跑到一半才失败,更不能静默改成 `copy` 模式。

## 14. 与 ada_chat / 其它模块的边界

`ada_chat` 目前通过 `ada acp --preset` 启动 agent,自身不依赖 `ada_go` 模块。
因此:

1. **agent 工具链**(本设计 P0/P1)天然被桌面端使用:只要 preset 启用
   `seam-git` + `git-gogit` + `git-helper`,所有 bot 都获得无 git 的 git 工具;
2. **桌面宿主自己的团队编排**(`ada_chat/docs/team.md`)若要在 UI 进程里直接
   做 worktree/merge,不能 import `ada_go/plugins/provider/git-gogit`
   (模块边界),有三个选择:
   - 通过自研 RPC 让 agent 执行(推荐,复用同一套策略);
   - 把引擎抽成独立模块 `ada_git`(需要新的 go.mod、CI、README,以及 ADR);
   - 在 `ada_chat` 里重复实现(拒绝)。
3. **本设计不抽 `ada_git`**。理由是当前只有 agent 工具一个真实消费者;
   团队功能尚未实现。等团队功能进入实现时,再按「第二个消费者」评审是否
   抽模块;抽的时候把 `provider/git-gogit` 的内部引擎搬过去,provider 变成
   薄适配,工具契约不变。

## 15. 测试策略

### 15.1 无 git 环境

```powershell
# CI job: PATH 里没有 git,仍然跑 git 工具链
$env:PATH = "$env:TEMP\empty-path"
go test ./plugins/seam/git/... ./plugins/provider/git-gogit/... ./plugins/tool/git-helper/... ./plugins/policy/git-guard/...
```

- 新测试不得 `exec.LookPath("git")` / `t.Skip("没有 git")`;
- 用 go-git 自己创建 fixture(init / commit / branch),不依赖系统 git;
- 反向断言:provider 包内 `grep` 不到 `os/exec` 的 git 调用。

### 15.2 测试矩阵

| # | 场景 | 期望 |
|---|---|---|
| 1 | 空仓库 status | `Unborn=true`,untracked 正确 |
| 2 | 已提交仓库 status | 分支/干净/修改/新增/删除正确 |
| 3 | path 过滤 | 只返回匹配路径;branch 头不变 |
| 4 | diff 默认/`cached`/`base..HEAD`/`--stat` | hunk、+/-、stats 正确 |
| 5 | 二进制文件 diff | `Binary files ... differ` |
| 6 | 大文件/大 diff | 截断 + `Truncated` |
| 7 | log limit/path/since | 顺序与数量正确 |
| 8 | 非仓库目录 | `ENOTREPO` |
| 9 | workspace 外 `/host` | 默认 `EDENIED`;allowHost 放行 |
| 10 | `..`/NUL/反斜杠/UNC | `EDENIED` |
| 11 | symlink 指向根外 | `EDENIED`(CVE 回归) |
| 12 | index v4 / SHA-256 / linked worktree | `EUNSUPPORTED` + 可读原因 |
| 13 | hooks 存在 | commit 不执行 hook |
| 14 | `.git/config` 含 `core.sshCommand`/credential helper | 不执行 |
| 15 | 并发两个写 | 锁串行,index 不损坏 |
| 16 | 两个进程写 | 跨进程锁串行 |
| 17 | clone 到非空目录 | `EINVALID`,不覆盖 |
| 18 | 非 FF merge/pull | `EUNSUPPORTED`,HEAD 不变 |
| 19 | force push 未授权 | `EDENIED` |
| 20 | CRLF 仓库 status/diff | 不误报;写按配置拒绝 |
| 21 | 取消/超时 | 阶段间返回 `ETIMEOUT`/`ECANCELED` |
| 22 | 工具 `details`/错误文本 | 无宿主绝对路径、无 token |

### 15.3 契约/门禁

- `seam/git` 增加契约/一致性测试(按 AGENTS §6.3;仓库已有 seamtest 约定则复用):
  无 provider → `EUNIMPLEMENTED`;Install/Decorate/Applied/Dispose 正确;
- `git-gogit` 全量契约测试;`git-exec`(P2)复用同一套;
- `go test -race ./...`;
- `pwsh scripts/guard.ps1`(gofmt/vet/staticcheck/race/交叉编译/预算);
- `govulncheck ./...`;
- `ada inspect --chain --preset examples/git/git.preset.json` 快照;
- 性能基准:1k / 10k 文件 status、log、diff;先记录基线,再定阈值
  (建议 status 10k ≤ 2s、diff 1MiB ≤ 300ms,以 CI 机器实测校准);
- 与系统 git 的对照测试只在有 git 的开发机跑,不作为 CI 门禁(否则又依赖 git)。

## 16. 实施切片

| 切片 | 内容 | 文件 | 预算(生产行) | 验收 |
|---|---|---|---|---|
| S1 | `seam/git`:类型/接口/Chain/错误/事件 + 契约测试 | `plugins/seam/git/*` | ~350 / 400 | 无 provider 返回 `EUNIMPLEMENTED`;Install/Decorate 测试 |
| S2 | `provider/git-gogit` 只读:open/status/diff/log/show/branches/capabilities | `plugins/provider/git-gogit/*` | ~600 / 800 | §15.2 用例 1–12、20 |
| S3 | `tool/git-helper` 改 Go,5 个只读工具 | `plugins/tool/git-helper/*` | ~350 / 800 | 工具名/参数兼容;无 git 环境全绿 |
| S4 | `policy/git-guard` 读/写/网络骨架 + caps | `plugins/policy/git-guard/*`、`platform/caps/*`、`docs/caps.md` | ~250 / 800 | 拒绝矩阵;`git/observe` |
| S5 | builtins / preset / docs / no-git job | `platform/host/builtins`、`examples/git/*`、`docs/*`、CI | 小 | `ada plan/up`、`inspect --chain`、no-git job |
| S6 | P1 写操作:add/commit/reset/clean/checkout/branch/merge(FF) + undo ref | provider + tool | +200,总 ≤800 | 无 git 写测试;非 FF 拒绝;锁测试 |
| S7 | P1 `ada:git` 注入模块 | `ada_jsrt/jsrt/runtime.go` + `platform/bridge` | bridge/jsrt 小 | 脚本 `status/diff/log`;无服务时模块不可用 |
| S8 | P2 远端:clone/fetch/pull/push/remotes + 认证/URL 策略 | provider + tool + guard | 可能 >800 | HTTP(S) 本地 server 测试;file:// 拒绝;redirect 拒绝 |
| S9 | P2 可选 `git-exec` provider | `plugins/provider/git-exec/*` | ~300 / 800 | 同一契约;系统 git 不存在时 `EUNIMPLEMENTED`/明确错误 |
| S10 | 团队编排接入(仅能力探测与降级) | `ada_chat` 侧(另评审) | — | worktree/三方合并缺能力时计划期失败 |
| S11 | (可选)v6 worktree 评估:整体切 v6 的 beta 风险、`x/plumbing/worktree` 的 add/open/lock 边界 | 独立分支 + ADR 修订 | — | 只在产品确认 worktree 为 P0 时启动;不混用 v5/v6 |

**预算**:S2 目标 800 行以内;S8 若超,先另写预算例外 ADR(或修订 ADR 0023)
申请 `git-gogit ≤1000` 并给复议日期,或把远端拆成
`git-gogit`(本地)+ `git-gogit-remote`(只做传输,服务名另议)——
不在实现中途偷偷改预算。

每个切片独立可回滚:S1/S2 不影响旧 preset;S3 切换工具实现前,旧 TS 版本
随提交历史保留,回退时恢复 `plugin.ts` 与 `inject.shell` 即可,仓库内不保留
并行的临时插件目录;S8 默认 `allowNetwork=false`,不影响本地。

## 17. 风险与未决

| # | 风险 | 影响 | 缓解 |
|---|---|---|---|
| R1 | v5 无 worktree;v6 的 worktree 仍 experimental | 团队 worktree 模式不可用 | v5 路径明确 `EUNSUPPORTED`;团队用 copy 模式或 git-exec;若必须纯 Go worktree,整体切 v6(见 §6.4),不混用 |
| R2 | index v4 / SHA-256 仓库 | 部分真实仓库直接不可用 | 打开前探测 + `EUNSUPPORTED` + 下一步;P2 git-exec |
| R3 | go-git 性能/内存(大仓库) | status 慢、OOM | 上限、基准、超时;必要时提示用 git-exec |
| R4 | diff 与 git 不一致(rename、hunk、CRLF) | 模型误判 | 语义兼容声明;CRLF 二次校验;树 diff 用 go-git 原生 |
| R5 | 写操作无 reflog / 无 hook | 恢复与行为差异 | `refs/ada/undo`;文档写明;不宣称等价 |
| R6 | 依赖漏洞 | 安全 | 最低 5.19.2、实际 5.19.4、`govulncheck`、CI 升级 |
| R7 | 二进制 +4.7 MiB | 桌面包变大 | ADR 记录;可评估 build tag 裁剪写/远端 |
| R8 | 跨进程锁只覆盖 ada | 与外部 git 并发仍可能冲突 | 文档明确;写前快照;失败可诊断 |
| R9 | Windows CRLF / symlink 权限 | 误报/写失败 | §9.9 测试;symlink 需要开发者模式时给出说明 |
| R10 | `file://` 仍需 git | 本地 clone 在无 git 环境不可用 | 明确拒绝;P2 可做纯 Go 本地 clone(另议) |

### 17.1 待确认(需要产品/架构拍板)

1. **P0 范围**:只做只读工具,还是 P0 就把本地写操作一起做?
   本文建议 P0 只读,先解决「不可用」;写操作单独切片,风险更可控。
2. **默认 preset 是否开启 git 栈**:桌面默认 preset 是否启用
   `seam-git` + `git-gogit` + `git-helper`?建议启用(否则用户仍会遇到
   「没有 git 就没有工具」),但会让所有安装多背 4.7 MiB。
3. **是否接受能力缺口**:worktree / 三方合并 / index v4 不做,是否可接受?
   如果团队功能近期要交付,需要把 `git-exec` 提前到 P0/P1;如果 worktree
   必须是纯 Go,则要考虑整体切到 v6 beta(§6.4),不能只在 v5 上补。
4. **是否抽 `ada_git` 独立模块**:目前建议不抽;若 ada_chat 团队功能确定在
   UI 进程内做,再评审。
5. **输出保真度**:工具输出允许与 git 不同(语义等价),还是必须逐字节?
   本文建议语义等价;逐字节会把 go-git 的每个差异都变成兼容性包袱。

## 18. 验收门禁

```powershell
cd ada_go
go test -race ./...
go vet ./...
pwsh scripts/guard.ps1
govulncheck ./...
# 无 git 环境(至少一个 CI job)
$env:PATH = "$env:TEMP\empty-path"
go test ./plugins/seam/git/... ./plugins/provider/git-gogit/... ./plugins/tool/git-helper/... ./plugins/policy/git-guard/...
# 装配/链路
go run ./cmd/ada plan --preset examples/git/git.preset.json
go run ./cmd/ada inspect --chain --preset examples/git/git.preset.json
go run ./cmd/ada agent --preset examples/git/git.preset.json -message "看看 git 状态"
```

通过标准:

1. 无 git 环境 `git_status/diff/log/show/branches` 全绿;
2. 拒绝矩阵全绿(index v4、SHA-256、worktree、越界、symlink、网络未授权);
3. `go test -race`、`guard.ps1`、`govulncheck` 通过;
4. 文档与 preset 同步;ADR 0023 接受;
5. `ada inspect --chain` 能看到 `seam-git` → `git-guard` → `git-gogit`。

## 19. 附录:go-git API 映射

| ada 操作 | go-git v5.19.4 | 备注 |
|---|---|---|
| open | `PlainOpenWithOptions` + `DetectDotGit` | 根内校验 |
| status | `Worktree.Status()` | 无 pathspec,结果过滤 |
| diff(commit) | `Commit.Patch(to)` + `diff.UnifiedEncoder` | 原生 |
| diff(worktree) | `Storer.Index()` + `difflib` | 自建;v5 无导出 worktree diff |
| log | `Repository.Log` + `LogOptions.PathFilter` | `OrderCommitterTime` |
| show | `CommitObject` + `Patch(parent)` | merge 只第一 parent |
| branches | `Repository.Branches` / `References` | 排序 |
| add | `Worktree.AddWithOptions` | All/Path/Glob |
| commit | `Worktree.Commit` | `CommitOptions.Author/AllowEmpty` |
| reset | `Worktree.Reset` | soft/mixed/hard;无 reflog |
| clean | `Worktree.Clean` | 只 untracked,无 `-x` |
| checkout | `Worktree.Checkout` | Create/Force |
| merge | `Repository.Merge` + `Worktree.Reset(hard)` | 只 FF;必须补工作区同步 |
| branch | `CreateBranch` / `DeleteBranch` | 删前 undo ref |
| clone | `PlainCloneContext` | 仅 HTTP(S)/SSH/git:// |
| fetch/pull/push | `Remote.*Context` / `Worktree.PullContext` | pull 只 FF |
| remotes | `Repository.Remotes` | 只读配置 |

---

## 20. 与现有文档的关系

- 安全总则仍以 [seam-api-security.md](seam-api-security.md)、
  [seam-fs.md](seam-fs.md)、[seam-shell.md](seam-shell.md) 为准;
  本文只增加「git 能力」这一层。
- 工作区解析以 [workspace-plugin.md](workspace-plugin.md) 为准;
  git provider 复用 `ResolveHost`,不另造路径规则。
- 工具迁移前,[tool-git-helper.md](tool-git-helper.md) 描述的是旧的
  TS + shell 实现;P0 落地时同步改写该文档。
- 团队编排的预期与缺口以 [../../ada_chat/docs/team.md](../../ada_chat/docs/team.md)
  为准;本文只声明 go-git 能提供什么。
