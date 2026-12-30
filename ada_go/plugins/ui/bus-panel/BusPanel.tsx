import { Button, Column, Divider, For, Modal, PrimaryButton, Row, ScrollView, Show, Split, Text, TextInput, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function BusPanel(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    open: false,
    available: false,
    // 批2 三态分明:phase=loading(首帧/打开读取中,控件不可点)/
    // error(读取失败,明示原因可刷新重试)/unavailable(宿主未建总线)/
    // ready。busy 防重复;发布/取消订阅先内联武装确认;校验与动作
    // 错误贴触发行,成功统一 toast;刷新等结果回来才报成功。
    phase: 'loading',
    loadError: '',
    busy: '',
    pubError: '',
    subError: '',
    liveError: '',
    confirmPublish: false,
    confirmUnsubId: '',
    confirmClear: false,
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

  async function reload() {
    try {
      const info = await host.dispatch("host.bus.list")
      apply(info)
      state.phase = state.available ? 'ready' : 'unavailable'
      state.loadError = ''
      return true
    } catch (e) {
      state.phase = 'error'
      state.loadError = '读取总线状态失败: ' + String(e)
      return false
    }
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
  async function poll() {
    try {
      const d = await host.dispatch("host.bus.poll", { pluginId: 'bus-panel', limit: 20 })
      if (d && d.messages) appendLive(d.messages)
      state.liveError = ''
    } catch (e) {
      state.liveError = '读取总线队列失败: ' + String(e)
    }
  }

  async function refresh() {
    if (state.busy !== '') return
    state.busy = 'refresh'
    const ok = await reload()
    await poll()
    state.busy = ''
    // 真刷新:等读取结果回来才报成功,失败明示不假报。
    if (ok && state.liveError === '') toast('总线状态已刷新')
    else if (!ok) toast(state.loadError)
  }

  let confirmTimer = null
  function armConfirm() {
    if (confirmTimer !== null) clearTimeout(confirmTimer)
    confirmTimer = setTimeout(disarmConfirm, 15000)
  }
  function disarmConfirm() {
    state.confirmPublish = false
    state.confirmUnsubId = ''
    state.confirmClear = false
    if (confirmTimer !== null) { clearTimeout(confirmTimer); confirmTimer = null }
  }
  // 发布会真实触发订阅者:先武装,确认行写明 topic 再发;改主题/正文即解除武装。
  function askPublish() {
    if (state.busy !== '' || state.phase === 'loading') return
    if (state.pubTopic.trim() === '' || state.pubText.trim() === '') {
      state.pubError = '先填主题与正文'
      return
    }
    state.pubError = ''
    state.confirmPublish = true
    state.confirmUnsubId = ''
    armConfirm()
  }

  async function publish() {
    if (state.busy !== '') return
    const topic = state.pubTopic.trim()
    const text = state.pubText.trim()
    disarmConfirm()
    state.busy = 'publish'
    state.pubError = ''
    try {
      const r = await host.dispatch("host.bus.publish", {
        pluginId: 'bus-panel', topic: topic, text: text,
      })
      state.pubText = ''
      await reload()
      toast('已发布到 ' + topic + '（匹配 ' + String((r && r.matched) || 0) + ' 个订阅）')
    } catch (e) {
      state.pubError = '发布失败: ' + String(e)
    } finally {
      state.busy = ''
    }
  }

  async function subscribe() {
    if (state.busy !== '' || state.phase === 'loading') return
    const topic = state.subTopic.trim()
    if (topic === '') {
      state.subError = '先填要订阅的主题，例如 topic/#'
      return
    }
    state.busy = 'subscribe'
    state.subError = ''
    try {
      await host.dispatch("host.bus.subscribe", { pluginId: 'bus-panel', topic: topic })
      await reload()
      await poll()
      toast('已订阅 ' + topic + '（关面板后订阅仍保留）')
    } catch (e) {
      state.subError = '订阅失败: ' + String(e)
    } finally {
      state.busy = ''
    }
  }

  function askUnsubscribe(id) {
    state.confirmUnsubId = id
    state.confirmPublish = false
    armConfirm()
  }
  async function unsubscribe(id) {
    if (state.busy !== '') return
    disarmConfirm()
    state.busy = 'unsub:' + id
    state.subError = ''
    try {
      await host.dispatch("host.bus.unsubscribe", { pluginId: 'bus-panel', subscriptionId: id })
      await reload()
      toast('已取消订阅')
    } catch (e) {
      state.subError = '取消订阅失败: ' + String(e)
    } finally {
      state.busy = ''
    }
  }

  function clearLive() {
    if (!state.confirmClear) {
      state.confirmClear = true
      armConfirm()
      return
    }
    disarmConfirm()
    state.live = []
    toast('实时消息已清空')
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
    state.phase = 'loading'
    disarmConfirm()
    reload()
    poll()
  }

  function close() {
    state.open = false
  }

  // 宿主只发「打开」;关闭由弹窗自己(Esc/遮罩/按钮)写回 open。
  // 订阅不随面板关闭取消：它归这个插件所有，直到用户点「取消订阅」或插件被停用。
  onEvent("plugin.bus-panel.open", open)
  onEvent("plugin.bus-panel.bus.event", function () { poll() })
  reload()
  poll()
  return (
    <Modal open={state.open} onChange={(v) => { state.open = v }} class="w-[760px] max-w-[94%] h-[640px] max-h-[88%] gap-0 p-0 rounded-md bg-elevated">
      <Column class="w-full h-full gap-0">
        <Row class="h-[48px] py-0 px-4 justify-between items-center">
          <Text class="text-[15px] font-semibold text-fg">消息总线</Text>
          <Row role="button" focusable label="关闭消息总线" onClick={close} class="w-[32px] h-[32px] items-center justify-center rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[18px] text-tertiary">×</Text></Row>
        </Row>
        <Column class="py-0 px-4 gap-2">
          <Show when={state.phase === 'loading'}>
            <Text class="text-[12px] text-tertiary">正在读取总线状态…</Text>
          </Show>
          <Show when={state.phase === 'error'}>
            <Text class="text-[12px] text-error-text">{state.loadError}。点下方「刷新」重试。</Text>
          </Show>
          <Show when={state.phase === 'unavailable'}>
            <Text class="text-[12px] text-tertiary">宿主还没有创建总线实例；机器人或本面板第一次发布/订阅后这里会显示状态。</Text>
          </Show>
          <Show when={state.phase === 'ready'}>
            <Column class="gap-2">
              <Text class="text-[12px] text-tertiary">{summaryText()}</Text>
              <Text class="text-[12px] text-tertiary">{limitsText()}</Text>
            </Column>
          </Show>
          <Row class="gap-1.5 items-center flex-wrap">
            <TextInput disabled={state.phase === 'loading' || state.busy !== ''} label="发布主题" placeholder="topic/ui" value={state.pubTopic} onChange={(v) => { state.pubTopic = v; state.confirmPublish = false }} onSubmit={askPublish} class="w-[220px] max-w-full shrink min-w-0" />
            <TextInput disabled={state.phase === 'loading' || state.busy !== ''} label="测试消息内容" placeholder="发一条测试消息到 topic/*" value={state.pubText} onChange={(v) => { state.pubText = v; state.confirmPublish = false }} onSubmit={askPublish} class="grow basis-[180px] min-w-0" />
            <PrimaryButton disabled={state.phase === 'loading' || state.busy !== ''} onClick={askPublish}>{state.busy === 'publish' ? '发布中…' : '发布'}</PrimaryButton>
          </Row>
          <Show when={state.confirmPublish}>
            <Row class="gap-2 items-center flex-wrap">
              <Text class="text-[12px] grow basis-[200px] min-w-0 text-error-text">{'将真实发布到 ' + state.pubTopic.trim() + ' 并触发订阅者，确认发布？'}</Text>
              <Button disabled={state.busy !== ''} onClick={publish}>确认发布</Button>
              <Button disabled={state.busy !== ''} onClick={disarmConfirm}>取消</Button>
            </Row>
          </Show>
          <Show when={state.pubError !== ''}>
            <Text class="text-[12px] text-error-text">{state.pubError}</Text>
          </Show>
          <Row class="gap-1.5 items-center flex-wrap">
            <TextInput disabled={state.phase === 'loading' || state.busy !== ''} label="订阅主题" placeholder="topic/#" value={state.subTopic} onChange={(v) => { state.subTopic = v }} onSubmit={subscribe} class="w-[220px] max-w-full shrink min-w-0" />
            <Button disabled={state.phase === 'loading' || state.busy !== ''} onClick={subscribe}>{state.busy === 'subscribe' ? '订阅中…' : '订阅（本面板）'}</Button>
          </Row>
          <Show when={state.subError !== ''}>
            <Text class="text-[12px] text-error-text">{state.subError}</Text>
          </Show>
          <Text class="text-[12px] text-tertiary">订阅 sys/bus/# 可看每 20 秒聚合的丢弃诊断事件。</Text>
        </Column>
        <Split size="340" class="h-full grow">
          <Column class="w-full h-full gap-2 py-2 pr-4 pl-2">
            <Row class="justify-between items-center">
              <Text class="text-[13px] font-semibold text-fg">订阅</Text>
              <Text class="text-[12px] text-tertiary">
                {state.subs.length}
                 条
              </Text>
            </Row>
            <ScrollView class="h-full grow">
              <Column class="gap-1.5">
                <Show when={state.phase === 'loading'}>
                  <Text class="text-[12px] text-tertiary">正在读取订阅…</Text>
                </Show>
                <Show when={state.phase !== 'loading' && state.subs.length === 0}>
                  <Text class="text-[12px] text-tertiary">还没有订阅。</Text>
                </Show>
                <Show when={state.subs.length > 0}>
                  <Column class="gap-1.5">
                  <For each={state.subs} key={(s) => s.id}>
                    {(s) => (
                      <Column class="gap-0.5 p-2 rounded-md hover:bg-fill-hover">
                    <Row class="gap-2 items-center flex-wrap">
                      <Text tooltip={s.ownerName + ' · ' + s.topic} class="text-[12px] font-semibold truncate grow basis-[140px] min-w-0 text-fg">
                        {s.ownerName}
                         · 
                        {s.topic}
                      </Text>
                      <Text class="text-[12px] text-tertiary">{s.mode}</Text>
                      <Show when={s.hostOwned}>
                        <Text class="text-[12px] text-accent-ink">宿主</Text>
                      </Show>
                      <Show when={s.allowSelf}>
                        <Text class="text-[12px] text-warning-text">allowSelf</Text>
                      </Show>
                      <Show when={s.pluginId === 'bus-panel' && state.confirmUnsubId !== s.id}>
                        <Button disabled={state.busy !== ''} onClick={() => { askUnsubscribe(s.id) }}>{state.busy === 'unsub:' + s.id ? '取消中…' : '取消订阅'}</Button>
                      </Show>
                      <Show when={s.pluginId === 'bus-panel' && state.confirmUnsubId === s.id}>
                        <Button disabled={state.busy !== ''} onClick={() => { unsubscribe(s.id) }}>确认取消（丢队列）</Button>
                        <Button disabled={state.busy !== ''} onClick={disarmConfirm}>保留</Button>
                      </Show>
                    </Row>
                    <Row class="gap-2 items-center">
                      <Text class="text-[12px] text-tertiary">
                        队列 
                        {s.queue}
                         · 丢弃 
                        {s.dropped}
                      </Text>
                      <Show when={s.lastDrop}>
                        <Text class="text-[12px] text-tertiary">
                        最近丢弃原因: 
                        {s.lastDrop}
                      </Text>
                      </Show>
                      <Show when={s.sessionId > 0}>
                        <Text class="text-[12px] text-tertiary">
                        会话 #
                        {s.sessionId}
                      </Text>
                      </Show>
                      <Show when={s.expiresAt !== ''}>
                        <Text class="text-[12px] text-tertiary">
                        到期 
                        {s.expiresAt}
                      </Text>
                      </Show>
                    </Row>
                    <Show when={whereText(s) !== ''}>
                      <Text class="text-[12px] text-tertiary">
                      过滤 
                      {whereText(s)}
                    </Text>
                    </Show>
                  </Column>
                    )}
                  </For>
                </Column>
                </Show>
              </Column>
            </ScrollView>
          </Column>
          <Column class="w-full h-full gap-2 py-2 pr-2 pl-4">
            <ScrollView class="h-full grow">
              <Column class="gap-2.5">
                <Row class="justify-between items-center">
                  <Text class="text-[13px] font-semibold text-fg">实时消息（本面板订阅）</Text>
                  <Show when={state.live.length > 0}>
                    <Button disabled={state.busy !== ''} onClick={clearLive}>{state.confirmClear ? '确认清空' : '清空（' + state.live.length + '）'}</Button>
                  </Show>
                </Row>
                <Show when={state.liveError !== ''}>
                  <Text class="text-[12px] text-error-text">{state.liveError}</Text>
                </Show>
                <Show when={state.phase !== 'loading' && state.live.length === 0}>
                  <Text class="text-[12px] text-tertiary">先在上面订阅一个主题；收到消息时这里会实时出现。</Text>
                </Show>
                <Show when={state.live.length > 0}>
                  <Column class="gap-1.5">
                  <For each={state.live} key={(m) => m.id}>
                    {(m) => (
                      <Column class="gap-0.5 p-2 rounded-md hover:bg-fill-hover">
                    <Row class="gap-2 items-center flex-wrap">
                      <Text tooltip={m.topic} class="text-[12px] font-semibold truncate grow basis-0 min-w-0 text-fg">{m.topic}</Text>
                      <Text class="text-[12px] text-tertiary">
                        {m.from}
                         · 
                        {m.at}
                      </Text>
                    </Row>
                    <Text class="text-[12px] text-tertiary">{m.text}</Text>
                    <Show when={replyText(m) !== ''}>
                      <Text class="text-[12px] text-tertiary">{replyText(m)}</Text>
                    </Show>
                  </Column>
                    )}
                  </For>
                </Column>
                </Show>
                <Divider class="text-divider" />
                <Text class="text-[13px] font-semibold text-fg">最近消息（全总线）</Text>
                <Show when={state.phase !== 'loading' && state.msgs.length === 0}>
                  <Text class="text-[12px] text-tertiary">还没有发布过消息。</Text>
                </Show>
                <Show when={state.msgs.length > 0}>
                  <Column class="gap-1.5">
                  <For each={state.msgs} key={(m) => m.id}>
                    {(m) => (
                      <Column class="gap-0.5 p-2 rounded-md hover:bg-fill-hover">
                    <Row class="gap-2 items-center flex-wrap">
                      <Text tooltip={m.topic} class="text-[12px] font-semibold truncate grow basis-0 min-w-0 text-fg">{m.topic}</Text>
                      <Text class="text-[12px] text-tertiary">
                        {m.from}
                         · 
                        {m.at}
                      </Text>
                    </Row>
                    <Text class="text-[12px] text-tertiary">{m.text}</Text>
                  </Column>
                    )}
                  </For>
                </Column>
                </Show>
              </Column>
            </ScrollView>
          </Column>
        </Split>
        <Row class="py-3 px-4 justify-end gap-2 items-center">
          <Button disabled={state.busy !== ''} onClick={refresh}>{state.busy === 'refresh' ? '刷新中…' : '刷新'}</Button>
          <Button onClick={close}>关闭</Button>
        </Row>
      </Column>
    </Modal>
  )
}

