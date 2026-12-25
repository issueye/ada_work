---
name: 机器人使用说明
description: 机器人是什么、有哪些字段、怎么新建与委派;新建机器人前先读这一份
version: 1.0.0
---

# 机器人使用说明

机器人 = 桌面宿主里一个独立的 agent 进程,有自己的工作区、权限、模型与提示词。
它不是一个"角色设定",而是**真的另一个进程**:可以并发跑、可以互相发消息。

## 字段

| 字段 | 作用 |
|---|---|
| `name` | 名字,必须与已有机器人不重名(`bot_send` / `bot_read` 靠它寻址) |
| `instruction` | 系统提示词。决定它怎么做事,是机器人之间最大的差别 |
| `description` | 一句话说明它擅长什么。给人看,也方便挑目标 |
| `permission` | `read-only` / `workspace-write` / `danger-full-access` |
| `workspace` | 进程工作目录,必须是绝对路径;不填沿用你的目录 |
| `model` / `thinking` | 可覆盖模型与思考等级,不填跟随全局 |
| `orchestration` / `role` | `orchestration:true` 时新机器人直接加进你自己的编排名单(你必须是 leader,先 `bot_task_create`);`role` 是它在名单里的角色。常驻工作目录默认取编排基准,可另指定 `workspace` |
| `soul` | 人格/语气/价值观,创建时写进家目录 `SOUL.md`(注入在 instruction 之前);不填用模板带的或默认生成。名字/性格/语气归 SOUL.md,事实/偏好/决定才写 memory |
| `template` | 角色模板 key,先用 `bot_template_list` 查;给了就用模板资料做默认值,显式字段优先 |

## 新建流程(按顺序做)

1. **先调 `bot_template_list`**,看有没有现成模板。
2. 有合适的 → `bot_add` 用 `template=<key>`,只补 `name`(以及需要覆盖的字段)。
   模板已经带了提示词、权限、模型,**不要重复抄一遍,更不要凭记忆改写提示词**。
3. 没有模板 → `bot_add` 自己填 `name` / `instruction` / `permission` 等。
4. 建完可以用 `bot_send` 给它派活;`await=true` 时它完成后会唤醒你。

## 权限

- `read-only`:只能读。
- `workspace-write`:能改工作区与 `/tmp`。
- `danger-full-access`:不限。

**新建的机器人权限不能高于你自己**,这是硬门禁,模板也不例外。

## 常见错误

- 用重名新建 → 报「已有同名机器人」,换名字。
- 想给比你自己更高的权限 → 报「不能高于发起方」。
- 没建编排就传 `orchestration:true` → 报先用 `bot_task_create` 建编排。
- 把别人的提示词凭印象重写 → 别这么做,有模板就用模板。

## 跨会话检索的角色过滤

`context_find` 的 `query` 与 `role` 至少给一个:

- 只给 `role` → 列出该角色下的全部内容,不需要关键词。例:
  `context_find {"role":"user"}` = 所有用户发送内容;
  `context_find {"role":"tool"}` = 所有工具调用与结果。
- 两个都给 → 先按角色收窄,再在角色内做关键词过滤。
- `role` 取值:`user`(用户消息)、`assistant`(助手正文)、`reasoning`(思考)、
  `tool`(工具调用/结果)、`context`(上下文注入)、`all`(全部)。
- 结果里的 `kind` 是内容块类型;`role` 是消息发送方(用户/助手),两者一起看:
  「用户消息里的正文」与「助手消息里的思考/工具」不会混。
- 想找「我以前说过什么」用 `role=user`;想找「某个工具输出里提过什么」用
  `role=tool` + `query`;归档会话记得 `includeArchived:true`。