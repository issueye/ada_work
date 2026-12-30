import { Button, Column, Divider, For, Modal, Row, ScrollView, Show, Split, Text, TextInput, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function BusPanel(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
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

  async function reload() {
    apply(await host.dispatch("host.bus.list"))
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
    } catch (e) {
      console.log('读取总线队列失败: ' + String(e))
    }
  }

  function refresh() {
    reload()
    poll()
    toast('总线状态已刷新')
  }

  async function publish() {
    const topic = state.pubTopic.trim()
    const text = state.pubText.trim()
    if (topic === '' || text === '') {
      toast('先填主题与正文')
      return
    }
    try {
      const r = await host.dispatch("host.bus.publish", {
        pluginId: 'bus-panel', topic: topic, text: text,
      })
      state.pubText = ''
      reload()
      toast('已发布到 ' + topic + '（匹配 ' + String((r && r.matched) || 0) + ' 个订阅）')
    } catch (e) {
      toast('发布失败: ' + String(e))
    }
  }

  async function subscribe() {
    const topic = state.subTopic.trim()
    if (topic === '') {
      toast('先填要订阅的主题，例如 topic/#')
      return
    }
    try {
      await host.dispatch("host.bus.subscribe", { pluginId: 'bus-panel', topic: topic })
      reload()
      poll()
      toast('已订阅 ' + topic)
    } catch (e) {
      toast('订阅失败: ' + String(e))
    }
  }

  async function unsubscribe(id) {
    try {
      await host.dispatch("host.bus.unsubscribe", { pluginId: 'bus-panel', subscriptionId: id })
      reload()
      toast('已取消订阅')
    } catch (e) {
      toast('取消失败: ' + String(e))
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
  onEvent("plugin.bus-panel.open", open)
  onEvent("plugin.bus-panel.bus.event", function () { poll() })
  reload()
  poll()
  return (
    <Modal open={state.open} onChange={(v) => { state.open = v }} class="w-[70%] h-[70%] gap-0 p-0 rounded-md bg-elevated">
      <Column class="w-full h-full gap-0">
        <Row class="h-[48px] py-0 px-4 justify-between items-center">
          <Text class="text-[15px] font-semibold text-fg">消息总线</Text>
          <Row role="button" focusable label="关闭消息总线" onClick={close} class="w-[32px] h-[32px] items-center justify-center rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[18px] text-tertiary">×</Text></Row>
        </Row>
        <Column class="py-0 px-4 gap-2">
          <Text class="text-[12px] text-tertiary">{summaryText()}</Text>
          <Text class="text-[12px] text-tertiary">{limitsText()}</Text>
          <Show when={!state.available}>
            <Text class="text-[12px] text-tertiary">宿主还没有创建总线实例；机器人第一次发布/订阅后这里会显示状态。</Text>
          </Show>
          <Row class="gap-1.5 items-center">
            <TextInput label="发布主题" placeholder="topic/ui" value={state.pubTopic} onChange={(v) => { state.pubTopic = v }} class="w-[220px]" />
            <TextInput label="测试消息内容" placeholder="发一条测试消息到 topic/*" value={state.pubText} onChange={(v) => { state.pubText = v }} class="grow" />
            <Button onClick={publish}>发布</Button>
          </Row>
          <Row class="gap-1.5 items-center">
            <TextInput label="订阅主题" placeholder="topic/#" value={state.subTopic} onChange={(v) => { state.subTopic = v }} class="w-[220px]" />
            <Button onClick={subscribe}>订阅（本面板）</Button>
          </Row>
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
                <Show when={state.subs.length === 0}>
                  <Text class="text-[12px] text-tertiary">还没有订阅。</Text>
                </Show>
                <Show when={state.subs.length > 0}>
                  <Column class="gap-1.5">
                  <For each={state.subs} key={(s) => s.id}>
                    {(s) => (
                      <Column class="gap-0.5 p-2 rounded-md hover:bg-fill-hover">
                    <Row class="gap-2 items-center">
                      <Text class="text-[12px] font-semibold truncate text-fg">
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
                      <Show when={s.pluginId === 'bus-panel'}>
                        <Button onClick={() => { unsubscribe(s.id) }}>取消订阅</Button>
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
                    <Button onClick={clearLive}>
                    清空（
                    {state.live.length}
                    ）
                  </Button>
                  </Show>
                </Row>
                <Show when={state.live.length === 0}>
                  <Text class="text-[12px] text-tertiary">先在上面订阅一个主题；收到消息时这里会实时出现。</Text>
                </Show>
                <Show when={state.live.length > 0}>
                  <Column class="gap-1.5">
                  <For each={state.live} key={(m) => m.id}>
                    {(m) => (
                      <Column class="gap-0.5 p-2 rounded-md hover:bg-fill-hover">
                    <Row class="gap-2 items-center">
                      <Text class="text-[12px] font-semibold truncate text-fg">{m.topic}</Text>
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
                <Show when={state.msgs.length === 0}>
                  <Text class="text-[12px] text-tertiary">还没有发布过消息。</Text>
                </Show>
                <Show when={state.msgs.length > 0}>
                  <Column class="gap-1.5">
                  <For each={state.msgs} key={(m) => m.id}>
                    {(m) => (
                      <Column class="gap-0.5 p-2 rounded-md hover:bg-fill-hover">
                    <Row class="gap-2 items-center">
                      <Text class="text-[12px] font-semibold truncate text-fg">{m.topic}</Text>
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
          <Button onClick={refresh}>刷新</Button>
          <Button onClick={close}>关闭</Button>
        </Row>
      </Column>
    </Modal>
  )
}

