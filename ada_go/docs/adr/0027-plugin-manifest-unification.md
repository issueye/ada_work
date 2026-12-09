# ADR 0027:插件清单单一并集 struct + 双校验器(`ada_go` 与 `ada_t` 共用)

- 状态:已接受(2026-12-08)
- 日期:2026-12-08
- 复议日期:2027-06-30
- 相关:AGENTS §5.3/§5.4、[ADR 0019](0019-ui-plugin-integration.md)、
  [`docs/protocol-and-plugin-unification.md`](../../../docs/protocol-and-plugin-unification.md) §2

## 1. 背景

`plugin.json` 是 `ada_go`(agent 运行时)与 `ada_t`(桌面渲染)之间的数据契约,
但今天有**两份 struct、两份 Validate**:

| 位置 | 行数 | 角色 |
|---|---|---|
| `ada_go/platform/plugin.Manifest` | 320(含加载器) | agent 侧:kind/entry/artifact/inject/caps/engines/activation |
| `ada_t/plugin.Manifest` | 366 | 桌面侧:ui 段/旧清单归一/签名 |

实测分叉只有 5 个字段(`description`/`publisher`、`deps`、顶层 `capabilities`/`slots`/
`sha256`/`signature` 只有 `ada_t` 认;`activation`/`engines` 只有 `ada_go` 认),
其余 15 个字段两边完全一致。但后果是硬的:

1. **两边都开 `DisallowUnknownFields`**:任何一份「并集清单」到了对方那里都是解析失败,
   所以「一份包、两个运行时」今天只能靠字段互斥来成立。
2. `ada_t/plugin.go:191-193` **无条件要求 `ui` 段**,导致 72 个 `ada_go` 清单里
   没有一一个能被 `ada_t` 直接解析;`ada_chat/internal/plugins/host.go:319-336`
   只好用 `map[string]json.RawMessage` **第三次解析**同一份文件来分类。
3. `id`/`version` 正则、`digest` 格式在两份里各写一遍,已经出现过改一边忘一边的风险。

## 2. 决策

1. **一份并集 struct**:在独立 module `ada_plugin` 里定义 `Manifest`(通用字段 + legacy 字段),
   `ada_go`/`ada_t` 各自用 `type Manifest = ada_plugin.Manifest` 别名,不再声明自己的字段。
   标识符与 JSON 标签逐字沿用现有两份的并集,`DisallowUnknownFields` 保留不动。
2. **两个校验器,不合并语义**:
   - `(*Manifest).ValidateAgent()`:`kind∈{go,ts,ui}`、`id`/`version` 形状、
     `kind=ui` 的约束、`entry/artifact` 规则、`activation` 取值、`digest` 格式、
     **legacy 字段出现即拒绝**(agent 清单不许写 `deps`/`capabilities`/`slots`/`sha256`/`signature`)。
   - `(*Manifest).ValidateUI()`:旧清单归一(`Normalize`)、`kind=ui` 约束、`ui` 段调用
     `Spec.Validate()`、legacy 的 `deps`/`sha256` 形状。
3. **只有 `ada_go` 才有的语义留在它的包装层**(`ada_go/platform/plugin.Validate`):
   `caps.Parse`、`version.ParseConstraint`、`caps.ValidTrust`、`provide`/`inject` 的重复与自依赖。
   理由:这些规则依赖 `ada_go` 的 `platform/caps` 与 `platform/version`,而 `ada_plugin`
   是被 `ada_go` 依赖的独立 module,**依赖方向不允许反过来 import**。把它们复制进 `ada_plugin`
   会制造第二套信任词表与第二套 semver 约束实现,正是本 ADR 要消除的那类分叉。
4. **`ada_t` 删除「无条件要求 `ui` 段」**,改为按字段判断:`kind:"ui"` 必须有 `ui`;
   其它 kind 允许没有 `ui`(后端插件清单自此可被桌面解析,但桌面只装载有 `ui` 段的)。
5. **保留「带 `ui` 段的插件必须在 `caps` 里声明 `ui`」**:`docs/protocol-and-plugin-unification.md`
   §2.6 P2 写的是连这条一起删,但 ADR 0019 与 AGENTS §5.4 明文规定这条,且本方案
   §4 对 0019 的修订只补「内置 UI 插件也走 plugin.json」、不改规则。按 AGENTS「红线优先于文档」,
   本 ADR 保留该规则;真正的阻塞点是第 4 条,删它也解锁不了任何真实清单。
6. **预算调整**:`ada_plugin` 从 ≤550 提高到 **≤800**(原口径是「只放 ui 段/产物摘要/签名信封」,
   现在它承担整份清单契约)。超出原预算的部分由本 ADR 授权,复议日期同上。

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 由一份 schema 生成两份 struct | 引入代码生成步骤 | 生成物是第二真相源:字段注释、`json` 标签、校验器的差异仍然要手写;还多一条构建链 |
| B. 保持两份 struct,只补三行 | 删 `ada_t` 的无条件 `ui` 要求 | 只解决 `hasUI()` 三解析,不解决「一份清单两边解析结果不同」;5 个字段的互斥仍然在,下一次加字段继续分叉 |
| C. 把 `caps`/`version` 规则也搬进 `ada_plugin` | 统一到一个 `Validate` | 复制信任词表与 semver 约束解析,产生两套实现(见决策 3) |
| D. 连装配层(`assemble` 服务依赖图、桌面槽位挂载)也统一 | 一个大装配器 | AGENTS §4-3:槽位是界面概念、装配是服务依赖,语义不同;统一会让 host 长出业务 |

## 4. 影响面

- 新增 `ada_plugin/manifest.go`(并集 struct、`Normalize`、UI 访问器、两个校验器),
  删除 `ada_t/plugin.Manifest` 的字段声明与 `ada_go` 的同名字段声明;`plugin.Inject`
  改为别名,`plugin.Contribution` 保留为 `ap.Slot` 的别名。
- 新增跨模块 golden:`ada_plugin/testdata/manifest/` 下 4 份 fixture(全栈并集 / 纯 UI /
  只有后端 / 旧清单),由 `ada_plugin`、`ada_go`、`ada_t` 三个测试同时读取并解析,
  证明「同一份文件两侧都能解析并通过各自校验器」。
- `ada_chat` 删除 `hasUI()` 第三次解析,改用 `plugin.Load` 后按 `UI != nil || kind == "ui"`
  判断(文件读取从 2 次降为 1 次)。
- 门禁:`ada_plugin`、`ada_go`、`ada_t`、`ada_chat` 的 `go build ./... && go test ./...`;
  `guard.ps1` 的行预算按新口径(800)通过。

## 5. 回滚方式

- 单提交 `git revert`:两份 struct 与各自 `Validate` 恢复,`ada_plugin/manifest.go` 删除。
- 无数据迁移:已有 `plugin.json` 一个字节都不用改(并集 struct 是字段超集,
  且 legacy 字段在 agent 侧仍被拒绝,严格性不下降)。
- 签名信封(`ada_plugin/envelope.go`)与本 ADR 无关,回滚不影响已签名插件。

## 6. 复议条件

- 2027-06-30 前若出现第三份清单解析者(例如 `ada_jsrt/mmnode` 要报告插件能力),
  先评估它能否直接引用 `ada_plugin.Manifest`,而不是再写一份;
- 若要为 `caps` 增加新信任等级(`caps.ValidTrust` 的语义),必须同时评估
  是否要把该词表也搬进 `ada_plugin`——那会让决策 3 反转,需要新 ADR。

## 7. 补充:caps 与 ui 段正交(2026-12-09)

**决策**:删除 `带 ui 段 ⇒ caps 含 ui` 这条校验(两个校验器各一处)。

**为什么**:它把两件正交的事绑在了一起——
- `caps` 是**资源授权**:`assemble` 会按它卡信任等级,而 `Requirement("ui")` 要求 `verified`,
  磁盘上的 TS/Go 插件却一律被 `ApplySourceTrust` 降为 `third-party`;
- `ui` 段是**界面存在性**:桌面宿主的 `LoadRoots` 只按 `UI != nil` 过滤。

绑在一起后「在 `plugins/` 里放界面」与「能被 agent preset 装配」互斥,直接后果是
`ada inspect --preset examples/agent/agent.preset.json` 报
`插件 "session-stats" 的 trust "third-party" 不足以持有能力 "ui"(需要 "verified")`。
既有代码早就知道这件事(packaging.md:148 要把 UI 插件移出 `plugins/` 才能过 `ada check`),
但那是个绕法,不是理由。

而 `caps["ui"]` 的本意(安装同意页提示「这个插件会往界面里放东西」)不需要这条耦合:
同意页读的就是 `ui` 段本身;`install.VerifyDir` 也已按 `kind`/`ui` 分支校验产物。
grep 全仓:**没有任何代码读取 `caps["ui"]` 做展示**。

**代价**:签名的语义更单一了——`ui` 段不再能借 `caps` 提高自己的信任要求。
如果未来确实需要「有界面的插件必须被更严格地签名」,应新增一项显式策略
(例如 `install` 的 `RequireSignature` 对 `UI != nil` 生效),而不是复用资源授权词表。

**影响面**:`ada_plugin.ValidateAgent`/`ValidateUI` 各删一段;6 个内置 UI 插件的清单
(`mcp-client`/`session-stats`/`schedule-helper`/`ask-helper`/`task-helper`/`todo-panel`)
去掉 `caps:["ui"]`;两份断言该规则的测试反转为「正交」断言。

**回滚**:恢复两处校验与清单里的 `caps:["ui"]` 即可;无数据迁移
(`ui` 段本身没变,签名信封不受影响)。
