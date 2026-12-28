import { AlertDialog, Button, Column, Divider, For, Row, ScrollView, Show, Spacer, Text, reactive } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function ProcessManager(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    processes: [],
    loaded: false,
    error: '',
    confirmOpen: false,
    pendingId: '',
    pendingName: '',
    pendingState: '',
  })

  async function reload() {
    try {
      const list = await host.dispatch("host.processes.list") || []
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

  async function stopConfirmed(e) {
    if (!e || e.index !== 1) return
    const id = state.pendingId
    state.confirmOpen = false
    try {
      await host.dispatch("host.processes.stop", { id: id })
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
    if (s === '运行中') return theme().successText || theme().fg
    if (s === '异常') return theme().errorText
    return theme().tertiary
  }

  function kindLabel(kind) {
    if (kind === 'self') return '宿主'
    if (kind === 'agent') return 'Agent 工作区进程'
    if (kind === 'pty-worker') return 'PTY 服务进程'
    if (kind === 'pty-shell') return 'PTY 交互终端'
    return kind
  }

  onEvent("plugin.process-manager.session", function () {
    try { reload() } catch (_e) {}
  })
  reload()
  return (
    /* 进程管理整页(page.main):页头与返回栏由宿主画,这里不重复标题;
    统一骨架——行式列表 + 发丝线,去外框卡与行卡。 */
    <Column style={{ width: "fill", height: "fill", gap: 0 }}>
      <ScrollView style={{ height: "fill", flexGrow: 1, minHeight: 0 }}>
        <Column style={{ padding: "16,24", gap: 16 }}>
          <Row style={{ gap: 8, alignItems: "center" }}>
            <Text style={{ fontSize: 13, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().muted }}>

            ada_chat 管理的所有进程 · 运行中 
              {runningCount()}
               / 
              {countText()}
            </Text>
            <Button onClick={reload}>刷新</Button>
          </Row>
          <Text style={{ fontSize: 13, lineHeight: 1.5, color: theme().muted }}>

          这里只列 ada_chat 自己启动或管理的进程：宿主、各工作区 Agent 进程、独立 ada_pty 服务及其终端。不会扫描系统里的其它进程。

          </Text>
          <Show when={state.error !== ''}>
            <Text style={{ fontSize: 13, color: theme().errorText }}>{state.error}</Text>
          </Show>
          <Column style={{ gap: 0 }}>
            <Row style={{ gap: 8, alignItems: "center", padding: "0,0,8,0" }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>进程</Text>
              <Spacer />
              <Text style={{ fontSize: 12, color: theme().tertiary }}>
                运行中 
                {runningCount()}
                 / 
                {state.processes.length}
              </Text>
            </Row>
            <Divider style={{ color: theme().divider }} />
            <Show when={state.loaded && state.processes.length === 0}>
              <Text style={{ fontSize: 13, color: theme().muted, padding: "10,0" }}>还没有由 ada_chat 管理的进程。</Text>
            </Show>
            <Show when={state.processes.length > 0}>
              <Column style={{ gap: 0 }}>
              <For each={state.processes} key={(p) => p.id}>
                {(p) => (
                  <Column style={{ gap: 0 }}>
                <Row style={{ gap: 10, alignItems: "center", padding: "9,8", borderRadius: 6, hover: { background: theme().fillHover } }}>
                  <Text style={{ fontSize: 13, color: stateColor(p.state) }}>●</Text>
                  <Column style={{ gap: 2, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
                    <Text style={{ fontSize: 13, fontWeight: 600, singleLine: true, color: theme().fg }}>{p.name}</Text>
                    <Show when={p.detail}>
                      <Text style={{ fontSize: 12, singleLine: true, color: theme().muted }}>{p.detail}</Text>
                    </Show>
                    <Show when={p.workspace}>
                      <Text style={{ fontSize: 12, singleLine: true, color: theme().tertiary }}>{p.workspace}</Text>
                    </Show>
                  </Column>
                  <Text style={{ fontSize: 12, fontWeight: 600, color: stateColor(p.state) }}>{p.state}</Text>
                  <Text style={{ fontSize: 12, color: theme().tertiary }}>{kindLabel(p.kind)}</Text>
                  <Text style={{ fontSize: 12, color: theme().tertiary }}>
                    PID 
                    {p.pid}
                  </Text>
                  <Show when={p.stoppable}>
                    <Row role="button" focusable label={'结束此进程 ' + p.name} onClick={() => { askStop(p) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>结束此进程</Text></Row>
                  </Show>
                </Row>
                <Divider style={{ color: theme().divider }} />
              </Column>
                )}
              </For>
            </Column>
            </Show>
          </Column>
          <Text style={{ fontSize: 12, lineHeight: 1.5, color: theme().tertiary }}>

          进程 id：self / agent:&lt;工作区 key&gt; / pty-worker / pty:&lt;终端 id&gt;。结束工作区 Agent 进程后，再次发消息会重新启动它；结束 ada_pty 会同时关闭其全部终端。

          </Text>
        </Column>
      </ScrollView>
      <AlertDialog title="结束进程" message={"确定结束「" + state.pendingName + "」(状态: " + state.pendingState + ") 吗？"} buttons="取消,确认结束" open={state.confirmOpen} onChange={(v) => { state.confirmOpen = v }} onAction={stopConfirmed} />
    </Column>
  )
}

