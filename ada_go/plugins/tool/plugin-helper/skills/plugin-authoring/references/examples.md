# 五个能跑的例子

每个都是**完整文件**,是生成物的形状参考:新建先用 `plugin_scaffold` 生成再照着改,不要照抄手写新建、更不要建到工作区根 `plugins/<id>/`(非扫描层)。

## 1. 工具插件:读 + 写一个 JSON 任务清单

`plugin.json`:

```json
{
  "id": "taskboard-helper",
  "name": "任务板",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": { "required": ["tools", "fs"] },
  "host": ["fs"]
}
```

`plugin.ts`:

```ts
import { read, write } from "ada:fs"

const FILE = "/workspace/.ada/taskboard.json"

type Task = { id: string; title: string; done: boolean }

function load(): Task[] {
  try {
    return JSON.parse(read(FILE)) as Task[]
  } catch (_err) {
    return []      // 文件不存在 = 空任务板;别把「没建过」当故障
  }
}

export function apply(ctx) {
  ctx.tool(
    {
      name: "taskboard_list",
      summary: "列出任务板上的任务",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => {
      const tasks = load()
      if (tasks.length === 0) return "任务板是空的"
      return tasks.map((t) => (t.done ? "[x] " : "[ ] ") + t.id + " " + t.title).join("\n")
    },
  )

  ctx.tool(
    {
      name: "taskboard_add",
      summary: "往任务板加一条任务",
      input: {
        type: "object",
        required: ["title"],
        properties: { title: { type: "string", description: "任务标题" } },
      },
    },
    (args) => {
      const title = String(args?.title ?? "").trim()
      if (title === "") return { status: "error", content: "title 不能为空" }
      const tasks = load()
      const task: Task = { id: "t" + (tasks.length + 1), title, done: false }
      tasks.push(task)
      write(FILE, JSON.stringify(tasks, null, 2))
      return { status: "ok", content: "已加 " + task.id, details: task }
    },
  )
}
```

要点:写文件走 `ada:fs`(沙箱/workspace 策略照常生效),清单必须 `host:["fs"]` + `inject` 含 `fs`,否则模块被裁掉;读失败要能区分「没建过」与「读坏了」。

## 2. UI 卡片:右侧信息栏显示当前会话统计

`plugin.json`:

```json
{
  "id": "session-badge",
  "name": "会话徽标",
  "version": "0.1.0",
  "kind": "ui",
  "caps": ["ui"],
  "ui": {
    "apiVersion": 2,
    "entry": "SessionBadge",
    "slots": [{ "slot": "panel.right", "component": "SessionBadge", "order": 20 }],
    "capabilities": ["host.sessions.list", "host.sessions.current"]
  }
}
```

`ui/SessionBadge.tsx`:

```tsx
import { Column, Text, reactive } from "mygo/ui"
import { host, useSignal } from "mygo/go"

export default function SessionBadge() {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({ current: "", total: 0 })
  async function refresh() {
    const cur = await host.dispatch("host.sessions.current")
    state.current = cur && cur.title ? cur.title : "(没有会话)"
    state.total = ((await host.dispatch("host.sessions.list")) || []).length
  }
  void refresh()
  return (
    <Column style={{ padding: 10, gap: 4, borderRadius: 8, background: theme().panel }}>
      <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>会话</Text>
      <Text style={{ fontSize: 12, color: theme().muted }}>{state.current}</Text>
      <Text style={{ fontSize: 12, color: theme().tertiary }}>{state.total} 个会话</Text>
    </Column>
  )
}
```

要点:`panel.right` 的卡填满宿主列宽(不写死 width),不要写死像素宽度;
dispatch 异步,初始为空、数据到了再填。

## 3. 自绘弹窗:定时提醒(常驻 `dialog.layer`)

`plugin.json` 的 ui 段:

```json
"ui": {
  "apiVersion": 2,
  "entry": "RemindCard",
  "slots": [{ "slot": "dialog.layer", "component": "RemindCard" }],
  "capabilities": ["host.sessions.current"]
}
```

`ui/RemindCard.tsx`:

```tsx
import { Button, Column, Divider, Modal, PrimaryButton, Row, Spacer, Text, TextInput, reactive, toast } from "mygo/ui"
import { onEvent, useSignal } from "mygo/go"

export default function RemindCard() {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({ open: false, text: "" })
  // 宿主在「插件」面板里点图标时发 plugin.<id>.open,自己弹自己
  onEvent("plugin.remind.open", () => { state.open = true })
  const close = () => { state.open = false }
  const save = () => {
    toast("已保存:" + state.text)
    state.open = false
  }
  return (
    <Modal open={state.open} onChange={(open) => { state.open = open }}
      style={{ width: 520, padding: 0, borderRadius: 12, background: theme().elevated }}>
      <Column style={{ gap: 0 }}>
        <Row style={{ height: 48, padding: "0,16", alignItems: "center" }}>
          <Text style={{ fontSize: 14, fontWeight: 600, color: theme().fg }}>提醒</Text>
          <Spacer />
          <Button onClick={close}>关闭</Button>
        </Row>
        <Divider />
        <Column style={{ padding: 16, gap: 8 }}>
          <TextInput value={state.text} onChange={(v) => { state.text = v }} placeholder="提醒内容" />
          <PrimaryButton onClick={save} style={{ width: 96 }}>保存</PrimaryButton>
        </Column>
      </Column>
    </Modal>
  )
}
```

要点:槽位**每帧都画**,开合靠 `open` 两向绑定;别忘了处理
`plugin.<id>.open` 事件,否则「点图标没反应」。

## 4. 整页插件:一个只读的文件浏览页

ui 段:

```json
"ui": {
  "apiVersion": 2,
  "entry": "FilesPage",
  "slots": [{ "slot": "page.main", "component": "FilesPage" }],
  "capabilities": ["host.sessions.current"]
}
```

`ui/FilesPage.tsx`:

```tsx
import { Column, PrimaryButton, Text, reactive } from "mygo/ui"
import { host, hostEvents, useSignal } from "mygo/go"

export default function FilesPage() {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({ title: "" })
  host.dispatch("host.sessions.current").then((cur: any) => {
    state.title = cur && cur.title ? cur.title : "(没有会话)"
  })
  const openIt = () => hostEvents.emit("page.open")
  return (
    <Column style={{ gap: 8, padding: 14 }}>
      <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>当前会话</Text>
      <Text style={{ fontSize: 12, color: theme().muted }}>{state.title}</Text>
      <PrimaryButton onClick={openIt}>打开</PrimaryButton>
    </Column>
  )
}
```

要点:打开要 `hostEvents.emit('page.open')`;宿主会画「← 返回对话」,插件不用自己做逃生入口。

## 5. 全栈:检查工具 → bus → 右侧面板

不要手抄这一例:必须用 `plugin_scaffold shape=fullstack` 生成;仓库
`ada_go/examples/fullstack-check`(与脚手架生成物同源,桥接测试逐文件
比对)。清单形状:

```json
{
  "id": "fullstack-check",
  "name": "检查面板示例",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": { "required": ["tools", "host"] },
  "host": ["host"],
  "hostMethods": ["bus.publish"],
  "ui": {
    "apiVersion": 2, "dir": "ui", "entry": "FullstackCheckPanel",
    "components": ["FullstackCheckPanel"],
    "slots": [{ "slot": "panel.right", "component": "FullstackCheckPanel", "order": 30, "title": "检查面板示例" }],
    "capabilities": ["host.bus.subscribe", "host.bus.poll"]
  }
}
```

- agent 侧工具产出 `{title, items:[{label,status,detail}]}`,
  `invoke("bus.publish", {topic:"topic/fullstack-check/result", text:JSON.stringify(...)})`;
  发布失败(headless/冒烟无宿主)只在结果里注明,结论照常返回;
- 面板挂载时 `host.dispatch("host.bus.subscribe", ...)` {pluginId:"fullstack-check", topic:"topic/fullstack-check/#"}`,
  收到 `plugin.fullstack-check.bus.event` 后 `host.dispatch("host.bus.poll", {pluginId:"fullstack-check"})` 拉正文渲染;
- **不写 `caps:["ui"]`**(TS 全栈磁盘装载是 third-party,写了装配失败);
  四处声明、主题命名、订阅限制与落点排查见 `references/fullstack.md`;
- 面板**整卡常驻**:没结果时显示「还没有结果:让机器人跑一次
  fullstack_check」空状态,不整卡消失(与 ambient 浮卡的分工见
  `references/ui-plugin.md` §2.3);items 的 `status` 词表
  (`ok/warn/error`)是示例约定、可自定,面板映射同步改即可
  (见 `references/fullstack.md` §1)。
