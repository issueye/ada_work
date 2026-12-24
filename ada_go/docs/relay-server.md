# 独立中继服务（ada-relay）

`ada-relay` 是给 A哒电脑端与移动端跨网络配对用的轻量 TCP 中继：两端都主动连它，
它只做握手鉴权、按房间配对与逐行转发 RPC 帧，**不装配 agent、不解析控制协议**。
它复用 `platform/host/relay`，与桌面「RPC 连接」的聚合出口和 `ada_mobile` 中继模式
使用同一套握手，不兼容旧的单 agent 直连方式。

```text
电脑端 ada rpc --relay tls://relay.example.com:17900 --room 办公室 -token 令牌
                              │ 主动注册为 agent
                              ▼
                    ada-relay（公网主机）
                              ▲
                              │ 主动注册为 client
手机端 ada_mobile → 我的 → 中继 → tls://relay.example.com:17900 / 办公室 / 令牌
```

## 与内嵌 `ada relay` 的关系

`ada.exe relay -listen 地址 [-token 令牌]` 仍保留，适合本机或可信内网的快速验证，
只有明文 TCP。独立 `ada-relay` 面向单独部署：

- 可只复制 `bin/ada-relay.exe`（或对应平台的 `ada-relay`）到服务器，不必部署整个桌面端；
- 支持命令行、环境变量与 JSON 配置文件，令牌可放环境变量，不必出现在进程命令行；
- 可选 TLS（TLS 1.2 及以上）与 HTTP 健康检查，支持房间数上限；
- 收到 Ctrl+C / SIGTERM 时关闭监听与所有在途连接，正常退出。

`build.ps1` 与 `package.ps1 -IncludeChat` 会自动把 `ada-relay` 编进发布包 `bin/`，
版本号与 `ada.exe` 同源，`ada-relay -version` 可核对。

## 快速开始

明文模式（仅可信网络或调试）：

```powershell
$env:ADA_RELAY_TOKEN = "请换成足够长的随机令牌"
.\bin\ada-relay.exe -listen 0.0.0.0:17900
```

电脑端在桌面插件「RPC 连接」选择「中继连接」，地址填 `relay.example.com:17900`，
房间号和令牌与手机端一致。非回环监听未设置令牌时程序拒绝启动（退出码 2）；令牌只做
访问控制，明文模式下仍可被链路上的人看到，公网请启用 TLS 或放在可信 VPN / SSH 隧道内。

### 启用 TLS

准备证书链与私钥（PEM）。证书须包含客户端连接时使用的主机名/IP，并由客户端信任的 CA
签发；自签证书不会被默认信任。例如用 `openssl` 为公网域名申请/生成证书后：

```powershell
$env:ADA_RELAY_TOKEN = "请换成足够长的随机令牌"
.\bin\ada-relay.exe -listen 0.0.0.0:17900 `
  -tls-cert C:\ada-relay\server.crt -tls-key C:\ada-relay\server.key `
  -health-listen 127.0.0.1:17901
```

客户端中继地址改为 `tls://relay.example.com:17900`（省略端口时补 `17900`）：

- 桌面端：`ada rpc --relay tls://relay.example.com --room 办公室 -token 令牌`，
  或在「RPC 连接」插件的中继地址直接填写带 `tls://` 的地址；配置会保留该前缀。
- 移动端：「我的 → 连接模式 → 中继」或客户端设置的中继地址填
  `tls://relay.example.com:17900`，令牌照常填写。

`tls://` 表示客户端与中继之间加密并校验服务端证书；中继令牌与 RPC 自身令牌校验都保留。
当前没有客户端到客户端的端到端加密，中继进程能读到透传的 RPC 内容，因此只应与自己
控制的电脑端配对。令牌错误、房间无电脑端等握手拒绝沿用 `relay.Error` 的错误码。

## 配置项

优先级：**命令行参数 > 环境变量 > `-config` 文件 > 默认值**。

| 命令行 | 环境变量 | 配置文件字段 | 说明 |
| --- | --- | --- | --- |
| `-listen host:port` | `ADA_RELAY_LISTEN` | `listen` | 必填；监听地址，非回环地址必须有令牌 |
| `-token 令牌` | `ADA_RELAY_TOKEN` | `token` | 电脑端与手机端共用的访问令牌；建议用环境变量，文件保存时权限收紧到仅服务账号可读 |
| `-max-rooms N` | `ADA_RELAY_MAX_ROOMS` | `maxRooms` | 同时保留的房间数上限，正整数，默认 `256` |
| `-tls-cert 文件` | `ADA_RELAY_TLS_CERT` | `tlsCert` | TLS 证书 PEM；必须与私钥成对出现 |
| `-tls-key 文件` | `ADA_RELAY_TLS_KEY` | `tlsKey` | TLS 私钥 PEM |
| `-health-listen host:port` | `ADA_RELAY_HEALTH_LISTEN` | `healthListen` | 可选健康检查 HTTP 监听；留空不启用 |
| `-config 文件` | `ADA_RELAY_CONFIG` | — | JSON 配置文件路径 |
| `-version` | — | — | 打印版本与提交后退出 |
| `-h` / `-help` | — | — | 打印用法 |

JSON 配置示例（未知字段、重复 JSON 对象会直接报错，防止笔误被静默忽略）：

```json
{
  "listen": "0.0.0.0:17900",
  "maxRooms": 256,
  "tlsCert": "server.crt",
  "tlsKey": "server.key",
  "healthListen": "127.0.0.1:17901"
}
```

配置里的相对证书/私钥路径按**配置文件所在目录**解析；环境变量或命令行给出的路径按
调用时工作目录解析。示例故意不写 `token`，建议通过 `ADA_RELAY_TOKEN` 注入；如写进
配置文件请限制文件权限。

退出码：`0` 正常退出（含 `-version`/`-h`），`1` 监听、证书加载或运行期失败，
`2` 参数或配置非法（缺少监听、对外无令牌、房间上限非正、TLS 只配了一半等）。

## 健康检查

配置 `-health-listen 127.0.0.1:17901` 后，`GET http://127.0.0.1:17901/healthz`
与 `/readyz` 返回 `200 {"status":"ok"}`；`HEAD` 只返回状态行；其它方法返回 405，
其它路径返回 404。它只表示中继进程正在监听并可接受连接，不暴露房间名、令牌或在线人数，
也没有鉴权，建议只绑回环或内网地址。健康监听启动失败时中继不会继续运行。

## 转发语义与边界

- 每个房间最多保留最新的一台电脑端与一部手机端；同角色重连会关闭旧连接并由新连接接管。
- 手机断开后电脑端保持在线，可随时用同一房间与令牌重新接入；电脑端离线会关闭该房间的
  手机连接并删除空房间。全部房间表在内存里，中继重启后两端需重新连接；没有离线消息、
  房间查询或跨实例共享状态，多实例部署需由外部按房间做一致性路由。
- 房间号 1–64 个字符、不能含换行/NUL；握手单行上限 8 KiB，RPC 单帧上限 8 MiB。
- 中继只转发非空行，不修改内容，不保存历史；手机未接入时电脑端下行帧会被丢弃（RPC
  请求-响应模型由客户端重发恢复）。明文/ TLS 均不改变这一语义。
- `ada-relay` 与内嵌 `ada relay` 使用相同的明文握手；启用 `-tls-cert/-tls-key` 后
  该端口只接受 TLS，不要再让旧客户端以明文连它。

## 部署建议

- 使用专门的非特权账号运行，只开放中继端口（默认 TCP `17900`）和防火墙允许的
  管理入口；健康检查端口、配置文件、私钥不给公网。
- 公网部署启用 TLS，令牌使用高强度随机值并定期轮换；不要把令牌写进命令行历史、日志或
  工单。日志只记录房间名与上下线/读写错误，不打印握手原文和令牌。
- 让 systemd、supervisord 或容器负责拉起并采集 stderr 日志；正常停服发 SIGTERM。
- 房间上限按内存与并发规模设置。每个房间只保留连接与缓冲，不存储 RPC 内容；不要拿它
  当消息队列或文件服务器。

## 验证

- `ada_go/platform/host/relay/tls_test.go`：`tls://` 地址归一、受信任根证书下双向透传、
  自签证书默认被拒绝、TLS 内仍执行令牌校验。
- `ada_go/cmd/ada-relay/main_test.go`：参数/配置/环境变量优先级、未知配置字段拒绝、
  明文转发、房间上限 `room_limit`、健康检查 GET/HEAD/POST、TLS 实际握手与转发、
  日志不泄露令牌、取消时优雅退出。
- `ada_go/platform/host/relay/server.go` 的 `closeAll` 改为持锁快照并标记关闭，
  修复关闭服务器与客户端下线并发时的数据竞争及关闭后的孤儿注册。
- 回归：`go test -race ./platform/host/relay ./cmd/ada-relay`、桌面
  `ada_chat/internal/bot` 的 RPC 连接测试；完整发布包通过包内自检。
