# policy/context-inject(工作区上下文注入）

> 把工作区里的说明文件拼成一段「工作区上下文」,追加到 system prompt;头部按会话冻结,文件中途变化只在请求尾部短提示,不废前缀缓存。
> 契约面：[seam-api.md](seam-api.md)（`llm/request` waterfall）；同类策略参考
> [seam-fs.md](seam-fs.md)（装饰器链）与 [plugin-authoring.md](plugin-authoring.md)（插件规范）。

## 1. 范围

```
plugins/policy/context-inject/   监听 llm/request,把文件内容并入第一条 system 消息(TS)
```

它解决的是「模型不知道项目约定」：AGENTS.md / README.md 里的规则、目录说明、
命令约定，不必每次让用户粘贴。**不是**记忆、不是检索、不是门禁。

## 2. 配置

| 键 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `title` | string | `工作区上下文` | 注入段的标题(`## <title>`) |
| `files` | string[] | — | 工作区相对路径;`/workspace` 前缀可省,也接受绝对 fs 路径 |
| `text` | string | — | 直接注入的静态文本;预算分配排在 AGENTS.md 之后、其余文件之前 |
| `maxBytes` | int | 32768 | 整段注入的上限(字节);小于 256 时按 256 处理 |
| `discoverAgents` | string\|bool | `"root"` | AGENTS.md 发现档位:`"root"`(默认)只识别工作区根;`"nested"` 根 + 一层子目录(跳过隐藏/`node_modules`/`dist`/`vendor`/`target`,上限 8 份,超出点名未注入);`false` 关闭发现、只读 `files`。旧配置 `true` 视为 `"nested"`(旧语义即层级发现),未配置按新默认 `"root"`;`nestedAgents: true` 是 `"nested"` 的别名,`discoverAgents` 显式配置时以它为准 |

```json
{ "context-inject": { "title": "项目约定", "files": ["AGENTS.md", "docs/architecture.md"], "maxBytes": 16384 } }
```

## 3. 行为

- 监听 `llm/request` waterfall(`Priority = 200`),把内容**追加**到第一条 `system`
  消息的文本块;没有 system 消息时前置一条。
- **位置放在头部是因为内容稳定**：工作区说明文件整段会话不变，留在缓存前缀里只付一次
  全价。易变内容（记忆召回、后台结果、会话回顾）走 `appendSystemSection` 追加到
  请求末尾，见 [plugin-authoring.md](plugin-authoring.md) §4.1。
- 文件通过 `fs` seam 的**装饰器链**读取：沙箱、workspace、caps、审批照常生效;
  读不到（不存在 / 被策略拒绝）就**跳过**,不往对话里塞错误,也不让整轮失败。
- 注入内容是**派生数据**：不进 session、不进模型可见事实;文件变化下一轮就生效。
- **AGENTS.md 识别与层级**：默认只识别工作区根的 `AGENTS.md`;子目录发现须显式
  `discoverAgents: "nested"`(根 + 一层子目录,如 `ada_go/AGENTS.md`),更深层靠模型进目录时
  `read_file`。`root` 档注入段明示子目录 AGENTS.md 未自动注入、进子目录前先读;`nested` 档
  明示优先级:用户当轮指令 > 机器人设定(SOUL.md/Instruction)> 深层 AGENTS.md(只约束其目录
  范围)> 根 AGENTS.md > README,冲突深层优先。AGENTS.md 是项目约定,不覆盖安全与审批边界。
  机器人与 AGENT 两模式同口径(本插件在 agent 运行时层,与桌面 ExecMode 无关)。
- **预算与清单一致**：`maxBytes` 按 AGENTS.md > 静态 `text` > 其余文件逐段分配,尾部明示
  预留预算不被正文挤掉;被截断、整段未注入、超发现上限的文件都在注入文本尾部逐个点名
  (清单过长时退化为计数),上报界面的注入清单只含实际进入最终文本的文件、截断/未注入附注,
  不冒充已注入。预算小到优先级注记装不下时注记退化为只有标题,不饿死正文。
- **变更感知与缓存**：头部按会话冻结(保前缀缓存),文件改动只在请求尾部短提示并指明实际
  注入文件,模型需要新版时 `read_file` 重读;新会话读最新版。每轮 `llm/request` 先列目录
  算清单签名(候选文件 size+mtime、nested 时的子目录集合),签名不变复用上次拼好的文本、
  不重读文件;列目录失败、候选在 `/workspace` 外、文件在却读失败时不缓存、每轮重试。

## 4. 不变量

| 不变量 | 理由 |
|---|---|
| 只改写请求,不阻断 | 门禁必须走装饰器/guard（AGENTS P7）;注入失败不应让对话失败 |
| 只并进第一条 system | 多家 OpenAI 兼容端点对多条 system 的拼接方式不一致 |
| 不读 secret | 注入的是项目说明,不是凭证 |
| 有上限 | prompt 预算有限,不能因为一个大文件把整轮挤爆 |

## 5. 已知边界

1. AGENTS.md 默认只发现根目录;`nested` 也只到一层子目录,不全仓递归（要目录摘要请用 `workspace-helper` / `text-helper`）;
2. 不按 token 精确计量,`maxBytes` 是字节近似;
3. 缓存签名是 size+mtime:同尺寸改内容且 mtime 被恢复(如 `touch -r`)时变更感知会漏检,下一次 size/mtime 变化才刷新;
4. 依赖 `fs` 服务；没有 fs 时只能注入 `text`。

实现是 TS（[plugin.ts](../plugins/policy/context-inject/plugin.ts)）：读取直接走
宿主的 `ada:fs` 贡献者（经 `__adaHost.dispatch`，同一条策略链），不静态 import `ada:fs`——没有 fs
的 preset 里该模块不会注册，静态导入会让插件装配失败。

> **界面可见性**：每会话首次注入时经 `control/update`(`kind:"context/injected"`,source=标题、text=实际注入文件清单,截断/未注入/超发现上限附注)上报宿主,桌面聊天出现「上下文注入」行可核对注入了哪些 AGENTS.md;上报失败不影响本轮。

## 6. 验证

```powershell
go test ./platform/bridge -run TestJSContextInject -v
# 在一个启用了 context-inject 的 preset 上:
go run ./cmd/ada plan --preset <preset>             # 看它在顺序里
go run ./cmd/ada inspect --preset <preset> --chain  # 装饰器链
```
