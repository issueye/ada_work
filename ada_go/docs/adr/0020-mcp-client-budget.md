# ADR 0020:MCP 客户端单插件预算例外

> 状态：**已接受(临时例外)**；复议日期 **2027-06-30**。

## 背景

`plugins/provider/mcp-client` 要做两件事,但它们共用同一套 MCP 生命周期:

1. JSON-RPC 2.0 请求/响应、pending 表、id 兼容(stdio 与 HTTP 共用);
2. stdio 子进程传输(一行一个 JSON、stderr 日志、退出清理);
3. Streamable HTTP 传输(POST、`Mcp-Session-Id`、JSON/SSE 两种响应、协议版本协商);
4. initialize / tools/list 分页 / tools/call / content 映射 / 凭据展开 / fail-fast。

非测试实现约 900 行,超过 AGENTS §5.3 的单插件 800 行预算。

## 决策

给 `mcp-client` 一个**单插件预算例外**,上限 1000 行(仅实现代码,不含测试):

- 传输与协议生命周期必须留在同一个插件内:stdio 与 HTTP 的 pending/代码映射
  共用,拆包会把同一份状态机拆成两半,增加“两个实现不一致”的风险;
- 仍然只做一件事:MCP 客户端;不接 resources/prompts/sampling,不接 ACP
  `mcpServers`,不把重连/守护塞进来;
- 超过 1000 行或出现第二个职责(例如把 ACP 的会话级 server 也塞进来)时,
  必须重新拆分或再写 ADR。

## 替代方案

1. **只做 stdio**:能进 800 行,但会丢掉 HTTP MCP server(大量远端 server 只提供
   Streamable HTTP),与“客户端支持”的目标不符。
2. **拆成 `mcp-transport` + `mcp-client` 两个插件**:传输不是插件(它不消费
   seam,也没有独立生命周期),拆出去会制造一个只为内部调用的伪插件。
3. **把 MCP 客户端塞进 `control-acp`**:ADR 0017 已明确拒绝;ACP 适配层是
   “协议映射”,MCP 是“工具来源”,职责不同。
4. **放到 `platform/` 基础设施**:MCP 是可选能力,不是所有宿主都要装;放
   `platform/` 会让所有产品背这个依赖。

## 影响面

- 只影响 `mcp-client` 的代码预算与文档;不改变 kernel/seam 契约。
- 发布包仍按 builtins 清单生成 `plugins/mcp-client/plugin.json`。
- 预算检查以 `wc -l` 的非测试 Go 文件为准;测试不计入。

## 回滚

删除 `plugins/provider/mcp-client` 与 builtins 注册即可;它不提供 seam 服务,
不影响其它插件。或者退回“只做 stdio”的版本,把预算降回 800 行以内。

## 复议

2027-06-30 前复查:

- 是否仍然只有 tools 一个职责;
- 是否出现了 resources/prompts/重连等第二职责;
- 是否能通过拆分 transport 子包把实现压回 800 行。
