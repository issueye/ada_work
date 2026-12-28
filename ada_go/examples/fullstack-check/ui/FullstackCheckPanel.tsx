import { Column, For, Row, Show, Text, reactive } from "mygo/ui"
import { host, onEvent } from "mygo/go"

// 检查面板示例的右侧面板:订阅 agent 侧工具发布的检查结果并渲染成列表。
// 订阅归本插件所有(pluginId 固定写插件 id),不随面板显隐取消;
// 宿主只推「有新消息」(plugin.fullstack-check.bus.event),正文由
// host.bus.poll 拉取。dispatch 是异步的:初始为空,数据到了再填。
export default function FullstackCheckPanel() {
  // 样式用 class 类名(语义色随主题自动切换),不用手读 theme 令牌。
  const state = reactive({ title: "检查面板示例", items: [] as any[], raw: "", seen: false })

  function applyMessage(m: any) {
    state.seen = true
    try {
      const body = JSON.parse(m.text || "{}")
      state.title = body.title || "检查面板示例"
      state.items = Array.isArray(body.items) ? body.items : []
      state.raw = ""
    } catch (e) {
      // 不是约定 JSON 时原样展示,不吞消息。
      state.items = []
      state.raw = String(m.text || "")
    }
  }

  async function poll() {
    try {
      const d = await host.dispatch("host.bus.poll", { pluginId: "fullstack-check", limit: 20 })
      const msgs = (d && d.messages) || []
      if (msgs.length > 0) applyMessage(msgs[msgs.length - 1])
    } catch (e) {
      console.log("读取检查结果失败: " + String(e))
    }
  }

  host
    .dispatch("host.bus.subscribe", { pluginId: "fullstack-check", topic: "topic/fullstack-check/#" })
    .catch((e: any) => console.log("订阅检查结果失败: " + String(e)))
  onEvent("plugin.fullstack-check.bus.event", () => { void poll() })
  void poll()

  // 改这里:状态文案与配色;status 约定 ok/warn/error。
  function statusText(s: string) {
    return s === "ok" ? "通过" : s === "warn" ? "警告" : s === "error" ? "失败" : String(s || "")
  }
  function summaryText() {
    if (!state.seen) return "还没有结果:让机器人跑一次 fullstack_check。"
    let ok = 0
    for (let i = 0; i < state.items.length; i++) if (state.items[i].status === "ok") ok++
    return state.items.length + " 项 · 通过 " + ok
  }

  return (
    <Column class="p-2.5 gap-1.5 rounded-md bg-panel">
      <Text class="text-[12px] font-semibold text-fg">{state.title}</Text>
      <Text class="text-[12px] text-tertiary">{summaryText()}</Text>
      <Show when={state.items.length > 0}>
        <Column class="gap-1">
          <For each={state.items} key={(i: any) => i.label}>
            {(i: any) => (
              <Column class="gap-0.5">
                <Row class="gap-1.5 items-center">
                  <Text class="text-[12px] font-semibold text-fg">{statusText(i.status)}</Text>
                  <Text class="text-[12px] text-muted">{i.label}</Text>
                </Row>
                <Text class="text-[12px] text-tertiary">{i.detail}</Text>
              </Column>
            )}
          </For>
        </Column>
      </Show>
      <Show when={state.raw !== ""}>
        <Text class="text-[12px] text-muted">{state.raw}</Text>
      </Show>
    </Column>
  )
}
