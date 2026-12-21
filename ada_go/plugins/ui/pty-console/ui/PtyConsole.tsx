import { reactive } from 'ada:surface'

export default {
  name: 'PtyConsole',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      id: 0,
      running: false,
      pid: 0,
      cwd: '',
      shell: '',
      cols: 0,
      rows: 0,
      exitCode: 0,
      error: '',
      output: '',
      draft: '',
      visible: true,
    })

    function errorText(e) {
      if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
      return String(e)
    }

    // ConPTY/PowerShell 会输出颜色、标题与光标控制序列；界面是文本控制台，
    // 不做完整 VT 重排，但把 CSI/OSC 与回车控制去掉，避免一屏乱码。
    function cleanTerminalText(raw) {
      let s = String(raw || '')
      s = s.replace(/\u001b\][^\u0007]*(?:\u0007|\u001b\\)/g, '')
      s = s.replace(/\u001b\[[0-?]*[ -/]*[@-~]/g, '')
      s = s.replace(/\u001b[()][0-9A-Za-z]/g, '')
      s = s.replace(/\u001b[=>]/g, '')
      s = s.replace(/\u0007/g, '')
      s = s.replace(/\r/g, '')
      return s
    }

    function appendOutput(raw) {
      const text = cleanTerminalText(raw)
      if (text === '') return
      state.output = state.output + text
      // 长时间运行的控制台只保留尾部，不能让一段刷屏输出无限撑大 JS 状态。
      if (state.output.length > 180000) {
        let cut = state.output.length - 120000
        const newline = state.output.indexOf('\n', cut)
        if (newline >= 0) cut = newline + 1
        state.output = state.output.slice(cut)
      }
    }

    function apply(s) {
      if (!s) return
      if (state.id !== (s.id || 0)) state.output = ''
      state.id = s.id || 0
      state.running = !!s.running
      state.pid = s.pid || 0
      state.cwd = s.cwd || ''
      state.shell = s.shell || ''
      state.cols = s.cols || 0
      state.rows = s.rows || 0
      state.exitCode = s.exitCode || 0
      state.error = s.error || ''
    }

    function connect() {
      state.error = ''
      try {
        apply(ctx.api.call('host', 'terminal.open'))
      } catch (e) {
        state.running = false
        state.error = errorText(e)
      }
    }

    function onTerminal(ev) {
      if (!ev || ev.id !== state.id) return
      if (ev.kind === 'output') {
        appendOutput(ev.text || '')
        return
      }
      if (ev.kind === 'exit') {
        state.running = false
        state.exitCode = ev.exitCode || 0
        if (ev.error) state.error = ev.error
        appendOutput('\n[进程已退出，退出码 ' + String(state.exitCode) + ']\n')
      }
    }

    function send() {
      if (!state.running) {
        state.error = '终端没有运行，点击「重启」后再输入。'
        return
      }
      const line = state.draft
      state.draft = ''
      try {
        ctx.api.call('host', 'terminal.write', line + '\r')
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function interrupt() {
      if (!state.running) return
      try {
        ctx.api.call('host', 'terminal.write', '\u0003')
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function restart() {
      state.error = ''
      try {
        ctx.api.call('host', 'terminal.close')
      } catch (e) {
        state.error = errorText(e)
      }
      state.id = 0
      state.running = false
      state.output = ''
      state.exitCode = 0
      connect()
    }

    function clearOutput() {
      state.output = ''
    }

    function closeConsole() {
      state.visible = false
      state.running = false
      try {
        ctx.api.call('host', 'terminal.close')
      } catch (e) {
        state.error = errorText(e)
      }
      ctx.emitHost('drawer.close')
    }

    function statusText() {
      if (state.running) return '运行中'
      if (state.error !== '') return '异常'
      if (state.id > 0) return '已退出 · 代码 ' + String(state.exitCode)
      return '未启动'
    }

    function statusColor() {
      if (state.running) return theme.successText || theme.fg
      if (state.error !== '') return theme.errorText || '#B4444C'
      return theme.tertiary
    }

    // 抽屉由宿主打开后组件才首次 setup；此后关闭/再打开或切换会话时，都按
    // 当前会话的有效工作区重新对齐终端（同一目录会复用已有进程）。
    ctx.on('terminal', onTerminal)
    ctx.on('open', function () {
      state.visible = true
      connect()
    })
    ctx.on('drawer.close', function () {
      state.visible = false
      state.running = false
    })
    ctx.on('session', function () {
      if (state.visible) connect()
    })
    ctx.onCleanup(function () {
      try {
        ctx.api.call('host', 'terminal.close')
      } catch (e) {
        ctx.log('关闭 PTY 失败: ' + errorText(e))
      }
    })
    connect()
    return {
      state, theme, send, interrupt, restart, clearOutput, closeConsole,
      statusText, statusColor,
    }
  },
}

export const template = (
<Column fill gap="0">
    <Column gap="8" padding="0,0,10,0">
      <Row gap="8" align="center" min-width="0">
        <Text font-size="12" a-bind:color={theme.tertiary}>起始目录</Text>
        <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.fg}>{state.cwd}</Text>
        <Text font-size="12" font-weight="600" a-bind:color={statusColor()}>{statusText()}</Text>
      </Row>
      <Row gap="6" align="center">
        <Button a-on:click={restart}>重启</Button>
        <Button a-on:click={interrupt}>中断 Ctrl+C</Button>
        <Button a-on:click={clearOutput}>清空显示</Button>
        <Spacer />
        <Button a-on:click={closeConsole}>关闭</Button>
      </Row>
      <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B4444C'}>{state.error}</Text>
    </Column>
    <Scroll fill-y grow min-height="0" radius="8" border="1"
            a-bind:border-color={theme.border} a-bind:background={theme.panel}>
      <Column padding="10,12" gap="0">
        <Text a-if={state.output === ''} font-size="12" a-bind:color={theme.tertiary}>正在连接 PTY…</Text>
        <Text a-if={state.output !== ''} font-size="12" line-height="1.5" a-bind:color={theme.fg}>{state.output}</Text>
      </Column>
    </Scroll>
    <Row gap="8" align="center" padding="8,0,0,0">
      <TextInput a-model={state.draft} grow placeholder="输入命令，按 Enter 发送" a-on:submit={send} />
      <Button a-on:click={send}>发送</Button>
    </Row>
  </Column>
)
