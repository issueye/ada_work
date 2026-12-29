# `policy/tool-exposure`：工具暴露裁剪与逃生口补齐

> 契约性质：本文件是 `policy/tool-exposure` 的行为契约。改行为先改本文，再改代码与测试。
> 背景与名单理由见 [tool-exposure.md](tool-exposure.md)。

下沉批 D 把原 `core/agent-loop` 的 `toolsCompact`/`toolsExpose`
配置裁剪（`compactTools`）与 `tool_find`/`tool_exec` 逃生口补齐
迁为独立 policy 插件。循环只组全量工具面；裁剪是 preset 组合
决定的策略，不再焊在循环里。

## 配置

```json
"patch": {
  "tool-exposure": { "toolsCompact": true, "toolsExpose": ["read_file", "..."] }
}
```

键名与下沉前 `agent-loop` 配置同名、只换归属。旧 preset 的
`patch.agent-loop` 两键在 preset 展开时自动迁移到
`patch.tool-exposure`（`platform/preset`，现行配置优先、旧键
删除）；新生成 preset 直接写新归属。名单单一事实源仍是
`scripts/tool-expose.json`（发布打包运行时读、示例 preset 由
`tool-expose-gen` 生成）。

## 行为

- `llm/request` waterfall 优先级 **205**（登记表
  `seam/llm.PriorityToolExposure`）：高于 `robot-tool-face`
  （200）、低于 `tool-discipline`（210，只改 Messages）。
  顺序即等价性：先裁到暴露名单+逃生口，机器人面再在其上
  收窄/展开，`tool-helper`（90）最后按最终面派生隐藏集索引
  ——与下沉前「循环先 compact、waterfall 再收窄」逐字等价，
  含输出顺序（注册表顺序过滤）。
- **逃生口不变量**：`toolsCompact` 开启时，只要
  `tool_find`/`tool_exec` 在注册表 `List`（当前 scope）里，
  裁剪后必在面内——名单漏写自动补、上游插件从请求里删掉也
  按注册表元数据补回原位。scope 外的逃生口不补（子代理范围
  是安全真相，裁剪只少给不多给）。名单内普通工具被上游删除
  不复活，只有逃生口有补齐保证。
- 名单外名称（拼错、插件禁用）安静忽略，不回退全暴露；
  请求里不在注册表的合成 schema 只在名单内保留。
- 只改 schema 面：不注册 Guard、不改 `tools.Scope`、不拦截
  执行。模型猜中隐藏工具名照常执行（scope/guard/审批/超时/
  caps 全生效），裁剪是上下文优化、不是安全边界。
- 读注册表失败时本步不裁剪（全暴露）并 warn，不把请求裁成
  空面锁死模型。

## 三态

| 状态 | 工具面 | 明示 |
|---|---|---|
| 等价：插件在场 + `toolsCompact=true` | 名单+逃生口（机器人会话再经 robot-tool-face 收窄/展开） | — |
| 降级：插件缺失/停用 | 全暴露（全部 schema 直接进请求，工具索引无隐藏集） | 降级登记自声明+宿主种子（order 80）：插件列表补行、横幅、preamble 明示全暴露 |
| 显式关闭：插件在场 + `toolsCompact=false` | 全暴露 | preset 显式选择，不算降级 |

preset 分档：裁剪下沉前在全部发布线生效，故 `tool-exposure`
进 `$agentBase`（agent/http/real/workspace/rpc 全线）与
`examples/agent`、`examples/rpc`，不只进 rpc 线。自定义旧
preset 用 enable 白名单且未加 `tool-exposure` 时走降级态，
在 enable 里加上即恢复等价。

## 测试

| 测试 | 覆盖 |
|---|---|
| `plugins/policy/tool-exposure/tool_exposure_internal_test.go` | 名单保留/裁剪/逃生口自动补与上游删除补回原位/拼错忽略/scope 外不补/合成 schema |
| `plugins/policy/tool-exposure/tool_exposure_test.go` | 真 agent-loop 三态等价/降级/显式关闭、与 robot-tool-face 组合默认/展开面、逃生口上游删除端到端补齐 |
| `platform/preset/preset_test.go` | 旧 patch 键迁移、插件缺失不报错、幂等 |
| `scripts/tools/tool-expose-gen/main_test.go` | 单源一致性、agent-loop patch 无旧键残留 |
