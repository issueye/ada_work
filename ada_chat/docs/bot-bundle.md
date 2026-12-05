# 机器人导出与导入

> 目标：把一个机器人的**资料、长期记忆与技能**带走，在另一台机器上重建一个等价的机器人。
> 入口：机器人右键菜单「导出机器人…」；侧栏顶部「导入机器人」图标。

## 1. 包里有什么

导出产物是一个 `.adabot` 文件，本质是 zip：

```
manifest.json                     资料与统计（format/version/bot/skills/memorySize）
files/.ada/memory.json            长期记忆（memory-helper 的单文档 JSON，可选）
files/.ada/tasks.json             工作区任务清单（可选）
files/skills/<id>/...             工作区技能（可选）
files/.ada/skills/<id>/...        隐藏目录里的技能（可选）
```

`manifest.json`：

```json
{
  "format": "ada-chat-bot",
  "version": 1,
  "exportedAt": "2026-12-04T07:30:00Z",
  "app": "ada_chat",
  "bot": {
    "name": "小助手",
    "description": "…",
    "instruction": "…",
    "permission": "workspace-write",
    "model": "gpt-4.1",
    "thinking": "medium",
    "icon": "bot",
    "color": "#7858f9"
  },
  "skills": 2,
  "memorySize": 842
}
```

技能只收**真正的技能目录**（目录里有 `SKILL.md` 或 `skill.md`），与面板的技能扫描口径一致；
`references/` 等附带文件按相对路径一起打包。

## 2. 刻意不导出

- **环境变量**（`Bot.Env`）：常放 `ADA_LLM_API_KEY` / `ADA_SECRET_*`，不属于可搬运的资料；
- **MCP 配置**（`.ada/mcp.json`）：可能含 token/header；
- **本机绝对路径**、机器人 id、会话与对话、审批与定时任务（`schedules`）；
- 工作区里的其它文件（代码、日志、构建产物）——包只承诺带记忆、任务清单与技能。

## 3. 导入行为

1. 在**机器人根目录**下新建工作区：默认是 `<配置目录>/ada_chat/bots/<名字>`（重名自动加 `-2`、`-3`）。
   根目录可在「设置 → 常规设置 → 机器人根目录」改成别的目录：填了就必须是**已存在的绝对路径目录**
   （保存时校验，导入时直接在它下面建工作区），留空回落到默认位置；
2. 按 manifest 重建机器人：名字重名时侧栏里加序号（`小助手 2`），环境变量为空；
3. 把记忆、任务清单与技能按原相对路径写回新工作区；
4. 新机器人随创建流程启动（与「添加机器人」一致）；权限/模型/思考等级等资料原样保留。

**权限默认值**：包里的 `permission` 非法或缺失时按 `workspace-write` 处理（`EffectivePermission`）。

## 4. 安全边界

- 解压前先校验所有条目：必须在 `files/` 下、拒绝 `..`、绝对路径、盘符与反斜杠；
- 拒绝符号链接条目；写盘前再校验目标路径落在新工作区内（zip-slip 双保险）；
- 上限：2000 个文件、解压后 32 MiB；超限报错，不留下半个工作区；
- 清单只认 `format=ada-chat-bot` 且 `version=1`，其它包直接拒绝；
- 导入失败会删掉刚建的工作区；导出先写同目录临时文件再改名，不会留下半个包。

## 5. 测试

```powershell
go test ./internal/app -run TestBotBundle -v
go test ./internal/ui -run 'TestBundle|TestBotMenuHasBundle' -v
```

覆盖：导出→导入 round-trip（资料/记忆/任务/技能）、密钥与 MCP 配置不进包、重名序号、
导入工作区落在 `bots/` 下、越界/绝对/盘符/反斜杠条目拒绝、格式与版本校验、空工作区报错、
取消文件对话框静默、坏包提示。

## 6. 已知边界

1. **模型 ID 不校验**：目标机器没有该模型时，机器人启动后由 agent 侧报错，导入本身不拦；
2. **记忆是整文件覆盖**：导入只在新工作区写 `memory.json`，不会与已有记忆合并；
3. **不含会话**：对话与消息不随机器人走，导入后从空会话开始；
4. **导入在 UI 线程执行**：包里是文本资源（上限 32 MiB），换取「创建机器人」的线程安全；
5. **权限原样恢复**：包里的 `permission` 会照单恢复（含 `danger-full-access`），只应导入信任的包；
6. **没有签名**：`.adabot` 不做来源校验，也不校验文件内容。
