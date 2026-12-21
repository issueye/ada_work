import { reactive } from 'ada:surface'

function errorText(e) {
  if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
  return String(e)
}

export default {
  name: 'ProcessManager',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      processes: [],
      loaded: false,
      error: '',
      confirmOpen: false,
      pendingId: '',
      pendingName: '',
      pendingState: '',
    })

    function reload() {
      try {
        const list = ctx.api.call('host', 'processes.list') || []
        state.processes = Array.isArray(list) ? list : []
        state.loaded = true
        state.error = ''
      } catch (e) {
        state.error = errorText(e)
        state.loaded = true
      }
    }

    function askStop(p) {
      state.pendingId = p.id
      state.pendingName = p.name
      state.pendingState = p.state
      state.confirmOpen = true
    }

    function stopConfirmed(e) {
      if (!e || e.index !== 1) return
      const id = state.pendingId
      state.confirmOpen = false
      try {
        ctx.api.call('host', 'processes.stop', { id: id })
        reload()
      } catch (err) {
        state.error = errorText(err)
        reload()
      }
    }

    function countText() {
      return String(state.processes.length) + ' 个进程'
    }

    function runningCount() {
      let n = 0
      for (let i = 0; i < state.processes.length; i++) {
        if (state.processes[i].state === '运行中') n++
      }
      return String(n)
    }

    function stateColor(s) {
      if (s === '运行中') return theme.successText || theme.fg
      if (s === '异常') return theme.errorText || '#B4444C'
      return theme.tertiary
    }

    function kindLabel(kind) {
      if (kind === 'self') return '宿主'
      if (kind === 'agent') return 'Agent 工作区进程'
      if (kind === 'pty-worker') return 'PTY 服务进程'
      if (kind === 'pty-shell') return 'PTY 交互终端'
      return kind
    }

    ctx.on('session', function () {
      try { reload() } catch (_e) {}
    })
    reload()
    return {
      state, theme, reload, askStop, stopConfirmed, countText, runningCount, stateColor, kindLabel,
    }
  },
}

export const template = (
<Column fill gap="0" padding="16,22,14,22">
    <Row gap="10" align="center">
      <Text font-size="20" font-weight="600" a-bind:color={theme.fg}>进程管理</Text>
      <Text font-size="12" a-bind:color={theme.tertiary}>ada_chat 管理的所有进程 · 运行中 {runningCount()} / {countText()}</Text>
      <Spacer />
      <Button a-on:click={reload}>刷新</Button>
    </Row>
    <Text font-size="12" a-bind:color={theme.tertiary} padding="6,0,10,0">
      这里只列 ada_chat 自己启动或管理的进程：宿主、各工作区 Agent 进程、独立 ada_pty 服务及其终端。不会扫描系统里的其它进程。
    </Text>
    <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B4444C'} padding="0,0,8,0">{state.error}</Text>
    <Scroll fill-y grow min-height="0" radius="10" border="1"
            a-bind:border-color={theme.border} a-bind:background={theme.panel}>
      <Column padding="12" gap="8">
        <Text a-if={state.loaded && state.processes.length === 0} font-size="13"
              a-bind:color={theme.tertiary} padding="8">还没有由 ada_chat 管理的进程。</Text>
        <Column a-for="p in state.processes" a-key={p.id} gap="5" padding="10,12" radius="8"
                border="1" a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Text font-size="13" font-weight="600" single-line grow basis="0" min-width="0"
                  a-bind:color={theme.fg}>{p.name}</Text>
            <Text font-size="12" font-weight="600" a-bind:color={stateColor(p.state)}>{p.state}</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>{kindLabel(p.kind)}</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>PID {p.pid}</Text>
            <Button a-if={p.stoppable} a-on:click={askStop(p)}>结束此进程</Button>
          </Row>
          <Text font-size="12" single-line a-bind:color={theme.tertiary}>{p.detail || ''}</Text>
          <Text a-if={p.workspace} font-size="12" single-line a-bind:color={theme.tertiary}>{p.workspace}</Text>
        </Column>
      </Column>
    </Scroll>
    <Text font-size="11" a-bind:color={theme.tertiary} padding="8,0,0,0">
      进程 id：self / agent:&lt;工作区 key&gt; / pty-worker / pty:&lt;终端 id&gt;。结束工作区 Agent 进程后，再次发消息会重新启动它；结束 ada_pty 会同时关闭其全部终端。
    </Text>
    <AlertDialog a-model={state.confirmOpen} title="结束进程"
                 message={"确定结束「" + state.pendingName + "」(状态: " + state.pendingState + ") 吗？"}
                 buttons="取消,确认结束" a-on:action={stopConfirmed} />
  </Column>
)
