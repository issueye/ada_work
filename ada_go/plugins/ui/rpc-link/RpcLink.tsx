import { Button, Checkbox, Column, Divider, For, PrimaryButton, Row, ScrollView, Segmented, Show, Spacer, Text, TextInput, onUnmount, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function RpcLink(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    loaded: false,
    available: false,
    busy: false,
    refreshing: false,
    // 批2:error 只留读取失败(页顶);开启/停止的校验与失败贴按钮行
    // (actionError);成功统一 toast;loaded 前不显假空态、控件不可点。
    error: '',
    actionError: '',
    stateName: 'stopped',
    running: false,
    tab: '局域网直连',
    listen: '0.0.0.0:17890',
    relay: '',
    room: '',
    token: '',
    showToken: false,
    choices: [],
    members: [],
    address: '',
    addresses: [],
    botId: 0,
    botName: '',
    workspace: '',
    message: '',
    startedAt: '',
  })

  let pollTimer = null
  let pollEpoch = 0
  let alive = true

  function applyConfig(cfg) {
    if (!cfg) return
    state.tab = cfg.mode === 'relay' ? '中继连接' : '局域网直连'
    state.listen = cfg.listen || '0.0.0.0:17890'
    state.relay = cfg.relay || ''
    state.room = cfg.room || ''
    state.token = cfg.token || ''
  }

  function seedSelection(info) {
    const ids = info && info.config && Array.isArray(info.config.botIds) ? info.config.botIds : []
    const seen = {}
    const out = []
    for (const raw of ids) {
      const id = Number(raw)
      if (id > 0 && !seen[id]) {
        seen[id] = true
        out.push(id)
      }
    }
    if (out.length === 0 && state.botId > 0) out.push(state.botId)
    return out
  }

  function mapChoice(b, chosen) {
    const id = Number(b.id) || 0
    return {
      id: id,
      name: b.name || '',
      workspace: b.resolved || b.workspace || '',
      current: id === state.botId,
      selected: !!chosen[id],
    }
  }

  // rebuildChoices 在重置表单时用保存的 BotIDs（没有就默认当前会话机器人）。
  function rebuildChoices(infoBots, info) {
    const list = Array.isArray(infoBots) ? infoBots : []
    const chosen = {}
    for (const id of seedSelection(info)) chosen[id] = true
    state.choices = list.map((b) => mapChoice(b, chosen))
  }

  // mergeChoices 在轮询时刷新已有机器人清单，但保留用户当前的勾选。
  function mergeChoices(infoBots) {
    const list = Array.isArray(infoBots) ? infoBots : []
    const chosen = {}
    for (const old of state.choices) {
      if (old.selected) chosen[old.id] = true
    }
    if (state.choices.length === 0) {
      for (const id of seedSelection({ config: {} })) chosen[id] = true
    }
    state.choices = list.map((b) => mapChoice(b, chosen))
  }

  function selectedIDs() {
    const out = []
    for (const c of state.choices) {
      if (c.selected) out.push(c.id)
    }
    return out
  }

  function selectedCount() {
    return selectedIDs().length
  }

  function applyInfo(info, syncForm) {
    if (!info) return false
    state.available = !!info.available
    state.stateName = info.state || 'stopped'
    state.running = !!info.running
    state.botId = Number(info.botId) || 0
    state.botName = info.botName || ''
    state.workspace = info.workspace || ''
    state.members = Array.isArray(info.members) ? info.members : []
    state.address = info.address || ''
    state.addresses = Array.isArray(info.addresses) ? info.addresses : []
    state.message = info.message || ''
    state.startedAt = info.startedAt || ''
    if (syncForm) {
      applyConfig(info.config || {})
      rebuildChoices(info.bots, info)
    } else {
      mergeChoices(info.bots)
    }
    state.loaded = true
    return true
  }

  async function refreshAll() {
    state.error = ''
    try {
      applyInfo(await host.dispatch("host.rpclink.get"), true)
    } catch (e) {
      state.error = errorText(e)
    }
    state.loaded = true
  }

  async function refreshStatus(manual) {
    if (state.refreshing) return
    state.refreshing = true
    try {
      applyInfo(await host.dispatch("host.rpclink.get"), false)
      state.error = ''
      if (manual) toast('RPC 状态已刷新')
    } catch (e) {
      state.error = '读取 RPC 状态失败: ' + errorText(e)
    } finally {
      state.refreshing = false
      state.loaded = true
    }
  }

  function formConfig() {
    return {
      mode: state.tab === '中继连接' ? 'relay' : 'lan',
      listen: state.listen,
      relay: state.relay,
      room: state.room,
      token: state.token,
    }
  }

  async function start() {
    if (state.busy) return
    if (state.running) {
      state.actionError = 'RPC 连接已在运行，请先停止当前连接'
      return
    }
    if (!state.available) {
      state.actionError = 'RPC 连接后端未就绪'
      return
    }
    const ids = selectedIDs()
    if (ids.length === 0) {
      state.actionError = '' // 已勾选提示就在按钮旁,不重复报错
      return
    }
    state.busy = true
    state.actionError = ''
    try {
      const info = await host.dispatch("host.rpclink.start", {
        botIds: ids,
        config: formConfig(),
      })
      applyInfo(info, true)
      toast('已发起 RPC 连接（' + ids.length + ' 个机器人）')
    } catch (e) {
      state.actionError = '开启失败: ' + errorText(e)
    } finally {
      state.busy = false
    }
  }

  async function stop() {
    if (state.busy) return
    state.busy = true
    state.actionError = ''
    try {
      const info = await host.dispatch("host.rpclink.stop")
      applyInfo(info, false)
      toast('RPC 连接已停止')
    } catch (e) {
      state.actionError = '停止失败: ' + errorText(e)
    } finally {
      state.busy = false
    }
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
      const info = await host.dispatch("host.rpclink.get")
      if (!alive || my !== pollEpoch) return
      applyInfo(info, false)
    } catch (_e) {
      // 轮询失败不覆盖用户正在看的错误提示；下一次请求会重新尝试。
    }
    if (alive && my === pollEpoch) {
      pollTimer = setTimeout(function () { poll(my) }, 1000)
    }
  }

  function startPolling() {
    stopPolling()
    const my = pollEpoch
    pollTimer = setTimeout(function () { poll(my) }, 250)
  }

  function toggleToken() {
    state.showToken = !state.showToken
  }

  function tokenState() {
    return state.token ? '已设置' : '未设置'
  }

  function canStop() {
    return state.loaded && state.running && !state.busy
  }

  function canStart() {
    return state.loaded && state.available && !state.running && !state.busy &&
      state.choices.length > 0 && selectedCount() > 0
  }

  function stateLabel() {
    if (!state.loaded) return '正在读取…'
    if (state.stateName === 'running') return '运行中'
    if (state.stateName === 'starting') return '启动中…'
    if (state.stateName === 'error') return '启动失败'
    return '未启动'
  }

  function stateColor() {
    if (state.stateName === 'running') return theme().successText || theme().fg
    if (state.stateName === 'error') return theme().errorText
    return theme().tertiary
  }

  onEvent("plugin.rpc-link.session", function () { refreshStatus(false) })
  onEvent("plugin.rpc-link.open", function () {
    refreshAll()
    startPolling()
  })
  onEvent("plugin.rpc-link.page.close", stopPolling)
  onUnmount(function () {
    alive = false
    stopPolling()
  })
  refreshAll()
  return (
    /* RPC 连接整页(page.main):页头与返回栏由宿主画,这里不重复标题;
    统一骨架——分区标题 13/600 + 发丝线、行式列表、去三层卡。 */
    <Column class="w-full h-full gap-0">
      <ScrollView class="h-full grow min-h-0">
        <Column class="py-4 px-4 gap-4 w-full max-w-[860px]">
          <Column class="gap-1">
            <Text class="text-[15px] font-semibold text-fg">供移动端连接桌面客户端</Text>
            <Text class="text-[13px] leading-[1.5] text-muted">

            多选机器人聚合到同一个客户端出口，只使用一个监听地址或一个中继房间；各机器人仍用自己的工作区、模型、权限与插件配置。手机连接到这个客户端后，会看到客户端下的机器人和每个机器人的会话。

            </Text>
          </Column>
          <Show when={state.error !== ''}>
            <Text class="text-[13px] text-error-text">{state.error}</Text>
          </Show>
          <Show when={state.message !== ''}>
            <Text class="text-[13px] text-muted">{state.message}</Text>
          </Show>
          <Show when={!state.running}>
            <Column class="gap-0">
            <Row class="gap-2 items-center pt-0 px-0 pb-2">
              <Text class="text-[13px] font-semibold text-fg">机器人</Text>
              <Spacer />
              <Text class="text-[12px] text-tertiary">
                已选 
                {selectedCount()}
                 / 
                {state.choices.length}
              </Text>
            </Row>
            <Divider class="text-divider" />
            <Show when={!state.loaded}>
              <Text class="text-[13px] text-muted py-2.5 px-0">正在读取机器人与连接状态…</Text>
            </Show>
            <Show when={state.loaded && state.choices.length === 0}>
              <Text class="text-[13px] text-muted py-2.5 px-0">

            桌面还没有已存在的机器人，请先在主界面添加机器人。

            </Text>
            </Show>
            <Show when={state.choices.length > 0}>
              <Column class="gap-0">
              <For each={state.choices} key={(bot) => bot.id}>
                {(bot) => (
                  <Column class="gap-0">
                <Row class="gap-2.5 items-center flex-wrap py-[9px] px-2 rounded-md hover:bg-fill-hover">
                  <Checkbox disabled={!state.loaded || state.busy} checked={bot.selected} label={bot.name} onChange={(v) => { bot.selected = v }} />
                  <Show when={bot.current}>
                    <Text class="text-[12px] text-tertiary">当前会话</Text>
                  </Show>
                  <Spacer />
                  <Text tooltip={bot.workspace || '未设置工作区'} class="text-[12px] truncate grow basis-[180px] min-w-0 text-right text-tertiary">{bot.workspace || '未设置工作区'}</Text>
                </Row>
                <Divider class="text-divider" />
              </Column>
                )}
              </For>
            </Column>
            </Show>
          </Column>
          </Show>
          <Show when={!state.running}>
            <Column class="gap-3">
            <Column class="gap-0">
              <Text class="text-[13px] font-semibold text-fg pt-0 px-0 pb-2">连接方式</Text>
              <Divider class="text-divider" />
            </Column>
            <Segmented label="连接方式" tooltip="连接方式：局域网直连或中继连接" disabled={!state.loaded || state.busy} options="局域网直连,中继连接" value={state.tab} onChange={(v) => { state.tab = v }} />
            <Show when={state.tab === '局域网直连'}>
              <Column class="gap-1.5">
              <Text class="text-[13px] font-semibold text-fg">监听地址</Text>
              <TextInput label="监听地址" placeholder="监听地址，如 0.0.0.0:17890" disabled={!state.loaded || state.busy} value={state.listen} onChange={(v) => { state.listen = v }} />
              <Text class="text-[12px] leading-[1.5] text-muted">

              0.0.0.0:17890 可供同一 Wi-Fi 里的手机访问；只填 127.0.0.1 则限本机。无论选几个机器人都只监听这一个地址；端口填 0 由系统分配。监听非回环地址时必须填写访问令牌。

              </Text>
            </Column>
            </Show>
            <Show when={state.tab === '中继连接'}>
              <Column class="gap-3">
              <Row class="gap-3 items-start flex-wrap">
                <Column class="gap-1.5 grow basis-[240px] min-w-0">
                  <Text class="text-[13px] font-semibold text-fg">中继地址</Text>
                  <TextInput label="中继地址" placeholder="中继地址，如 relay.example.com:17900" disabled={!state.loaded || state.busy} value={state.relay} onChange={(v) => { state.relay = v }} />
                </Column>
                <Column class="gap-1.5 grow basis-[240px] min-w-0">
                  <Text class="text-[13px] font-semibold text-fg">房间号</Text>
                  <TextInput label="房间号" placeholder="房间号，如 office-desktop" disabled={!state.loaded || state.busy} value={state.room} onChange={(v) => { state.room = v }} />
                </Column>
              </Row>
              <Text class="text-[12px] leading-[1.5] text-muted">

              中继服务需已运行（ada relay）；手机与电脑填相同的地址、房间号和令牌。省略端口时默认 17900。无论选几个机器人都只使用这一个房间。

              </Text>
            </Column>
            </Show>
            <Column class="gap-1.5">
              <Text class="text-[13px] font-semibold text-fg">访问令牌</Text>
              <Row class="gap-2 items-center">
                <Column class="grow basis-0 min-w-0"><TextInput password={!state.showToken} label="访问令牌（手机连接时填同一个）" placeholder="访问令牌（手机连接时填同一个）" disabled={!state.loaded || state.busy} value={state.token} onChange={(v) => { state.token = v }} /></Column>
                <Button disabled={!state.loaded || state.busy} onClick={toggleToken}>{state.showToken ? '隐藏' : '显示'}</Button>
              </Row>
              <Text class="text-[12px] leading-[1.5] text-muted">

              桌面与手机必须一致；保存在本机配置目录，不写入日志。强烈建议设置，局域网监听非回环地址时必填。

              </Text>
            </Column>
            <Row class="gap-2.5 items-center flex-wrap">
              <PrimaryButton disabled={!canStart()} onClick={start}>{state.busy ? '开启中…' : '开启 RPC 连接'}</PrimaryButton>
              <Show when={state.actionError !== ''}>
                <Text class="text-[13px] text-error-text">{state.actionError}</Text>
              </Show>
              <Show when={state.choices.length > 0 && selectedCount() === 0}>
                <Text class="text-[13px] text-error-text">

              至少勾选一个机器人。

              </Text>
              </Show>
              <Text class="text-[12px] text-tertiary">中继为明文 TCP，请放在可信网络或 VPN / SSH 隧道内。</Text>
            </Row>
          </Column>
          </Show>
          <Show when={state.running}>
            <Column class="gap-3">
            <Column class="gap-0">
              <Row class="gap-2 items-center pt-0 px-0 pb-2">
                <Text class="text-[13px] font-semibold text-fg">客户端出口</Text>
                <Text class="text-[13px] font-semibold" style={{ color: stateColor() }}>{stateLabel()}</Text>
                <Spacer />
                <Show when={state.stateName === 'running' && state.members.length > 0}>
                  <Text class="text-[12px] text-tertiary">
                  {state.members.length}
                   个机器人 · 共用 1 个出口

                </Text>
                </Show>
              </Row>
              <Divider class="text-divider" />
            </Column>
            <Show when={state.tab === '局域网直连' && state.addresses.length > 0}>
              <Column class="gap-1">
              <Text class="text-[13px] text-muted">手机端「局域网模式」服务器地址（任选一个，所有机器人共用一个出口）：</Text>
              <For each={state.addresses} key={(addr) => addr}>
                {(addr) => (
                  <Text class="text-[15px] font-semibold text-fg">{addr}</Text>
                )}
              </For>
            </Column>
            </Show>
            <Show when={state.tab === '局域网直连' && state.stateName === 'starting'}>
              <Text class="text-[13px] text-muted">

            正在启动机器人并绑定唯一的客户端出口…

            </Text>
            </Show>
            <Show when={state.tab === '局域网直连' && state.stateName === 'running' && state.addresses.length === 0}>
              <Text class="text-[13px] text-muted">

            未发现可用局域网地址，可改监听 0.0.0.0 后重试，或用 adb reverse 配 127.0.0.1。

            </Text>
            </Show>
            <Show when={state.tab === '中继连接' && state.stateName === 'running'}>
              <Column class="gap-1">
              <Text class="text-[13px] text-fg">
                中继：
                {state.relay}
              </Text>
              <Text class="text-[13px] text-fg">
                房间号：
                {state.room}
              </Text>
            </Column>
            </Show>
            <Show when={state.tab === '中继连接' && state.stateName === 'starting'}>
              <Text class="text-[13px] text-muted">

            正在连接中继并注册唯一房间…

            </Text>
            </Show>
            <Column class="gap-0">
              <Text class="text-[13px] font-semibold text-fg pt-0 px-0 pb-2">
                已包含的机器人（
                {state.members.length}
                ）
              </Text>
              <Divider class="text-divider" />
              <Text class="text-[12px] text-muted pt-2 px-0 pb-1">

              手机连接到这个客户端后，会看到这些机器人，以及每个机器人下列出的会话。

              </Text>
              <Show when={state.members.length > 0}>
                <Column class="gap-0">
                <For each={state.members} key={(m) => m.botId}>
                  {(m) => (
                    <Column class="gap-0">
                  <Row class="gap-2 items-center p-2 rounded-md hover:bg-fill-hover"><Text class="text-[13px] font-semibold text-fg">{m.botName}</Text></Row>
                  <Divider class="text-divider" />
                </Column>
                  )}
                </For>
              </Column>
              </Show>
            </Column>
            <Text class="text-[12px] text-muted">
              访问令牌：与上方设置保持一致（当前
              {tokenState()}
              ）。
            </Text>
            <Row class="gap-2.5 items-center flex-wrap">
              <Button disabled={!canStop()} onClick={stop}>{state.busy ? '停止中…' : '停止客户端连接'}</Button>
              <Show when={state.actionError !== ''}>
                <Text class="text-[13px] text-error-text">{state.actionError}</Text>
              </Show>
              <Text class="text-[12px] text-tertiary">停止后可重新选择机器人并修改参数。</Text>
            </Row>
          </Column>
          </Show>
          <Column class="gap-0">
            <Divider class="text-divider" />
            <Row class="gap-2 items-center flex-wrap pt-2.5 px-0 pb-0">
              <Text class="text-[13px] font-semibold" style={{ color: stateColor() }}>
                ● 
                {stateLabel()}
              </Text>
              <Text class="text-[12px] text-tertiary">{state.running ? '关闭或退出桌面后连接结束。' : '配置已保存到本机配置目录。'}</Text>
              <Spacer />
              <Row role="button" focusable disabled={!state.loaded || state.refreshing} label="刷新状态" onClick={() => { refreshStatus(true) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-muted">{state.refreshing ? '刷新中…' : '刷新状态'}</Text></Row>
            </Row>
          </Column>
        </Column>
      </ScrollView>
    </Column>
  )
}

