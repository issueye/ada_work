import { AlertDialog, Button, Column, Divider, For, Icon, Popover, PrimaryButton, Row, ScrollView, Show, Spacer, Text, TextInput, computed, createSignal, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"
import { VtTerminal, estimateSize, VT_DEFAULT_BG } from './vt'

export default function PtyConsole(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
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
  const [termVersion, setTermVersion] = createSignal(0)
  function refreshLines() {
    setTermVersion(termVersion() + 1)
  }
  const lines = computed(function () {
    termVersion()
    if (state.current === 0) return []
    const query = state.searchOpen ? state.searchQuery : ''
    return termOf(state.current).renderLines(400, query)
  })
  const searchCount = computed(function () {
    if (!state.searchOpen || state.searchQuery.trim() === '') return 0
    return lines().length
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

  async function loadSnapshot(id) {
    try {
      const s = await host.dispatch("host.pty.snapshot", { id: id })
      mergeSession(s)
      const term = new VtTerminal(s.cols || state.cols, s.rows || state.rows)
      term.feed(s.transcript || '')
      terms[id] = term
      if (id === state.current) refreshLines()
    } catch (e) {
      state.error = errorText(e)
    }
  }

  async function listSessions() {
    const list = await host.dispatch("host.pty.list", {}) || []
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

  async function applySize(force) {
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
          await host.dispatch("host.pty.resize", { id: s.id, cols: size.cols, rows: size.rows })
          s.cols = size.cols
          s.rows = size.rows
        } catch (e) {
          // 会话刚退出时 resize 会失败，不打扰用户；状态行仍显示目标尺寸。
        }
      }
    }
    refreshLines()
  }

  async function newSession(cwd) {
    state.error = ''
    const target = String(cwd || '').trim()
    try {
      // 留空时宿主回落到当前活动会话绑定的工作区；显式目录仍优先。
      const arg = target ? { cwd: target } : {}
      const s = await host.dispatch("host.pty.open", arg)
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
    if (s && s.running) return theme().successText || '#1f7a4d'
    if (s && s.error !== '') return theme().errorText || '#c62f3b'
    return theme().tertiary || '#9b9ba2'
  }

  function currentKind() {
    return currentInfo().kind || 'local'
  }

  function outputHint() {
    if (state.current === 0) {
      if (!state.loaded) return '正在读取会话…'
      return '还没有 PTY 会话，点击上方「新建会话」开始。'
    }
    if (state.searchOpen && state.searchQuery.trim() !== '' && lines().length === 0) {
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

  async function copyOutput() {
    const term = terms[state.current]
    const text = term ? term.plainText() : ''
    if (text === '') {
      state.error = '当前终端没有可复制的输出。'
      return
    }
    try {
      await host.dispatch("host.pty.copy", { text: text })
      toast('已复制全部输出（' + text.length + ' 字符）')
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

  async function connectSSH() {
    state.error = ''
    if (!state.sshHost.trim() || !state.sshUser.trim()) {
      state.error = 'SSH 连接需要填写主机与用户名。'
      return
    }
    try {
      const port = Number(state.sshPort) || 22
      const s = await host.dispatch("host.pty.ssh.open", {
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

  async function sftpReload() {
    state.sftpLoaded = true
    if (state.current === 0) return
    try {
      const out = await host.dispatch("host.pty.sftp.list", { id: state.current, path: state.sftpPath || '.' })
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

  async function sftpOpenFile(entry) {
    try {
      const path = joinSftpPath(entry.name)
      const text = await host.dispatch("host.pty.sftp.read", { id: state.current, path: path })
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

  async function saveConfirmed(e) {
    state.confirmSave = false
    if (!e || e.index !== 1) return
    try {
      const text = state.sftpLines.map(function (l) { return l.text }).join('\n')
      await host.dispatch("host.pty.sftp.write", {
        id: state.current, path: state.sftpFile, text: text,
      })
      state.sftpOriginal = text
      sftpSay('ok', '已保存 ' + state.sftpFile)
      toast('SFTP 文件已保存')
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

  async function runTransfer(t, overwrite) {
    const method = t.kind === 'download' ? 'pty.sftp.download' : 'pty.sftp.upload'
    const out = await host.dispatch('host.' + method, {
      id: state.current, path: t.path, localPath: t.localPath, overwrite: overwrite,
    })
    const verb = t.kind === 'download' ? '已下载到 ' : '已上传到 '
    sftpSay('ok', verb + (out.path || t.path) + '（' + formatBytes(out.bytes) + '）')
    toast(t.kind === 'download' ? '下载完成' : '上传完成')
    if (t.kind === 'upload') sftpReload()
  }

  async function startTransfer(t) {
    try {
      await runTransfer(t, false)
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

  async function transferConfirmed(e) {
    state.confirmTransfer = false
    if (!e || e.index !== 1 || !pendingTransfer) return
    const t = pendingTransfer
    pendingTransfer = null
    try {
      await runTransfer(t, true)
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
    if (state.sftpMsgKind === 'ok') return theme().successText || '#1f7a4d'
    if (state.sftpMsgKind === 'error') return theme().errorText || '#c62f3b'
    return theme().tertiary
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

  async function closeSession(id) {
    if (!id) return
    try {
      await host.dispatch("host.pty.close", { id: id })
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

  async function clearOutput() {
    const id = state.current
    if (id === 0) return
    try {
      await host.dispatch("host.pty.clear", { id: id })
      if (terms[id]) terms[id].clearAll()
      refreshLines()
    } catch (e) {
      state.error = errorText(e)
    }
  }

  // —— 输入 ——

  async function writeRaw(text) {
    const cur = currentInfo()
    if (cur.id === 0) return false
    if (!cur.running) {
      state.error = '当前终端没有运行，点击「···」里的「重启终端」后再输入。'
      return false
    }
    try {
      await host.dispatch("host.pty.write", { id: cur.id, text: text })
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

  onEvent("plugin.pty-console.terminal", onTerminal)
  onEvent("plugin.pty-console.window.resize", function (ev) {
    if (!ev) return
    const w = Number(ev.width) || 0
    const h = Number(ev.height) || 0
    if (w <= 0 || h <= 0) return
    state.winW = w
    state.winH = h
    applySize(false)
  })
  // 新窗口打开时组件实例可能沿用上次的，每次重新显示都重读会话表。
  onEvent("plugin.pty-console.open", function () {
    ensureStarted()
  })
  ensureStarted()
  return (
    <Column style={{ width: "fill", height: "fill", gap: 8, padding: "12,16" }}>
      <Row style={{ gap: 10, alignItems: "center" }}>
        <Row style={{ width: 28, height: 28, borderRadius: 6, alignItems: "center", justifyContent: "center", background: theme().fillSelected }}><Icon name="terminal" style={{ fontSize: 15, color: theme().accentInk }} /></Row>
        <Text style={{ fontSize: 15, fontWeight: 600, color: theme().fg }}>PTY 控制台</Text>
        <Row style={{ width: 8, height: 8, borderRadius: 4, background: statusDot(currentInfo()) }} />
        <Text style={{ fontSize: 12, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().tertiary }}>{headerStatus()}</Text>
        <PrimaryButton onClick={() => { newSession('') }}>+ 新建会话</PrimaryButton>
        <Button onClick={toggleSSH}>{state.sshOpen ? '取消 SSH' : 'SSH 连接'}</Button>
        <Popover open={state.menuOpen} placement="bottom" onChange={onMenuChange}>
          <Button>…</Button>
          <Column style={{ width: 210, padding: 6, gap: 2, borderRadius: 6, borderWidth: 1, borderColor: theme().border, background: theme().elevated }}>
            <Row onClick={menuNewCwd} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().fg }}>在指定目录新建…</Text></Row>
            <Row onClick={menuRename} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().fg }}>重命名当前会话…</Text></Row>
            <Row onClick={menuSearch} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().fg }}>搜索输出</Text></Row>
            <Row onClick={menuCopy} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().fg }}>复制全部输出</Text></Row>
            <Show when={currentKind() === 'ssh'}>
              <Row onClick={menuFiles} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().fg }}>SFTP 文件</Text></Row>
            </Show>
            <Divider />
            <Row onClick={menuClear} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().fg }}>清空显示</Text></Row>
            <Row onClick={menuRestart} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().fg }}>重启终端</Text></Row>
            <Row onClick={menuClose} style={{ padding: "6,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 13, color: theme().errorText }}>关闭终端</Text></Row>
          </Column>
        </Popover>
      </Row>
      <Show when={state.sshOpen}>
        <Column style={{ gap: 6, padding: "10,12", borderRadius: 6, borderWidth: 1, borderColor: theme().border, background: theme().panel }}>
        <Row style={{ gap: 6, alignItems: "center" }}>
          <TextInput placeholder="SSH 主机，如 192.168.1.10" value={state.sshHost} onChange={(v) => { state.sshHost = v }} style={{ flexGrow: 1 }} />
          <TextInput placeholder="端口 22" value={state.sshPort} onChange={(v) => { state.sshPort = v }} style={{ width: 84 }} />
        </Row>
        <Row style={{ gap: 6, alignItems: "center" }}>
          <TextInput placeholder="用户名" value={state.sshUser} onChange={(v) => { state.sshUser = v }} style={{ flexGrow: 1 }} />
          <TextInput password placeholder="密码（不保存）" value={state.sshPass} onChange={(v) => { state.sshPass = v }} style={{ flexGrow: 1 }} />
          <PrimaryButton onClick={connectSSH}>连接 SSH</PrimaryButton>
        </Row>
      </Column>
      </Show>
      <Show when={state.newCwdOpen}>
        <Row style={{ gap: 6, alignItems: "center" }}>
        <Text style={{ fontSize: 12, color: theme().tertiary }}>本地目录</Text>
        <TextInput placeholder="绝对路径，如 D:\work\ada_work" value={state.newCwd} onChange={(v) => { state.newCwd = v }} onSubmit={openNewCwd} style={{ flexGrow: 1 }} />
        <PrimaryButton onClick={openNewCwd}>新建会话</PrimaryButton>
        <Button onClick={cancelNewCwd}>取消</Button>
      </Row>
      </Show>
      <Show when={state.renameOpen}>
        <Row style={{ gap: 6, alignItems: "center" }}>
        <Text style={{ fontSize: 12, color: theme().tertiary }}>会话名</Text>
        <TextInput placeholder="留空恢复目录名" value={state.renameDraft} onChange={(v) => { state.renameDraft = v }} onSubmit={saveRename} style={{ flexGrow: 1 }} />
        <PrimaryButton onClick={saveRename}>保存名称</PrimaryButton>
        <Button onClick={cancelRename}>取消</Button>
      </Row>
      </Show>
      <Row style={{ gap: 4, alignItems: "center" }}>
        <For each={state.sessions} key={(s) => s.id}>
          {(s) => (
            <Row role="tab" focusable label={sessionLabel(s)} selected={s.id === state.current} onClick={() => { select(s.id) }} style={{ gap: 6, alignItems: "center", padding: "5,8", borderRadius: 6, cursor: "pointer", background: s.id === state.current ? theme().fillSelected : theme().panel, hover: { background: s.id === state.current ? theme().fillSelected : theme().fillHover } }}>
          <Row style={{ width: 7, height: 7, borderRadius: 4, background: statusDot(s) }} />
          <Text style={{ fontSize: 13, singleLine: true, maxWidth: 170, fontWeight: s.id === state.current ? 600 : 400, color: s.running ? theme().fg : theme().tertiary }}>{tabTitle(s)}</Text>
          <Show when={state.unread[s.id] && s.id !== state.current}>
            <Row style={{ width: 7, height: 7, borderRadius: 4, background: theme().accentInk }} />
          </Show>
          <Row role="button" focusable label={'关闭会话 ' + tabTitle(s)} onClick={() => { closeTab(s) }} style={{ padding: "0,2", borderRadius: 4, cursor: "pointer", hover: { background: theme().fillHover } }}><Icon name="x" style={{ fontSize: 12, color: theme().tertiary }} /></Row>
        </Row>
          )}
        </For>
        <Row role="button" focusable label="新建会话" onClick={() => { newSession('') }} style={{ padding: "5,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Icon name="plus" style={{ fontSize: 14, color: theme().tertiary }} /></Row>
        <Spacer />
        <Show when={state.winW >= 900}>
          <Text style={{ fontSize: 11, color: theme().tertiary }}>未读输出以圆点提示 · 重命名在 ··· 菜单</Text>
        </Show>
      </Row>
      <Show when={state.searchOpen}>
        <Row style={{ gap: 6, alignItems: "center" }}>
        <Icon name="search" style={{ fontSize: 14, color: theme().tertiary }} />
        <TextInput placeholder="搜索输出（只显示命中行并高亮）" value={state.searchQuery} onChange={(v) => { state.searchQuery = v }} style={{ flexGrow: 1 }} />
        <Text style={{ fontSize: 12, color: theme().tertiary }}>
          {searchCount()}
           行命中
        </Text>
        <Button onClick={closeSearch}>关闭搜索</Button>
      </Row>
      </Show>
      <Show when={state.error !== ''}>
        <Text style={{ fontSize: 12, color: theme().errorText }}>{state.error}</Text>
      </Show>
      <Row style={{ flexGrow: 1, flexBasis: 0, minHeight: 0, gap: 10, alignItems: "stretch" }}>
        <Column style={{ flexGrow: 1, flexBasis: 0, minWidth: 0, borderRadius: 6, padding: "8,12", background: VT_DEFAULT_BG }}>
          <ScrollView scrollKey={outputScrollKey()} followEnd style={{ flexGrow: 1, minHeight: 0 }}>
            <Column style={{ gap: 0 }}>
              <Show when={outputHint() !== ''}>
                <Text style={{ fontSize: 12, color: "#9b9ba2" }}>{outputHint()}</Text>
              </Show>
              <For each={lines()} key={(line) => line.key}>
                {(line) => (
                  <Row style={{ height: 18, alignItems: "center", gap: 0 }}>
                <For each={line.runs} key={(run) => ri}>
                  {(run, ri) => (
                    <Row style={{ height: 18, alignItems: "center", minWidth: run.text === ' ' ? 8 : 0, background: run.bg }}><Text style={{ fontFamily: "monospace", fontSize: 13, singleLine: true, color: run.fg, fontWeight: (run.bold ? 700 : 400), italic: run.italic, underline: run.underline }}>{run.text}</Text></Row>
                  )}
                </For>
              </Row>
                )}
              </For>
            </Column>
          </ScrollView>
        </Column>
        <Show when={currentKind() === 'ssh' && state.sftpOpen}>
          <Column style={{ width: 300, minHeight: 0, gap: 6, padding: "10,12", borderRadius: 6, borderWidth: 1, borderColor: theme().border, background: theme().panel }}>
          <Row style={{ gap: 6, alignItems: "center" }}>
            <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>SFTP 文件</Text>
            <Spacer />
            <Button onClick={toggleFiles}>关闭</Button>
          </Row>
          <Row style={{ gap: 6, alignItems: "center" }}>
            <Button onClick={sftpParent}>上级</Button>
            <TextInput placeholder="远程目录路径" value={state.sftpPath} onChange={(v) => { state.sftpPath = v }} onSubmit={sftpReload} style={{ flexGrow: 1 }} />
            <Button onClick={sftpReload}>加载</Button>
          </Row>
          <Show when={state.sftpMsg !== ''}>
            <Text style={{ fontSize: 11, color: sftpMsgColor() }}>{state.sftpMsg}</Text>
          </Show>
          <ScrollView style={{ maxHeight: 180, minHeight: 0 }}>
            <Column style={{ gap: 2 }}>
              <Show when={state.sftpLoaded && state.sftpEntries.length === 0}>
                <Text style={{ fontSize: 12, color: theme().tertiary, padding: 4 }}>此目录没有文件。</Text>
              </Show>
              <For each={state.sftpEntries} key={(e) => e.name}>
                {(e) => (
                  <Row role="button" focusable label={sftpEntryLabel(e)} onClick={() => { sftpClick(e) }} style={{ gap: 6, alignItems: "center", padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}>
                <Icon name={e.isDir ? 'folder' : 'file'} style={{ fontSize: 13, color: e.isDir ? theme().accentInk : theme().tertiary }} />
                <Text style={{ fontSize: 12, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().fg }}>{e.name}</Text>
                <Show when={!e.isDir}>
                  <Text style={{ fontSize: 11, color: theme().tertiary }}>{formatBytes(e.size)}</Text>
                </Show>
              </Row>
                )}
              </For>
            </Column>
          </ScrollView>
          <Divider />
          <Row style={{ gap: 6, alignItems: "center" }}>
            <Text style={{ fontSize: 12, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().fg }}>{state.sftpFile === '' ? '点选文件后在此编辑' : state.sftpFile}</Text>
            <Show when={sftpDirty()}>
              <Row style={{ width: 7, height: 7, borderRadius: 4, background: theme().accentInk }} />
            </Show>
            <Show when={sftpDirty()}>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>未保存</Text>
            </Show>
          </Row>
          <ScrollView style={{ flexGrow: 1, minHeight: 0 }}>
            <Column style={{ gap: 4 }}>
              <For each={state.sftpLines} key={(line) => line.n}>
                {(line) => (
                  <Row style={{ gap: 6, alignItems: "center" }}>
                <Text style={{ fontSize: 11, width: 28, color: theme().tertiary }}>{line.n}</Text>
                <TextInput placeholder=" " value={line.text} onChange={(v) => { line.text = v }} style={{ flexGrow: 1 }} />
                <Row role="button" focusable label={'删除第 ' + line.n + ' 行'} onClick={() => { sftpRemoveLine(line) }} style={{ padding: "2,4", borderRadius: 4, cursor: "pointer", hover: { background: theme().fillHover } }}><Icon name="x" style={{ fontSize: 12, color: theme().tertiary }} /></Row>
              </Row>
                )}
              </For>
            </Column>
          </ScrollView>
          <Row style={{ gap: 6, alignItems: "center" }}>
            <Button onClick={sftpAddLine}>加一行</Button>
            <Show when={sftpDirty()}>
              <Button onClick={sftpRestore}>还原</Button>
            </Show>
            <Spacer />
            <Show when={state.sftpFile !== ''}>
              <PrimaryButton onClick={askSave}>保存</PrimaryButton>
            </Show>
          </Row>
          <Divider />
          <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>上传 / 下载</Text>
          <TextInput placeholder="本机路径，如 D:\downloads\file.txt" value={state.sftpLocalPath} onChange={(v) => { state.sftpLocalPath = v }} />
          <TextInput placeholder="上传后的远程文件名（留空用本机文件名）" value={state.sftpUploadName} onChange={(v) => { state.sftpUploadName = v }} />
          <Row style={{ gap: 6, alignItems: "center" }}>
            <Button onClick={sftpDownload}>下载选中文件</Button>
            <Button onClick={sftpUpload}>上传到当前目录</Button>
          </Row>
        </Column>
        </Show>
      </Row>
      <Row style={{ gap: 8, alignItems: "center" }}>
        <Text style={{ fontSize: 14, fontWeight: 600, color: theme().accentInk }}>›</Text>
        <TextInput placeholder="输入命令，Tab 补全 · ↑↓ 历史 · 粘贴多行先确认" value={state.draft} onChange={(v) => { state.draft = v }} onSubmit={send} style={{ flexGrow: 1 }} />
        <PrimaryButton onClick={send}>发送</PrimaryButton>
      </Row>
      <Row style={{ gap: 4, alignItems: "center" }}>
        <Row role="button" focusable label="Tab 补全" onClick={chipTab} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Tab 补全</Text></Row>
        <Row role="button" focusable label="↑ 历史" onClick={chipUp} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>↑ 历史</Text></Row>
        <Row role="button" focusable label="↓" onClick={chipDown} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>↓</Text></Row>
        <Text style={{ fontSize: 12, color: theme().tertiary }}>|</Text>
        <Row role="button" focusable label="Ctrl+C" onClick={ctrlC} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Ctrl+C</Text></Row>
        <Row role="button" focusable label="Ctrl+A" onClick={ctrlA} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Ctrl+A</Text></Row>
        <Row role="button" focusable label="Ctrl+E" onClick={ctrlE} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Ctrl+E</Text></Row>
        <Row role="button" focusable label="Ctrl+U" onClick={ctrlU} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Ctrl+U</Text></Row>
        <Row role="button" focusable label="Ctrl+K" onClick={ctrlK} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Ctrl+K</Text></Row>
        <Row role="button" focusable label="Ctrl+L" onClick={ctrlL} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Ctrl+L</Text></Row>
        <Row role="button" focusable label="Ctrl+D" onClick={ctrlD} style={{ padding: "4,8", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().panel, hover: { background: theme().fillHover } }}><Text style={{ fontSize: 12, color: theme().fg }}>Ctrl+D</Text></Row>
      </Row>
      <Row style={{ gap: 8, alignItems: "center" }}>
        <Text style={{ fontSize: 11, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().tertiary }}>{statusBarLeft()}</Text>
        <Show when={state.winW >= 900}>
          <Text style={{ fontSize: 11, color: theme().tertiary }}>搜索/复制/清空/重启/关闭收进 ··· 菜单</Text>
        </Show>
      </Row>
      <AlertDialog title={closeDialogTitle()} message="将结束该会话中正在运行的程序。关闭后进程和未保存的输出都不可恢复。" buttons="取消,关闭终端" open={state.confirmClose} onChange={(v) => { state.confirmClose = v }} onAction={closeConfirmed} />
      <AlertDialog title="重启终端" message="将结束当前会话并新建同目录终端，当前运行的程序会被中断。" buttons="取消,重启" open={state.confirmRestart} onChange={(v) => { state.confirmRestart = v }} onAction={restartConfirmed} />
      <AlertDialog title="保存 SFTP 文件" message={'将覆盖远程文件 ' + state.sftpFile + '，远程原内容不可恢复。'} buttons="取消,覆盖保存" open={state.confirmSave} onChange={(v) => { state.confirmSave = v }} onAction={saveConfirmed} />
      <AlertDialog title="放弃未保存修改" message="当前文件有未保存修改，打开其它文件将丢弃这些修改。" buttons="取消,放弃修改" open={state.confirmDiscard} onChange={(v) => { state.confirmDiscard = v }} onAction={discardConfirmed} />
      <AlertDialog title="目标已存在" message="目标位置已有同名文件，继续将覆盖它且不可恢复。" buttons="取消,覆盖" open={state.confirmTransfer} onChange={(v) => { state.confirmTransfer = v }} onAction={transferConfirmed} />
      <AlertDialog title="发送多行内容" message={'将向终端发送 ' + pasteLineCount() + ' 行内容，shell 可能逐行执行。确认发送？'} buttons="取消,发送" open={state.confirmPaste} onChange={(v) => { state.confirmPaste = v }} onAction={pasteConfirmed} />
    </Column>
  )
}

