import { reactive, onUnmount } from 'ada:surface'

function errorText(e) {
  if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
  return String(e)
}

export default {
  name: 'RpcLink',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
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

    function refreshAll() {
      state.error = ''
      try {
        applyInfo(ctx.api.call('host', 'rpclink.get'), true)
      } catch (e) {
        state.error = errorText(e)
      }
      state.loaded = true
    }

    function refreshStatus() {
      try {
        applyInfo(ctx.api.call('host', 'rpclink.get'), false)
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
        const info = await ctx.api.callAsync('host', 'rpclink.start', {
          botIds: ids,
          config: formConfig(),
        })
        applyInfo(info, true)
        ctx.toast('已发起 RPC 连接（' + ids.length + ' 个机器人）')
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
        const info = await ctx.api.callAsync('host', 'rpclink.stop')
        applyInfo(info, false)
        ctx.toast('RPC 连接已停止')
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
        const info = await ctx.api.callAsync('host', 'rpclink.get')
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
      if (state.stateName === 'running') return theme.successText || theme.fg
      if (state.stateName === 'error') return theme.errorText || '#B4444C'
      return theme.tertiary
    }

    ctx.on('session', refreshStatus)
    ctx.on('open', function () {
      refreshAll()
      startPolling()
    })
    ctx.on('page.close', stopPolling)
    onUnmount(function () {
      alive = false
      stopPolling()
    })
    refreshAll()

    return {
      state, theme, refreshStatus, start, stop,
      selectedCount, tokenState, canStop, canStart, stateLabel, stateColor,
    }
  },
}

export const template = (
  <Column fill gap="0" padding="16,22,14,22">
    <Row gap="10" align="center">
      <Text font-size="20" font-weight="600" a-bind:color={theme.fg}>RPC 连接</Text>
      <Text font-size="12" a-bind:color={theme.tertiary}>供移动端连接桌面客户端，统一访问多个机器人</Text>
      <Spacer />
      <Button a-on:click={refreshStatus}>刷新状态</Button>
    </Row>
    <Text font-size="12" a-bind:color={theme.tertiary} padding="6,0,8,0">
      可以多选桌面已有的机器人：它们会聚合在同一个客户端出口下，只使用一个监听地址或一个中继房间。手机连接到这个客户端后，会看到客户端下的机器人和每个机器人的会话。每个机器人仍使用自己的工作区、模型、权限和插件配置。
    </Text>
    <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B4444C'} padding="0,0,8,0">{state.error}</Text>
    <Text a-if={state.message !== ''} font-size="12" a-bind:color={theme.tertiary} padding="0,0,8,0">{state.message}</Text>

    <Scroll fill-y grow min-height="0" radius="10" border="1"
            a-bind:border-color={theme.border} a-bind:background={theme.panel}>
      <Column padding="12" gap="10">
        <Column a-if={!state.running} gap="8" padding="10,12" radius="8" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>已有机器人</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>已选 {selectedCount()} / {state.choices.length}</Text>
            <Spacer />
            <Text a-if={state.botName !== ''} font-size="12" a-bind:color={theme.tertiary}>当前会话：{state.botName}</Text>
          </Row>
          <Text a-if={state.choices.length === 0} font-size="12" a-bind:color={theme.tertiary}>
            桌面还没有已存在的机器人，请先在主界面添加机器人。
          </Text>
          <Column a-if={state.choices.length > 0} gap="6">
            <Column a-for="bot in state.choices" a-key={bot.id} gap="2" padding="8,10" radius="8" border="1"
                    a-bind:border-color={theme.border} a-bind:background={theme.panel}>
              <Row gap="6" align="center">
                <Checkbox a-model={bot.selected}>{bot.name}</Checkbox>
                <Text a-if={bot.current} font-size="11" a-bind:color={theme.tertiary}>当前会话</Text>
              </Row>
              <Text font-size="11" single-line a-bind:color={theme.tertiary}>{bot.workspace || '未设置工作区'}</Text>
            </Column>
          </Column>
        </Column>

        <Column a-if={!state.running} gap="10">
          <Tabs a-model={state.tab} options="局域网直连,中继连接" />

          <Column a-if={state.tab === '局域网直连'} gap="6">
            <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>监听地址</Text>
            <TextInput a-model={state.listen} placeholder="监听地址，如 0.0.0.0:17890" />
            <Text font-size="12" a-bind:color={theme.tertiary}>
              0.0.0.0:17890 可供同一 Wi-Fi 里的手机访问；只填 127.0.0.1 则限本机。无论选几个机器人都只监听这一个地址；端口填 0 由系统分配。监听非回环地址时必须填写访问令牌。
            </Text>
          </Column>

          <Column a-if={state.tab === '中继连接'} gap="6">
            <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>中继地址</Text>
            <TextInput a-model={state.relay} placeholder="中继地址，如 relay.example.com:17900" />
            <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>房间号</Text>
            <TextInput a-model={state.room} placeholder="房间号，如 office-desktop" />
            <Text font-size="12" a-bind:color={theme.tertiary}>
              中继服务需已运行（ada relay）；手机与电脑填相同的地址、房间号和令牌。省略端口时默认 17900。无论选几个机器人都只使用这一个房间。
            </Text>
          </Column>

          <Column gap="6">
            <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>访问令牌</Text>
            <TextInput a-model={state.token} placeholder="访问令牌（手机连接时填同一个）" />
            <Text font-size="12" a-bind:color={theme.tertiary}>
              桌面端与手机必须一致。强烈建议设置；局域网监听非回环地址时必填。令牌保存在本机配置目录，不会写入日志。
            </Text>
          </Column>

          <Row gap="8" align="center">
            <PrimaryButton a-if={canStart()} a-on:click={start}>开启 RPC 连接</PrimaryButton>
            <Text a-if={state.busy} font-size="12" a-bind:color={theme.tertiary}>正在处理…</Text>
            <Text a-if={state.choices.length > 0 && selectedCount() === 0} font-size="12" a-bind:color={theme.errorText || '#B4444C'}>
              至少勾选一个机器人。
            </Text>
          </Row>
        </Column>

        <Row a-if={state.running} gap="8" align="center">
          <Button a-if={canStop()} a-on:click={stop}>停止客户端连接</Button>
          <Text a-if={state.busy} font-size="12" a-bind:color={theme.tertiary}>正在处理…</Text>
          <Text font-size="12" a-bind:color={theme.tertiary}>停止后可重新选择机器人并修改参数。</Text>
        </Row>

        <Column a-if={state.running} gap="8">
          <Column gap="4" padding="10,12" radius="8" border="1"
                  a-bind:border-color={theme.border} a-bind:background={theme.bg}>
            <Row gap="8" align="center">
              <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>客户端出口</Text>
              <Text font-size="12" font-weight="600" a-bind:color={stateColor()}>{stateLabel()}</Text>
              <Spacer />
              <Text a-if={state.stateName === 'running' && state.members.length > 0} font-size="12" a-bind:color={theme.tertiary}>
                {state.members.length} 个机器人 · 共用 1 个出口
              </Text>
            </Row>
            <Column a-if={state.tab === '局域网直连' && state.addresses.length > 0} gap="2">
              <Text font-size="12" a-bind:color={theme.tertiary}>手机端「局域网模式」服务器地址（任选一个，所有机器人共用一个出口）：</Text>
              <Text a-for="addr in state.addresses" a-key={addr} font-size="14" font-weight="600"
                    a-bind:color={theme.fg}>{addr}</Text>
            </Column>
            <Text a-if={state.tab === '局域网直连' && state.stateName === 'starting'} font-size="12" a-bind:color={theme.tertiary}>
              正在启动机器人并绑定唯一的客户端出口…
            </Text>
            <Text a-if={state.tab === '局域网直连' && state.stateName === 'running' && state.addresses.length === 0} font-size="12" a-bind:color={theme.tertiary}>
              未发现可用局域网地址，可改监听 0.0.0.0 后重试，或用 adb reverse 配 127.0.0.1。
            </Text>
            <Column a-if={state.tab === '中继连接' && state.stateName === 'running'} gap="2">
              <Text font-size="13" a-bind:color={theme.fg}>中继：{state.relay}</Text>
              <Text font-size="13" a-bind:color={theme.fg}>房间号：{state.room}</Text>
            </Column>
            <Text a-if={state.tab === '中继连接' && state.stateName === 'starting'} font-size="12" a-bind:color={theme.tertiary}>
              正在连接中继并注册唯一房间…
            </Text>
          </Column>
          <Column gap="4">
            <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>已包含的机器人（{state.members.length}）</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>
              手机连接到这个客户端后，会看到这些机器人，以及每个机器人下列出的会话。
            </Text>
            <Column a-if={state.members.length > 0} gap="2">
              <Text a-for="m in state.members" a-key={m.botId} font-size="13"
                    a-bind:color={theme.fg}>• {m.botName}</Text>
            </Column>
          </Column>
          <Text font-size="12" a-bind:color={theme.tertiary}>访问令牌：与上方设置保持一致（当前{tokenState()}）。</Text>
        </Column>

        <Text font-size="12" a-bind:color={theme.tertiary}>
          提示：一个客户端出口可包含多个机器人；关闭或退出桌面后连接结束。中继为明文 TCP，请放在可信网络或 VPN/SSH 隧道内。
        </Text>
      </Column>
    </Scroll>
  </Column>
)
