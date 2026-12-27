import { reactive } from 'ada:surface'

export default {
  name: 'BusPanel',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      open: false,
      available: false,
      subs: [],
      msgs: [],
      live: [],
      summary: { subscriptions: 0, queue: 0, dropped: 0 },
      limits: {},
      pubTopic: 'topic/ui',
      pubText: '',
      subTopic: 'topic/#',
    })

    function apply(info) {
      state.available = !!(info && info.available)
      state.subs = (info && info.subscriptions) || []
      state.msgs = (info && info.recent) || []
      state.summary = (info && info.summary) || { subscriptions: 0, queue: 0, dropped: 0 }
      state.limits = (info && info.limits) || {}
    }

    function reload() {
      apply(ctx.api.call('host', 'bus.list'))
    }

    function appendLive(msgs) {
      if (!msgs || msgs.length === 0) return
      const seen = {}
      for (let i = 0; i < state.live.length; i++) seen[state.live[i].id] = true
      const next = state.live.slice()
      for (let i = 0; i < msgs.length; i++) {
        if (seen[msgs[i].id]) continue
        seen[msgs[i].id] = true
        next.push(msgs[i])
      }
      // 面板只留最近 50 条，避免长时间开着的窗口越攒越多。
      state.live = next.slice(next.length > 50 ? next.length - 50 : 0)
    }

    // poll 是唯一的取走入口：宿主只推「有新消息」，正文由这里拉取。
    function poll() {
      try {
        const d = ctx.api.call('host', 'bus.poll', { pluginId: 'bus-panel', limit: 20 })
        if (d && d.messages) appendLive(d.messages)
      } catch (e) {
        ctx.log('读取总线队列失败: ' + String(e))
      }
    }

    function refresh() {
      reload()
      poll()
      ctx.toast('总线状态已刷新')
    }

    function publish() {
      const topic = state.pubTopic.trim()
      const text = state.pubText.trim()
      if (topic === '' || text === '') {
        ctx.toast('先填主题与正文')
        return
      }
      try {
        const r = ctx.api.call('host', 'bus.publish', {
          pluginId: 'bus-panel', topic: topic, text: text,
        })
        state.pubText = ''
        reload()
        ctx.toast('已发布到 ' + topic + '（匹配 ' + String((r && r.matched) || 0) + ' 个订阅）')
      } catch (e) {
        ctx.toast('发布失败: ' + String(e))
      }
    }

    function subscribe() {
      const topic = state.subTopic.trim()
      if (topic === '') {
        ctx.toast('先填要订阅的主题，例如 topic/#')
        return
      }
      try {
        ctx.api.call('host', 'bus.subscribe', { pluginId: 'bus-panel', topic: topic })
        reload()
        poll()
        ctx.toast('已订阅 ' + topic)
      } catch (e) {
        ctx.toast('订阅失败: ' + String(e))
      }
    }

    function unsubscribe(id) {
      try {
        ctx.api.call('host', 'bus.unsubscribe', { pluginId: 'bus-panel', subscriptionId: id })
        reload()
        ctx.toast('已取消订阅')
      } catch (e) {
        ctx.toast('取消失败: ' + String(e))
      }
    }

    function clearLive() {
      state.live = []
    }

    function summaryText() {
      const s = state.summary || {}
      return '订阅 ' + String(s.subscriptions || 0) + ' · 队列 ' + String(s.queue || 0) +
        ' · 丢弃 ' + String(s.dropped || 0)
    }

    function limitsText() {
      const l = state.limits || {}
      return '限额: 正文 ' + String(l.textRunes || 0) + ' 字符 · 每会话 ' +
        String(l.subscriptionsPerSession || 0) + ' 条订阅 · 宿主合计 ' +
        String(l.subscriptionsTotal || 0) + ' 条 · 每插件 ' +
        String(l.subscriptionsPerPlugin || 0) + ' 条 · 扇出 ' + String(l.maxFanout || 0) +
        ' · auto ' + String(l.autoPerBotPerMinute || 0) + ' 次/机器人/分钟'
    }

    function whereText(s) {
      const w = (s && s.where) || {}
      const keys = Object.keys(w)
      if (keys.length === 0) return ''
      return keys.map(function (k) { return k + '=' + String(w[k]) }).join(', ')
    }

    function replyText(m) {
      if (!m || !m.replyTo) return ''
      let text = '↩ 回复到 ' + String(m.replyTo)
      if (m.correlationId) text += ' · correlationId=' + String(m.correlationId)
      return text
    }

    function open() {
      state.open = true
      reload()
      poll()
    }

    function close() {
      state.open = false
    }

    // 宿主只发「打开」;关闭由弹窗自己(Esc/遮罩/按钮)写回 open。
    // 订阅不随面板关闭取消：它归这个插件所有，直到用户点「取消订阅」或插件被停用。
    ctx.on('open', open)
    ctx.on('bus.event', function () { poll() })
    reload()
    poll()

    return {
      state, theme, close, refresh, publish, subscribe, unsubscribe, clearLive,
      summaryText, limitsText, whereText, replyText,
    }
  },
}

export const template = (
<Modal a-model={state.open} width="70%" height="70%" gap="0" padding="0" radius="12" a-bind:background={theme.elevated}>
    <Column fill gap="0">
      <Row height="48" padding="0,16" justify="space-between" align="center">
        <Text font-size="15" font-weight="600" a-bind:color={theme.fg}>消息总线</Text>
        <Row a-on:click={close} width="32" height="32" align="center" justify="center" radius="6" cursor="pointer" role="button" focusable label="关闭消息总线" a-bind:hover-background={theme.fillHover}>
          <Text font-size="18" a-bind:color={theme.tertiary}>×</Text>
        </Row>
      </Row>
      <Column padding="0,16" gap="8">
        <Text font-size="12" a-bind:color={theme.tertiary}>{summaryText()}</Text>
        <Text font-size="12" a-bind:color={theme.tertiary}>{limitsText()}</Text>
        <Text a-if={!state.available} font-size="12" a-bind:color={theme.tertiary}>宿主还没有创建总线实例；机器人第一次发布/订阅后这里会显示状态。</Text>

        <Row gap="6" align="center">
          <TextInput a-model={state.pubTopic} placeholder="topic/ui" width="220" />
          <TextInput a-model={state.pubText} placeholder="发一条测试消息到 topic/*" grow />
          <Button a-on:click={publish}>发布</Button>
        </Row>

        <Row gap="6" align="center">
          <TextInput a-model={state.subTopic} placeholder="topic/#" width="220" />
          <Button a-on:click={subscribe}>订阅（本面板）</Button>
        </Row>
        <Text font-size="12" a-bind:color={theme.tertiary}>订阅 sys/bus/# 可看每 20 秒聚合的丢弃诊断事件。</Text>
      </Column>

      <Split size="340" fill-y grow>
        <Column fill gap="8" padding="8,16,8,8">
          <Row justify="space-between" align="center">
            <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>订阅</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>{state.subs.length} 条</Text>
          </Row>
          <Scroll fill-y grow>
            <Column gap="6">
              <Text a-if={state.subs.length === 0} font-size="12" a-bind:color={theme.tertiary}>还没有订阅。</Text>
              <Column a-if={state.subs.length > 0} gap="6">
                <Column a-for="s in state.subs" a-key={s.id} gap="2" padding="8,8" radius="6" a-bind:hover-background={theme.fillHover}>
                  <Row gap="8" align="center">
                    <Text font-size="12" font-weight="600" single-line a-bind:color={theme.fg}>{s.ownerName} · {s.topic}</Text>
                    <Text font-size="12" a-bind:color={theme.tertiary}>{s.mode}</Text>
                    <Text a-if={s.hostOwned} font-size="12" a-bind:color={theme.accentInk}>宿主</Text>
                    <Text a-if={s.allowSelf} font-size="12" a-bind:color={theme.warningText}>allowSelf</Text>
                    <Button a-if={s.pluginId === 'bus-panel'} a-on:click={unsubscribe(s.id)}>取消订阅</Button>
                  </Row>
                  <Row gap="8" align="center">
                    <Text font-size="12" a-bind:color={theme.tertiary}>队列 {s.queue} · 丢弃 {s.dropped}</Text>
                    <Text a-if={s.lastDrop} font-size="12" a-bind:color={theme.tertiary}>最近丢弃原因: {s.lastDrop}</Text>
                    <Text a-if={s.sessionId > 0} font-size="12" a-bind:color={theme.tertiary}>会话 #{s.sessionId}</Text>
                    <Text a-if={s.expiresAt !== ''} font-size="12" a-bind:color={theme.tertiary}>到期 {s.expiresAt}</Text>
                  </Row>
                  <Text a-if={whereText(s) !== ''} font-size="12" a-bind:color={theme.tertiary}>过滤 {whereText(s)}</Text>
                </Column>
              </Column>
            </Column>
          </Scroll>
        </Column>

        <Column fill gap="8" padding="8,8,8,16">
          <Scroll fill-y grow>
            <Column gap="10">
              <Row justify="space-between" align="center">
                <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>实时消息（本面板订阅）</Text>
                <Button a-if={state.live.length > 0} a-on:click={clearLive}>清空（{state.live.length}）</Button>
              </Row>
              <Text a-if={state.live.length === 0} font-size="12" a-bind:color={theme.tertiary}>先在上面订阅一个主题；收到消息时这里会实时出现。</Text>
              <Column a-if={state.live.length > 0} gap="6">
                <Column a-for="m in state.live" a-key={m.id} gap="2" padding="8,8" radius="6" a-bind:hover-background={theme.fillHover}>
                  <Row gap="8" align="center">
                    <Text font-size="12" font-weight="600" single-line a-bind:color={theme.fg}>{m.topic}</Text>
                    <Text font-size="12" a-bind:color={theme.tertiary}>{m.from} · {m.at}</Text>
                  </Row>
                  <Text font-size="12" a-bind:color={theme.tertiary}>{m.text}</Text>
                  <Text a-if={replyText(m) !== ''} font-size="12" a-bind:color={theme.tertiary}>{replyText(m)}</Text>
                </Column>
              </Column>

              <Divider a-bind:color={theme.divider} />
              <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>最近消息（全总线）</Text>
              <Text a-if={state.msgs.length === 0} font-size="12" a-bind:color={theme.tertiary}>还没有发布过消息。</Text>
              <Column a-if={state.msgs.length > 0} gap="6">
                <Column a-for="m in state.msgs" a-key={m.id} gap="2" padding="8,8" radius="6" a-bind:hover-background={theme.fillHover}>
                  <Row gap="8" align="center">
                    <Text font-size="12" font-weight="600" single-line a-bind:color={theme.fg}>{m.topic}</Text>
                    <Text font-size="12" a-bind:color={theme.tertiary}>{m.from} · {m.at}</Text>
                  </Row>
                  <Text font-size="12" a-bind:color={theme.tertiary}>{m.text}</Text>
                </Column>
              </Column>
            </Column>
          </Scroll>
        </Column>
      </Split>
      <Row padding="12,16" justify="end" gap="8" align="center">
        <Button a-on:click={refresh}>刷新</Button>
        <Button a-on:click={close}>关闭</Button>
      </Row>
    </Column>
  </Modal>
)
