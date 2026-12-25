import { reactive } from 'ada:surface'

// 检查面板示例的右侧面板:订阅 agent 侧工具发布的检查结果并渲染成列表。
// 订阅归本插件所有(pluginId 固定写插件 id),不随面板显隐取消;
// 宿主只推「有新消息」(bus.event),正文由 host.bus.poll 拉取。
export default {
  name: "FullstackCheckPanel",
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({ title: "检查面板示例", items: [], raw: '', seen: false })

    function applyMessage(m) {
      state.seen = true
      try {
        const body = JSON.parse(m.text || '{}')
        state.title = body.title || "检查面板示例"
        state.items = Array.isArray(body.items) ? body.items : []
        state.raw = ''
      } catch (e) {
        // 不是约定 JSON 时原样展示,不吞消息。
        state.items = []
        state.raw = String(m.text || '')
      }
    }

    function poll() {
      try {
        const d = ctx.api.call('host', 'bus.poll', { pluginId: "fullstack-check", limit: 20 })
        const msgs = (d && d.messages) || []
        if (msgs.length > 0) applyMessage(msgs[msgs.length - 1])
      } catch (e) {
        ctx.log('读取检查结果失败: ' + String(e))
      }
    }

    try {
      ctx.api.call('host', 'bus.subscribe', { pluginId: "fullstack-check", topic: "topic/fullstack-check/#" })
    } catch (e) {
      ctx.log('订阅检查结果失败: ' + String(e))
    }
    ctx.on('bus.event', function () { poll() })
    poll()

    // 改这里:状态文案与配色;status 约定 ok/warn/error。
    function statusText(s) {
      return s === 'ok' ? '通过' : s === 'warn' ? '警告' : s === 'error' ? '失败' : String(s || '')
    }
    function summaryText() {
      if (!state.seen) return '还没有结果:让机器人跑一次 fullstack_check。'
      let ok = 0
      for (let i = 0; i < state.items.length; i++) if (state.items[i].status === 'ok') ok++
      return state.items.length + ' 项 · 通过 ' + ok
    }
    return { state, theme, statusText, summaryText }
  },
}

export const template = (
  <Column fill padding="10" gap="6" radius="8" a-bind:background={theme.panel}>
    <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>{state.title}</Text>
    <Text font-size="12" a-bind:color={theme.tertiary}>{summaryText()}</Text>
    <Column a-if={state.items.length > 0} gap="4">
      <Column a-for="i in state.items" a-key={i.label} gap="2">
        <Row gap="6" align="center">
          <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>{statusText(i.status)}</Text>
          <Text font-size="12" a-bind:color={theme.muted}>{i.label}</Text>
        </Row>
        <Text font-size="12" a-bind:color={theme.tertiary}>{i.detail}</Text>
      </Column>
    </Column>
    <Text a-if={state.raw !== ''} font-size="12" a-bind:color={theme.muted}>{state.raw}</Text>
  </Column>
)
