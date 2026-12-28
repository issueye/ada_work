# 能力抽屉与明细

对话标题栏右上角的「右侧栏」图标打开**能力抽屉**。它是
`internal/ui/caps.go` 里从右侧覆盖主区的抽屉，不占消息列宽度、不改变输入框布局；
抽屉顶部对齐窗口标题栏下方（盖住对话标题栏右侧），自己的「收起能力栏」按钮或 Esc 都能关闭，
默认收起。

## 抽屉里的三类内容

- **工具**：agent 在 RPC `hello.caps.tools` 里报告；`caps.toolDetails` 提供说明、
  只读属性、超时、来源、标签与 JSON Schema 输入参数。
- **技能**：ada_chat 扫描项目 `skills/`、`.ada/skills/`、组家目录与机器人私有目录，
  复用 `skill-helper` 的目录发现规则。列表显示作用域/来源/使用次数；明细读取
  `SKILL.md` frontmatter 与正文，并显示 `version`。正文默认以 Markdown 视图渲染，
  可用文档标题右侧的「视图查看 / 源码查看」切换为原始文本。
- **插件**：agent 在 `hello.caps.plugins` 里报告的已装配插件；`caps.pluginDetails`
  补充 id 对应的清单名称、版本、类型、描述、发布者、能力、提供服务与依赖，以及该插件
  注册的工具（按工具 `source == 插件 id` 归属）、清单声明的自带技能，和插件目录
  `README.md` 的正文。README 同样支持「视图查看 / 源码查看」切换，默认视图渲染。

三个类目用一排**标签页**切换（`技能` / `工具` / `插件`，使用 MyGo 的标签页控件，
一次只显示选中的一类，数量放在标签页内容顶部）；每条右侧箭头（无障碍名称为
「查看 … 明细」）打开该项明细，明细上方有「← 返回能力列表」。能力内容在检查器
「能力」页签内（旧能力栏停靠/抽屉壳已整删），`panel.right` 的插件卡画在页签
内容顶部，记忆块入口与刷新/技能自检动作在页签动作行；桌面不提供手动新建技能，
技能只由机器人/AGENT 经 `skill_scaffold` 等工具创建，抽屉只做列表与明细查看。

旧 agent 没有 `toolDetails`/`pluginDetails` 时，界面仍按名字显示工具/插件并说明
明细不可用，不会编造说明或版本；技能来自本地扫描，不受此限制。

## 协议与数据

`plugins/seam/control.ServerCaps`（Go 与 TS 共用的 JSON 契约）新增：

```json
{
  "toolDetails": [{
    "name": "run_shell",
    "summary": "在工作区执行一条 shell 命令",
    "readOnly": false,
    "timeoutMs": 120000,
    "source": "shell-helper",
    "tags": ["shell"],
    "input": { "type": "object", "properties": {}, "required": ["command", "title"] }
  }],
  "pluginDetails": [{
    "id": "fs-local",
    "name": "本地文件系统",
    "version": "0.1.0",
    "kind": "go",
    "description": "工作区文件读写",
    "caps": ["fs.read", "fs.write"],
    "provide": ["fs"]
  }, {
    "id": "text-helper",
    "name": "文本读写",
    "version": "0.2.0",
    "kind": "ts",
    "description": "文本读写与搜索",
    "tools": ["read_file", "write_file"],
    "skills": [{"name": "文本工具使用说明", "description": "读写与搜索工作区文件的用法"}],
    "readme": "# text-helper\n\n用于读写、搜索工作区文本文件。"
  }]
}
```

`tools` / `plugins` 名字列表保留，旧宿主可以忽略新字段。`hostcaps.Collect` 从工具
注册表和当前已装配 fiber 收集名字，再把 `platform/host/cli` 传入的插件清单元数据
按 id 合并；工具按注册表的 `source` 归到插件名下，技能取自清单的 `skills`，README.md
从清单目录读取（缺失时为空、最多 128 KiB）。只有已装配的插件才会出现在能力抽屉里。
`rpcclient.Hello` 把字段带进
`bot.appCapabilities`，再写入 `Bot.Caps`（不落盘，进程停止即清空）。

技能明细由 `App.SkillDetail(bot, scope, id)` 按作用域精确定位，去除 frontmatter 后
最多展示 128 KiB 正文；同名技能在项目/编排（leader）/机器人私有作用域各自独立。
文档查看方式按 `capsDetail` 的稳定 key 记在 `UI.capsDocSource` 中，同一篇的 README.md
或 SKILL.md 回到列表后再进入会沿用上次选择。

## 测试

- `internal/ui/caps_test.go`：抽屉开关、工具/技能/插件标签页切换、整体滚动、
  工具/技能/插件明细与返回。
- `internal/ui/panel_right_test.go`：抽屉内的插件卡；`caps_test.go` 另守桌面无手动新建技能入口。
- `internal/rpcclient/client_test.go`、`internal/bot/supervisor_caps_test.go`：hello 的
  插件工具/技能/README 往返与桌面映射。
- `ada_go/platform/host/hostcaps/caps_test.go`：工具来源分组与 README 读取。
- `ada_go/platform/bridge` / `platform/host/cli`：hello 明细、工具 schema 与插件清单。
