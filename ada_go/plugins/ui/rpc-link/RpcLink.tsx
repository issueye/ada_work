import { Button, Checkbox, Column, Divider, For, PrimaryButton, Row, ScrollView, Segmented, Show, Spacer, Text, TextInput, onUnmount, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function RpcLink(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    loaded: false,
    available: false,
    busy: false,
    error: '',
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

  async function refreshStatus() {
    try {
      applyInfo(await host.dispatch("host.rpclink.get"), false)
    } catch (e) {
      state.error = errorText(e)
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
      state.error = 'RPC 连接已在运行，请先停止当前连接'
      return
    }
    if (!state.available) {
      state.error = 'RPC 连接后端未就绪'
      return
    }
    const ids = selectedIDs()
    if (ids.length === 0) {
      state.error = '至少勾选一个已有的机器人'
      return
    }
    state.busy = true
    state.error = ''
    try {
      const info = await host.dispatch("host.rpclink.start", {
        botIds: ids,
        config: formConfig(),
      })
      applyInfo(info, true)
      toast('已发起 RPC 连接（' + ids.length + ' 个机器人）')
    } catch (e) {
      state.error = errorText(e)
    } finally {
      state.busy = false
    }
  }

  async function stop() {
    if (state.busy) return
    state.busy = true
    state.error = ''
    try {
      const info = await host.dispatch("host.rpclink.stop")
      applyInfo(info, false)
      toast('RPC 连接已停止')
    } catch (e) {
      state.error = errorText(e)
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
    return state.running && !state.busy
  }

  function canStart() {
    return !state.running && !state.busy
  }

  function stateLabel() {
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

  onEvent("plugin.rpc-link.session", refreshStatus)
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
    <Column style={{ width: "fill", height: "fill", gap: 0 }}>
      <ScrollView style={{ height: "fill", flexGrow: 1, minHeight: 0 }}>
        <Column style={{ padding: "16,24", gap: 16 }}>
          <Column style={{ gap: 4 }}>
            <Text style={{ fontSize: 15, fontWeight: 600, color: theme().fg }}>供移动端连接桌面客户端</Text>
            <Text style={{ fontSize: 13, lineHeight: 1.5, color: theme().muted }}>

            多选机器人聚合到同一个客户端出口，只使用一个监听地址或一个中继房间；各机器人仍用自己的工作区、模型、权限与插件配置。手机连接到这个客户端后，会看到客户端下的机器人和每个机器人的会话。

            </Text>
          </Column>
          <Show when={state.error !== ''}>
            <Text style={{ fontSize: 13, color: theme().errorText }}>{state.error}</Text>
          </Show>
          <Show when={state.message !== ''}>
            <Text style={{ fontSize: 13, color: theme().muted }}>{state.message}</Text>
          </Show>
          <Show when={!state.running}>
            <Column style={{ gap: 0 }}>
            <Row style={{ gap: 8, alignItems: "center", padding: "0,0,8,0" }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>机器人</Text>
              <Spacer />
              <Text style={{ fontSize: 12, color: theme().tertiary }}>
                已选 
                {selectedCount()}
                 / 
                {state.choices.length}
              </Text>
            </Row>
            <Divider style={{ color: theme().divider }} />
            <Show when={state.choices.length === 0}>
              <Text style={{ fontSize: 13, color: theme().muted, padding: "10,0" }}>

            桌面还没有已存在的机器人，请先在主界面添加机器人。

            </Text>
            </Show>
            <Show when={state.choices.length > 0}>
              <Column style={{ gap: 0 }}>
              <For each={state.choices} key={(bot) => bot.id}>
                {(bot) => (
                  <Column style={{ gap: 0 }}>
                <Row style={{ gap: 10, alignItems: "center", padding: "9,8", borderRadius: 6, hover: { background: theme().fillHover } }}>
                  <Checkbox checked={bot.selected} onChange={(v) => { bot.selected = v }}>{bot.name}</Checkbox>
                  <Show when={bot.current}>
                    <Text style={{ fontSize: 12, color: theme().tertiary }}>当前会话</Text>
                  </Show>
                  <Spacer />
                  <Text style={{ fontSize: 12, singleLine: true, color: theme().tertiary }}>{bot.workspace || '未设置工作区'}</Text>
                </Row>
                <Divider style={{ color: theme().divider }} />
              </Column>
                )}
              </For>
            </Column>
            </Show>
          </Column>
          </Show>
          <Show when={!state.running}>
            <Column style={{ gap: 12 }}>
            <Column style={{ gap: 0 }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg, padding: "0,0,8,0" }}>连接方式</Text>
              <Divider style={{ color: theme().divider }} />
            </Column>
            <Segmented options="局域网直连,中继连接" value={state.tab} onChange={(v) => { state.tab = v }} />
            <Show when={state.tab === '局域网直连'}>
              <Column style={{ gap: 6 }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>监听地址</Text>
              <TextInput placeholder="监听地址，如 0.0.0.0:17890" value={state.listen} onChange={(v) => { state.listen = v }} />
              <Text style={{ fontSize: 12, lineHeight: 1.5, color: theme().muted }}>

              0.0.0.0:17890 可供同一 Wi-Fi 里的手机访问；只填 127.0.0.1 则限本机。无论选几个机器人都只监听这一个地址；端口填 0 由系统分配。监听非回环地址时必须填写访问令牌。

              </Text>
            </Column>
            </Show>
            <Show when={state.tab === '中继连接'}>
              <Column style={{ gap: 12 }}>
              <Row style={{ gap: 12, alignItems: "start" }}>
                <Column style={{ gap: 6, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
                  <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>中继地址</Text>
                  <TextInput placeholder="中继地址，如 relay.example.com:17900" value={state.relay} onChange={(v) => { state.relay = v }} />
                </Column>
                <Column style={{ gap: 6, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
                  <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>房间号</Text>
                  <TextInput placeholder="房间号，如 office-desktop" value={state.room} onChange={(v) => { state.room = v }} />
                </Column>
              </Row>
              <Text style={{ fontSize: 12, lineHeight: 1.5, color: theme().muted }}>

              中继服务需已运行（ada relay）；手机与电脑填相同的地址、房间号和令牌。省略端口时默认 17900。无论选几个机器人都只使用这一个房间。

              </Text>
            </Column>
            </Show>
            <Column style={{ gap: 6 }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>访问令牌</Text>
              <Row style={{ gap: 8, alignItems: "center" }}>
                <Column style={{ flexGrow: 1, flexBasis: 0, minWidth: 0 }}><TextInput password={!state.showToken} placeholder="访问令牌（手机连接时填同一个）" value={state.token} onChange={(v) => { state.token = v }} /></Column>
                <Button onClick={toggleToken}>{state.showToken ? '隐藏' : '显示'}</Button>
              </Row>
              <Text style={{ fontSize: 12, lineHeight: 1.5, color: theme().muted }}>

              桌面与手机必须一致；保存在本机配置目录，不写入日志。强烈建议设置，局域网监听非回环地址时必填。

              </Text>
            </Column>
            <Row style={{ gap: 10, alignItems: "center" }}>
              <Show when={canStart()}>
                <PrimaryButton onClick={start}>开启 RPC 连接</PrimaryButton>
              </Show>
              <Show when={state.busy}>
                <Text style={{ fontSize: 13, color: theme().muted }}>正在处理…</Text>
              </Show>
              <Show when={state.choices.length > 0 && selectedCount() === 0}>
                <Text style={{ fontSize: 13, color: theme().errorText }}>

              至少勾选一个机器人。

              </Text>
              </Show>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>中继为明文 TCP，请放在可信网络或 VPN / SSH 隧道内。</Text>
            </Row>
          </Column>
          </Show>
          <Show when={state.running}>
            <Column style={{ gap: 12 }}>
            <Column style={{ gap: 0 }}>
              <Row style={{ gap: 8, alignItems: "center", padding: "0,0,8,0" }}>
                <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>客户端出口</Text>
                <Text style={{ fontSize: 13, fontWeight: 600, color: stateColor() }}>{stateLabel()}</Text>
                <Spacer />
                <Show when={state.stateName === 'running' && state.members.length > 0}>
                  <Text style={{ fontSize: 12, color: theme().tertiary }}>
                  {state.members.length}
                   个机器人 · 共用 1 个出口

                </Text>
                </Show>
              </Row>
              <Divider style={{ color: theme().divider }} />
            </Column>
            <Show when={state.tab === '局域网直连' && state.addresses.length > 0}>
              <Column style={{ gap: 4 }}>
              <Text style={{ fontSize: 13, color: theme().muted }}>手机端「局域网模式」服务器地址（任选一个，所有机器人共用一个出口）：</Text>
              <For each={state.addresses} key={(addr) => addr}>
                {(addr) => (
                  <Text style={{ fontSize: 15, fontWeight: 600, color: theme().fg }}>{addr}</Text>
                )}
              </For>
            </Column>
            </Show>
            <Show when={state.tab === '局域网直连' && state.stateName === 'starting'}>
              <Text style={{ fontSize: 13, color: theme().muted }}>

            正在启动机器人并绑定唯一的客户端出口…

            </Text>
            </Show>
            <Show when={state.tab === '局域网直连' && state.stateName === 'running' && state.addresses.length === 0}>
              <Text style={{ fontSize: 13, color: theme().muted }}>

            未发现可用局域网地址，可改监听 0.0.0.0 后重试，或用 adb reverse 配 127.0.0.1。

            </Text>
            </Show>
            <Show when={state.tab === '中继连接' && state.stateName === 'running'}>
              <Column style={{ gap: 4 }}>
              <Text style={{ fontSize: 13, color: theme().fg }}>
                中继：
                {state.relay}
              </Text>
              <Text style={{ fontSize: 13, color: theme().fg }}>
                房间号：
                {state.room}
              </Text>
            </Column>
            </Show>
            <Show when={state.tab === '中继连接' && state.stateName === 'starting'}>
              <Text style={{ fontSize: 13, color: theme().muted }}>

            正在连接中继并注册唯一房间…

            </Text>
            </Show>
            <Column style={{ gap: 0 }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg, padding: "0,0,8,0" }}>
                已包含的机器人（
                {state.members.length}
                ）
              </Text>
              <Divider style={{ color: theme().divider }} />
              <Text style={{ fontSize: 12, color: theme().muted, padding: "8,0,4,0" }}>

              手机连接到这个客户端后，会看到这些机器人，以及每个机器人下列出的会话。

              </Text>
              <Show when={state.members.length > 0}>
                <Column style={{ gap: 0 }}>
                <For each={state.members} key={(m) => m.botId}>
                  {(m) => (
                    <Column style={{ gap: 0 }}>
                  <Row style={{ gap: 8, alignItems: "center", padding: "8,8", borderRadius: 6, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>{m.botName}</Text></Row>
                  <Divider style={{ color: theme().divider }} />
                </Column>
                  )}
                </For>
              </Column>
              </Show>
            </Column>
            <Text style={{ fontSize: 12, color: theme().muted }}>
              访问令牌：与上方设置保持一致（当前
              {tokenState()}
              ）。
            </Text>
            <Row style={{ gap: 10, alignItems: "center" }}>
              <Show when={canStop()}>
                <Button onClick={stop}>停止客户端连接</Button>
              </Show>
              <Show when={state.busy}>
                <Text style={{ fontSize: 13, color: theme().muted }}>正在处理…</Text>
              </Show>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>停止后可重新选择机器人并修改参数。</Text>
            </Row>
          </Column>
          </Show>
          <Column style={{ gap: 0 }}>
            <Divider style={{ color: theme().divider }} />
            <Row style={{ gap: 8, alignItems: "center", padding: "10,0,0,0" }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: stateColor() }}>
                ● 
                {stateLabel()}
              </Text>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>{state.running ? '关闭或退出桌面后连接结束。' : '配置已保存到本机配置目录。'}</Text>
              <Spacer />
              <Row role="button" focusable label="刷新状态" onClick={refreshStatus} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>刷新状态</Text></Row>
            </Row>
          </Column>
        </Column>
      </ScrollView>
    </Column>
  )
}

