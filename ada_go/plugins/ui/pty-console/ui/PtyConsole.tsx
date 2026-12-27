import { reactive, ref, computed } from 'ada:surface'
import { VtTerminal, estimateSize, VT_DEFAULT_BG } from './vt'

// PTY 控制台（独立窗口）：顶部标签页多会话 + VT 真终端渲染（颜色/光标/
// 备用屏见 vt.ts）+ 输入条（Tab 补全/历史/Ctrl 芯片）+ SSH 的 SFTP 右侧
// 抽屉。窗口尺寸由宿主 window.resize 事件下发，界面按等宽字宽估算列行
// 并调用 pty.resize 跟随；框架没有键盘事件通道，Tab/方向键/Ctrl 组合
// 以芯片按钮发送同样的控制序列。

export default {
  name: 'PtyConsole',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const empty = {
      id: 0, running: false, pid: 0, cwd: '', shell: '', kind: 'local',
      title: '', cols: 0, rows: 0, exitCode: 0, error: '',
    }
    const state = reactive({
      sessions: [],
      current: 0,
      draft: '',
      error: '',
      loaded: false,
      names: {}, // id -> 用户改名（仅本窗口会话内保留）
      unread: {}, // id -> 非当前标签有新输出
      winW: 1060,
      winH: 720,
      cols: 100,
      rows: 30,
      menuOpen: false,
      newCwdOpen: false,
      newCwd: '',
      renameOpen: false,
      renameDraft: '',
      searchOpen: false,
      searchQuery: '',
      sshOpen: false,
      sshHost: '',
      sshPort: '22',
      sshUser: '',
      sshPass: '',
      sftpOpen: false,
      sftpPath: '.',
      sftpEntries: [],
      sftpFile: '',
      sftpLines: [], // [{n, text}] 行式多行编辑
      sftpOriginal: '',
      sftpMsg: '',
      sftpMsgKind: 'info', // info | ok | error
      sftpLoaded: false,
      sftpLocalPath: '',
      sftpUploadName: '',
      confirmClose: false,
      confirmRestart: false,
      confirmSave: false,
      confirmDiscard: false,
      confirmTransfer: false,
      confirmPaste: false,
    })
    // 每个会话一块 VT 屏幕；输出事件按 id 路由喂给对应解析器，
    // 切标签不重放 transcript（除首次打开/快照恢复）。
    const terms = {}
    const history = []
    let histIdx = -1
    let histSaved = ''
    let partialLine = false // Tab 补全后 shell 里留着半行，发送只补后半段
    let pendingCloseId = 0
    let pendingDiscard = null // {entry} 脏编辑时待打开的文件
    let pendingTransfer = null // {kind: 'download'|'upload', ...}
    let pendingPasteText = ''
    let lastAppliedCols = 0
    let lastAppliedRows = 0

    function errorText(e) {
      if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
      return String(e)
    }

    function sessionOf(id) {
      return state.sessions.find(function (s) { return s.id === id }) || null
    }

    function currentInfo() {
      return sessionOf(state.current) || empty
    }

    function termOf(id) {
      if (!terms[id]) {
        const s = sessionOf(id)
        terms[id] = new VtTerminal((s && s.cols) || state.cols, (s && s.rows) || state.rows)
      }
      return terms[id]
    }

    // 行模型走 computed：依赖当前会话、搜索词与输出版本号。输出事件只
    // bump 版本号，渲染时才真正重算 run，避免每片输出都全量重排。
    const termVersion = ref(0)
    function refreshLines() {
      termVersion.value++
    }
    const lines = computed(function () {
      termVersion.value
      if (state.current === 0) return []
      const query = state.searchOpen ? state.searchQuery : ''
      return termOf(state.current).renderLines(400, query)
    })
    const searchCount = computed(function () {
      if (!state.searchOpen || state.searchQuery.trim() === '') return 0
      return lines.value.length
    })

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
        const term = new VtTerminal(s.cols || state.cols, s.rows || state.rows)
        term.feed(s.transcript || '')
        terms[id] = term
        if (id === state.current) refreshLines()
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function listSessions() {
      const list = ctx.api.call('host', 'pty.list', {}) || []
      state.sessions = Array.isArray(list) ? list : []
      state.loaded = true
      if (state.current !== 0 && sessionOf(state.current)) {
        refreshLines()
        return
      }
      state.current = state.sessions.length > 0 ? state.sessions[0].id : 0
      if (state.current !== 0) loadSnapshot(state.current)
      else refreshLines()
    }

    // 窗口尺寸 → 列行估算 → pty.resize。展开面板（SSH 表单/搜索/SFTP
    // 抽屉）占掉的空间要扣掉，否则终端列数会溢出可见区。
    function chromeHeight() {
      let h = 196 // 页头+标签+输入条+芯片行+状态行+内边距
      if (state.sshOpen) h += 104
      if (state.newCwdOpen || state.renameOpen) h += 44
      if (state.searchOpen) h += 44
      if (state.error !== '') h += 24
      return h
    }

    function applySize(force) {
      const sideW = state.sftpOpen && currentKind() === 'ssh' ? 312 : 0
      const size = estimateSize(state.winW, state.winH, chromeHeight(), sideW)
      state.cols = size.cols
      state.rows = size.rows
      if (!force && size.cols === lastAppliedCols && size.rows === lastAppliedRows) return
      lastAppliedCols = size.cols
      lastAppliedRows = size.rows
      for (const s of state.sessions) {
        if (terms[s.id]) terms[s.id].resize(size.cols, size.rows)
        if (s.running) {
          try {
            ctx.api.call('host', 'pty.resize', { id: s.id, cols: size.cols, rows: size.rows })
            s.cols = size.cols
            s.rows = size.rows
          } catch (e) {
            // 会话刚退出时 resize 会失败，不打扰用户；状态行仍显示目标尺寸。
          }
        }
      }
      refreshLines()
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
          partialLine = false
          loadSnapshot(hit.id)
          applySize(true)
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
      partialLine = false
      delete state.unread[id]
      if (!terms[id]) loadSnapshot(id)
      else refreshLines()
      if (state.sftpOpen) {
        // SFTP 抽屉绑定当前 SSH 会话，切标签后旧路径/编辑内容作废。
        state.sftpFile = ''
        state.sftpLines = []
        state.sftpOriginal = ''
        if (currentKind() === 'ssh') sftpReload()
      }
      applySize(false)
    }

    function ensureStarted() {
      state.error = ''
      try {
        listSessions()
        // 首次打开时按当前工作区建一个会话；只有列表真正为空才建。
        if (state.sessions.length === 0) newSession('')
        applySize(true)
      } catch (e) {
        state.error = errorText(e)
        state.loaded = true
      }
    }

    function baseName(p) {
      const s = String(p || '').replace(/[\\/]+$/, '')
      const idx = Math.max(s.lastIndexOf('/'), s.lastIndexOf('\\'))
      return idx >= 0 ? s.slice(idx + 1) : s
    }

    function shellLabel(s) {
      const raw = baseName(s.shell || '').toLowerCase()
      if (raw === 'powershell.exe' || raw === 'powershell') return 'PowerShell'
      if (raw === 'pwsh.exe' || raw === 'pwsh') return 'PowerShell'
      if (raw === 'cmd.exe' || raw === 'cmd') return 'cmd'
      if (raw === 'ssh') return 'SSH'
      return raw.replace(/\.exe$/, '') || 'shell'
    }

    function sessionTitle(s) {
      if (!s || s.id === 0) return '终端'
      if (state.names[s.id]) return state.names[s.id]
      if (s.kind === 'ssh') return s.title || ('SSH ' + (s.cwd || ''))
      return baseName(s.cwd) || shellLabel(s) || ('终端 #' + s.id)
    }

    function tabTitle(s) {
      const name = sessionTitle(s)
      return s.running ? name : name + '（已退出）'
    }

    function headerStatus() {
      const s = currentInfo()
      if (s.id === 0) return state.loaded ? '未启动' : '正在读取会话…'
      let out = statusText(s) + ' · ' + shellLabel(s)
      if (s.pid) out += ' · PID ' + s.pid
      out += ' · ' + state.sessions.length + ' 个会话'
      return out
    }

    function statusText(s) {
      if (!s || s.id === 0) return '未启动'
      if (s.running) return '运行中'
      if (s.error !== '') return '异常'
      return '已退出 · 代码 ' + String(s.exitCode || 0)
    }

    function statusDot(s) {
      if (s && s.running) return theme.successText || '#1f7a4d'
      if (s && s.error !== '') return theme.errorText || '#c62f3b'
      return theme.tertiary || '#9b9ba2'
    }

    function currentKind() {
      return currentInfo().kind || 'local'
    }

    function outputHint() {
      if (state.current === 0) {
        if (!state.loaded) return '正在读取会话…'
        return '还没有 PTY 会话，点击上方「新建会话」开始。'
      }
      if (state.searchOpen && state.searchQuery.trim() !== '' && lines.value.length === 0) {
        return '没有匹配「' + state.searchQuery.trim() + '」的输出行。'
      }
      const term = terms[state.current]
      if (term && term.plainText() !== '') return ''
      if (currentInfo().running) return '终端已就绪，输入命令开始使用。'
      if (currentInfo().error !== '') return '终端异常：' + currentInfo().error
      return '终端没有输出。'
    }

    function outputScrollKey() {
      return 'pty-console-output-' + String(state.current) + (state.searchOpen ? '-search' : '')
    }

    function sessionLabel(s) {
      return '终端 #' + s.id + ' ' + tabTitle(s) + '，' + statusText(s) +
        (s.id === state.current ? '，当前会话' : '') + '，' + (s.cwd || '')
    }

    // —— 菜单与面板开关（弹窗深度 ≤1：开确认框前先关菜单）——

    function closeMenu() {
      state.menuOpen = false
    }

    function onMenuChange(e) {
      state.menuOpen = !!(e && e.open)
    }

    function toggleSSH() {
      state.sshOpen = !state.sshOpen
      applySize(false)
    }

    function menuNewCwd() {
      closeMenu()
      state.newCwdOpen = true
      state.renameOpen = false
      applySize(false)
    }

    function openNewCwd() {
      const cwd = state.newCwd
      state.newCwdOpen = false
      state.newCwd = ''
      newSession(cwd)
      applySize(false)
    }

    function cancelNewCwd() {
      state.newCwdOpen = false
      applySize(false)
    }

    function menuRename() {
      closeMenu()
      if (state.current === 0) return
      state.renameDraft = sessionTitle(currentInfo())
      state.renameOpen = true
      state.newCwdOpen = false
      applySize(false)
    }

    function saveRename() {
      const name = state.renameDraft.trim()
      if (name !== '') state.names[state.current] = name
      else delete state.names[state.current]
      state.renameOpen = false
      applySize(false)
    }

    function cancelRename() {
      state.renameOpen = false
      applySize(false)
    }

    function menuSearch() {
      closeMenu()
      state.searchOpen = true
      refreshLines()
      applySize(false)
    }

    function closeSearch() {
      state.searchOpen = false
      state.searchQuery = ''
      refreshLines()
      applySize(false)
    }

    function menuCopy() {
      closeMenu()
      copyOutput()
    }

    function copyOutput() {
      const term = terms[state.current]
      const text = term ? term.plainText() : ''
      if (text === '') {
        state.error = '当前终端没有可复制的输出。'
        return
      }
      try {
        ctx.api.call('host', 'pty.copy', { text: text })
        ctx.toast('已复制全部输出（' + text.length + ' 字符）')
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function menuFiles() {
      closeMenu()
      toggleFiles()
    }

    function menuClear() {
      closeMenu()
      clearOutput()
    }

    function menuRestart() {
      closeMenu()
      askRestart()
    }

    function menuClose() {
      closeMenu()
      askClose(state.current)
    }

    // —— SSH / SFTP ——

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
          cols: state.cols, rows: state.rows,
        })
        const hit = mergeSession(s)
        if (hit) {
          state.current = hit.id
          state.sshOpen = false
          state.sshPass = ''
          loadSnapshot(hit.id)
          applySize(true)
        }
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function sftpSay(kind, msg) {
      state.sftpMsgKind = kind
      state.sftpMsg = msg
    }

    function toggleFiles() {
      if (state.sftpOpen) {
        state.sftpOpen = false
        applySize(false)
        return
      }
      state.sftpOpen = true
      sftpReload()
      applySize(false)
    }

    function sftpReload() {
      state.sftpLoaded = true
      if (state.current === 0) return
      try {
        const out = ctx.api.call('host', 'pty.sftp.list', { id: state.current, path: state.sftpPath || '.' })
        state.sftpPath = out.path || state.sftpPath
        state.sftpEntries = out.entries || []
        if (state.sftpMsgKind === 'error') sftpSay('info', '')
      } catch (e) {
        sftpSay('error', errorText(e))
      }
    }

    function joinSftpPath(name) {
      let p = state.sftpPath || '.'
      if (p === '.' || p === '') return name
      if (p.endsWith('/')) return p + name
      return p + '/' + name
    }

    function sftpParent() {
      const p = (state.sftpPath || '.').replace(/\/+$/, '')
      if (p === '' || p === '.' || p === '/') {
        state.sftpPath = p === '/' ? '/' : '.'
      } else {
        const idx = p.lastIndexOf('/')
        state.sftpPath = idx > 0 ? p.slice(0, idx) : (idx === 0 ? '/' : '.')
      }
      sftpReload()
    }

    function sftpDirty() {
      if (state.sftpFile === '') return false
      return state.sftpLines.map(function (l) { return l.text }).join('\n') !== state.sftpOriginal
    }

    function sftpOpenFile(entry) {
      try {
        const path = joinSftpPath(entry.name)
        const text = ctx.api.call('host', 'pty.sftp.read', { id: state.current, path: path })
        state.sftpFile = path
        state.sftpOriginal = String(text || '')
        const lines = state.sftpOriginal.split('\n')
        // 行式编辑上限 300 行；超限文件请下载到本机编辑，避免界面卡死。
        state.sftpLines = lines.slice(0, 300).map(function (t, i) { return { n: i + 1, text: t } })
        if (lines.length > 300) {
          sftpSay('error', '文件共 ' + lines.length + ' 行，界面只编辑前 300 行；完整编辑请下载到本机。')
        } else {
          sftpSay('info', '')
        }
        if (!state.sftpLocalPath) state.sftpLocalPath = entry.name
      } catch (err) {
        sftpSay('error', errorText(err))
      }
    }

    function sftpClick(entry) {
      if (entry.isDir) {
        state.sftpPath = joinSftpPath(entry.name)
        sftpReload()
        return
      }
      if (sftpDirty()) {
        pendingDiscard = entry
        state.confirmDiscard = true
        return
      }
      sftpOpenFile(entry)
    }

    function discardConfirmed(e) {
      state.confirmDiscard = false
      if (!e || e.index !== 1 || !pendingDiscard) return
      const entry = pendingDiscard
      pendingDiscard = null
      sftpOpenFile(entry)
    }

    function sftpAddLine() {
      state.sftpLines = state.sftpLines.concat([{ n: state.sftpLines.length + 1, text: '' }])
    }

    function sftpRemoveLine(line) {
      state.sftpLines = state.sftpLines
        .filter(function (l) { return l.n !== line.n })
        .map(function (l, i) { return { n: i + 1, text: l.text } })
    }

    function sftpRestore() {
      state.sftpLines = state.sftpOriginal.split('\n').slice(0, 300)
        .map(function (t, i) { return { n: i + 1, text: t } })
      sftpSay('info', '已还原为远程文件内容。')
    }

    function askSave() {
      if (state.sftpFile === '') return
      state.confirmSave = true
    }

    function saveConfirmed(e) {
      state.confirmSave = false
      if (!e || e.index !== 1) return
      try {
        const text = state.sftpLines.map(function (l) { return l.text }).join('\n')
        ctx.api.call('host', 'pty.sftp.write', {
          id: state.current, path: state.sftpFile, text: text,
        })
        state.sftpOriginal = text
        sftpSay('ok', '已保存 ' + state.sftpFile)
        ctx.toast('SFTP 文件已保存')
      } catch (err) {
        sftpSay('error', errorText(err))
      }
    }

    function formatBytes(n) {
      if (!n) return ''
      if (n < 1024) return n + ' B'
      if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB'
      return (n / 1024 / 1024).toFixed(1) + ' MB'
    }

    function runTransfer(t, overwrite) {
      const method = t.kind === 'download' ? 'pty.sftp.download' : 'pty.sftp.upload'
      const out = ctx.api.call('host', method, {
        id: state.current, path: t.path, localPath: t.localPath, overwrite: overwrite,
      })
      const verb = t.kind === 'download' ? '已下载到 ' : '已上传到 '
      sftpSay('ok', verb + (out.path || t.path) + '（' + formatBytes(out.bytes) + '）')
      ctx.toast(t.kind === 'download' ? '下载完成' : '上传完成')
      if (t.kind === 'upload') sftpReload()
    }

    function startTransfer(t) {
      try {
        runTransfer(t, false)
      } catch (err) {
        const msg = errorText(err)
        if (msg.includes('已存在')) {
          pendingTransfer = t
          state.confirmTransfer = true
        } else {
          sftpSay('error', msg)
        }
      }
    }

    function transferConfirmed(e) {
      state.confirmTransfer = false
      if (!e || e.index !== 1 || !pendingTransfer) return
      const t = pendingTransfer
      pendingTransfer = null
      try {
        runTransfer(t, true)
      } catch (err) {
        sftpSay('error', errorText(err))
      }
    }

    function sftpDownload() {
      if (state.sftpFile === '') {
        sftpSay('error', '先在列表里点选要下载的远程文件。')
        return
      }
      if (!state.sftpLocalPath.trim()) {
        sftpSay('error', '填写本机保存路径后再下载。')
        return
      }
      startTransfer({ kind: 'download', path: state.sftpFile, localPath: state.sftpLocalPath.trim() })
    }

    function sftpUpload() {
      const local = state.sftpLocalPath.trim()
      if (!local) {
        sftpSay('error', '填写本机文件路径后再上传。')
        return
      }
      const name = state.sftpUploadName.trim() || baseName(local)
      startTransfer({ kind: 'upload', path: joinSftpPath(name), localPath: local })
    }

    function sftpEntryLabel(e) {
      return (e.isDir ? '文件夹 ' : '文件 ') + e.name + (e.size ? '，' + formatBytes(e.size) : '')
    }

    function sftpMsgColor() {
      if (state.sftpMsgKind === 'ok') return theme.successText || '#1f7a4d'
      if (state.sftpMsgKind === 'error') return theme.errorText || '#c62f3b'
      return theme.tertiary
    }

    // —— 会话关闭/重启/清空 ——

    function afterClosed(id) {
      state.sessions = state.sessions.filter(function (s) { return s.id !== id })
      delete terms[id]
      delete state.names[id]
      delete state.unread[id]
      if (state.current !== id) return
      state.current = state.sessions.length > 0 ? state.sessions[0].id : 0
      partialLine = false
      if (state.current !== 0 && !terms[state.current]) loadSnapshot(state.current)
      else refreshLines()
    }

    function closeSession(id) {
      if (!id) return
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
      const kind = cur.kind
      state.error = ''
      closeSession(cur.id)
      if (kind === 'ssh') {
        state.error = 'SSH 会话已关闭，请用「SSH 连接」重新连接（密码不保存）。'
        state.sshOpen = true
        applySize(false)
        return
      }
      newSession(cwd)
    }

    function askClose(id) {
      if (!id) return
      pendingCloseId = id
      state.error = ''
      state.confirmClose = true
    }

    function closeTab(s) {
      askClose(s.id)
    }

    function closeConfirmed(e) {
      state.confirmClose = false
      if (!e || e.index !== 1) return
      closeSession(pendingCloseId)
      pendingCloseId = 0
    }

    function closeDialogTitle() {
      const s = sessionOf(pendingCloseId)
      return '关闭终端' + (s ? '「' + sessionTitle(s) + '」' : '')
    }

    function askRestart() {
      if (state.current === 0) return
      state.error = ''
      state.confirmRestart = true
    }

    function restartConfirmed(e) {
      state.confirmRestart = false
      if (!e || e.index !== 1) return
      restart()
    }

    function clearOutput() {
      const id = state.current
      if (id === 0) return
      try {
        ctx.api.call('host', 'pty.clear', { id: id })
        if (terms[id]) terms[id].clearAll()
        refreshLines()
      } catch (e) {
        state.error = errorText(e)
      }
    }

    // —— 输入 ——

    function writeRaw(text) {
      const cur = currentInfo()
      if (cur.id === 0) return false
      if (!cur.running) {
        state.error = '当前终端没有运行，点击「···」里的「重启终端」后再输入。'
        return false
      }
      try {
        ctx.api.call('host', 'pty.write', { id: cur.id, text: text })
        return true
      } catch (e) {
        state.error = errorText(e)
        return false
      }
    }

    function pushHistory(line) {
      if (line.trim() === '') return
      if (history[history.length - 1] !== line) history.push(line)
      if (history.length > 200) history.shift()
      histIdx = -1
    }

    function sendText(line) {
      const term = terms[state.current]
      let payload = line
      if (line.includes('\n')) {
        const body = line.replace(/\r\n/g, '\n').replace(/\n/g, '\r')
        payload = term && term.bracketedPaste
          ? '\x1b[200~' + body + '\x1b[201~\r'
          : body + '\r'
      } else {
        payload = line + '\r'
      }
      if (writeRaw(payload)) {
        pushHistory(line.split('\n')[0])
        partialLine = false
      }
    }

    function send() {
      if (state.current === 0) return
      const line = state.draft
      if (line.includes('\n')) {
        // 多行粘贴先确认：整段发进 shell 可能逐行执行，不能静默发送。
        pendingPasteText = line
        state.confirmPaste = true
        return
      }
      state.draft = ''
      sendText(line)
    }

    function pasteConfirmed(e) {
      state.confirmPaste = false
      if (!e || e.index !== 1) return
      state.draft = ''
      sendText(pendingPasteText)
      pendingPasteText = ''
    }

    function pasteLineCount() {
      return pendingPasteText === '' ? 0 : pendingPasteText.split('\n').length
    }

    // Tab 芯片：把当前草稿 + Tab 发给 shell 做补全，shell 里留半行；
    // 之后在输入框续写并发送，只补后半段 + 回车。
    function chipTab() {
      const line = state.draft
      if (writeRaw(line + '\t')) {
        state.draft = ''
        partialLine = true
      }
    }

    function chipHistory(dir) {
      if (partialLine) {
        // shell 里有半行时方向键交给 shell 自己的历史/编辑。
        const term = terms[state.current]
        const seq = term && term.appCursorKeys
          ? (dir < 0 ? '\x1bOA' : '\x1bOB')
          : (dir < 0 ? '\x1b[A' : '\x1b[B')
        writeRaw(seq)
        return
      }
      if (history.length === 0) return
      if (histIdx === -1) {
        if (dir > 0) return
        histSaved = state.draft
        histIdx = history.length - 1
      } else {
        histIdx += dir
        if (histIdx >= history.length) {
          histIdx = -1
          state.draft = histSaved
          return
        }
        if (histIdx < 0) histIdx = 0
      }
      state.draft = history[histIdx]
    }

    function chipUp() { chipHistory(-1) }
    function chipDown() { chipHistory(1) }

    const CTRL = {
      C: '\x03', A: '\x01', E: '\x05', U: '\x15', K: '\x0b',
      L: '\x0c', D: '\x04', W: '\x17', R: '\x12', Z: '\x1a',
    }

    function chipCtrl(letter) {
      if (writeRaw(CTRL[letter] || '')) {
        if (letter === 'C' || letter === 'U') {
          partialLine = false
          if (letter === 'C') state.draft = ''
        }
      }
    }

    function ctrlC() { chipCtrl('C') }
    function ctrlA() { chipCtrl('A') }
    function ctrlE() { chipCtrl('E') }
    function ctrlU() { chipCtrl('U') }
    function ctrlK() { chipCtrl('K') }
    function ctrlL() { chipCtrl('L') }
    function ctrlD() { chipCtrl('D') }

    function statusBarLeft() {
      const s = currentInfo()
      const where = s.id === 0 ? '无会话' : (s.cwd || sessionTitle(s))
      return where + ' · ' + state.cols + '×' + state.rows + ' 随窗口调整 · UTF-8'
    }

    // —— 事件 ——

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
        termOf(ev.id).feed(ev.text || '')
        if (ev.id === state.current) refreshLines()
        else state.unread[ev.id] = true
        return
      }
      if (ev.kind === 'exit') {
        const s = sessionOf(ev.id)
        if (s) {
          s.running = false
          s.exitCode = ev.exitCode || 0
          if (ev.error) s.error = ev.error
        }
        termOf(ev.id).feed('\r\n[进程已退出，退出码 ' + String(ev.exitCode || 0) + ']\r\n')
        if (ev.id === state.current) refreshLines()
        else state.unread[ev.id] = true
      }
    }

    ctx.on('terminal', onTerminal)
    ctx.on('window.resize', function (ev) {
      if (!ev) return
      const w = Number(ev.width) || 0
      const h = Number(ev.height) || 0
      if (w <= 0 || h <= 0) return
      state.winW = w
      state.winH = h
      applySize(false)
    })
    // 新窗口打开时组件实例可能沿用上次的，每次重新显示都重读会话表。
    ctx.on('open', function () {
      ensureStarted()
    })
    ensureStarted()

    return {
      state, theme, VT_DEFAULT_BG, lines, searchCount,
      select, closeTab, newSession, toggleSSH, connectSSH,
      onMenuChange, menuNewCwd, openNewCwd, cancelNewCwd,
      menuRename, saveRename, cancelRename,
      menuSearch, closeSearch, menuCopy, menuFiles, menuClear, menuRestart, menuClose,
      send, chipTab, chipUp, chipDown,
      ctrlC, ctrlA, ctrlE, ctrlU, ctrlK, ctrlL, ctrlD,
      currentInfo, currentKind, sessionTitle, tabTitle, headerStatus,
      statusText, statusDot, outputHint, outputScrollKey, sessionLabel,
      closeConfirmed, restartConfirmed, closeDialogTitle,
      pasteConfirmed, pasteLineCount,
      toggleFiles, sftpReload, sftpParent, sftpClick, sftpEntryLabel,
      sftpDirty, sftpAddLine, sftpRemoveLine, sftpRestore, askSave, saveConfirmed,
      discardConfirmed, sftpDownload, sftpUpload, transferConfirmed,
      sftpMsgColor, formatBytes, statusBarLeft,
    }
  },
}

export const template = (
<Column fill gap="8" padding="12,16">
  <Row gap="10" align="center">
    <Row width="28" height="28" radius="6" align="center" justify="center"
         a-bind:background={theme.fillSelected}>
      <Icon name="terminal" font-size="15" a-bind:color={theme.accentInk} />
    </Row>
    <Text font-size="15" font-weight="600" a-bind:color={theme.fg}>PTY 控制台</Text>
    <Row width="8" height="8" radius="4" a-bind:background={statusDot(currentInfo())} />
    <Text font-size="12" single-line grow basis="0" min-width="0"
          a-bind:color={theme.tertiary}>{headerStatus()}</Text>
    <PrimaryButton a-on:click={newSession('')}>+ 新建会话</PrimaryButton>
    <Button a-on:click={toggleSSH}>{state.sshOpen ? '取消 SSH' : 'SSH 连接'}</Button>
    <Popover a-bind:open={state.menuOpen} placement="bottom" a-on:change={onMenuChange}>
      <Button>…</Button>
      <Column width="210" padding="6" gap="2" radius="6" border="1"
              a-bind:border-color={theme.border} a-bind:background={theme.elevated}>
        <Row padding="6,8" radius="6" cursor="pointer" a-on:click={menuNewCwd}
             a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.fg}>在指定目录新建…</Text>
        </Row>
        <Row padding="6,8" radius="6" cursor="pointer" a-on:click={menuRename}
             a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.fg}>重命名当前会话…</Text>
        </Row>
        <Row padding="6,8" radius="6" cursor="pointer" a-on:click={menuSearch}
             a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.fg}>搜索输出</Text>
        </Row>
        <Row padding="6,8" radius="6" cursor="pointer" a-on:click={menuCopy}
             a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.fg}>复制全部输出</Text>
        </Row>
        <Row a-if={currentKind() === 'ssh'} padding="6,8" radius="6" cursor="pointer"
             a-on:click={menuFiles} a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.fg}>SFTP 文件</Text>
        </Row>
        <Divider />
        <Row padding="6,8" radius="6" cursor="pointer" a-on:click={menuClear}
             a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.fg}>清空显示</Text>
        </Row>
        <Row padding="6,8" radius="6" cursor="pointer" a-on:click={menuRestart}
             a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.fg}>重启终端</Text>
        </Row>
        <Row padding="6,8" radius="6" cursor="pointer" a-on:click={menuClose}
             a-bind:hover-background={theme.fillHover}>
          <Text font-size="13" a-bind:color={theme.errorText}>关闭终端</Text>
        </Row>
      </Column>
    </Popover>
  </Row>

  <Column a-if={state.sshOpen} gap="6" padding="10,12" radius="6" border="1"
          a-bind:border-color={theme.border} a-bind:background={theme.panel}>
    <Row gap="6" align="center">
      <TextInput a-model={state.sshHost} grow placeholder="SSH 主机，如 192.168.1.10" />
      <TextInput a-model={state.sshPort} width="84" placeholder="端口 22" />
    </Row>
    <Row gap="6" align="center">
      <TextInput a-model={state.sshUser} grow placeholder="用户名" />
      <TextInput a-model={state.sshPass} grow password placeholder="密码（不保存）" />
      <PrimaryButton a-on:click={connectSSH}>连接 SSH</PrimaryButton>
    </Row>
  </Column>

  <Row a-if={state.newCwdOpen} gap="6" align="center">
    <Text font-size="12" a-bind:color={theme.tertiary}>本地目录</Text>
    <TextInput a-model={state.newCwd} grow placeholder="绝对路径，如 D:\work\ada_work" a-on:submit={openNewCwd} />
    <PrimaryButton a-on:click={openNewCwd}>新建会话</PrimaryButton>
    <Button a-on:click={cancelNewCwd}>取消</Button>
  </Row>

  <Row a-if={state.renameOpen} gap="6" align="center">
    <Text font-size="12" a-bind:color={theme.tertiary}>会话名</Text>
    <TextInput a-model={state.renameDraft} grow placeholder="留空恢复目录名" a-on:submit={saveRename} />
    <PrimaryButton a-on:click={saveRename}>保存名称</PrimaryButton>
    <Button a-on:click={cancelRename}>取消</Button>
  </Row>

  <Row gap="4" align="center">
    <Row a-for="s in state.sessions" a-key={s.id} gap="6" align="center"
         padding="5,8" radius="6" cursor="pointer"
         role="tab" focusable a-bind:label={sessionLabel(s)} a-bind:selected={s.id === state.current}
         a-on:click={select(s.id)}
         a-bind:background={s.id === state.current ? theme.fillSelected : theme.panel}
         a-bind:hover-background={s.id === state.current ? theme.fillSelected : theme.fillHover}>
      <Row width="7" height="7" radius="4" a-bind:background={statusDot(s)} />
      <Text font-size="13" single-line max-width="170"
            a-bind:font-weight={s.id === state.current ? 600 : 400}
            a-bind:color={s.running ? theme.fg : theme.tertiary}>{tabTitle(s)}</Text>
      <Row a-if={state.unread[s.id] && s.id !== state.current} width="7" height="7" radius="4"
           a-bind:background={theme.accentInk} />
      <Row padding="0,2" radius="4" cursor="pointer" a-on:click={closeTab(s)}
           role="button" focusable a-bind:label={'关闭会话 ' + tabTitle(s)}
           a-bind:hover-background={theme.fillHover}>
        <Icon name="x" font-size="12" a-bind:color={theme.tertiary} />
      </Row>
    </Row>
    <Row padding="5,8" radius="6" cursor="pointer" a-on:click={newSession('')}
         role="button" focusable label="新建会话" a-bind:hover-background={theme.fillHover}>
      <Icon name="plus" font-size="14" a-bind:color={theme.tertiary} />
    </Row>
    <Spacer />
    <Text a-if={state.winW >= 900} font-size="11" a-bind:color={theme.tertiary}>未读输出以圆点提示 · 重命名在 ··· 菜单</Text>
  </Row>

  <Row a-if={state.searchOpen} gap="6" align="center">
    <Icon name="search" font-size="14" a-bind:color={theme.tertiary} />
    <TextInput a-model={state.searchQuery} grow placeholder="搜索输出（只显示命中行并高亮）" />
    <Text font-size="12" a-bind:color={theme.tertiary}>{searchCount} 行命中</Text>
    <Button a-on:click={closeSearch}>关闭搜索</Button>
  </Row>

  <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText}>{state.error}</Text>

  <Row grow basis="0" min-height="0" gap="10" align="stretch">
    <Column grow basis="0" min-width="0" radius="6" padding="8,12"
            a-bind:background={VT_DEFAULT_BG}>
      <Scroll grow min-height="0" a-bind:scroll-key={outputScrollKey()} follow-end>
        <Column gap="0">
          <Text a-if={outputHint() !== ''} font-size="12" color="#9b9ba2">{outputHint()}</Text>
          <Row a-for="line in lines" a-key={line.key} height="18" align="center" gap="0">
            <Row a-for="run, ri in line.runs" a-key={ri} height="18" align="center"
                 a-bind:min-width={run.text === ' ' ? 8 : 0}
                 a-bind:background={run.bg}>
              <Text font-family="monospace" font-size="13" single-line
                    a-bind:color={run.fg} a-bind:bold={run.bold}
                    a-bind:italic={run.italic} a-bind:underline={run.underline}>{run.text}</Text>
            </Row>
          </Row>
        </Column>
      </Scroll>
    </Column>

    <Column a-if={currentKind() === 'ssh' && state.sftpOpen} width="300" min-height="0"
            gap="6" padding="10,12" radius="6" border="1"
            a-bind:border-color={theme.border} a-bind:background={theme.panel}>
      <Row gap="6" align="center">
        <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>SFTP 文件</Text>
        <Spacer />
        <Button a-on:click={toggleFiles}>关闭</Button>
      </Row>
      <Row gap="6" align="center">
        <Button a-on:click={sftpParent}>上级</Button>
        <TextInput a-model={state.sftpPath} grow placeholder="远程目录路径" a-on:submit={sftpReload} />
        <Button a-on:click={sftpReload}>加载</Button>
      </Row>
      <Text a-if={state.sftpMsg !== ''} font-size="11" a-bind:color={sftpMsgColor()}>{state.sftpMsg}</Text>
      <Scroll max-height="180" min-height="0">
        <Column gap="2">
          <Text a-if={state.sftpLoaded && state.sftpEntries.length === 0}
                font-size="12" a-bind:color={theme.tertiary} padding="4">此目录没有文件。</Text>
          <Row a-for="e in state.sftpEntries" a-key={e.name} gap="6" align="center"
               padding="4,6" radius="6" cursor="pointer"
               role="button" focusable a-bind:label={sftpEntryLabel(e)}
               a-on:click={sftpClick(e)} a-bind:hover-background={theme.fillHover}>
            <Icon a-bind:name={e.isDir ? 'folder' : 'file'} font-size="13"
                  a-bind:color={e.isDir ? theme.accentInk : theme.tertiary} />
            <Text font-size="12" single-line grow basis="0" min-width="0"
                  a-bind:color={theme.fg}>{e.name}</Text>
            <Text a-if={!e.isDir} font-size="11" a-bind:color={theme.tertiary}>{formatBytes(e.size)}</Text>
          </Row>
        </Column>
      </Scroll>
      <Divider />
      <Row gap="6" align="center">
        <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.fg}>
          {state.sftpFile === '' ? '点选文件后在此编辑' : state.sftpFile}
        </Text>
        <Row a-if={sftpDirty()} width="7" height="7" radius="4" a-bind:background={theme.accentInk} />
        <Text a-if={sftpDirty()} font-size="11" a-bind:color={theme.tertiary}>未保存</Text>
      </Row>
      <Scroll grow min-height="0">
        <Column gap="4">
          <Row a-for="line in state.sftpLines" a-key={line.n} gap="6" align="center">
            <Text font-size="11" width="28" a-bind:color={theme.tertiary}>{line.n}</Text>
            <TextInput a-model={line.text} grow placeholder=" " />
            <Row padding="2,4" radius="4" cursor="pointer" a-on:click={sftpRemoveLine(line)}
                 role="button" focusable a-bind:label={'删除第 ' + line.n + ' 行'}
                 a-bind:hover-background={theme.fillHover}>
              <Icon name="x" font-size="12" a-bind:color={theme.tertiary} />
            </Row>
          </Row>
        </Column>
      </Scroll>
      <Row gap="6" align="center">
        <Button a-on:click={sftpAddLine}>加一行</Button>
        <Button a-if={sftpDirty()} a-on:click={sftpRestore}>还原</Button>
        <Spacer />
        <PrimaryButton a-if={state.sftpFile !== ''} a-on:click={askSave}>保存</PrimaryButton>
      </Row>
      <Divider />
      <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>上传 / 下载</Text>
      <TextInput a-model={state.sftpLocalPath} placeholder="本机路径，如 D:\downloads\file.txt" />
      <TextInput a-model={state.sftpUploadName} placeholder="上传后的远程文件名（留空用本机文件名）" />
      <Row gap="6" align="center">
        <Button a-on:click={sftpDownload}>下载选中文件</Button>
        <Button a-on:click={sftpUpload}>上传到当前目录</Button>
      </Row>
    </Column>
  </Row>

  <Row gap="8" align="center">
    <Text font-size="14" font-weight="600" a-bind:color={theme.accentInk}>›</Text>
    <TextInput a-model={state.draft} grow
               placeholder="输入命令，Tab 补全 · ↑↓ 历史 · 粘贴多行先确认"
               a-on:submit={send} />
    <PrimaryButton a-on:click={send}>发送</PrimaryButton>
  </Row>
  <Row gap="4" align="center">
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Tab 补全" a-on:click={chipTab}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Tab 补全</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="↑ 历史" a-on:click={chipUp}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>↑ 历史</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="↓" a-on:click={chipDown}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>↓</Text>
    </Row>
    <Text font-size="12" a-bind:color={theme.tertiary}>|</Text>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Ctrl+C" a-on:click={ctrlC}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Ctrl+C</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Ctrl+A" a-on:click={ctrlA}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Ctrl+A</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Ctrl+E" a-on:click={ctrlE}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Ctrl+E</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Ctrl+U" a-on:click={ctrlU}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Ctrl+U</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Ctrl+K" a-on:click={ctrlK}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Ctrl+K</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Ctrl+L" a-on:click={ctrlL}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Ctrl+L</Text>
    </Row>
    <Row padding="4,8" radius="6" border="1" cursor="pointer" role="button" focusable
         label="Ctrl+D" a-on:click={ctrlD}
         a-bind:border-color={theme.border} a-bind:background={theme.panel}
         a-bind:hover-background={theme.fillHover}>
      <Text font-size="12" a-bind:color={theme.fg}>Ctrl+D</Text>
    </Row>
  </Row>
  <Row gap="8" align="center">
    <Text font-size="11" single-line grow basis="0" min-width="0"
          a-bind:color={theme.tertiary}>{statusBarLeft()}</Text>
    <Text a-if={state.winW >= 900} font-size="11" a-bind:color={theme.tertiary}>搜索/复制/清空/重启/关闭收进 ··· 菜单</Text>
  </Row>

  <AlertDialog a-model={state.confirmClose} a-bind:title={closeDialogTitle()}
               message="将结束该会话中正在运行的程序。关闭后进程和未保存的输出都不可恢复。"
               buttons="取消,关闭终端" a-on:action={closeConfirmed} />
  <AlertDialog a-model={state.confirmRestart} title="重启终端"
               message="将结束当前会话并新建同目录终端，当前运行的程序会被中断。"
               buttons="取消,重启" a-on:action={restartConfirmed} />
  <AlertDialog a-model={state.confirmSave} title="保存 SFTP 文件"
               message={'将覆盖远程文件 ' + state.sftpFile + '，远程原内容不可恢复。'}
               buttons="取消,覆盖保存" a-on:action={saveConfirmed} />
  <AlertDialog a-model={state.confirmDiscard} title="放弃未保存修改"
               message="当前文件有未保存修改，打开其它文件将丢弃这些修改。"
               buttons="取消,放弃修改" a-on:action={discardConfirmed} />
  <AlertDialog a-model={state.confirmTransfer} title="目标已存在"
               message="目标位置已有同名文件，继续将覆盖它且不可恢复。"
               buttons="取消,覆盖" a-on:action={transferConfirmed} />
  <AlertDialog a-model={state.confirmPaste} title="发送多行内容"
               message={'将向终端发送 ' + pasteLineCount() + ' 行内容，shell 可能逐行执行。确认发送？'}
               buttons="取消,发送" a-on:action={pasteConfirmed} />
</Column>
)
