import { reactive } from 'ada:surface'

export default {
  name: 'LeaderWatchCard',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      sessionId: 0,
      leaderId: 0,
      leaderName: '',
      leaderName: '',
      currentIsLeader: false,
      enabled: false,
      runningTasks: 0,
      reminders: 0,
      intervalSeconds: 0,
      idleSeconds: 0,
      longSeconds: 0,
      cooldownSeconds: 0,
      maxPerHour: 0,
      autoSteer: false,
      steerLevel: '',
      open: false,
      openBySession: {},
    })

    function apply(info) {
      const id = info && info.sessionId ? info.sessionId : 0
      state.sessionId = id
      state.leaderId = info && info.leaderId ? info.leaderId : 0
      state.leaderName = info && info.leaderName ? info.leaderName : ''
      state.leaderName = info && info.leaderName ? info.leaderName : ''
      state.currentIsLeader = !!(info && info.currentIsLeader)
      state.enabled = !!(info && info.enabled)
      state.runningTasks = info ? Number(info.runningTasks) || 0 : 0
      state.reminders = info ? Number(info.reminders) || 0 : 0
      state.intervalSeconds = info ? Number(info.intervalSeconds) || 0 : 0
      state.idleSeconds = info ? Number(info.idleSeconds) || 0 : 0
      state.longSeconds = info ? Number(info.longSeconds) || 0 : 0
      state.cooldownSeconds = info ? Number(info.cooldownSeconds) || 0 : 0
      state.maxPerHour = info ? Number(info.maxPerHour) || 0 : 0
      state.autoSteer = !!(info && info.autoSteer)
      state.steerLevel = info && info.steerLevel ? String(info.steerLevel) : ''
      const saved = state.openBySession[id]
      state.open = typeof saved === 'boolean' ? saved : false
    }

    apply(ctx.api.call('host', 'watch.get'))
    ctx.on('watch', apply)

    function toggle() {
      state.open = !state.open
      state.openBySession[state.sessionId] = state.open
    }

    function headline() {
      if (!state.enabled) return '已关闭'
      if (state.runningTasks > 0) return '运行中 · 监听 ' + String(state.runningTasks) + ' 个任务'
      return '运行中 · 待命'
    }

    function statusColor() {
      return state.enabled ? (theme.accent || theme.fg || '') : (theme.tertiary || '')
    }

    function statusText() {
      if (!state.enabled) return '本机后台监听已关闭，不会扫描任务或提醒 leader。可在「设置 → leader 监听」查看或开启；环境变量显式配置仍优先。'
      if (state.runningTasks <= 0) return '监听已开启，当前没有运行中的任务；成员开始任务后会自动纳入扫描。'
      return '监听正在工作：定期检查运行中任务的空闲与时长，把异常提醒送到 leader 会话。'
    }

    function leaderText() {
      const who = state.leaderName !== '' ? state.leaderName : '未指定'
      return '接收提醒的 leader：' + who + (state.currentIsLeader ? '（当前会话）' : '')
    }

    function ruleText() {
      let text = ''
      if (state.longSeconds > 0) text += '长任务 ≥ ' + String(Math.round(state.longSeconds / 60)) + ' 分钟'
      if (state.idleSeconds > 0) text += (text !== '' ? ' · ' : '') + '无活动 ≥ ' + String(Math.round(state.idleSeconds / 60)) + ' 分钟'
      if (state.cooldownSeconds > 0) text += (text !== '' ? ' · ' : '') + '冷却 ' + String(Math.round(state.cooldownSeconds / 60)) + ' 分钟'
      return text
    }

    function detailText() {
      let text = '每 ' + String(state.intervalSeconds) + ' 秒扫描一次'
      if (state.maxPerHour > 0) text += ' · 每任务每小时最多 ' + String(state.maxPerHour) + ' 次'
      if (state.reminders > 0) text += ' · 累计已提醒 ' + String(state.reminders) + ' 次'
      return text
    }

    function autoText() {
      if (!state.autoSteer) return '自动纠偏：关闭（只提醒 leader）'
      return '自动纠偏：' + state.steerLevel + '（超过次数后回退为提醒）'
    }

    return { state, theme, toggle, headline, statusColor, statusText, leaderText, ruleText, detailText, autoText }
  },
}

export const template = (
/* leader 监听状态浮窗:只在当前会话属于有 leader 的编排时出现。
       头部永远显示「运行中/待命/已关闭」,这是「当前页能否看出存在监听」的答案;
       任务数、提醒次数与策略放在展开区,默认不挡消息。 */
  /* 停靠右侧:展开时是贴右的完整卡片;收起时只留一枚靠右的 36×36 眼睛图标。 */
  <Column gap="0" width="100%" align="end">
    <Column a-if={state.leaderId > 0 && state.open} width="100%" gap="0" radius="12" clip border="1"
            a-bind:border-color={theme.border} shadow="2" shadow-y="1" shadow2="32" shadow2-y="12"
            a-bind:background={theme.elevated}>
      <Row a-on:click={toggle} padding="9,12,9,12" gap="6" align="center" cursor="pointer"
           animate="160" animate-ease="out"
           a-bind:background={theme.elevated} a-bind:hover-background={theme.bg}>
        <Icon name="eye" font-size="14" a-bind:color={theme.tertiary} />
        <Text font-size="12" font-weight="600" a-bind:color={theme.muted}>leader 监听</Text>
        <Text font-size="12" grow single-line basis="0" min-width="0"
              a-bind:color={statusColor()}>{headline()}</Text>
        <Icon name="chevron-down" font-size="12" a-bind:color={theme.tertiary} />
      </Row>
      <Column gap="0">
        <Divider a-bind:color={theme.border} />
        <Column gap="6" padding="10,12,12,12">
          <Text font-size="12" line-height="1.45" a-bind:color={theme.muted}>{statusText()}</Text>
          <Text font-size="12" line-height="1.45" a-bind:color={theme.fg}>{leaderText()}</Text>
          <Text a-if={state.enabled} font-size="12" line-height="1.45" a-bind:color={theme.muted}>{ruleText()}</Text>
          <Text a-if={state.enabled} font-size="12" line-height="1.45" a-bind:color={theme.muted}>{detailText()}</Text>
          <Text a-if={state.enabled} font-size="12" line-height="1.45" a-bind:color={theme.muted}>{autoText()}</Text>
        </Column>
      </Column>
    </Column>
    <Row a-if={state.leaderId > 0 && !state.open} a-on:click={toggle} width="36" height="36" radius="10"
         align="center" justify="center" cursor="pointer" border="1"
         a-bind:border-color={theme.border} a-bind:background={theme.elevated} a-bind:hover-background={theme.bg}
         shadow="2" shadow-y="1" shadow2="32" shadow2-y="12" animate="160" animate-ease="out">
      <Icon name="eye" font-size="16" a-bind:color={statusColor()} />
    </Row>
  </Column>
)
