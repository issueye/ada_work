# 提示词缓存:命中率、实测与优化

> 面向「为什么输入框下面的缓存命中率不高、怎么把它提上去」。结论先行:
> **位置约定已经把可缓存的前缀做到了 97–99%**,真正把整轮命中率拖下来的是
> **超大工具结果**;本页记录实测数据、损失来源与对应的预算策略。

## 1. 指标是什么

供应商按**前缀缓存**计费:一次请求里,从第 0 个 token 到第一个不同 token 的那段
命中缓存,后面的全部按未命中重算(块对齐通常 64 token)。`provider/llm-openai`
把三种写法统一成 `Usage.CacheRead`(OpenAI 顶层 `cached_tokens`、DeepSeek
`prompt_cache_hit_tokens`、新版 `prompt_tokens_details.cached_tokens`)。

桌面端显示的「本轮累计缓存命中」是**整轮累加**:

```text
缓存命中率 = ΣcacheRead / ΣinputTokens        (一轮里每一次模型调用都计入)
```

所以它同时受两件事影响:

1. **前缀是否稳定**(位置约定、历史是否 append-only);
2. **每次新增多少 token**(工具结果、助手正文、注入的易变段)。

第 1 件做对了,单次调用的命中率会随上下文增长逼近 100%;第 2 件决定整轮的
分母有多大——一次 8 万 token 的工具结果会让当轮命中率直接掉到一半。

弹层里另有一行「最近一次调用命中」,来自 `LastCacheRead / LastInputTokens`(只算末次
模型调用),不与整轮累计混用。旧 agent 不报这两个原始数字时,这一行隐藏,不把未知
当成 0%。一次低命中会把累计值明显拉低(例如 286,697 输入里只命中 10,240,单次 3.6%),
随后多次 ~100% 的调用才会把累计摊回去;两种口径要分开看。

## 2. 位置约定(已有设计,别再改)

| 内容 | 稳定性 | 注入方式 | 位置 |
|---|---|---|---|
| identity / rules / 机器人提示词 / 工具说明(prompts Section) | 会话内稳定 | `prompts.Assemble` | 首条 system |
| 工作区上下文(`context-inject`) | 改文件才变 | 并入首条 system,**按会话冻结** | 头部 |
| 技能清单 / `always` 技能正文 | 改技能才变 | `insertSystemSection`,**按会话冻结** | 首条 system 之后 |
| 工具索引 | 工具集变化才变 | `insertSystemSection`,**按会话冻结** | 首条 system 之后 |
| 计划(`plan`) | 每次 `plan_update` 才变 | `llm/request` waterfall 尾注入(优先级 125),**user 角色** | 历史之后、召回段之后 |
| 记忆召回 / 后台结果 / 总线 pull / 思考预算告警 | 每轮都可能变 | `appendSystemSection`,**user 角色** | 请求最末尾 |
| 桌面 preamble 插件段(批 3) | set 更新才变 | 随 preamble 拼用户消息,**user 角色**;顺序带 context 在内置段后、tail 最后 | 历史尾部 |

两条硬约定(2026-12-26 实测后补):

1. **尾部易变段必须用 user 角色,不能用 system**。不少 OpenAI 兼容网关会把
   所有 system 消息合并/提到请求头部(Anthropic 形态转换更是必须),尾部
   system 段一被提起就回到头部,每变一次废掉整段历史缓存。实测一个
   409 次调用的会话:101 次命中骤降到 2–6k token,其中 `plan` 事件
   (尾部 system 段更新)之后下一步 **97% 骤降**(32/33),新一轮首调
   (记忆召回等尾部段变化)75% 骤降,而普通工具步只有约 18%(上游
   淘汰/路由基线)。标记文本以【…】开头,模型仍能辨认是系统注入。
2. **头部注入按会话冻结**。工作区文件/技能/工具集在会话中途变化时,
   头部保持会话开始时的版本,变化只在尾部追加一条短提示,模型需要时
   自己重读/查找(读结果进历史后同样被缓存);新会话读最新版。头部
   注入也不能 best-effort 跳过——忽有忽无同样废缓存。

不变量:**历史 append-only**;除 compaction 之外没有任何一步会重写已有消息。
对应的回归用例:`platform/bridge/TestCachePrefixStableAcrossQuestions`、
`TestVolatileInjectionsSitAtTail`、`TestPlanInjectedAtTail`。

## 3. 实测(2026-12-12 ~ 12-13,本机 `deepseek-flash`)

### 3.1 真实会话

把每个 agent 会话的 `assistant/message.usage` 按会话累加。注意桌面 `state.json` 里的
`usage` 只留**最近一轮**,不能拿来当会话总量:

```powershell
$s = Get-Content "$env:APPDATA\ada_chat\state.json" -Raw | ConvertFrom-Json
$dirs = $s.bots.workspace | Sort-Object -Unique | ForEach-Object { Join-Path $_ ".ada/sessions" }
$rows = foreach ($f in Get-ChildItem $dirs -Filter *.jsonl) {
  $in = 0; $cache = 0; $n = 0
  foreach ($line in Get-Content $f.FullName) {
    $e = $line | ConvertFrom-Json
    if ($e.type -eq "assistant/message" -and $e.data.usage) {
      $n++; $in += $e.data.usage.inputTokens; $cache += $e.data.usage.cacheRead
    }
  }
  [pscustomobject]@{ 会话 = $f.Name; 调用 = $n; 输入 = $in; 缓存 = $cache
    命中率 = [math]::Round(100 * $cache / [math]::Max($in, 1), 1) }
}
$rows | Sort-Object 输入 -Descending | Format-Table
```

| 会话 | 调用次数 | 输入 token | 缓存读取 | 命中率 |
|---|---|---|---|---|
| 「你好」 | 14 | 87,492 | 76,032 | 86.9% |
| 「我是谁」(短) | 32 | 370,056 | 333,952 | 90.2% |
| 「我是谁」(长) | 36 | 5,301,512 | 3,118,976 | **58.8%** |

长会话里最差的一轮是第 4 轮(15 次调用):3,309,000 输入 / 1,340,032 缓存,
命中率 **40.5%**——桌面 `state.json` 里留下的正是这一轮的数,容易被误读成
「整个会话只有 40%」。

长会话的**逐次**数据(把上面循环里的累加换成逐条打印 `inputTokens/cacheRead`)显示
两种截然不同的形态:

- 健康步骤:97–99.9%(例如 218,512 → 缓存 218,240);
- 异常步骤:输入 218,000、缓存**恰好 2,048**(0.9%),耗时 40–60 秒。

异常步骤在时间线上和正常步骤交错出现,且 `2,048` 反复出现:这是上游缓存里
**只剩一段约 2k token 的公共前缀**、其余被淘汰后的表现,不是本项目把内容插到了
历史中间(否则会稳定地每次全灭,而不是交错)。

### 3.2 受控实验

用一个空的机器人工作区、同一份 release preset,经本地网关跑 4 轮真实对话:

| 调用 | 输入 | 缓存 | 命中率 |
|---|---|---|---|
| 1(会话首调) | 5,593 | 0 | 0% |
| 2 | 5,660 | 5,504 | 97.2% |
| 3 | 5,734 | 5,632 | 98.2% |
| 4 | 5,793 | 5,632 | 97.2% |
| 5(下一轮首调) | 5,828 | 5,760 | 98.8% |
| 6 | 5,892 | 5,760 | 97.8% |

再验证「重启宿主 → `session.load` → 继续提问」:首调 6,185 输入、6,144 命中
(99.3%)。**重启不会打断前缀**——只要 working set 还在上游缓存里。

### 3.3 损失来源

| 来源 | 量级 | 能不能优化 |
|---|---|---|
| 会话首调(头部 5–6k token) | 每会话一次 | 只能靠缓存跨会话复用;首调 0% 是物理下限 |
| **超大工具结果** | 长会话里单次 8 万 token | **能**:见 §4 |
| 上游淘汰(空闲/并发大会话) | 一次重算 218k ≈ 40 s | 不能直接控制;缩小上下文能降低重算代价 |
| 头部内容中途变化(改 AGENTS.md/技能/工具集) | 一次全量重算 | **已治**:头部按会话冻结,变化只尾部短提示(见 §2) |
| 尾部 system 段被网关合并提起 | 每次变化全量重算 | **已治**:尾部段改 user 角色(见 §2) |
| compaction 重写历史 | 一次全量重算 | 设计上的显式取舍 |

长会话的 36 次调用里,工具结果合计 **656 KB**(约 20 万 token):

| 工具 | 最大单次 | 说明 |
|---|---|---|
| `search_files` | 280 KB | 命中行是整行 JSONL,一条 20 KB |
| `read_file` | 205 KB | 直接读了整个会话文件 |
| `run_shell` | 73 KB | 已有 64 KiB 上限,但仍偏大 |

`read_file` 的两次大读取出现在会话前半段,之后 20+ 次请求都带着它们:
上下文峰值从本可以 ~30–40k token 变成 ~225k token,命中率也从 ~97% 掉到 40%。

## 4. 优化:进入模型的工具结果必须有上限

新增 `plugins/policy/tool-result-cap`(TS,默认 32 KiB):

- 挂在 `tools/post-execute` 上,在结果写进会话**之前**截断,所以之后每轮请求都小;
- 只改模型可见正文:**保留头 + 尾**(2:1),中间换成带字节数的省略标记;
  `Status`/`Details`/`Usage` 原样保留,UI 仍能拿到完整细节;
- 文本块才处理,图片/结构化块不切;
- 上限可配:`{ "tool-result-cap": { "maxBytes": 32768 } }`。
- 截断策略跨 JS 边界并扫描大结果,单 worker 在并发多路大输出收尾时会排队超过默认
  2s。`tool-result-cap` 声明 `stateless: true`、`runtime.pool = 8`,桥接层把
  waterfall 也按轮询分派到各槽位并行截断;同时 `tools/post-execute` 注册为
  `priority: 250, timeoutMs: 10000`(内核允许的监听器上限),给慢机与大结果留余量。

配套让大结果**可恢复**:

- `read_file` 按行读(`startLine`/`endLine`/`limit` 都是行数),单次
  32 KiB 字节封顶,返回总行数与续读行号;大文件分页读,不再一次灌进历史。
- `search_files` 每条命中只保留命中位置附近 **240 字**,整份结果 32 KiB 封顶,
  超出的条数用「已显示 N/M 条」提示;一行 100 KB 的 JSONL 不再整行进上下文。

单次结果有上限并不等于长会话有界：`core/agent-loop` **不设调用次数/单轮累计 Token 上限**，
而是按模型窗口的 `compactThreshold`（默认 80%）监控实时上下文，达到阈值自动压缩旧前缀为摘要，
下一次模型调用再按真实 `inputTokens+outputTokens` 校准占用；这样长会话继续工作时不会反复重发全部历史。
同一工具连续同类失败只在错误结果里附换策略提示,不停轮、不另注入。原始用量仍原样展示，详见
[m4.5-agent-core.md](m4.5-agent-core.md)。

### 预期效果(按长会话的实测数据估算)

- 656 KB 工具结果 → 每条约 ≤32 KiB,合计 ≤ ~150 KB;
- 上下文峰值 ~225k token → ~30–50k token;
- 同一条时间线里,后续请求的分母缩小约 3–5 倍,回合命中率从 ~40% 回到 ~90%+;
- 代价:模型看不到超长结果的后半段——省略标记会说明如何分页继续读。

### 真实端点上的前后对比(同一份 194 KB 文件,同一条问题)

「用 read_file 一次读完整份 big.txt,然后告诉我最后一行」:

| 版本 | 本轮输入 token | 缓存命中 | 命中率 | 最终上下文 | 用时 | 工具结果 |
|---|---|---|---|---|---|---|
| 0.2.2(无预算) | 258,333 | 159,616 | 61.8% | 98,284 | 65.5 s | 一次返回 **206,946 字节** |
| 本次改动 | 65,141 | 58,496 | **89.8%** | 8,621 | 38.2 s | 首次只返回 3,139 字节(按 offset 分页) |

同一轮对话里,输入 token 降到 1/4,最终上下文降到 1/11,命中率提高 28 个百分点。

## 5. 怎么验证

```powershell
# 预算策略与分页/裁剪
go test ./platform/bridge -run 'TestToolResultCap|TestReadFilePaging|TestSearchFilesClipsLongLines' -v

# 前缀位置约定(缓存能命中的前提)
go test ./platform/bridge -run 'TestCachePrefixStableAcrossQuestions|TestVolatileInjectionsSitAtTail' -v
go test ./plugins/core/agent-loop -run 'TestPlanInjectedAtTail|TestConsecutiveRequestsPrefixByteStable' -v
```

真实端点上的对比实验:准备两个只放同一份大文件的工作区,用旧/新二进制各跑一遍
「读这个大文件再总结」,比较 `session.prompt` 返回的 `usage.inputTokens /
usage.cacheRead`。无上限时工具结果会把输入撑到整份文件的大小;有上限时单次结果
不超过 32 KiB(§4 的 A/B 表即用这个方法得到)。

## 6. 已知边界

1. **上游淘汰是外部因素**:空闲十几分钟或同账号有超大并发会话时,前缀可能只剩
   2k token。客户端能做的只有「别把上下文做大」,不能保证命中。
2. **新会话首调必不命中头部**:除非供应商允许跨会话共享同一 system 前缀(多数
   实现会共享,实测新会话首调也能命中 4–5k)。
3. **头部内容变了就整段重算**:这是前缀缓存的物理性质,不要往头部放易变内容。
4. **`read_file` 的单文件上限仍是 1 MiB**(`fs.DefaultReadLimit`),超过的部分
   分页也读不到;需要时用 shell 处理或增大 provider 上限。
5. **修复在运行时里,交付必须同批**:尾部段角色与 `ada:prompt` shim 在
   agent 运行时 `ada.exe`(Go 内置插件),不在桌面与 `plugins/` 里。
   只换桌面四件套+plugins 时机器人仍跑旧运行时,plan 更新后照样骤降
   (2026-12-26 晚实测连续三次只命中 6,144)。`ada_pack` 桌面目标
   默认带同提交的 `ada`;桌面启动逐件 `--version` 核对五件提交,
   全局 footer 常驻展示桌面/ada 版本,不一致/缺失/旧版未报告警告,
   已连接进程再以 hello 报告的运行时提交复核(见 CHANGELOG 五件套
   版本检测)。
