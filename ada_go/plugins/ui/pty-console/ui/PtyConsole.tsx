import { reactive } from 'ada:surface'

export default {
  name: 'PtyConsole',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const empty = {
      id: 0, running: false, pid: 0, cwd: '', shell: '',
      cols: 0, rows: 0, exitCode: 0, error: '',
    }
    const state = reactive({
      sessions: [],
      outputs: {},
      current: 0,
      draft: '',
      error: '',
      loaded: false,
      newCwd: '',
      sshOpen: false,
      sshHost: '',
      sshPort: '22',
      sshUser: '',
      sshPass: '',
      sftpOpen: false,
      sftpPath: '.',
      sftpEntries: [],
      sftpPreview: '',
      sftpFile: '',
      sftpMsg: '',
      sftpLoaded: false,
      confirmClose: false,
      confirmRestart: false,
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

    function sessionOf(id) {
      return state.sessions.find(function (s) { return s.id === id }) || null
    }

    function currentInfo() {
      return sessionOf(state.current) || empty
    }

    function currentOutput() {
      return state.outputs[state.current] || ''
    }

    function currentCwd() {
      return currentInfo().cwd
    }

    function setOutput(id, text) {
      state.outputs[id] = text
    }

    function appendOutput(id, raw) {
      const text = cleanTerminalText(raw)
      if (text === '') return
      let out = (state.outputs[id] || '') + text
      // 长时间运行的控制台只保留尾部，不能让一段刷屏输出无限撑大 JS 状态。
      if (out.length > 180000) {
        let cut = out.length - 120000
        const newline = out.indexOf('\n', cut)
        if (newline >= 0) cut = newline + 1
        out = out.slice(cut)
      }
      setOutput(id, out)
    }

    function mergeSession(s) {
      if (!s || !s.id) return null
      let hit = sessionOf(s.id)
      if (!hit) {
        hit = Object.assign({}, empty)
        state.sessions = state.sessions.concat([hit])
      }
      hit.id = s.id
      hit.running = !!s.running
      hit.kind = s.kind || 'local'
      hit.title = s.title || ''
      hit.pid = s.pid || 0
      hit.cwd = s.cwd || ''
      hit.shell = s.shell || ''
      hit.cols = s.cols || 0
      hit.rows = s.rows || 0
      hit.exitCode = s.exitCode || 0
      hit.error = s.error || ''
      return hit
    }

    function loadSnapshot(id) {
      try {
        const s = ctx.api.call('host', 'pty.snapshot', { id: id })
        mergeSession(s)
        setOutput(id, cleanTerminalText(s.transcript || ''))
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function listSessions() {
      const list = ctx.api.call('host', 'pty.list', {}) || []
      state.sessions = Array.isArray(list) ? list : []
      state.loaded = true
      if (state.current !== 0 && sessionOf(state.current)) return
      state.current = state.sessions.length > 0 ? state.sessions[0].id : 0
      if (state.current !== 0) loadSnapshot(state.current)
    }

    function newSession(cwd) {
      state.error = ''
      const target = String(cwd || '').trim()
      try {
        // 留空时宿主回落到当前活动会话绑定的工作区；显式目录仍优先。
        const arg = target ? { cwd: target } : {}
        const s = ctx.api.call('host', 'pty.open', arg)
        const hit = mergeSession(s)
        if (hit) {
          state.current = hit.id
          state.draft = ''
          loadSnapshot(hit.id)
        }
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function select(id) {
      if (id === state.current) return
      state.current = id
      state.draft = ''
      state.error = ''
      loadSnapshot(id)
    }

    function openNew() {
      newSession(state.newCwd)
    }

    function ensureStarted() {
      state.error = ''
      try {
        listSessions()
        // 首次打开时按当前工作区建一个会话（与旧版桌面行为一致）；
        // 只有列表真正为空才建，不会抢占已有会话。
        if (state.sessions.length === 0) newSession('')
      } catch (e) {
        state.error = errorText(e)
        state.loaded = true
      }
    }

    function sessionTitle(s) {
      if (s.kind === 'ssh') return s.title || ('SSH ' + (s.cwd || ''))
      return '终端 #' + s.id
    }

    function currentKind() {
      return currentInfo().kind || 'local'
    }

    function currentLabel() {
      return currentKind() === 'ssh' ? '远程主机' : '起始目录'
    }

    function toggleSSH() {
      state.sshOpen = !state.sshOpen
    }

    function connectSSH() {
      state.error = ''
      if (!state.sshHost.trim() || !state.sshUser.trim()) {
        state.error = 'SSH 连接需要填写主机与用户名。'
        return
      }
      try {
        const port = Number(state.sshPort) || 22
        const s = ctx.api.call('host', 'pty.ssh.open', {
          host: state.sshHost.trim(), port: port, user: state.sshUser.trim(),
          password: state.sshPass, title: state.sshHost.trim(),
        })
        const hit = mergeSession(s)
        if (hit) {
          state.current = hit.id
          state.sshOpen = false
          state.sshPass = ''
          state.sftpOpen = false
          loadSnapshot(hit.id)
        }
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function toggleFiles() {
      if (state.sftpOpen) {
        state.sftpOpen = false
        return
      }
      state.sftpOpen = true
      sftpReload()
    }

    function sftpReload() {
      state.sftpMsg = ''
      state.sftpLoaded = true
      if (state.current === 0) return
      try {
        const out = ctx.api.call('host', 'pty.sftp.list', { id: state.current, path: state.sftpPath || '.' })
        state.sftpPath = out.path || state.sftpPath
        state.sftpEntries = out.entries || []
      } catch (e) {
        state.sftpMsg = errorText(e)
      }
    }

    function joinSftpPath(name) {
      let p = state.sftpPath || '.'
      if (p === '.' || p === '') return name
      if (p.endsWith('/')) return p + name
      return p + '/' + name
    }

    function sftpClick(e) {
      if (e.isDir) {
        state.sftpPath = joinSftpPath(e.name)
        state.sftpPreview = ''
        state.sftpFile = ''
        sftpReload()
        return
      }
      try {
        state.sftpFile = joinSftpPath(e.name)
        state.sftpPreview = ctx.api.call('host', 'pty.sftp.read', { id: state.current, path: state.sftpFile })
        state.sftpMsg = ''
      } catch (err) {
        state.sftpMsg = errorText(err)
      }
    }

    function sftpSave() {
      if (state.sftpFile === '') return
      try {
        ctx.api.call('host', 'pty.sftp.write', {
          id: state.current, path: state.sftpFile, text: state.sftpPreview,
        })
        state.sftpMsg = '已保存 ' + state.sftpFile
      } catch (err) {
        state.sftpMsg = errorText(err)
      }
    }

    function afterClosed(id) {
      state.sessions = state.sessions.filter(function (s) { return s.id !== id })
      delete state.outputs[id]
      if (state.current !== id) return
      state.current = state.sessions.length > 0 ? state.sessions[0].id : 0
      if (state.current !== 0) loadSnapshot(state.current)
    }

    function closeSession() {
      const id = state.current
      if (id === 0) return
      try {
        ctx.api.call('host', 'pty.close', { id: id })
        afterClosed(id)
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function restart() {
      const cur = currentInfo()
      if (cur.id === 0) return
      const cwd = cur.cwd
      state.error = ''
      try {
        ctx.api.call('host', 'pty.close', { id: cur.id })
        afterClosed(cur.id)
      } catch (e) {
        state.error = errorText(e)
      }
      newSession(cwd)
    }

    function askClose() {
      if (state.current === 0) return
      state.error = ''
      state.confirmClose = true
    }

    function closeConfirmed(e) {
      if (!e || e.index !== 1) return
      state.confirmClose = false
      closeSession()
    }

    function askRestart() {
      if (state.current === 0) return
      state.error = ''
      state.confirmRestart = true
    }

    function restartConfirmed(e) {
      if (!e || e.index !== 1) return
      state.confirmRestart = false
      restart()
    }

    function send() {
      const cur = currentInfo()
      if (cur.id === 0) return
      if (!cur.running) {
        state.error = '当前终端没有运行，点击「重启」后再输入。'
        return
      }
      const line = state.draft
      state.draft = ''
      try {
        ctx.api.call('host', 'pty.write', { id: cur.id, text: line + '\r' })
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function interrupt() {
      const cur = currentInfo()
      if (cur.id === 0 || !cur.running) return
      try {
        ctx.api.call('host', 'pty.write', { id: cur.id, text: '\u0003' })
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function clearOutput() {
      const id = state.current
      if (id === 0) return
      try {
        ctx.api.call('host', 'pty.clear', { id: id })
        setOutput(id, '')
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function onTerminal(ev) {
      if (!ev || !ev.id) return
      if (ev.kind === 'open') {
        try { listSessions() } catch (e) { state.error = errorText(e) }
        return
      }
      if (ev.kind === 'closed') {
        afterClosed(ev.id)
        return
      }
      if (ev.kind === 'output') {
        if (typeof state.outputs[ev.id] === 'string') appendOutput(ev.id, ev.text || '')
        return
      }
      if (ev.kind === 'exit') {
        const s = sessionOf(ev.id)
        if (s) {
          s.running = false
          s.exitCode = ev.exitCode || 0
          if (ev.error) s.error = ev.error
        }
        if (typeof state.outputs[ev.id] === 'string') {
          appendOutput(ev.id, '\n[进程已退出，退出码 ' + String(ev.exitCode || 0) + ']\n')
        }
      }
    }

    function statusText(s) {
      if (!s || s.id === 0) return '未启动'
      if (s.running) return '运行中'
      if (s.error !== '') return '异常'
      return '已退出 · 代码 ' + String(s.exitCode || 0)
    }

    function statusColor(s) {
      if (s && s.running) return theme.successText || theme.fg
      if (s && s.error !== '') return theme.errorText
      return theme.tertiary
    }

    // 空输出的提示要区分「首次加载」「正在运行但清屏了」「已退出」，
    // 不能一直写“正在连接 PTY…”（清空显示后也清空了输出）。
    function outputHint() {
      if (state.current === 0) {
        if (!state.loaded) return '正在读取会话…'
        return '还没有 PTY 会话，可在上方「新建会话」开始。'
      }
      if (currentOutput() !== '') return ''
      if (currentInfo().running) return '终端已就绪，输入命令开始使用。'
      if (currentInfo().error !== '') return '终端异常：' + currentInfo().error
      return '终端没有输出。'
    }

    function outputScrollKey() {
      return 'pty-console-output-' + String(state.current)
    }

    function sessionLabel(s) {
      return sessionTitle(s) + '，' + statusText(s) + (s.id === state.current ? '，当前会话' : '') + '，' + (s.cwd || '')
    }

    function sftpEntryLabel(e) {
      return (e.isDir ? '文件夹 ' : '文件 ') + e.name + (e.size ? '，' + e.size : '')
    }

    ctx.on('terminal', onTerminal)
    // 新窗口打开时组件实例可能沿用上次的（adata 的 slot view 按 view ID 存活），
    // 每次重新显示都重读一次会话表，避免错过关窗期间新建的会话。
    ctx.on('open', function () {
      ensureStarted()
    })
    ensureStarted()
    return {
      state, theme, send, interrupt, restart, clearOutput, closeSession, newSession, openNew, select,
      currentCwd,
      currentInfo, currentOutput, statusText, statusColor, outputHint, outputScrollKey,
      askClose, closeConfirmed, askRestart, restartConfirmed, sessionLabel, sftpEntryLabel,
      sessionTitle, currentKind, currentLabel, toggleSSH, connectSSH, toggleFiles, sftpReload, sftpClick, sftpSave,
    }
  },
}

export const template = (
<Column fill gap="0">
    <Row gap="10" align="center" padding="14,16,8,16">
      <Row width="28" height="28" radius="6" align="center" justify="center"
           a-bind:background={theme.fillSelected}>
        <Icon name="terminal" font-size="15" a-bind:color={theme.accentInk} />
      </Row>
      <Column gap="1">
        <Text font-size="15" font-weight="600" a-bind:color={theme.fg}>PTY 控制台</Text>
        <Text font-size="12" a-bind:color={theme.tertiary}>独立进程 ada_pty · 多会话终端</Text>
      </Column>
      <Spacer />
      <Text font-size="12" a-bind:color={theme.tertiary}>{state.sessions.length} 个会话</Text>
      <Button a-on:click={toggleSSH}>{state.sshOpen ? '取消 SSH' : 'SSH 连接'}</Button>
    </Row>
    <Row gap="6" align="center" padding="0,16,8,16">
      <Text font-size="12" a-bind:color={theme.tertiary}>本地目录</Text>
      <TextInput a-model={state.newCwd} grow placeholder="留空则用当前会话的工作区；或填绝对路径" />
      <PrimaryButton a-on:click={openNew}>新建会话</PrimaryButton>
    </Row>
    <Column a-if={state.sshOpen} gap="6" padding="0,16,8,16">
      <Row gap="6" align="center">
        <TextInput a-model={state.sshHost} grow placeholder="SSH 主机，如 127.0.0.1" />
        <TextInput a-model={state.sshPort} width="70" placeholder="端口 22" />
        <TextInput a-model={state.sshUser} width="130" placeholder="用户名" />
        <TextInput a-model={state.sshPass} width="170" password placeholder="密码（不保存）" />
        <Button a-on:click={connectSSH}>连接 SSH</Button>
      </Row>
    </Column>
    <Row grow basis="0" min-height="0" gap="14" padding="0,16,12,16" align="stretch">
      <Column width="230" min-height="0" gap="4">
        <Row gap="6" align="center" padding="0,4,4,4">
          <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>会话</Text>
          <Spacer />
          <Text font-size="11" a-bind:color={theme.tertiary}>点击切换</Text>
        </Row>
        <Scroll grow min-height="0" radius="6" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Column padding="6" gap="6">
            <Column a-for="s in state.sessions" a-key={s.id} a-on:click={select(s.id)}
                    role="button" focusable a-bind:label={sessionLabel(s)} a-bind:selected={s.id === state.current}
                    padding="8,10" gap="4" radius="6" cursor="pointer"
                    a-bind:background={s.id === state.current ? theme.fillSelected : theme.panel}
                    a-bind:hover-background={s.id === state.current ? theme.fillSelected : theme.fillHover}>
              <Row gap="6" align="center">
                <Icon name="terminal" font-size="13"
                      a-bind:color={s.id === state.current ? theme.accentInk : theme.tertiary} />
                <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>{sessionTitle(s)}</Text>
                <Spacer />
                <Text font-size="11" a-bind:color={statusColor(s)}>{statusText(s)}</Text>
              </Row>
              <Text font-size="12" single-line a-bind:color={theme.tertiary}>{s.cwd}</Text>
            </Column>
            <Text a-if={state.loaded && state.sessions.length === 0} font-size="12"
                  a-bind:color={theme.tertiary} padding="8">还没有会话，点击上方「新建会话」开始。</Text>
          </Column>
        </Scroll>
      </Column>
      <Column grow basis="0" min-width="0" gap="10">
        <Column gap="7" padding="10,12" radius="6" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Row gap="8" align="center" min-width="0">
            <Text font-size="12" a-bind:color={theme.tertiary}>{currentLabel()}</Text>
            <Text font-size="12" single-line grow basis="0" min-width="0"
                  a-bind:color={theme.fg}>{currentCwd()}</Text>
            <Text font-size="12" font-weight="600" a-bind:color={statusColor(currentInfo())}>{statusText(currentInfo())}</Text>
          </Row>
          <Row gap="6" align="center">
            <Button a-on:click={askRestart}>重启</Button>
            <Button a-on:click={interrupt}>中断 Ctrl+C</Button>
            <Button a-on:click={clearOutput}>清空显示</Button>
            <Button a-if={currentKind() === 'ssh'} a-on:click={toggleFiles}>SFTP 文件</Button>
            <Spacer />
            <Button a-on:click={askClose}>关闭终端</Button>
          </Row>
        </Column>
        <Column a-if={currentKind() === 'ssh' && state.sftpOpen} gap="6" padding="8,12" radius="6"
                border="1" a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Row gap="6" align="center">
            <Text font-size="12" a-bind:color={theme.tertiary}>SFTP 路径</Text>
            <TextInput a-model={state.sftpPath} grow placeholder="远程目录或文件的路径" />
            <Button a-on:click={sftpReload}>加载</Button>
          </Row>
          <Text a-if={state.sftpMsg !== ''} font-size="11" a-bind:color={theme.errorText}>{state.sftpMsg}</Text>
          <Scroll max-height="130" min-height="0">
            <Column gap="2">
              <Text a-if={state.sftpLoaded && state.sftpEntries.length === 0 && state.sftpMsg === ''}
                    font-size="12" a-bind:color={theme.tertiary} padding="4">此目录没有文件。</Text>
              <Column a-for="e in state.sftpEntries" a-key={e.name} a-on:click={sftpClick(e)}
                      role="button" focusable a-bind:label={sftpEntryLabel(e)}
                      padding="3,6" radius="6" cursor="pointer" a-bind:hover-background={theme.fillHover}>
                <Text font-size="12" single-line a-bind:color={theme.fg}>{e.isDir ? '[目录] ' : '[文件] '}{e.name}  {e.size}</Text>
              </Column>
            </Column>
          </Scroll>
          <TextInput a-model={state.sftpPreview} placeholder="点击文件载入文本内容" />
          <Row gap="6" align="center">
            <Text a-if={state.sftpFile !== ''} font-size="11" a-bind:color={theme.tertiary}>{state.sftpFile}</Text>
            <Spacer />
            <Button a-if={state.sftpFile !== ''} a-on:click={sftpSave}>保存 SFTP 文件</Button>
          </Row>
        </Column>
        <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText}>{state.error}</Text>
        <Scroll grow min-height="0" radius="6" border="1"
                a-bind:scroll-key={outputScrollKey()} follow-end
                a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Column padding="10,12" gap="0">
            <Text a-if={outputHint() !== ''} font-size="12" a-bind:color={theme.tertiary}>{outputHint()}</Text>
            <Text a-if={currentOutput() !== ''} font-size="12" line-height="1.5" a-bind:color={theme.fg}>{currentOutput()}</Text>
          </Column>
        </Scroll>
        <Row gap="8" align="center" padding="8,0,0,0">
          <TextInput a-model={state.draft} grow placeholder="输入命令，按 Enter 发送" a-on:submit={send} />
          <PrimaryButton a-on:click={send}>发送</PrimaryButton>
        </Row>
      </Column>
    </Row>
    <AlertDialog a-model={state.confirmClose} title="关闭终端"
                 message={"将结束「" + sessionTitle(currentInfo()) + "」中正在运行的程序。关闭后进程和未保存的输出都不可恢复。"}
                 buttons="取消,关闭终端" a-on:action={closeConfirmed} />
    <AlertDialog a-model={state.confirmRestart} title="重启终端"
                 message={"将结束当前「" + sessionTitle(currentInfo()) + "」并新建同目录终端，当前运行的程序会被中断。"}
                 buttons="取消,重启" a-on:action={restartConfirmed} />
  </Column>
)
