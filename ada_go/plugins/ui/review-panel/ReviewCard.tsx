import { reactive } from 'ada:surface'

export default {
  name: 'ReviewCard',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      sessionId: 0,
      botId: 0,
      botName: '',
      known: false,
      available: false,
      hasLatest: false,
      latestAction: '',
      latestWritten: 0,
      latestSkills: 0,
      latestKinds: [],
      latestReason: '',
      open: false,
      openBySession: {},
    })

    function apply(info) {
      const id = info && info.sessionId ? info.sessionId : 0
      state.sessionId = id
      state.botId = info && info.botId ? info.botId : 0
      state.botName = info && info.botName ? info.botName : ''
      state.known = !!(info && info.known)
      state.available = !!(info && info.available)
      const latest = info && info.latest ? info.latest : null
      state.hasLatest = !!latest
      state.latestAction = latest ? String(latest.action || '') : ''
      state.latestWritten = latest ? Number(latest.written) || 0 : 0
      state.latestSkills = latest ? Number(latest.skillsWritten) || 0 : 0
      state.latestKinds = latest && Array.isArray(latest.kinds) ? latest.kinds : []
      state.latestReason = latest ? String(latest.reason || '') : ''
      const saved = state.openBySession[id]
      state.open = typeof saved === 'boolean' ? saved : false
    }

    apply(ctx.api.call('host', 'review.get'))
    ctx.on('review', apply)

    function toggle() {
      state.open = !state.open
      state.openBySession[state.sessionId] = state.open
    }

    function statusLabel() {
      if (!state.known) return '等待连接'
      if (!state.available) return '未启用'
      return '已开启'
    }

    function latestSummary() {
      if (state.latestAction !== 'remember') return '未记录'
      const parts = []
      if (state.latestWritten > 0) parts.push('记住 ' + String(state.latestWritten) + ' 条')
      if (state.latestSkills > 0) parts.push('生成 ' + String(state.latestSkills) + ' 个技能')
      if (parts.length === 0) parts.push('记住 0 条')
      const kinds = state.latestKinds && state.latestKinds.length > 0
        ? state.latestKinds.join(' / ')
        : ''
      return parts.join(' · ') + (kinds ? ' · ' + kinds : '')
    }

    function headline() {
      const label = statusLabel()
      return state.hasLatest ? label + ' · ' + latestSummary() : label
    }

    function latestText() {
      return state.latestAction === 'remember'
        ? '最近一次回顾：' + latestSummary()
        : '最近一次回顾：未记录'
    }

    function statusText() {
      if (!state.known) return '等待机器人连接并报告插件清单；连上后这里会显示回顾是否启用。'
      if (!state.available) return '当前机器人未加载回顾插件，本会话不会自动回顾。可在插件列表确认 retrospect 已启用，然后重启机器人。'
      if (!state.hasLatest) return '回顾已启用；本会话还没有收到回顾结果，它通常在助手回复结束后返回。'
      return '回顾已启用。消息下方的回顾行记录每一轮的结果，这里保留最近一次。'
    }

    function statusColor() {
      if (state.available) return theme.accent || theme.fg || ''
      return theme.tertiary || ''
    }

    return { state, theme, toggle, headline, latestText, statusText, statusColor }
  },
}

export const template = (
/* 回顾状态浮窗:只有当前会话绑定了机器人才出现。
       它和消息下方的回顾行互补:行记录某一轮的结果,这张卡回答「这个机器人到底
       有没有在回顾、最近一次是什么」。没有数据时也要能看出「未启用/等待连接」,
       所以不按 hasLatest 隐藏整张卡。 */
  /* 停靠右侧:展开时是贴右的完整卡片(288 宽);收起时只留一枚靠右的 36×36 图标,
       不再常驻标题/状态文字。 */
  <Column gap="0" width="100%" align="end">
    <Column a-if={state.botId > 0 && state.open} width="100%" gap="0" radius="12" clip border="1"
            a-bind:border-color={theme.border} shadow="2" shadow-y="1" shadow2="32" shadow2-y="12"
            a-bind:background={theme.elevated}>
      <Row a-on:click={toggle} padding="9,12,9,12" gap="6" align="center" cursor="pointer"
           animate="160" animate-ease="out"
           a-bind:background={theme.elevated} a-bind:hover-background={theme.bg}>
        <Icon name="sparkles" font-size="14" a-bind:color={theme.tertiary} />
        <Text font-size="12" font-weight="600" a-bind:color={theme.muted}>回顾</Text>
        <Text font-size="12" grow single-line basis="0" min-width="0"
              a-bind:color={statusColor()}>{headline()}</Text>
        <Icon name="chevron-down" font-size="12" a-bind:color={theme.tertiary} />
      </Row>
      <Column gap="0">
        <Divider a-bind:color={theme.border} />
        <Column gap="6" padding="10,12,12,12">
          <Text font-size="12" line-height="1.45" a-bind:color={theme.muted}>{statusText()}</Text>
          <Column a-if={state.hasLatest} gap="4">
            <Text font-size="12" font-weight="600" line-height="1.45" a-bind:color={theme.fg}>{latestText()}</Text>
            <Text a-if={state.latestReason !== ''} font-size="12" line-height="1.45"
                  a-bind:color={theme.tertiary}>{state.latestReason}</Text>
          </Column>
        </Column>
      </Column>
    </Column>
    <Row a-if={state.botId > 0 && !state.open} a-on:click={toggle} width="36" height="36" radius="10"
         align="center" justify="center" cursor="pointer" border="1"
         a-bind:border-color={theme.border} a-bind:background={theme.elevated} a-bind:hover-background={theme.bg}
         shadow="2" shadow-y="1" shadow2="32" shadow2-y="12" animate="160" animate-ease="out">
      <Icon name="sparkles" font-size="16" a-bind:color={statusColor()} />
    </Row>
  </Column>
)
