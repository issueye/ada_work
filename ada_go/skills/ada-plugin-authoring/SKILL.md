---
name: ada-plugin-authoring
description: 创建插件/做个插件/新建插件/写个插件/加个面板/加个卡片/加个界面/加个工具/写个工具/给机器人加功能/做个检查面板/改插件/修改已有插件/插件不生效/面板不出现/工具看不到时必读：先读本技能再动手，第一步必须调 plugin_scaffold 生成骨架（选形态与等级落点），禁止手写目录新建、不要读宿主源码
version: 2.0.0
---

# 新建 ada 插件

> **插件创作规范 v3。** 若本技能与 `plugin_scaffold` / `plugin_guide` 工具摘要
> 不一致，以工具为准（工具随宿主更新，旧会话加载的技能可能是旧版）；
> 发现不一致时建议用户新开会话再创作，不要按旧口径继续。

细节单源在 plugin-helper 自带技能「写一个插件」（`skill_show name=写一个插件`，
附带 references 按需读一份）与 `plugin_guide` 工具；原理与边界在仓库
`ada_go/docs/plugin-authoring.md`，命令全参考在
`ada_go/docs/plugin-api-reference.md`。本技能只给最短路径与红线，
不复述清单字段与 API，避免多处漂移。文档已覆盖全流程：
先读技能、不要读宿主源码。

## 最短路径（没有手写退路）

1. **第一步必须调 `plugin_scaffold`**：选形态 `shape=tool|fullstack|ui|assets`
   （纯工具 / 工具+右侧面板 / 纯界面卡片 / 带大文件资产）与等级落点
   `level=global|shared|workspace|private`（缺省 `private` 机器人家目录，
   试作默认选它），给 `id`（小写 kebab-case）与 `summary`。然后只改生成物。
2. **禁止手写目录、`plugin.json` 或源码新建插件**，尤其禁止建到工作区根
   `plugins/<id>/` 等非扫描层——没人装配，重启也看不到。五级落点只有：
   系统内置（不能生成）/ `global` 全局 / `shared` 编排共享 /
   `workspace` 项目（正确路径 `<工作区>/.ada/plugins/<id>`，也要经
   `level=workspace` 生成；桌面不扫这一层，面板不出现）/ `private` 机器人。
   某层本会话不可用时工具会明示报错并列可选落点，照它选，不要猜路径。
3. 生成即可装配，**不用改 preset**（`plugin_preset` 只用于把目录写进某份
   preset 的场景）。改完生成物后验证：`ada check "<工具回报的目录>"`，
   有工具的再 `--smoke <工具名> --args '<JSON>'`；UI/全栈另跑
   `adat plugin build -write` + `verify`（命令细节见技能「写一个插件」§六）。
4. **调 `plugin_activate` 生效**：agent 侧在运行中的机器人进程内动态装配，
   工具下一轮对话可见；带面板的面板由桌面收到激活通知后自动重扫
   挂载（通知未达时用户在插件列表手动刷新/点启用或重启桌面也可）。
   返回 pending_consent 时把权限面告诉用户、等桌面插件列表同意后
   再调一次，agent 不能自己批准；下一轮验证工具/面板。不要杀掉
   承载当前会话的宿主。

Go 插件不能运行期新建：要改 Go 代码、注册 builtins、重新编译宿主。

## 红线

- 一个插件只做一件事：seam（契约）/ provider（实现）/ policy（门禁）/ tool（工具）；
- 插件之间不 import 彼此的包，协作走服务或事件；
- 拒绝只能走装饰器 / guard，不许用事件做门禁；
- secret 不进 config、日志、事件、工具结果，按名从 `ada:secrets` 取；
- 禁止 eval、运行时 `node_modules` 解析、`.node`、`require`；
- 注释与文案用中文，标识符用英文。

## 常见失败

| 现象 | 原因 | 修法 |
|---|---|---|
| 生成/写完看不到 | 建到了非扫描层（如工作区根 `plugins/<id>/`）、没调 plugin_activate、或 pending_consent 未同意 | 用 `plugin_scaffold` 按等级落点重新生成后调 plugin_activate；pending_consent 等用户在桌面插件列表同意后再调一次 |
| 面板不出现 | 落了 `workspace` 项目层，桌面不扫 | 改落 `private`/`global` 重新生成 |
| 插件 pending | `inject.required` 服务未启用 | 查技能 references/pitfalls.md，先跑 `ada check <目录>` 看诊断 |
