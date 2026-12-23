# mcp-client

MCP(Model Context Protocol)客户端:按 preset 的 `mcp-client` 配置连接 stdio 或
Streamable HTTP 的 MCP server,把 `tools/list` 注册进 `tools` seam,调用时转发
`tools/call`。工具名形如 `mcp__<server>__<tool>`。

```json
"patch": {
  "mcp-client": {
    "servers": {
      "filesystem": {
        "command": "npx",
        "args": ["-y", "@modelcontextprotocol/server-filesystem", "/workspace"]
      },
      "remote": {
        "url": "https://mcp.example.com/mcp",
        "headers": { "Authorization": "Bearer ${MCP_TOKEN}" }
      }
    }
  }
}
```

- 凭据用 `${VAR}` 展开(经 `ada:env.expand`),不写进 preset;stdio 经 `ada:shell.open`
  走 shell seam(沙箱/shell-guard 策略生效),子进程拿到 shell-local 受管环境加显式 `env`。
- 没有显式 `servers` 时默认读工作区 `.ada/mcp.json`(CLI 只把该文件本身加入只读白名单);A哒 设置里的
  「MCP 服务器」页写同一个文件,保存后重启机器人进程生效。
- 连接/初始化/列工具失败会 fail-fast,不静默跳过。
- 工具调用仍受 `tools.Registry` 的 guard/approval/timeout 链约束。
- A哒 的 MCP 管理页支持列出/新增/删除/启停 server，并可为 HTTP server 逐项添加、修改、删除
  请求头：已有请求头会读回编辑框，值支持 `${VAR}` 引用环境变量，保存后重启机器人进程生效。
  stdio env 等其余字段仍可在页外直接编辑同一个 JSON。

完整范围、已知边界与测试见 [docs/mcp-client.md](../../../docs/mcp-client.md)。
