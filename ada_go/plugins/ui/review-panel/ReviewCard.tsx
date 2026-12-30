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
    // 批2:读取失败显错误条可重试,不留空白/旧数据静默;重试 busy 防重复。
    loadError: '',
    retrying: false,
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

  async function load() {
    if (state.retrying) return
    state.retrying = true
    try {
      apply(await host.dispatch("host.review.get"))
      state.loadError = ''
    } catch (e) {
      state.loadError = '回顾加载失败: ' + String(e && e.message ? e.message : e)
    } finally {
      state.retrying = false
    }
  }
  load()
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
    /* 收缩条摘要:有结果只报记住/生成(设计稿),无结果报状态。 */
    return state.hasLatest ? latestSummary() : statusLabel()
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

  return (
    /* 回顾浮卡(对话区右上,窄窗左上):只有当前会话绑定了机器人才出现。
    它和消息下方的回顾行互补:行记录某一轮的结果,这张卡回答「这个机器人到底
    有没有在回顾、最近一次是什么」。没有数据时也要能看出「未启用/等待连接」,
    所以不按 hasLatest 隐藏整张卡。 */
    /* 默认收缩为一条入口(设计稿 floatstrip:回顾);有结果时
    不带摘要(消息下回顾行已报,不重复),无结果时保留
    等待连接/未启用状态不藏。展开:状态说明+最近一次详情。
    收缩状态按会话记住,有新回顾不自动弹开。 */
    <Column class="gap-0 w-[100%] items-end">
      <Show when={state.loadError !== ''}>
        <Row class="gap-2 items-center py-2 px-3 rounded-md border border-border bg-elevated">
          <Text class="text-[12px] text-error-text">{state.loadError}</Text>
          <Row role="button" focusable disabled={state.retrying} label="重试加载回顾" onClick={load} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[12px] text-muted">{state.retrying ? '重试中…' : '重试'}</Text></Row>
        </Row>
      </Show>
      <Show when={state.botId > 0}>
        <Column class={() => "gap-0 rounded-md overflow-clip border border-border bg-elevated" + (state.open ? " w-[100%]" : "")}>
          <Row role="button" focusable label={state.open ? '收缩回顾卡' : '展开回顾卡'} expanded={state.open} tooltip={state.open ? '收缩回顾卡' : '展开回顾卡'} onClick={toggle} class="py-2.5 px-3 gap-1.5 items-center cursor-pointer bg-elevated hover:bg-fill-hover">
            <Icon name="sparkles" class="text-[14px] text-tertiary" />
            <Text class="text-[13px] font-semibold text-fg">回顾</Text>
            <Text tooltip={headline()} class="text-[12px] grow truncate basis-0 min-w-0 text-tertiary">{state.open || !state.hasLatest ? headline() : ''}</Text>
            <Icon name={state.open ? 'chevron-down' : 'chevron-right'} class="text-[14px] text-tertiary" />
          </Row>
          <Show when={state.open}>
            <Column class="gap-0">
              <Divider class="text-divider" />
              <Column class="gap-1.5 pt-2.5 px-3 pb-3">
                <Text class="text-[12px] leading-[1.45] text-muted">{statusText()}</Text>
                <Show when={state.hasLatest}>
                  <Column class="gap-1">
                    <Text class="text-[12px] font-semibold leading-[1.45] text-fg">{latestText()}</Text>
                    <Show when={state.latestReason !== ''}>
                      <Text class="text-[12px] leading-[1.45] text-tertiary">{state.latestReason}</Text>
                    </Show>
                  </Column>
                </Show>
              </Column>
            </Column>
          </Show>
        </Column>
      </Show>
    </Column>
  )
}

