import { reactive } from 'ada:surface'

export default {
  name: 'TokenWeather',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      active: false,
      pct: 0,
      label: '',
    })

    // 阈值按用户约定：<30 晴 / 30-40 多云 / 40-60 阴 / 60-80 小雨 / >=80 大雨
    function weatherOf(p) {
      if (p < 30) return '晴天'
      if (p < 40) return '多云'
      if (p < 60) return '阴天'
      if (p < 80) return '小雨'
      return '大雨'
    }

    function apply(u) {
      if (!u || !u.active) {
        state.active = false
        return
      }
      const window = Number(u.contextWindow) || 0
      const used = Number(u.contextUsed) || 0
      const p = window > 0 ? Math.min(100, Math.max(0, Math.round(used * 100 / window))) : 0
      state.active = true
      state.pct = p
      state.label = weatherOf(p)
    }

    apply(ctx.api.call('host', 'usage.get'))
    ctx.on('usage', apply)

    return { state, theme }
  },
}

export const template = (
  <Column gap="0">
    <Row a-if={state.active} align="center" gap="6" padding="2,8,2,8" radius="6" a-bind:background={theme.bg}>
      <Text font-size="12" a-bind:color={theme.muted}>上下文</Text>
      <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>{state.label}</Text>
      <Text font-size="12" a-bind:color={theme.tertiary}>{state.pct}%</Text>
    </Row>
  </Column>
)
