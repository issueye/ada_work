import { Button, Column, Divider, For, Row, ScrollView, Show, Spacer, Text, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function ProcessManager(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    processes: [],
    loaded: false,
    error: '',
    // 批2:结束进程改行内武装确认(后果写进确认行,15 秒过期),
    // 不再叠 AlertDialog;busy 防重复,错误贴该行,成功 toast。
    confirmId: '',
    busy: '',
    rowErrorId: '',
    rowError: '',
  })

  async function reload() {
    try {
      const list = await host.dispatch("host.processes.list") || []
      state.processes = Array.isArray(list) ? list : []
      state.error = ''
      return true
    } catch (e) {
      state.error = '读取进程失败: ' + errorText(e)
      return false
    } finally {
      state.loaded = true
    }
  }

  async function refresh() {
    if (state.busy !== '') return
    state.busy = 'refresh'
    const ok = await reload()
    state.busy = ''
    if (ok) toast('进程状态已刷新')
  }

  let confirmTimer = null
  function askStop(p) {
    state.confirmId = p.id
    state.rowError = ''
    if (confirmTimer !== null) clearTimeout(confirmTimer)
    confirmTimer = setTimeout(function () { state.confirmId = '' }, 15000)
  }
  function disarmStop() {
    state.confirmId = ''
    if (confirmTimer !== null) { clearTimeout(confirmTimer); confirmTimer = null }
  }
  function stopConsequence(p) {
    if (p.kind === 'pty-worker') return '结束 ada_pty 会同时关闭其全部终端，不可恢复。'
    if (p.kind === 'agent') return '结束后该工作区 Agent 停止；再次发消息会重新启动它。'
    return '将结束该进程，正在运行的工作会被中断。'
  }

  async function stopConfirmed(p) {
    if (state.busy !== '') return
    disarmStop()
    state.busy = 'stop:' + p.id
    state.rowError = ''
    try {
      await host.dispatch("host.processes.stop", { id: p.id })
      toast('已结束进程「' + p.name + '」')
      await reload()
    } catch (err) {
      state.rowErrorId = p.id
      state.rowError = '结束失败: ' + errorText(err)
      await reload()
    } finally {
      state.busy = ''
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
    <Column class="w-full h-full gap-0">
      <ScrollView class="h-full grow min-h-0">
        <Column class="py-4 px-4 gap-4 w-full max-w-[860px]">
          <Row class="gap-2 items-center">
            <Text class="text-[13px] grow basis-0 min-w-0 text-muted">

            {state.loaded ? 'ada_chat 管理的所有进程 · 运行中 ' + runningCount() + ' / ' + countText() : '正在读取进程…'}
            </Text>
            <Button disabled={!state.loaded || state.busy !== ''} onClick={refresh}>{state.busy === 'refresh' ? '刷新中…' : '刷新'}</Button>
          </Row>
          <Text class="text-[13px] leading-[1.5] text-muted">

          这里只列 ada_chat 自己启动或管理的进程：宿主、各工作区 Agent 进程、独立 ada_pty 服务及其终端。不会扫描系统里的其它进程。

          </Text>
          <Show when={state.error !== ''}>
            <Text class="text-[13px] text-error-text">{state.error}</Text>
          </Show>
          <Column class="gap-0">
            <Row class="gap-2 items-center pt-0 px-0 pb-2">
              <Text class="text-[13px] font-semibold text-fg">进程</Text>
              <Spacer />
              <Show when={state.loaded}>
                <Text class="text-[12px] text-tertiary">
                  运行中
                  {runningCount()}
                   /
                  {state.processes.length}
                </Text>
              </Show>
            </Row>
            <Divider class="text-divider" />
            <Show when={state.loaded && state.processes.length === 0}>
              <Text class="text-[13px] text-muted py-2.5 px-0">还没有由 ada_chat 管理的进程。</Text>
            </Show>
            <Show when={state.processes.length > 0}>
              <Column class="gap-0">
              <For each={state.processes} key={(p) => p.id}>
                {(p) => (
                  <Column class="gap-0">
                <Row class="gap-2.5 items-center flex-wrap py-[9px] px-2 rounded-md hover:bg-fill-hover">
                  <Text class="text-[13px]" style={{ color: stateColor(p.state) }}>●</Text>
                  <Column class="gap-0.5 grow basis-[220px] min-w-0">
                    <Text tooltip={p.name} class="text-[13px] font-semibold truncate text-fg">{p.name}</Text>
                    <Show when={p.detail}>
                      <Text tooltip={p.detail} class="text-[12px] truncate text-muted">{p.detail}</Text>
                    </Show>
                    <Show when={p.workspace}>
                      <Text tooltip={p.workspace} class="text-[12px] truncate text-tertiary">{p.workspace}</Text>
                    </Show>
                  </Column>
                  <Text class="text-[13px] font-semibold" style={{ color: stateColor(p.state) }}>{p.state}</Text>
                  <Text class="text-[12px] text-tertiary">{kindLabel(p.kind)}</Text>
                  <Text class="text-[12px] text-tertiary">
                    PID 
                    {p.pid}
                  </Text>
                  <Show when={p.stoppable && state.confirmId !== p.id}>
                    <Row role="button" focusable disabled={state.busy !== ''} label={'结束此进程 ' + p.name} onClick={() => { askStop(p) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-error-text">{state.busy === 'stop:' + p.id ? '结束中…' : '结束此进程'}</Text></Row>
                  </Show>
                </Row>
                <Show when={state.confirmId === p.id}>
                  <Row class="gap-2 items-center flex-wrap py-1.5 px-2">
                    <Text class="text-[12px] grow basis-0 min-w-0 text-error-text">{'确定结束「' + p.name + '」(状态: ' + p.state + ')？' + stopConsequence(p)}</Text>
                    <Row role="button" focusable disabled={state.busy !== ''} label={'确认结束 ' + p.name} onClick={() => { stopConfirmed(p) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] font-semibold text-error-text">确认结束</Text></Row>
                    <Row role="button" focusable label="取消结束进程" onClick={disarmStop} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-muted">取消</Text></Row>
                  </Row>
                </Show>
                <Show when={state.rowErrorId === p.id && state.rowError !== ''}>
                  <Text class="text-[12px] text-error-text py-1 px-2">{state.rowError}</Text>
                </Show>
                <Divider class="text-divider" />
              </Column>
                )}
              </For>
            </Column>
            </Show>
          </Column>
          <Text class="text-[12px] leading-[1.5] text-tertiary">

          进程 id：self / agent:&lt;工作区 key&gt; / pty-worker / pty:&lt;终端 id&gt;。结束工作区 Agent 进程后，再次发消息会重新启动它；结束 ada_pty 会同时关闭其全部终端。

          </Text>
        </Column>
      </ScrollView>
    </Column>
  )
}

