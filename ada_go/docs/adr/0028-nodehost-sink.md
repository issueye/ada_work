# ADR 0028:网络 provider 下沉 `ada_jsrt/nodehost`,bridge 改为调用

- 状态:**已接受**(2026-12-09 落地;实施记录见 §7)
- 日期:2026-12-09
- 复议日期:2027-03-31
- 相关:AGENTS §5.1/§12、[mmnode 设计](../../../ada_jsrt/docs/mmnode-design.md) §4.10、[ADR 0011](0011-node-network-direct.md)、[ADR 0012](0012-remove-seam-net.md)、[node-runtime-compat.md](../../../ada_jsrt/docs/node-runtime-compat.md)

## 1. 背景

`node:http`/`https`/`dns`/`net`/`tls` 与 `fetch` 都需要 `jsrt.Host` 的六个网络回调
(`HTTPDo` / `DNSLookup` / `NetDial` / `TLSDial` / `NetListen` / `TLSListen`)。它们现在只有一份实现,
在 **`ada_go/platform/bridge/node_net.go`**(427 行),由 `bridge` 装配给进程内插件。

mmnode 是第二个宿主,它同样要跑这些模块(设计 §4.10 的 B1),但**不能引用 `ada_go`**
(模块反向依赖;`ada_jsrt` 是 `ada_go` 的依赖,不是反过来)。于是只有三条路:

| 方案 | 做法 | 代价 |
|---|---|---|
| B2 复制 | mmnode 抄一份 | 两套 `node:http` 行为必然漂移(超时、字节上限、TLS 参数、DNS 记录格式);这些都是可观测的安全边界 |
| B3 不做 | mmnode 不支持网络 | 不能 `fetch` 的「mini node」价值折半,与 G2/G3 的目标冲突 |
| **B1(选)下沉** | 在 `ada_jsrt/nodehost` 实现一份,bridge 改为调用、删掉重复 | 一次跨模块搬代码;需要本 ADR |

## 2. 决策

1. 新增包 **`ada_jsrt/nodehost`**:把 `node_net.go` 的六个回调实现搬过去,签名保持与
   `jsrt.Host` 一致(它接受 `jsrt` 的类型:`NetConn`/`NetListener`/`TLSOptions`),因此
   `nodehost` 只依赖 `ada_jsrt/jsrt`,不反过来被 jsrt 依赖(依赖方向:宿主 → 执行层)。
2. 包内按传输拆文件:`http.go`(HTTPDo/HTTPS 与字节上限)、`dns.go`(DNSLookup 的记录形状)、
   `conn.go`(NetConn 包装、dial/listen、TLS)。行为**逐字保留**:
   - 4 MiB 响应/请求体上限、跳转次数、per-request 超时;
   - DNS 记录类型的 JSON 形状;
   - TLS 的 `ServerName`/`InsecureSkipVerify`/`ALPNNextProtos`;
   - `NetConn.Read/Write` 的 ctx 语义(取消即关闭)。
3. `ada_go/platform/bridge` 的 `node_net.go` 改为**调用 `nodehost`**:bridge 只保留
   「把 host 回调接到 `jsrt.Host` 字段」的装配代码,不再拥有实现。
4. `ada_jsrt/mmnode` 的 `Options.Host` 直接接 `nodehost`:mmnode 的网络模块因此与插件侧
   同一份实现(设计 §4.10 的「一份实现两处用」)。
5. **`fetch` 的出口判定不变**:仍由 `jsrt` 的 `netPolicy`(若无)与 `nodehost` 的直连实现决定;
   ADR 0011/0012 的结论(网络直连、无 `seam/net`/`net-guard`)不变。

## 3. 替代方案

| 方案 | 否决理由 |
|---|---|
| A. 复制进 mmnode(B2) | 两套实现漂移;而这里漂移的每一项(超时/上限/TLS 参数)都是安全可观测面,不是风格问题 |
| B. 让 `ada_go` 反向依赖 mmnode/ada_jsrt 的宿主层 | 模块方向反了:`ada_jsrt` 是底层库,不该被上层宿主「借壳」实现 |
| C. 抽成新的 `ada_net` 模块 | 第 6 个 `go.mod` + 一条新的 `replace`/发布/CI;现在只有两个消费者,收益为负 |
| D. 只在 bridge 里留实现,mmnode 通过 bridge 的 Go 包复用 | mmnode 就依赖 `ada_go`,与 B 同样反了方向 |

## 4. 影响面

- `ada_jsrt/nodehost` 新增约 450 行(预算 500,与 `ipc` 同档);`bridge/node_net.go` 从 427 行降到
  约 80 行(只剩装配与 `jsrt.Host` 字段映射)。
- `ada_go` 侧没有接口变化:`jsrt.Host` 的字段签名不动,行为逐字保留。
- 测试:现有 `node:http`/`dns`/`net`/`tls` 的端到端用例(`jsrt` 的 `net*_test.go`、`http*_test.go`,
  `bridge/webapi_test.go`)一条不改地保护这次搬迁;新增 `nodehost` 包内单测(字节上限、DNS 记录形状、
  TLS 参数透传)。
- `guard.ps1` 的依赖检查要补一行:允许 `ada_jsrt/*` 被 `platform/bridge` 引用(已是现状,
  仅补文档);`nodehost` 出现在 `plugins/*` 的 import 列表里属于违规(策略层不许直接开网络)。

## 5. 回滚方式

- 把 `nodehost` 的四个文件搬回 `bridge`,删除 `ada_jsrt/nodehost` 与 bridge 的调用;
  mmnode 的网络能力退回「未实现」(与 P2 之前一致)。
- 无持久化数据、无协议变化,`git revert` 一个提交即可。

## 6. 复议条件

- 出现第三个消费者(例如 `ada_chat` 的独立进程也要跑 JS 网络模块);
- 或网络模块需要**按策略**收口(逐主机白名单、审计)时 —— 那时要评估是否把策略放进
  `nodehost` 的 `Options`,而不是现在的「无策略直连」。

## 7. 实施记录(2026-12-09)

| 项 | 实际 |
|---|---|
| 新包 | `ada_jsrt/nodehost`(单文件 `nodehost.go` 443 行,预算 500):`HTTPDo`/`DNSLookup`/`NetDial`/`TLSDial` + `Bind(jsrt.Host) jsrt.Host` |
| 拆文件 | **未按 §2.2 的 http/dns/conn 三文件拆**:迁移后的实现是 443 行、三段边界清晰,拆成三个文件只会让 import 重复三遍;等它再长到一个文件读不动时再拆(预算内不拆) |
| `bridge` | `node_net.go`(427 行)删除;`plugin.go` 的 Host 字面量改成 `nodehost.HTTPDo/DNSLookup/NetDial/TLSDial`(只做装配) |
| `mmnode` | `localHost.host()` 用 `nodehost.Bind` 接线:与插件侧同一份实现;出网仍由 `Permissions.Net` 在 jsrt 的调用点判定 |
| 能力面 | **只搬 4 个回调**:`NetListen`/`TLSListen` 保持留空(服务端监听 v1 从未实现,这次搬代码不扩大能力面);真要做时按同一条路径加并同步 `node-runtime-compat.md` |
| 行为 | 逐字保留:4 MiB 正文上限、不跟随重定向(`http.ErrUseLastResponse`)、30s 默认超时、DNS 记录形状、TLS `ServerName/Insecure/ALPN`、`NetConn.Read/Write` 的 ctx deadline |
| 测试 | `nodehost_test.go` 8 条(GET/截断/重定向/协议拒绝/DNS 错误/dial+read/TLS/Bind 语义);`bridge` 的 `webapi_test.go`(fetch 取本地服务)一条不改地跑绿;`mmnode` 新增 3 条(fetch、node:http、`--deny-net` 拒绝) |
| 门禁 | `ada_go` `go test -p 1 ./...` 全绿;`ada_jsrt` `go test ./...` 全绿;`gofmt -l` 干净 |

**遗留**:`ada_go` 的 `platform/bridge` 仍 import `ada_jsrt/nodehost`(L2 基础设施互相引用,依赖方向正确);
`plugins/*` 不许 import `nodehost`(策略层不许直接开网络),由 AGENTS §5.1 的依赖禁令覆盖。