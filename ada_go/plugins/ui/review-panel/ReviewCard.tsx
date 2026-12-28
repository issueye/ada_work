import { Column, Divider, Icon, Row, Show, Text, reactive } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function ReviewCard(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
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

  host.dispatch("host.review.get").then(apply)
  onEvent("plugin.review-panel.review", apply)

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
    if (state.available) return theme().accentInk
    return theme().tertiary
  }
  return (
    /* 回顾状态浮窗:只有当前会话绑定了机器人才出现。
    它和消息下方的回顾行互补:行记录某一轮的结果,这张卡回答「这个机器人到底
    有没有在回顾、最近一次是什么」。没有数据时也要能看出「未启用/等待连接」,
    所以不按 hasLatest 隐藏整张卡。 */
    /* 停靠右侧:展开时是贴右的完整卡片(288 宽);收起时只留一枚靠右的 36×36 图标,
    不再常驻标题/状态文字。 */
    <Column style={{ gap: 0, width: "100%", alignItems: "end" }}>
      <Show when={state.botId > 0 && state.open}>
        <Column style={{ width: "100%", gap: 0, borderRadius: 6, overflow: "clip", borderWidth: 1, borderColor: theme().border, background: theme().elevated, shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
        <Row onClick={toggle} style={{ padding: "9,12,9,12", gap: 6, alignItems: "center", cursor: "pointer", background: theme().elevated, hover: { background: theme().fillHover } }}>
          <Icon name="sparkles" style={{ fontSize: 14, color: theme().tertiary }} />
          <Text style={{ fontSize: 12, fontWeight: 600, color: theme().muted }}>回顾</Text>
          <Text style={{ fontSize: 12, flexGrow: 1, singleLine: true, flexBasis: 0, minWidth: 0, color: statusColor() }}>{headline()}</Text>
          <Icon name="chevron-down" style={{ fontSize: 12, color: theme().tertiary }} />
        </Row>
        <Column style={{ gap: 0 }}>
          <Divider style={{ color: theme().divider }} />
          <Column style={{ gap: 6, padding: "10,12,12,12" }}>
            <Text style={{ fontSize: 12, lineHeight: 1.45, color: theme().muted }}>{statusText()}</Text>
            <Show when={state.hasLatest}>
              <Column style={{ gap: 4 }}>
              <Text style={{ fontSize: 12, fontWeight: 600, lineHeight: 1.45, color: theme().fg }}>{latestText()}</Text>
              <Show when={state.latestReason !== ''}>
                <Text style={{ fontSize: 12, lineHeight: 1.45, color: theme().tertiary }}>{state.latestReason}</Text>
              </Show>
            </Column>
            </Show>
          </Column>
        </Column>
      </Column>
      </Show>
      <Show when={state.botId > 0 && !state.open}>
        <Row onClick={toggle} style={{ width: 36, height: 36, borderRadius: 6, alignItems: "center", justifyContent: "center", cursor: "pointer", borderWidth: 1, borderColor: theme().border, background: theme().elevated, hover: { background: theme().fillHover } }}><Icon name="sparkles" style={{ fontSize: 16, color: theme().muted }} /></Row>
      </Show>
    </Column>
  )
}

