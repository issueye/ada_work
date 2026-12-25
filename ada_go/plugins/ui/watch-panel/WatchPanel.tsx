import { reactive, onUnmount } from 'ada:surface'

// 监听面板:纯 UI 插件,只经 host.watchPanel.* 读宿主快照与切开关。
// 每机器人开关汇总、信号阈值、干预阶梯、跨机器人事件流(快路+慢路
// 合并,来源标注)。行内展开、弹窗深度 0,窄窗纵向堆叠。

function errorText(e) {
  if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
  return String(e)
}

function fmtTime(v) {
  if (!v) return '—'
  let s = String(v)
  const t = s.indexOf('T')
  if (t > 0) {
    s = s.slice(0, t) + ' ' + s.slice(t + 1)
    s = s.replace(/\.\d+/, '').replace(/Z$/, '').replace(/[+-]\d{2}:\d{2}$/, '')
  }
  return s
}

export default {
  name: 'WatchPanel',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      loaded: false,
      error: '',
      notice: '',
      globalEnabled: true,
      bots: [],
      events: [],
      thresholds: [],
      ladder: [],
      busyBot: 0,
      expandedEvent: -1,
    })

    let pollTimer = null
    let pollEpoch = 0
    let alive = true

    function applyInfo(info) {
      if (!info || typeof info !== 'object') return false
      state.globalEnabled = info.globalEnabled !== false
      state.bots = Array.isArray(info.bots) ? info.bots : []
      state.events = Array.isArray(info.events) ? info.events : []
      state.thresholds = Array.isArray(info.thresholds) ? info.thresholds : []
      state.ladder = Array.isArray(info.ladder) ? info.ladder : []
      state.loaded = true
      return true
    }

    function refresh(silent) {
      try {
        applyInfo(ctx.api.call('host', 'watchPanel.get', {}))
        if (!silent) state.error = ''
      } catch (e) {
        if (!silent) state.error = errorText(e)
        state.loaded = true
      }
    }

    function refreshNow() {
      state.notice = ''
      refresh(false)
    }

    async function toggleBot(b) {
      if (state.busyBot !== 0) return
      state.busyBot = b.id
      state.error = ''
      state.notice = ''
      try {
        const info = await ctx.api.callAsync('host', 'watchPanel.setBot', {
          botId: b.id,
          on: !!b.watchOff,
        })
        state.busyBot = 0
        if (!applyInfo(info)) refresh(true)
        state.notice = b.name + (b.watchOff ? ' 监听已开启' : ' 监听已关闭')
      } catch (err) {
        state.busyBot = 0
        state.error = '切换监听失败:' + errorText(err)
        refresh(true)
      }
    }

    function toggleEvent(i) {
      state.expandedEvent = state.expandedEvent === i ? -1 : i
    }

    function botStateText(b) {
      const parts = []
      parts.push(b.watchOff ? '监听关' : '监听开')
      if (b.running) parts.push('运行中')
      return parts.join(' · ')
    }

    function eventMeta(ev) {
      const parts = []
      parts.push(fmtTime(ev.at))
      if (ev.botName) parts.push(String(ev.botName))
      parts.push(String(ev.level || 'hint'))
      parts.push(String(ev.source || '慢路'))
      if (Array.isArray(ev.reasons) && ev.reasons.length > 0) {
        parts.push(ev.reasons.join(', '))
      }
      return parts.join(' · ')
    }

    function levelColor(ev) {
      if (ev.level === 'correct' || ev.level === 'paused') return theme.errorText || theme.fg // paused 为旧事件兼容
      if (ev.level === 'warning') return theme.warningText || theme.tertiary
      return theme.tertiary
    }

    function stopPolling() {
      pollEpoch++
      if (pollTimer !== null) {
        clearTimeout(pollTimer)
        pollTimer = null
      }
    }

    async function poll(my) {
      if (!alive || my !== pollEpoch) return
      try {
        const info = await ctx.api.callAsync('host', 'watchPanel.get', {})
        if (!alive || my !== pollEpoch) return
        applyInfo(info)
      } catch (_e) {
        // 轮询失败不覆盖提示;下一次再试。
      }
      if (alive && my === pollEpoch) {
        pollTimer = setTimeout(function () { poll(my) }, 1500)
      }
    }

    function startPolling() {
      stopPolling()
      const my = pollEpoch
      pollTimer = setTimeout(function () { poll(my) }, 1500)
    }

    ctx.on('session', function () { refresh(true) })
    ctx.on('open', function () {
      refresh(false)
      startPolling()
    })
    ctx.on('page.close', stopPolling)
    onUnmount(function () {
      alive = false
      stopPolling()
    })
    refresh(false)

    return {
      state, theme, refreshNow, toggleBot, toggleEvent,
      botStateText, eventMeta, levelColor,
    }
  },
}

export const template = (
<Column fill gap="0" padding="16,22,14,22">
    <Row gap="10" align="center">
      <Icon name="eye" font-size="18" a-bind:color={theme.tertiary} />
      <Text font-size="20" font-weight="600" single-line a-bind:color={theme.fg}>监听</Text>
      <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>
        单机器人监听陪跑:偏离与停滞时提醒纠正,多次无改善暂停请你裁决
      </Text>
      <Button a-on:click={refreshNow}>刷新</Button>
    </Row>
    <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B4444C'} padding="6,0,0,0">{state.error}</Text>
    <Text a-if={state.notice !== ''} font-size="12" a-bind:color={theme.successText || theme.tertiary} padding="6,0,0,0">{state.notice}</Text>
    <Text a-if={state.loaded && !state.globalEnabled} font-size="12" a-bind:color={theme.warningText || theme.tertiary} padding="6,0,0,0">
      全局监听已关闭(设置/环境变量),下面的每机器人开关暂不生效。
    </Text>

    <Scroll fill-y grow min-height="0" radius="10" border="1"
            a-bind:border-color={theme.border} a-bind:background={theme.panel}>
      <Column padding="12" gap="10">

        <Column gap="8" padding="10,12" radius="8" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Icon name="bot" font-size="14" a-bind:color={theme.tertiary} />
            <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>每机器人开关</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>共 {state.bots.length} 个</Text>
          </Row>
          <Text a-if={state.loaded && state.bots.length === 0} font-size="12" a-bind:color={theme.tertiary}>
            还没有机器人。添加机器人后,它的监听开关会出现在这里,默认开启。
          </Text>
          <Column a-for="b in state.bots" a-key={b.id} gap="4" padding="8,10" radius="8" border="1"
                  a-bind:border-color={theme.border} a-bind:background={theme.panel}>
            <Row gap="8" align="center">
              <Text font-size="13" font-weight="600" single-line grow basis="0" min-width="0"
                    a-bind:color={theme.fg}>{b.name}</Text>
              <Text font-size="12" a-bind:color={theme.tertiary}>{botStateText(b)}</Text>
              <Button a-on:click={toggleBot(b)}>{b.watchOff ? '开启监听' : '关闭监听'}</Button>
            </Row>
            <Text a-if={state.busyBot === b.id} font-size="11" a-bind:color={theme.tertiary}>正在切换…</Text>
          </Column>
        </Column>

        <Column gap="8" padding="10,12" radius="8" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Icon name="gauge" font-size="14" a-bind:color={theme.tertiary} />
            <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>信号阈值</Text>
          </Row>
          <Text a-for="line in state.thresholds" a-key={line} font-size="12" a-bind:color={theme.tertiary}>{line}</Text>
          <Divider a-bind:color={theme.border} />
          <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>干预阶梯</Text>
          <Text a-for="line in state.ladder" a-key={line} font-size="12" a-bind:color={theme.tertiary}>{line}</Text>
        </Column>

        <Column gap="8" padding="10,12" radius="8" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Icon name="list" font-size="14" a-bind:color={theme.tertiary} />
            <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>监听事件</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>快路与慢路合并,最近 {state.events.length} 条</Text>
          </Row>
          <Text a-if={state.loaded && state.events.length === 0} font-size="12" a-bind:color={theme.tertiary}>
            监听开着,暂无干预。机器人偏离或停滞时,干预记录会出现在这里。
          </Text>
          <Column a-for="(ev, i) in state.events" a-key={eventMeta(ev) + ev.text} gap="3" padding="8,10" radius="8" border="1"
                  role="button" focusable a-bind:label={eventMeta(ev)} cursor="pointer" a-on:click={toggleEvent(i)}
                  a-bind:border-color={theme.border} a-bind:background={theme.panel}>
            <Text font-size="11" single-line a-bind:color={levelColor(ev)}>{eventMeta(ev)}</Text>
            <Text a-if={state.expandedEvent !== i} font-size="12" max-lines="2" a-bind:color={theme.fg}>{ev.text}</Text>
            <Text a-if={state.expandedEvent === i} font-size="12" a-bind:color={theme.fg}>{ev.text}</Text>
          </Column>
        </Column>

      </Column>
    </Scroll>
  </Column>
)
