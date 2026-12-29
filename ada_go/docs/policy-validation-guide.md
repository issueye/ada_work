# policy/validation-guide — 验证闭环发现与说明（下沉批C）

> 实现：[plugins/policy/validation-guide](../plugins/policy/validation-guide/validation_guide.go)；
> 共享口径：[platform/validation/discovery.go](../platform/validation/discovery.go)。

## 1. 它是什么

原桌面宿主 `validation_loop.go` 的两件事迁到 agent 层：

- **发现**：扫描工作区根 + 一层子目录的项目标记文件
  （`go.mod`/`package.json`/`Cargo.toml`/`pyproject.toml`/
  `pytest.ini`/`setup.py`/`Makefile`），按固定白名单模板
  给出验证命令（多模块带 `cd "<dir>" &&` 前缀）；
- **说明**：机器人主轮（带任务契约 Brief）每步请求经
  `llm/request` waterfall（优先级登记 135）尾注入
  【验证闭环】段，文案与原宿主 preamble 段逐字一致
  （去掉段自带前导换行），并经 `context/injected`
  （来源「验证」）上报宿主过程行，每轮只报一次。

发现结果按（会话，轮）缓存：一轮只扫一次（与原宿主每轮
preamble 扫描一次同频），尾段文本轮内稳定；下一轮重扫，
轮内新建标记文件下一轮才发现。

## 2. 边界（判定权不下放）

- 本插件只发现命令、拼说明，**不判 verified**：验证结局
  与契约条目完成判定仍在宿主（`ada_chat`
  `validation_classify` 严格口径 + 模块锚点归一），完成
  核对小结在 `completion-audit`。插件缺失只失去发现与
  说明注入，判定不降级。
- 发现模板与两侧分类同源对账：`platform/validation`
  `Templates` 是单一清单，发现发出的每条模板（根形态与
  cd 子模块形态）必须被 agent 严格分类
  （`StrictScopes`，completion-audit 用）与宿主判定
  （`classifyValidation`）都认作验证，两侧各有等价测试
  对同一清单守漂移。
- 扫描经 `seam/fs` 虚拟路径 `/workspace`（装饰器链同一
  授权面），不碰宿主路径。`fs` 是可选依赖：最小 preset
  （如 examples/rpc 回放线）没有 seam-fs 时插件照常装配，
  发现明示根不可读，不让整组不可装配。只在带 Brief 的会话注入，
  AGENT/子代理/直连会话不注入，不扩大口径。

## 3. 安全防御（与原宿主等价迁移）

- 命令只能来自固定模板：`package.json` 只认
  `typecheck`/`lint`/`test` 三个脚本名存在与否，
  `Makefile` 只认 `test` 目标存在与否，仓库脚本内容
  永不进命令文本。
- 子目录名净化（`validation.SafeDirName`）：控制字符、
  bidi/零宽格式字符、双引号内仍展开的字符
  （`"` `$` `` ` `` `%` `!` `\` `/`）、拉丁与西里尔/希腊
  同形混排一律不发现并明示；空格/`&` 等双引号引用为
  字面量；`-` 开头目录加 `./` 前缀防 `cd` 选项切 HOME。
- 符号链接：指向工作区内的子目录照扫；指向工作区外的
  由 fs 授权层拒绝（`Stat` denied），不纳入发现并明示
  （运行其 test/lint 等于执行工作区外项目代码）；断链
  静默跳过，其它不可解析明示。`seam/fs` List 条目新增
  `KindSymlink` 区分链接条目，目标类型由 Stat 回答。
- 标记文件防御：只读普通文件且限量（package.json
  1MiB、Makefile 256KiB），目录/FIFO/设备/坏 JSON/超限
  明示未发现不静默；`fs-local` 非普通文件不打开
  （Stat 报 `other`、Read 明示拒绝、类型探测不 open
  FIFO），发现不会阻塞在仓库内容上。
- 漏发现一律明示：超扫描上限（64 个子目录）、危险目录
  名、外部链接、隐藏模块带标记、根不可读/条目过多，
  都进说明的「注意:」段，不静默漏模块。

## 4. 降级与 preset

- 只进 rpc 线（`examples/rpc` + 发布 `rpc-release`）：
  带契约的机器人主轮才注入，headless 此前无此段不扩大；
  手动 enable 仍可启用（无 Brief 不注入）。
- 降级登记自声明 + 宿主种子（order 70）：缺失/停用时
  preamble 明示没有发现命令与注入、靠自觉找验证方式，
  横幅/footer 逐项点名；装载未知不断言。
- 配置 `inject`（默认开）：关闭后不注入任何验证文本。

## 5. 测试

```powershell
go test ./plugins/policy/validation-guide/ ./platform/validation/ ./plugins/provider/fs-local/
cd ../ada_chat; go test ./internal/app/ -run "TestDiscoveryTemplatesHostClassified|TestRobotPolicy|TestToolDiscipline"
```

覆盖：根/多模块发现与文案等价、固定脚本名白名单、隐藏/
node_modules/二层不扫、无契约不注入、同轮缓存下一轮
重扫、外部/区内/断链符号链接、危险目录名与负号目录、
FIFO/目录/坏 JSON/超限标记、超扫描上限明示、模板两侧
分类对账。Windows 符号链接/FIFO 真机未验（测试跳过）。
