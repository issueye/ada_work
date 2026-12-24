# computer 能力:已收进 computer_use 独立进程

> 已移除:`seam-computer` / `computer-win32` / `computer-guard` 三个插件及 builtin
> 注册已删除。它们自 `computer-helper` 工具移除后无工具消费者、不在任何 preset;
> 真实通道是独立进程 `plugins/computer_use` + `ada_go/plugins/ui/computer-use`
> 的 `computer_*` 工具经 `host.computer.*` RPC。旧 preset 引用三 id 时,preset
> 展开会报错并给出迁移提示(改用 `computer-use`、删除 guard 配置)。
> 本文保留为移除说明与授权判定记录;历史实现见 git。

## 现行分层

```
model ──tool_call──▶ ui/computer-use 的 computer_* 工具
                        │ host.computer.* RPC(宿主审批链在此判定)
                        ▼
                    plugins/computer_use 独立进程
                        │ internal/screen:契约类型 + Win32 GDI 抓屏
                        ▼
                    截图 base64 返回宿主,图片块进模型上下文
```

屏幕契约类型(Monitor/Region/Request/Capture/Screen)与 GDI 抓屏实现原属
seam/computer 与 provider/computer-win32,现收进
`plugins/computer_use/internal/screen`,不再经插件装配;非 Windows 平台调用
返回 EUNIMPLEMENTED。

## 截屏授权(原 computer-guard 判定,现由宿主审批链承担)

截屏读到的是用户眼前的一切,比读工作区文件敏感,默认要问。判定顺序保留
原 guard 思路:完全权限档不问;其余每会话首次截屏问一次,本会话授权后不
再问;没有审批通道、被拒绝或超时一律 fail-closed 不截屏。列显示器不涉及
屏幕内容,直接放行。
