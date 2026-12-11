# policy/time-inject(当前时间注入)

> 每次模型调用前,把「当前时间」作为**独立的一条 system 消息**注入,并放在所有稳定注入块
> 之后(紧贴对话)——前缀缓存因此只到时间之前那一段为止失效。
> 契约面:[seam-api.md](seam-api.md)(`llm/request` waterfall);同类策略见
> [context-inject.md](context-inject.md)(工作区上下文注入)。

## 1. 范围

```
plugins/policy/time-inject/   监听 llm/request,把当前时间追加成请求末尾的一条 system 消息(TS)
```

它解决的是「模型不知道现在几点」:模型训练数据里的时间感会过期,涉及
「今天/本周/最近」、日期计算、按时间排序的任务时,必须有一个可信的时钟来源。
**不是**计时器、不是调度器、不是时区服务。

## 2. 配置

| 键 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `title` | string | `当前时间` | 注入段的标题(`## <title>`),同时是去重标记 |
| `includeSeconds` | bool | `true` | 是否输出秒;发布 preset 设为 `false`(秒级变化对模型无意义,还浪费 token) |
| `utcOffsetMinutes` | number | 跟随机器时区 | 固定时区偏移,**东为正**(北京填 `480`);钉死它可让多机部署看到同一时区 |

```json
{ "time-inject": { "title": "当前时间", "includeSeconds": false, "utcOffsetMinutes": 480 } }
```

注入形如:

```
## 当前时间
2026-12-08 12:49 星期二 UTC+08:00
```

## 3. 行为

- 监听 `llm/request` waterfall(`Priority = 250`,**最高**),并且是**后序注入**(先 `next`
  再改写请求):优先级最高 = 包在最外层,后序注入 = 注入发生在内层之后,两条合起来让它
  成为整条请求的**最后一块**。已有时间块时原位替换。
- **为什么放在最末尾**(2026-12-10 调整):提示词缓存是**前缀缓存**——命中长度 = 从第 0 个
  token 到第一个不同 token。时间默认每分钟变一次(开秒后每秒,多步工具循环跨过整分钟也会变),
  一旦它出现在对话之前(原先是并进第一条 system),整段 system、技能清单、工具索引与**全部
  历史对话**都会跟着重算。放到末尾后,稳定的那一段与历史对话继续命中,每轮只多算这一小块。
- 兼容开关 `position`:`"tail"`(默认,末尾)/ `"inline"`(插在第一条 system 之后,
  给不接受尾部 system 的端点兜底)。
- 时间每轮重新取:重试、多步工具循环拿到的都是最新值,不复用上一轮。
- 以标题行 `## <title>` 作去重标记,重复经过 waterfall 时**原位替换**旧块而非叠加、位置不漂移。
- 注入后经 `control/update`(`kind = context/injected`)上报 `{sessionId, turnId, data:{source,text}}`;
  自研 RPC 把它作为 `{"v":1,"ev":"update"}` 原样转发，桌面宿主据此在聊天里显示
  「上下文注入 · 当前时间」行。**只上报、不阻断**：宿主不展示或上报失败时注入照常生效。

## 4. 不变量

| 不变量 | 理由 |
|---|---|
| 只改写请求,不阻断 | 注入失败(请求形态不对)只放行,不能让整轮失败(AGENTS P7:门禁才用装饰器) |
| 不写 session | 时间不是会话事实;写进 append-only 会话日志会让 replay/resume 读到过期时钟 |
| **放在请求最末尾** | 前缀缓存:易变段越靠后,可命中的前缀越长(见 `TestJSTimeInjectSitsDeepest`) |
| 用 UTC 取数 + 手算偏移 | 不依赖 JS 引擎实现完整的本地时区栈 |

## 5. 已知边界

1. 只给「墙上时间」,不提供耗时、单调时钟与倒计时;需要计时请用工具或 `sched`;
2. 时区是**固定偏移**,不处理夏令时(中国无夏令时;需要在有 DST 的地区使用时,请按当地规则调整 offset);
3. 秒级默认关闭是发布 preset 的选择,插件默认值仍为 `true`;
4. 不校验宿主时钟是否正确——时间来自本机 `Date.now()`,机器时间错就注入错。

实现是 TS([plugin.ts](../plugins/policy/time-inject/plugin.ts)):走
`llm/request` waterfall,与 `context-inject` 同一口径(只改写请求、不阻断、不落盘)。

## 6. 验证

```powershell
go test ./platform/bridge -run TestJSTimeInject -v
# 在一个启用了 time-inject 的 preset 上:
go run ./cmd/ada plan --preset <preset>             # 看它在顺序里
go run ./cmd/ada inspect --preset <preset>          # 看 fiber 是否 active、waterfall 是否登记
```

自动化用例覆盖四件事:放请求末尾且不叠加、`position="inline"` 的兜底位置、
重试/多步循环只保留一个时间块、注入后经 `control/update` 上报
`context/injected`（桌面落成「上下文注入 · 当前时间」行）。
