import { AlertDialog, Button, Checkbox, Column, Divider, For, Icon, Image, NumberInput, Popover, PrimaryButton, Row, ScrollView, Segmented, Show, Spacer, Tabs, Text, TextInput, onUnmount, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function ComputerUse(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    history: [], scripts: [], scriptInput: '', scriptError: '', scriptOpen: false, scriptBusy: false,
    message: '', listsError: '', loaded: false,
    mode: '', backend: '', isolated: false, created: false, desktopName: '',
    activeHwnd: 0, pointer: null, apps: [], windows: [], statusError: '',
    preview: '', previewError: '', previewSize: '', autoRefresh: true, polling: false,
    historyQuery: '', onlyFailed: false, expandedKey: '',
    takeover: false, menuOpen: false, layout: '右栏', bottomTab: '操作记录', previewTier: '清晰',
    launchOpen: false, launchPath: '', launchBusy: false,
    confirmOpen: false, confirmKind: '', confirmTitle: '', confirmMessage: '', confirmPid: 0, confirmHwnd: 0, confirmVerb: '确定',
    // 批2:statusLoaded 前不显假空态、主控件不可点;busyAction 防重复
    // (接管/控制垫/窗口与应用动作);错误贴触发区(launch/pad/list/script),
    // 成功统一 toast;关窗与跑脚本先内联武装确认。
    statusLoaded: false, refreshing: false, busyAction: '',
    launchError: '', padError: '', listError: '',
    confirmCloseHwnd: 0, confirmScript: false, scriptSummary: '',
    padStep: '50', padX: 0, padY: 0, padText: '', dragging: false,
  })

  let alive = false
  let session = 0
  let timer = null
  let busy = false
  let monitors = []
  let lastListsAt = 0

  function errorText(e) {
    if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
    return String(e)
  }
  // 预览档位与菜单文案同口径:清晰 5fps·2560 PNG / 均衡 2fps·1600 PNG /
  // 流畅 1fps·1024 JPEG;interval 是两次抓取开始时间的节拍(ms)。
  const TIERS = {
    '清晰': { fps: '5fps', maxEdge: 2560, format: 'png', interval: 200 },
    '均衡': { fps: '2fps', maxEdge: 1600, format: 'png', interval: 500 },
    '流畅': { fps: '1fps', maxEdge: 1024, format: 'jpeg', interval: 1000 },
  }
  // 脚本可用端点与后端 Methods() 同口径(去掉 computer. 前缀);
  // script.run 不能递归、takeover.set/clipboard.set 只供操作界面,
  // 后端 scriptRun 亦拒绝这三者,本地校验先拦下给可操作错误。
  const SCRIPT_METHODS = [
    'displays', 'screenshot', 'preview',
    'mouse.move', 'mouse.click', 'mouse.scroll', 'mouse.down', 'mouse.up',
    'keyboard.type', 'keyboard.key', 'uia.list',
    'window.list', 'window.click', 'window.type', 'window.focus', 'window.close',
    'script.list', 'history.list', 'history.clear',
    'desktop.status', 'desktop.reset', 'app.launch', 'app.stop',
  ]
  function tier() { return TIERS[state.previewTier] || TIERS['清晰'] }

  async function reloadLists() {
    try {
      const h = await host.dispatch("host.computer.history.list", { limit: 100 }) || []
      const s = await host.dispatch("host.computer.script.list", {}) || []
      state.history = Array.isArray(h) ? h : []
      state.scripts = Array.isArray(s) ? s : []
      state.loaded = true
      state.listsError = ''
    } catch (e) {
      state.listsError = errorText(e)
      state.loaded = true
    }
    lastListsAt = Date.now()
  }

  function clearDesktopState() {
    state.mode = ''; state.backend = ''; state.isolated = false; state.created = false
    state.desktopName = ''; state.activeHwnd = 0; state.pointer = null
    state.apps = []; state.windows = []; state.preview = ''; state.previewError = ''; state.previewSize = ''
  }

  // 预览聚焦当前活动窗口（连同少量边距，限制在所在显示器内），避免整屏缩到
  // 面板宽度后应用窗口太小看不清；多显示器时按窗口与哪块屏重叠最多来选。
  function previewRegionForActiveWindow() {
    let win = null
    for (let i = 0; i < state.windows.length; i++) {
      if (state.windows[i].hwnd === state.activeHwnd) { win = state.windows[i]; break }
    }
    if (!win && state.windows.length > 0) win = state.windows[0]
    if (!win || monitors.length === 0) return null
    const wx = Number(win.x) || 0, wy = Number(win.y) || 0
    const ww = Number(win.width) || 0, wh = Number(win.height) || 0
    if (ww <= 0 || wh <= 0) return null
    let best = null, bestArea = 0
    for (let i = 0; i < monitors.length; i++) {
      const m = monitors[i]
      const mx = Number(m.x) || 0, my = Number(m.y) || 0
      const mw = Number(m.width) || 0, mh = Number(m.height) || 0
      const area = Math.max(0, Math.min(wx + ww, mx + mw) - Math.max(wx, mx)) *
        Math.max(0, Math.min(wy + wh, my + mh) - Math.max(wy, my))
      if (area > bestArea) { best = m; bestArea = area }
    }
    if (!best || bestArea <= 0) return null
    const mx = Number(best.x) || 0, my = Number(best.y) || 0, pad = 24
    const left = Math.max(mx, wx - pad), top = Math.max(my, wy - pad)
    const right = Math.min(mx + (Number(best.width) || 0), wx + ww + pad)
    const bottom = Math.min(my + (Number(best.height) || 0), wy + wh + pad)
    const rw = Math.round(right - left), rh = Math.round(bottom - top)
    if (rw <= 0 || rh <= 0) return null
    return { monitor: Number(best.index) || 0, region: { x: Math.round(left - mx), y: Math.round(top - my), width: rw, height: rh } }
  }

  async function refreshPreview(my) {
    let st = null
    try {
      st = await host.dispatch("host.computer.desktop.status", {})
    } catch (e) {
      if (my !== session || !alive) return
      clearDesktopState()
      state.statusError = errorText(e)
      state.statusLoaded = true
      return
    }
    if (my !== session || !alive) return
    if (!st || typeof st !== 'object') {
      clearDesktopState()
      state.statusError = '后端没有返回桌面状态'
      state.statusLoaded = true
      return
    }
    state.statusLoaded = true
    state.statusError = ''
    state.mode = String(st.mode || '')
    state.backend = String(st.backend || '')
    state.isolated = !!st.isolated
    state.created = !!st.created
    state.desktopName = String(st.desktopName || '')
    state.activeHwnd = Number(st.activeHwnd) || 0
    state.pointer = st.pointer || null
    state.apps = Array.isArray(st.apps) ? st.apps : []
    state.windows = Array.isArray(st.windows) ? st.windows : []
    state.takeover = !!st.takeover

    // 只自动预览 virtual 私有桌面；交互模式不偷偷截取用户真实屏幕。
    if (state.mode !== 'virtual' || !state.created || state.windows.length === 0) {
      state.preview = ''; state.previewError = ''; state.previewSize = ''
      return
    }
    try {
      if (monitors.length === 0) {
        const ds = await host.dispatch("host.computer.displays", {})
        if (my !== session || !alive) return
        if (Array.isArray(ds)) monitors = ds
      }
      const t = tier()
      const req = { monitor: 'active', maxEdge: t.maxEdge, format: t.format }
      const focus = previewRegionForActiveWindow()
      if (focus) { req.monitor = focus.monitor; req.region = focus.region }
      const shot = await host.dispatch("host.computer.preview", req)
      if (my !== session || !alive) return
      if (!shot || !shot.imageBase64) {
        state.preview = ''; state.previewError = '预览响应不含图片'; state.previewSize = ''
        return
      }
      state.preview = 'data:' + String(shot.mimeType || 'image/png') + ';base64,' + String(shot.imageBase64)
      state.previewError = ''
      state.previewSize = String(shot.sourceWidth || 0) + '×' + String(shot.sourceHeight || 0)
    } catch (e) {
      if (my !== session || !alive) return
      state.preview = ''; state.previewError = errorText(e); state.previewSize = ''
    }
  }

  async function refreshCycle(my) {
    if (my !== session || !alive || busy) return
    const startedAt = Date.now()
    busy = true
    try {
      if (startedAt - lastListsAt >= 1000) reloadLists()
      await refreshPreview(my)
    } finally {
      const elapsed = Date.now() - startedAt
      if (my === session) busy = false
      if (my === session && alive && state.autoRefresh) {
        if (timer !== null) clearTimeout(timer)
        // 按两次抓取开始时间的档位节拍补足剩余时间；机器较慢时完成即下一帧。
        timer = setTimeout(function () { refreshCycle(my) }, Math.max(0, tier().interval - elapsed))
      }
    }
  }

  function stopPolling() {
    session++
    alive = false
    state.polling = false
    busy = false
    if (timer !== null) { clearTimeout(timer); timer = null }
  }

  function startPolling() {
    if (timer !== null) { clearTimeout(timer); timer = null }
    session++
    alive = true
    busy = false
    state.polling = true
    state.preview = ''
    state.previewSize = ''
    refreshCycle(session)
  }

  function kickRefresh() {
    reloadLists()
    if (alive && !busy) refreshCycle(session)
  }

  async function manualRefresh() {
    if (state.refreshing) return
    state.refreshing = true
    state.message = ''
    if (timer !== null) { clearTimeout(timer); timer = null }
    reloadLists()
    if (alive && !busy) await refreshCycle(session)
    state.refreshing = false
    if (state.statusError === '' && state.listsError === '') toast('computer_use 状态已刷新')
  }

  function toggleAuto() {
    state.autoRefresh = !state.autoRefresh
    if (timer !== null) { clearTimeout(timer); timer = null }
    if (state.autoRefresh && alive && !busy) refreshCycle(session)
  }

  function onMenuChange(e) { state.menuOpen = !!(e && e.open) }

  // 手动调用统一带 manual:true：接管期间只有这类调用能通过后端接管锁，
  // 操作记录里也会标「手动」，和机器人操作区分。
  function callManual(method, params) {
    const p = params || {}
    p.manual = true
    return host.dispatch('host.computer.' + method, p)
  }

  // guardKey 非空时同类动作在途禁用重入(接管连点进-出竞态、控制垫
  // 连点重复点击/按键都靠它);errorField 决定错误贴哪个触发区。
  async function manualAction(method, params, okText, guardKey, errorField) {
    if (guardKey && state.busyAction !== '') return null
    if (guardKey) state.busyAction = guardKey
    if (errorField) state[errorField] = ''
    else state.message = ''
    try {
      const out = await callManual(method, params)
      if (okText) toast(okText)
      kickRefresh()
      return out
    } catch (e) {
      if (errorField) state[errorField] = errorText(e)
      else state.message = errorText(e)
      kickRefresh()
      return null
    } finally {
      if (guardKey && state.busyAction === guardKey) state.busyAction = ''
    }
  }

  // ---- 应用与窗口 ----
  function baseName(path) {
    const s = String(path || '')
    const i = Math.max(s.lastIndexOf('\\'), s.lastIndexOf('/'))
    return i >= 0 ? s.slice(i + 1) : s
  }
  function windowTitle(w) { return w.title || w.class || '未命名窗口' }
  function appName(a) { return a.title || baseName(a.path) || ('PID ' + String(a.pid || 0)) }
  function isActiveWindow(w) { return w.hwnd === state.activeHwnd }

  function focusWindow(w) { manualAction('window.focus', { hwnd: w.hwnd }, '', 'window', 'listError') }
  // 关闭窗口与停止应用后果相近:先内联武装,确认行就在该窗口行下。
  let closeTimer = null
  function askCloseWindow(w) {
    state.confirmCloseHwnd = w.hwnd
    if (closeTimer !== null) clearTimeout(closeTimer)
    closeTimer = setTimeout(function () { state.confirmCloseHwnd = 0 }, 15000)
  }
  function disarmCloseWindow() {
    state.confirmCloseHwnd = 0
    if (closeTimer !== null) { clearTimeout(closeTimer); closeTimer = null }
  }
  function closeWindow(w) {
    disarmCloseWindow()
    manualAction('window.close', { hwnd: w.hwnd }, '已发送关闭', 'window', 'listError')
  }
  function toggleLaunch() { state.launchOpen = !state.launchOpen }

  async function launchApp() {
    const path = String(state.launchPath || '').trim()
    if (path === '') { state.launchError = '请输入应用名或路径，如 notepad.exe'; return }
    if (state.launchBusy || !state.statusLoaded) return
    state.launchBusy = true
    state.launchError = ''
    try {
      const out = await host.dispatch("host.computer.app.launch",
        { path: path, args: [], waitMs: 4000, maximize: false, manual: true })
      if (out && out.windowReady) toast('已启动 ' + (out.title || path))
      else toast('进程已启动，窗口尚未出现')
      state.launchPath = ''
      state.launchOpen = false
    } catch (e) {
      state.launchError = errorText(e)
    } finally {
      state.launchBusy = false
      kickRefresh()
    }
  }

  // ---- 确认弹窗（清空/重置/停止共用一个，深度恒为 1）----
  function askConfirm(kind, title, message, pid) {
    state.menuOpen = false
    state.confirmVerb = kind === 'clear' ? '清空记录' : kind === 'reset' ? '重置桌面' : '停止应用'
    state.confirmKind = kind
    state.confirmTitle = title
    state.confirmMessage = message
    state.confirmPid = pid || 0
    state.confirmOpen = true
  }
  function askClear() { askConfirm('clear', '清空操作记录', '将清空全部操作记录（最近 300 条），无法恢复。', 0) }
  function askReset() { askConfirm('reset', '重置私有桌面', '将终止私有桌面中的全部应用并清空会话状态；不影响你真实桌面上的程序。', 0) }
  function askStopApp(a) {
    askConfirm('stop', '停止应用', '将强制终止「' + appName(a) + '」（PID ' + String(a.pid || 0) + '），未保存的内容会丢失。', a.pid)
  }
  function confirmAction(e) {
    if (!e || e.index !== 1) return
    state.confirmOpen = false
    if (state.confirmKind === 'clear') manualAction('history.clear', {}, '已清空记录', 'confirm', 'listError')
    else if (state.confirmKind === 'reset') manualAction('desktop.reset', {}, '私有桌面已重置', 'confirm', 'listError')
    else if (state.confirmKind === 'stop') manualAction('app.stop', { pid: state.confirmPid }, '已停止应用', 'confirm', 'listError')
  }

  // ---- 手动接管与指针控制垫 ----
  // 插件 UI 框架只有 click/input/change/submit 事件，没有指针坐标、拖拽、
  // 滚轮手势与逐键键盘事件，预览画面无法直接点按。接管后用控制垫定位
  // 虚拟指针（坐标即私有桌面物理像素）再点击/拖拽/滚动，文本整段发送、
  // 常用键用按钮；组合键虚拟后端本身也不支持，均在界面明示。
  async function toggleTakeover() {
    const next = !state.takeover
    const out = await manualAction('takeover.set', { on: next }, next ? '已手动接管，机器人写操作将被拒绝' : '已退出接管', 'takeover', 'padError')
    if (out) {
      state.takeover = next
      state.dragging = false
      if (next) {
        if (state.pointer) { state.padX = state.pointer.x; state.padY = state.pointer.y }
        else {
          const w = activeWindow()
          if (w) { state.padX = Math.round(w.x + w.width / 2); state.padY = Math.round(w.y + w.height / 2) }
        }
      }
    }
  }
  function activeWindow() {
    for (let i = 0; i < state.windows.length; i++) {
      if (state.windows[i].hwnd === state.activeHwnd) return state.windows[i]
    }
    return state.windows.length > 0 ? state.windows[0] : null
  }
  function padMoveTo(x, y) {
    state.padX = Math.round(x); state.padY = Math.round(y)
    manualAction('mouse.move', { x: state.padX, y: state.padY }, '', 'pad', 'padError')
  }
  function padNudge(dx, dy) {
    const step = Number(state.padStep) || 50
    padMoveTo(state.padX + dx * step, state.padY + dy * step)
  }
  function padGo() { padMoveTo(Number(state.padX) || 0, Number(state.padY) || 0) }
  function padClick(button, count) {
    manualAction('mouse.click', { x: state.padX, y: state.padY, button: button, count: count }, '', 'pad', 'padError')
  }
  async function padDown() {
    if (await manualAction('mouse.down', { x: state.padX, y: state.padY, button: 'left' }, '', 'pad', 'padError')) state.dragging = true
  }
  function padUp() {
    manualAction('mouse.up', { x: state.padX, y: state.padY, button: 'left' }, '', 'pad', 'padError')
    state.dragging = false
  }
  async function padScroll(delta) {
    // 滚轮作用于虚拟指针处，先把指针移到控制垫坐标再滚动。
    if (await manualAction('mouse.move', { x: state.padX, y: state.padY }, '', 'pad', 'padError')) {
      manualAction('mouse.scroll', { delta: delta }, '', 'pad', 'padError')
    }
  }
  async function padSendText() {
    const text = String(state.padText || '')
    if (text === '') return
    if (await manualAction('keyboard.type', { text: text }, '', 'pad', 'padError')) state.padText = ''
  }
  function pressKey(key) { manualAction('keyboard.key', { key: key }, '', 'pad', 'padError') }

  // ---- 操作记录人话化 ----
  function parseInput(h) {
    try { return JSON.parse(h.input || '{}') } catch (e) { return {} }
  }
  function keyName(key) {
    const names = { enter: 'Enter', tab: 'Tab', backspace: '退格', delete: 'Delete', esc: 'Esc',
      escape: 'Esc', space: '空格', up: '上', down: '下', left: '左', right: '右',
      home: 'Home', end: 'End', pageup: 'PageUp', pagedown: 'PageDown' }
    return names[String(key || '').toLowerCase()] || String(key || '')
  }
  function historyTitle(h) {
    const p = parseInput(h)
    switch (h.method) {
      case 'app.launch': return '启动 ' + (baseName(p.path) || '应用')
      case 'app.stop': return '停止应用（PID ' + String(p.pid || 0) + '）'
      case 'desktop.reset': return '重置私有桌面'
      case 'desktop.status': return '查看桌面状态'
      case 'takeover.set': return p.on ? '手动接管' : '退出接管'
      case 'clipboard.set': return '复制记录'
      case 'mouse.click': {
        const kind = p.count > 1 ? '双击' : (p.button === 'right' ? '右键点击' : p.button === 'middle' ? '中键点击' : '点击')
        return kind + (p.x !== undefined ? ' (' + p.x + ', ' + p.y + ')' : '')
      }
      case 'mouse.move': return '移动指针 (' + String(p.x) + ', ' + String(p.y) + ')'
      case 'mouse.down': return '按下鼠标 (' + String(p.x) + ', ' + String(p.y) + ')'
      case 'mouse.up': return '释放鼠标 (' + String(p.x) + ', ' + String(p.y) + ')'
      case 'mouse.scroll': return (Number(p.delta) < 0 ? '滚轮下' : '滚轮上')
      case 'keyboard.type': case 'window.type':
        return '输入文本「' + String(p.text || '') + '」'
      case 'keyboard.key': return '按键 ' + keyName(p.key)
      case 'window.focus': return '切换窗口'
      case 'window.close': return '关闭窗口'
      case 'window.click': return '窗口内点击 (' + String(p.x) + ', ' + String(p.y) + ')'
      case 'window.list': return '列出窗口'
      case 'screenshot': return '截图'
      case 'preview': return '预览'
      case 'displays': return '读取显示器'
      case 'uia.list': return '读取无障碍树'
      case 'script.run': return '运行脚本'
      case 'history.clear': return '清空记录'
      default: return h.method
    }
  }
  function durationText(ms) {
    const n = Number(ms) || 0
    if (n < 1000) return String(n) + 'ms'
    return (n / 1000).toFixed(1) + 's'
  }
  function historyMeta(h) {
    return (h.ok ? '成功' : '失败') + ' · ' + durationText(h.durationMs) + ' · ' + String(h.time || '')
  }
  function historyKey(h) { return String(h.time) + '|' + h.method + '|' + String(h.input || '') }
  function toggleExpand(h) {
    const k = historyKey(h)
    state.expandedKey = state.expandedKey === k ? '' : k
  }
  function isExpanded(h) { return state.expandedKey === historyKey(h) }
  function copyHistory(h) {
    const text = historyTitle(h) + '\n' + historyMeta(h) +
      (h.input ? '\n' + h.method + ' ' + h.input : '\n' + h.method) +
      (h.error ? '\n错误：' + h.error : '')
    manualAction('clipboard.set', { text: text }, '已复制到剪贴板', 'copy', 'listError')
  }
  function historyMatches(h) {
    if (state.onlyFailed && h.ok) return false
    const q = String(state.historyQuery || '').trim().toLowerCase()
    if (q === '') return true
    const hay = [historyTitle(h), h.method, h.input, h.error, h.time].join(' ').toLowerCase()
    return hay.indexOf(q) >= 0
  }
  function historyShownCount() {
    let n = 0
    for (let i = 0; i < state.history.length; i++) if (historyMatches(state.history[i])) n++
    return n
  }

  // ---- 脚本（高级）----
  function scriptText(s) {
    try { return JSON.stringify(s.steps || []) } catch (e) { return '' }
  }
  function fillScriptExample(kind) {
    state.scriptError = ''
    state.confirmScript = false
    state.scriptInput = kind === 'launch'
      ? '[{"method":"app.launch","params":{"path":"notepad.exe"}}]'
      : '[{"method":"desktop.status"},{"method":"screenshot","params":{"maxEdge":1200}}]'
  }
  // 运行前校验：JSON 形状、步数、方法名白名单都在本地先查一遍，
  // 错误直接提示，不把明显写错的脚本发给后端跑一半。
  function validateScript() {
    let parsed = null
    try {
      parsed = JSON.parse(state.scriptInput || '[]')
    } catch (e) {
      return { error: 'JSON 解析失败：' + errorText(e) }
    }
    const steps = Array.isArray(parsed) ? parsed : parsed.steps
    if (!Array.isArray(steps) || steps.length === 0) return { error: '请输入非空的脚本步骤 JSON 数组，如 [{"method":"desktop.status"}]' }
    if (steps.length > 100) return { error: '脚本最多 100 步，当前 ' + steps.length + ' 步' }
    for (let i = 0; i < steps.length; i++) {
      const s = steps[i]
      if (!s || typeof s.method !== 'string' || s.method === '') {
        return { error: '第 ' + (i + 1) + ' 步缺少 method（端点名，如 mouse.click）' }
      }
      if (s.method.indexOf('computer_') === 0 || s.method.indexOf('_') >= 0) {
        return { error: '第 ' + (i + 1) + ' 步 method「' + s.method + '」应写端点名（如 mouse.click），不要写工具名或下划线' }
      }
      if (SCRIPT_METHODS.indexOf(s.method) < 0) {
        return { error: '第 ' + (i + 1) + ' 步 method「' + s.method + '」不在可用端点清单里' }
      }
      if (s.params !== undefined && (typeof s.params !== 'object' || s.params === null || Array.isArray(s.params))) {
        return { error: '第 ' + (i + 1) + ' 步 params 必须是对象' }
      }
    }
    if (state.takeover) return { error: '手动接管中：脚本里的写操作会被拒绝，请先退出接管再运行脚本' }
    return { steps: steps.map(function (s) { return { method: s.method, params: s.params || {} } }) }
  }
  const SCRIPT_WRITE_METHODS = ['mouse.move', 'mouse.click', 'mouse.scroll', 'mouse.down', 'mouse.up',
    'keyboard.type', 'keyboard.key', 'window.click', 'window.type', 'window.focus', 'window.close',
    'history.clear', 'desktop.reset', 'app.launch', 'app.stop']
  // 脚本可含写操作:先校验并内联确认(步数+写操作清单),改输入即解除武装。
  function askRunScript() {
    if (state.scriptBusy || !state.statusLoaded) return
    const v = validateScript()
    if (v.error) { state.scriptError = v.error; state.confirmScript = false; return }
    const writes = []
    for (const step of v.steps) {
      if (SCRIPT_WRITE_METHODS.indexOf(step.method) >= 0 && writes.indexOf(step.method) < 0) writes.push(step.method)
    }
    state.scriptError = ''
    state.scriptSummary = '将执行 ' + v.steps.length + ' 步' +
      (writes.length > 0 ? '，含写操作: ' + writes.join('、') : '，无写操作') + '，确认运行？'
    state.confirmScript = true
  }
  async function runScript() {
    if (state.scriptBusy) return
    const v = validateScript()
    if (v.error) { state.scriptError = v.error; state.confirmScript = false; return }
    state.scriptError = ''
    state.confirmScript = false
    state.scriptBusy = true
    try {
      const out = await host.dispatch("host.computer.script.run", { name: 'window-script', steps: v.steps })
      if (out && out.ok) toast('脚本执行完成')
      else state.scriptError = '脚本失败：' + String((out && out.error) || '未知错误')
    } catch (e) {
      state.scriptError = errorText(e)
    } finally {
      state.scriptBusy = false
      kickRefresh()
    }
  }
  function toggleScript() { state.scriptOpen = !state.scriptOpen }

  // ---- 状态文案 ----
  function headerStatus() {
    if (state.statusError !== '') return '后端不可用'
    if (state.mode === 'interactive') return '交互桌面 · 不自动预览真实屏幕'
    if (state.mode !== 'virtual') return '正在连接私有桌面…'
    if (!state.created) return '私有桌面未启动 · 启动应用后创建'
    return '私有桌面运行中' + (state.isolated ? ' · 输入隔离' : '')
  }
  function previewPlaceholder() {
    if (!state.polling) return '预览已停止；重新打开独立窗口后继续刷新。'
    if (state.statusError !== '') return '无法读取 computer_use 状态：' + state.statusError
    if (state.mode === '') return '正在连接 computer_use 独立进程…'
    if (state.mode === 'interactive') return '当前是交互桌面模式。为避免截取你的真实屏幕，这里只自动预览私有虚拟桌面；操作记录仍然可用。'
    if (!state.created) return '私有虚拟桌面尚未启动应用。点上方「+ 启动应用」，或让机器人调用 computer_app_launch。'
    if (state.windows.length === 0) return '私有桌面暂无可见应用窗口；等待应用窗口出现，或再启动一个应用。'
    if (state.previewError !== '') return '预览暂不可用：' + state.previewError
    return '正在读取私有虚拟桌面画面…'
  }
  function footerText() {
    const parts = []
    if (state.mode === 'virtual') parts.push('私有桌面' + (state.previewSize ? ' · ' + state.previewSize : ''))
    else if (state.mode === 'interactive') parts.push('交互桌面')
    if (state.preview !== '') parts.push('预览 ' + tier().fps + (state.autoRefresh ? '' : '（已暂停）'))
    if (state.pointer) parts.push('指针 (' + state.pointer.x + ', ' + state.pointer.y + ')')
    return parts.join(' · ') || '等待后端状态'
  }
  function takeoverBarText() {
    if (state.statusError !== '') return '后端不可用，无法接管'
    if (state.mode === '') return '正在连接私有桌面…'
    if (state.mode === 'interactive') return '交互模式操作的是你的真实桌面，不提供接管；切到 virtual 私有桌面后可手动接管'
    if (state.takeover) return '手动接管中 · 机器人写操作已被拒绝，用下方控制垫操作私有桌面'
    return '机器人操作中 · 点「手动接管」后机器人写操作会被拒绝，你可用控制垫操作'
  }
  function noticeText() {
    if (state.message !== '') return state.message
    return state.listsError
  }

  function releaseTakeover() {
    // 关窗/卸载时释放接管锁，否则机器人会被一直挡在外面。
    if (!state.takeover) return
    state.takeover = false
    state.dragging = false
    callManual('takeover.set', { on: false }).catch(function () { /* 后端已不可用时无锁可放 */ })
  }
  function onWindowClose() {
    releaseTakeover()
    stopPolling()
    state.preview = ''
    state.previewSize = ''
    state.previewError = ''
  }

  onEvent("plugin.computer-use.open", startPolling)
  onEvent("plugin.computer-use.window.close", onWindowClose)
  onUnmount(function () { releaseTakeover(); stopPolling() })
  reloadLists()
  return (
    <Column class="w-full h-full gap-0">
      <Row class="gap-2 items-center pt-2.5 px-3.5 pb-2">
        <Icon name="monitor" class="text-[16px] text-accent-ink" />
        <Text class="text-[15px] font-semibold text-fg">computer_use</Text>
        <Row class={() => "w-[7px] h-[7px] rounded" + ((state.statusError !== '') ? " bg-error" : " bg-success")} />
        <Text class="text-[12px] truncate grow basis-0 min-w-0 text-tertiary">{headerStatus()}</Text>
        <Button onClick={toggleAuto}>{state.autoRefresh ? '暂停预览' : '继续预览'}</Button>
        <Button disabled={state.refreshing} onClick={manualRefresh}>{state.refreshing ? '刷新中…' : '刷新'}</Button>
        <Popover open={state.menuOpen} placement="bottom" onChange={onMenuChange}>
          <Button>…</Button>
          <Column class="w-[240px] gap-2 p-2.5">
            <Text class="text-[12px] font-semibold text-fg">布局</Text>
            <Segmented options="右栏,底部页签" value={state.layout} onChange={(v) => { state.layout = v }} />
            <Text class="text-[12px] text-tertiary">窄窗选「底部页签」，预览占满宽度（框架不提供窗口宽度，无法自动切换）</Text>
            <Text class="text-[12px] font-semibold text-fg">预览档位</Text>
            <Segmented options="清晰,均衡,流畅" value={state.previewTier} onChange={(v) => { state.previewTier = v }} />
            <Text class="text-[12px] text-tertiary">清晰 5fps·2560 PNG / 均衡 2fps·1600 PNG / 流畅 1fps·1024 JPEG</Text>
            <Divider class="text-divider" />
            <Button disabled={!state.statusLoaded || state.busyAction !== ''} onClick={askReset}>重置私有桌面</Button>
            <Button disabled={!state.loaded || state.busyAction !== ''} onClick={askClear}>清空操作记录</Button>
          </Column>
        </Popover>
      </Row>
      <Divider class="text-divider" />
      <Show when={state.layout === '右栏'}>
        <Row class="grow basis-0 min-h-0 gap-0 items-stretch">
        <Column class="grow basis-0 min-w-0 min-h-0 gap-2 pt-2.5 pr-3 pb-2 pl-3.5">
          <Row class="gap-1.5 items-center">
            <For each={state.windows} key={(w) => w.hwnd}>
              {(w) => (
                <Row role="button" focusable label={windowTitle(w)} selected={isActiveWindow(w)} onClick={() => { focusWindow(w) }} class={() => "cursor-pointer py-[3px] px-[9px] rounded-md border" + ((isActiveWindow(w)) ? " border-accent" : " border-border") + ((isActiveWindow(w)) ? " bg-fill-selected" : " bg-panel") + " hover:bg-fill-hover"}><Text class={() => "text-[12px] truncate max-w-[150px]" + ((isActiveWindow(w)) ? " text-accent-ink" : " text-fg")}>{windowTitle(w)}</Text></Row>
              )}
            </For>
            <Row role="button" focusable label="启动应用" onClick={toggleLaunch} class="cursor-pointer py-[3px] px-[9px] rounded-md border border-border bg-panel hover:bg-fill-hover"><Text class="text-[12px] text-tertiary">+ 启动应用</Text></Row>
            <Spacer />
            <Show when={state.takeover}>
              <Text class="text-[12px] font-semibold text-warning-text">接管中</Text>
            </Show>
          </Row>
          <Show when={state.launchOpen}>
            <Row class="gap-1.5 items-center">
            <TextInput disabled={state.launchBusy} label="应用名或路径" placeholder="应用名或路径，如 notepad.exe" value={state.launchPath} onChange={(v) => { state.launchPath = v }} onSubmit={launchApp} class="grow" />
            <PrimaryButton disabled={!state.statusLoaded || state.launchBusy} onClick={launchApp}>{state.launchBusy ? '启动中…' : '启动'}</PrimaryButton>
          </Row>
          </Show>
          <Show when={state.launchError !== ''}>
            <Text class="text-[12px] text-error-text">{state.launchError}</Text>
          </Show>
          <Column class="grow basis-0 min-h-0 rounded-md border overflow-clip p-0 border-border bg-bg">
            <Show when={state.preview !== ''}>
              <Image src={state.preview} fit="contain" label="私有虚拟桌面实时预览" class="w-[100%] h-[100%]" />
            </Show>
            <Show when={state.preview === ''}>
              <Column class="w-full h-full grow items-center justify-center gap-2 p-7">
              <Icon name="eye" class="text-[24px] text-tertiary" />
              <Text class="text-[13px] text-center leading-[1.5] text-muted">{previewPlaceholder()}</Text>
              <Text class="text-[12px] text-center text-tertiary">画面来自私有桌面内应用窗口的合成，不会切走或截取你的真实屏幕。</Text>
            </Column>
            </Show>
          </Column>
          <Row class="gap-2 items-center py-1.5 px-2.5 rounded-md bg-solid">
            <Row class={() => "w-[7px] h-[7px] rounded" + ((state.takeover) ? " bg-success" : " bg-warning")} />
            <Text class="text-[12px] truncate grow basis-0 min-w-0 text-solid-text">{takeoverBarText()}</Text>
            <Show when={state.mode === 'virtual'}>
              <Button disabled={!state.statusLoaded || state.busyAction !== ''} onClick={toggleTakeover}>{state.busyAction === 'takeover' ? '切换中…' : (state.takeover ? '退出接管' : '手动接管')}</Button>
            </Show>
          </Row>
          <Show when={state.padError !== ''}>
            <Text class="text-[12px] text-error-text">{state.padError}</Text>
          </Show>
          <Show when={state.takeover}>
            <Column class="gap-1.5 py-2 px-2.5 rounded-md border border-border bg-panel">
            <Row class="gap-1.5 items-center">
              <Text class="text-[12px] font-semibold text-fg">
                指针 (
                {state.padX}
                , 
                {state.padY}
                )
              </Text>
              <Text class="text-[12px] text-tertiary">步长</Text>
              <Segmented options="1,10,50,200" value={state.padStep} onChange={(v) => { state.padStep = v }} />
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(-1, 0) }}>左</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(1, 0) }}>右</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(0, -1) }}>上</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(0, 1) }}>下</Button>
              <Spacer />
              <NumberInput value={state.padX} onChange={(v) => { state.padX = v }} class="w-[76px]" />
              <NumberInput value={state.padY} onChange={(v) => { state.padY = v }} class="w-[76px]" />
              <Button disabled={state.busyAction === 'pad'} onClick={padGo}>移动到</Button>
            </Row>
            <Row class="gap-1.5 items-center">
              <PrimaryButton disabled={state.busyAction === 'pad'} onClick={() => { padClick('left', 1) }}>点击</PrimaryButton>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padClick('left', 2) }}>双击</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padClick('right', 1) }}>右键</Button>
              <Show when={!state.dragging}>
                <Button disabled={state.busyAction === 'pad'} onClick={padDown}>按下（拖拽）</Button>
              </Show>
              <Show when={state.dragging}>
                <Button disabled={state.busyAction === 'pad'} onClick={padUp}>释放</Button>
              </Show>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padScroll(120) }}>滚轮上</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { padScroll(-120) }}>滚轮下</Button>
              <Show when={state.dragging}>
                <Text class="text-[12px] text-warning-text">已按下，移动指针后点「释放」</Text>
              </Show>
            </Row>
            <Row class="gap-1.5 items-center">
              <TextInput label="发送到活动窗口的文本" placeholder="输入文本，发送到活动窗口" disabled={state.busyAction === 'pad'} value={state.padText} onChange={(v) => { state.padText = v }} onSubmit={padSendText} class="grow" />
              <Button disabled={state.busyAction === 'pad'} onClick={padSendText}>发送文本</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('enter') }}>Enter</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('tab') }}>Tab</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('backspace') }}>退格</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('delete') }}>Delete</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('esc') }}>Esc</Button>
            </Row>
            <Row class="gap-1.5 items-center">
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('left') }}>方向左</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('right') }}>方向右</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('up') }}>方向上</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('down') }}>方向下</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('home') }}>Home</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('end') }}>End</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('pageup') }}>PageUp</Button>
              <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('pagedown') }}>PageDown</Button>
            </Row>
            <Text class="text-[12px] text-tertiary">插件界面没有指针坐标与逐键键盘事件，预览画面不能直接点按；坐标为私有桌面物理像素。Ctrl+C 等组合键虚拟后端不支持。</Text>
          </Column>
          </Show>
        </Column>
        <Column class="w-[320px] min-h-0 gap-0">
          <ScrollView scrollKey="computer-use-rail" class="grow min-h-0">
            <Column class="gap-2.5 py-2.5 pr-3.5 pl-0.5">
              <Column class="gap-0.5">
                <Text class="text-[13px] font-semibold text-fg">应用与窗口</Text>
                <Show when={state.listError !== ''}>
                  <Text class="text-[12px] text-error-text">{state.listError}</Text>
                </Show>
                <Show when={!state.statusLoaded}>
                  <Text class="text-[12px] text-tertiary py-1 px-0">正在读取应用与窗口…</Text>
                </Show>
                <Show when={state.statusLoaded && state.windows.length === 0 && state.apps.length === 0}>
                  <Text class="text-[12px] text-tertiary py-1 px-0">还没有应用。点「+ 启动应用」或让机器人启动。</Text>
                </Show>
                <For each={state.windows} key={(w) => w.hwnd}>
                  {(w) => (
                    <Column class="gap-0 py-[5px] px-0">
                  <Row class="gap-1.5 items-center">
                    <Row class="w-[7px] h-[7px] rounded bg-success" />
                    <Text class="text-[12px] truncate grow basis-0 min-w-0 text-fg">{windowTitle(w)}</Text>
                    <Show when={isActiveWindow(w)}>
                      <Text class="text-[12px] text-accent-ink">活动窗口</Text>
                    </Show>
                    <Show when={!isActiveWindow(w)}>
                      <Button disabled={state.busyAction !== ''} onClick={() => { focusWindow(w) }}>切换</Button>
                    </Show>
                    <Show when={state.confirmCloseHwnd !== w.hwnd}>
                      <Button disabled={state.busyAction !== ''} onClick={() => { askCloseWindow(w) }}>关闭</Button>
                    </Show>
                    <Show when={state.confirmCloseHwnd === w.hwnd}>
                      <Button disabled={state.busyAction !== ''} onClick={() => { closeWindow(w) }}>确认关闭</Button>
                      <Button disabled={state.busyAction !== ''} onClick={disarmCloseWindow}>取消</Button>
                    </Show>
                  </Row>
                  <Text class="text-[12px] text-tertiary py-0 pr-0 pl-[13px]">
                    {w.class}
                     · 
                    {w.width}
                    ×
                    {w.height}
                  </Text>
                  <Divider class="text-divider" />
                </Column>
                  )}
                </For>
                <For each={state.apps} key={(a) => a.pid}>
                  {(a) => (
                    <Column class="gap-0 py-[5px] px-0">
                  <Row class="gap-1.5 items-center">
                    <Row class={() => "w-[7px] h-[7px] rounded" + ((a.running) ? " bg-success" : " bg-tertiary")} />
                    <Text class="text-[12px] truncate grow basis-0 min-w-0 text-fg">{appName(a)}</Text>
                    <Show when={a.running}>
                      <Button disabled={state.busyAction !== ''} onClick={() => { askStopApp(a) }}>停止</Button>
                    </Show>
                  </Row>
                  <Text class="text-[12px] text-tertiary py-0 pr-0 pl-[13px]">
                    {a.running ? '运行中' : '已退出'}
                     · PID 
                    {a.pid}
                  </Text>
                  <Divider class="text-divider" />
                </Column>
                  )}
                </For>
                <Row class="gap-1.5 items-center pt-1.5 px-0 pb-0">
                  <Button onClick={toggleLaunch}>启动应用</Button>
                  <Button disabled={!state.statusLoaded || state.busyAction !== ''} onClick={askReset}>重置桌面</Button>
                </Row>
              </Column>
              <Column class="gap-1">
                <Row class="gap-1.5 items-center">
                  <Text class="text-[13px] font-semibold text-fg">操作记录</Text>
                  <Spacer />
                  <Text class="text-[12px] text-tertiary">
                    {historyShownCount()}
                     / 
                    {state.history.length}
                     条
                  </Text>
                </Row>
                <Row class="gap-1.5 items-center">
                  <TextInput label="搜索操作" placeholder="搜索操作…" value={state.historyQuery} onChange={(v) => { state.historyQuery = v }} class="grow" />
                  <Checkbox checked={state.onlyFailed} onChange={(v) => { state.onlyFailed = v }}>仅失败</Checkbox>
                </Row>
                <Show when={state.loaded && state.history.length === 0}>
                  <Text class="text-[12px] text-tertiary py-1.5 px-0">还没有操作记录。可以让机器人调用 computer_* 工具，或手动接管操作。</Text>
                </Show>
                <Show when={state.loaded && state.history.length > 0 && historyShownCount() === 0}>
                  <Text class="text-[12px] text-tertiary py-1.5 px-0">没有符合条件的操作记录。</Text>
                </Show>
                <For each={state.history} key={(h) => historyKey(h)}>
                  {(h) => (
                    <Column>
                  <Show when={historyMatches(h)}>
                    <Column class="gap-px py-[5px] px-0">
                    <Row class="gap-1.5 items-center">
                      <Row class={() => "w-[7px] h-[7px] rounded" + ((h.ok) ? " bg-success" : " bg-error")} />
                      <Text class="text-[12px] truncate grow basis-0 min-w-0 text-fg">{historyTitle(h)}</Text>
                      <Show when={h.source === 'manual'}>
                        <Text class="text-[12px] text-accent-ink">手动</Text>
                      </Show>
                      <Button onClick={() => { toggleExpand(h) }}>{isExpanded(h) ? '收起' : '展开'}</Button>
                    </Row>
                    <Text class={() => "text-[12px]" + ((h.ok) ? " text-tertiary" : " text-error-text") + " py-0 pr-0 pl-[13px]"}>
                      {historyMeta(h)}
                      {h.error ? ' · ' + h.error : ''}
                    </Text>
                    <Show when={isExpanded(h)}>
                      <Column class="gap-[3px] pt-1 pr-0 pb-0.5 pl-[13px]">
                      <Text class="text-[12px] text-muted">
                        {h.method}
                        {h.input ? ' ' + h.input : ''}
                      </Text>
                      <Row class="gap-1.5">
                        <Button disabled={state.busyAction !== ''} onClick={() => { copyHistory(h) }}>复制这条记录</Button>
                      </Row>
                    </Column>
                    </Show>
                    <Divider class="text-divider" />
                  </Column>
                  </Show>
                </Column>
                  )}
                </For>
              </Column>
              <Column class="gap-1">
                <Row role="button" focusable label="脚本（高级）" expanded={state.scriptOpen} onClick={toggleScript} class="gap-1.5 items-center cursor-pointer py-0.5 px-0">
                  <Text class="text-[13px] font-semibold text-fg">脚本（高级）</Text>
                  <Spacer />
                  <Text class="text-[12px] text-accent-ink">{state.scriptOpen ? '收起' : '展开'}</Text>
                </Row>
                <Show when={!state.scriptOpen}>
                  <Text class="text-[12px] text-tertiary">JSON 脚本与示例收进折叠区，不占主界面</Text>
                </Show>
                <Show when={state.scriptOpen}>
                  <Column class="gap-1.5">
                  <TextInput disabled={state.scriptBusy} label="操作脚本 JSON" placeholder={'[{"method":"app.launch","params":{"path":"notepad.exe"}}]'} value={state.scriptInput} onChange={(v) => { state.scriptInput = v; state.confirmScript = false }} />
                  <Row class="gap-1.5 items-center">
                    <PrimaryButton disabled={!state.statusLoaded || state.scriptBusy} onClick={askRunScript}>{state.scriptBusy ? '运行中…' : '运行脚本'}</PrimaryButton>
                    <Button disabled={state.scriptBusy} onClick={() => { fillScriptExample('launch') }}>示例：启动记事本</Button>
                    <Button disabled={state.scriptBusy} onClick={() => { fillScriptExample('shot') }}>示例：状态+截图</Button>
                  </Row>
                  <Show when={state.confirmScript}>
                    <Row class="gap-2 items-center">
                      <Text class="text-[12px] grow basis-0 min-w-0 text-error-text">{state.scriptSummary}</Text>
                      <Button disabled={state.scriptBusy} onClick={runScript}>确认运行</Button>
                      <Button disabled={state.scriptBusy} onClick={() => { state.confirmScript = false }}>取消</Button>
                    </Row>
                  </Show>
                  <Show when={state.scriptError !== ''}>
                    <Text class="text-[12px] text-error-text">{state.scriptError}</Text>
                  </Show>
                  <Text class="text-[12px] text-tertiary">method 写端点名（mouse.click），不要写 computer_ 工具名；运行前会校验 JSON 与方法名。</Text>
                  <For each={state.scripts} key={(s) => s.at + s.name}>
                    {(s) => (
                      <Column class="gap-px py-1 px-0">
                    <Row class="gap-1.5 items-center">
                      <Row class={() => "w-[7px] h-[7px] rounded" + ((s.ok) ? " bg-success" : " bg-error")} />
                      <Text class="text-[12px] text-fg">{s.name || '未命名脚本'}</Text>
                      <Text class="text-[12px] text-tertiary">{s.at}</Text>
                    </Row>
                    <Text class="text-[12px] truncate text-tertiary py-0 pr-0 pl-[13px]">{scriptText(s)}</Text>
                    <Show when={!!s.error}>
                      <Text class="text-[12px] text-error-text py-0 pr-0 pl-[13px]">{s.error}</Text>
                    </Show>
                  </Column>
                    )}
                  </For>
                </Column>
                </Show>
              </Column>
            </Column>
          </ScrollView>
        </Column>
      </Row>
      </Show>
      <Show when={state.layout !== '右栏'}>
        <Column class="grow basis-0 min-h-0 gap-2 pt-2.5 px-3.5 pb-2">
        <Row class="gap-1.5 items-center">
          <For each={state.windows} key={(w) => w.hwnd}>
            {(w) => (
              <Row role="button" focusable label={windowTitle(w)} selected={isActiveWindow(w)} onClick={() => { focusWindow(w) }} class={() => "cursor-pointer py-[3px] px-[9px] rounded-md border" + ((isActiveWindow(w)) ? " border-accent" : " border-border") + ((isActiveWindow(w)) ? " bg-fill-selected" : " bg-panel") + " hover:bg-fill-hover"}><Text class={() => "text-[12px] truncate max-w-[150px]" + ((isActiveWindow(w)) ? " text-accent-ink" : " text-fg")}>{windowTitle(w)}</Text></Row>
            )}
          </For>
          <Row role="button" focusable label="启动应用" onClick={toggleLaunch} class="cursor-pointer py-[3px] px-[9px] rounded-md border border-border bg-panel hover:bg-fill-hover"><Text class="text-[12px] text-tertiary">+ 启动应用</Text></Row>
          <Spacer />
          <Show when={state.takeover}>
            <Text class="text-[12px] font-semibold text-warning-text">接管中</Text>
          </Show>
        </Row>
        <Show when={state.launchOpen}>
          <Row class="gap-1.5 items-center">
          <TextInput disabled={state.launchBusy} label="应用名或路径" placeholder="应用名或路径，如 notepad.exe" value={state.launchPath} onChange={(v) => { state.launchPath = v }} onSubmit={launchApp} class="grow" />
          <PrimaryButton disabled={!state.statusLoaded || state.launchBusy} onClick={launchApp}>{state.launchBusy ? '启动中…' : '启动'}</PrimaryButton>
        </Row>
        </Show>
        <Show when={state.launchError !== ''}>
          <Text class="text-[12px] text-error-text">{state.launchError}</Text>
        </Show>
        <Column class="grow basis-0 min-h-0 rounded-md border overflow-clip p-0 border-border bg-bg">
          <Show when={state.preview !== ''}>
            <Image src={state.preview} fit="contain" label="私有虚拟桌面实时预览" class="w-[100%] h-[100%]" />
          </Show>
          <Show when={state.preview === ''}>
            <Column class="w-full h-full grow items-center justify-center gap-2 p-7">
            <Icon name="eye" class="text-[24px] text-tertiary" />
            <Text class="text-[13px] text-center leading-[1.5] text-muted">{previewPlaceholder()}</Text>
            <Text class="text-[12px] text-center text-tertiary">画面来自私有桌面内应用窗口的合成，不会切走或截取你的真实屏幕。</Text>
          </Column>
          </Show>
        </Column>
        <Row class="gap-2 items-center py-1.5 px-2.5 rounded-md bg-solid">
          <Row class={() => "w-[7px] h-[7px] rounded" + ((state.takeover) ? " bg-success" : " bg-warning")} />
          <Text class="text-[12px] truncate grow basis-0 min-w-0 text-solid-text">{takeoverBarText()}</Text>
          <Show when={state.mode === 'virtual'}>
            <Button disabled={!state.statusLoaded || state.busyAction !== ''} onClick={toggleTakeover}>{state.busyAction === 'takeover' ? '切换中…' : (state.takeover ? '退出接管' : '手动接管')}</Button>
          </Show>
        </Row>
        <Show when={state.padError !== ''}>
          <Text class="text-[12px] text-error-text">{state.padError}</Text>
        </Show>
        <Show when={state.takeover}>
          <Column class="gap-1.5 py-2 px-2.5 rounded-md border border-border bg-panel">
          <Row class="gap-1.5 items-center">
            <Text class="text-[12px] font-semibold text-fg">
              指针 (
              {state.padX}
              , 
              {state.padY}
              )
            </Text>
            <Text class="text-[12px] text-tertiary">步长</Text>
            <Segmented options="1,10,50,200" value={state.padStep} onChange={(v) => { state.padStep = v }} />
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(-1, 0) }}>左</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(1, 0) }}>右</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(0, -1) }}>上</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padNudge(0, 1) }}>下</Button>
            <Spacer />
            <NumberInput value={state.padX} onChange={(v) => { state.padX = v }} class="w-[76px]" />
            <NumberInput value={state.padY} onChange={(v) => { state.padY = v }} class="w-[76px]" />
            <Button disabled={state.busyAction === 'pad'} onClick={padGo}>移动到</Button>
          </Row>
          <Row class="gap-1.5 items-center">
            <PrimaryButton disabled={state.busyAction === 'pad'} onClick={() => { padClick('left', 1) }}>点击</PrimaryButton>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padClick('left', 2) }}>双击</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padClick('right', 1) }}>右键</Button>
            <Show when={!state.dragging}>
              <Button disabled={state.busyAction === 'pad'} onClick={padDown}>按下（拖拽）</Button>
            </Show>
            <Show when={state.dragging}>
              <Button disabled={state.busyAction === 'pad'} onClick={padUp}>释放</Button>
            </Show>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padScroll(120) }}>滚轮上</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { padScroll(-120) }}>滚轮下</Button>
            <Show when={state.dragging}>
              <Text class="text-[12px] text-warning-text">已按下，移动指针后点「释放」</Text>
            </Show>
          </Row>
          <Row class="gap-1.5 items-center">
            <TextInput label="发送到活动窗口的文本" placeholder="输入文本，发送到活动窗口" disabled={state.busyAction === 'pad'} value={state.padText} onChange={(v) => { state.padText = v }} onSubmit={padSendText} class="grow" />
            <Button disabled={state.busyAction === 'pad'} onClick={padSendText}>发送文本</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('enter') }}>Enter</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('tab') }}>Tab</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('backspace') }}>退格</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('delete') }}>Delete</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('esc') }}>Esc</Button>
          </Row>
          <Row class="gap-1.5 items-center">
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('left') }}>方向左</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('right') }}>方向右</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('up') }}>方向上</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('down') }}>方向下</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('home') }}>Home</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('end') }}>End</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('pageup') }}>PageUp</Button>
            <Button disabled={state.busyAction === 'pad'} onClick={() => { pressKey('pagedown') }}>PageDown</Button>
          </Row>
          <Text class="text-[12px] text-tertiary">插件界面没有指针坐标与逐键键盘事件，预览画面不能直接点按；坐标为私有桌面物理像素。Ctrl+C 等组合键虚拟后端不支持。</Text>
        </Column>
        </Show>
        <Tabs options="操作记录,应用与窗口,脚本" value={state.bottomTab} onChange={(v) => { state.bottomTab = v }} />
        <Show when={state.bottomTab === '操作记录'}>
          <ScrollView scrollKey="computer-use-history-narrow" class="h-[190px] min-h-0">
          <Column class="gap-1 py-0.5 px-0">
            <Row class="gap-1.5 items-center">
              <TextInput label="搜索操作" placeholder="搜索操作…" value={state.historyQuery} onChange={(v) => { state.historyQuery = v }} class="grow" />
              <Checkbox checked={state.onlyFailed} onChange={(v) => { state.onlyFailed = v }}>仅失败</Checkbox>
              <Text class="text-[12px] text-tertiary">
                {historyShownCount()}
                 / 
                {state.history.length}
                 条
              </Text>
            </Row>
            <Show when={state.loaded && state.history.length === 0}>
              <Text class="text-[12px] text-tertiary py-1.5 px-0">还没有操作记录。可以让机器人调用 computer_* 工具，或手动接管操作。</Text>
            </Show>
            <For each={state.history} key={(h) => historyKey(h)}>
              {(h) => (
                <Column>
              <Show when={historyMatches(h)}>
                <Column class="gap-px py-[5px] px-0">
                <Row class="gap-1.5 items-center">
                  <Row class={() => "w-[7px] h-[7px] rounded" + ((h.ok) ? " bg-success" : " bg-error")} />
                  <Text class="text-[12px] truncate grow basis-0 min-w-0 text-fg">{historyTitle(h)}</Text>
                  <Show when={h.source === 'manual'}>
                    <Text class="text-[12px] text-accent-ink">手动</Text>
                  </Show>
                  <Button onClick={() => { toggleExpand(h) }}>{isExpanded(h) ? '收起' : '展开'}</Button>
                </Row>
                <Text class={() => "text-[12px]" + ((h.ok) ? " text-tertiary" : " text-error-text") + " py-0 pr-0 pl-[13px]"}>
                  {historyMeta(h)}
                  {h.error ? ' · ' + h.error : ''}
                </Text>
                <Show when={isExpanded(h)}>
                  <Column class="gap-[3px] pt-1 pr-0 pb-0.5 pl-[13px]">
                  <Text class="text-[12px] text-muted">
                    {h.method}
                    {h.input ? ' ' + h.input : ''}
                  </Text>
                  <Row class="gap-1.5">
                    <Button disabled={state.busyAction !== ''} onClick={() => { copyHistory(h) }}>复制这条记录</Button>
                  </Row>
                </Column>
                </Show>
                <Divider class="text-divider" />
              </Column>
              </Show>
            </Column>
              )}
            </For>
          </Column>
        </ScrollView>
        </Show>
        <Show when={state.bottomTab === '应用与窗口'}>
          <ScrollView scrollKey="computer-use-apps-narrow" class="h-[190px] min-h-0">
          <Column class="gap-0.5 py-0.5 px-0">
            <Show when={state.listError !== ''}>
              <Text class="text-[12px] text-error-text">{state.listError}</Text>
            </Show>
            <Show when={!state.statusLoaded}>
                  <Text class="text-[12px] text-tertiary py-1 px-0">正在读取应用与窗口…</Text>
                </Show>
                <Show when={state.statusLoaded && state.windows.length === 0 && state.apps.length === 0}>
              <Text class="text-[12px] text-tertiary py-1 px-0">还没有应用。点「+ 启动应用」或让机器人启动。</Text>
            </Show>
            <For each={state.windows} key={(w) => w.hwnd}>
              {(w) => (
                <Column class="gap-0 py-[5px] px-0">
              <Row class="gap-1.5 items-center">
                <Row class="w-[7px] h-[7px] rounded bg-success" />
                <Text class="text-[12px] truncate grow basis-0 min-w-0 text-fg">{windowTitle(w)}</Text>
                <Show when={isActiveWindow(w)}>
                  <Text class="text-[12px] text-accent-ink">活动窗口</Text>
                </Show>
                <Show when={!isActiveWindow(w)}>
                  <Button disabled={state.busyAction !== ''} onClick={() => { focusWindow(w) }}>切换</Button>
                </Show>
                <Show when={state.confirmCloseHwnd !== w.hwnd}>
                      <Button disabled={state.busyAction !== ''} onClick={() => { askCloseWindow(w) }}>关闭</Button>
                    </Show>
                    <Show when={state.confirmCloseHwnd === w.hwnd}>
                      <Button disabled={state.busyAction !== ''} onClick={() => { closeWindow(w) }}>确认关闭</Button>
                      <Button disabled={state.busyAction !== ''} onClick={disarmCloseWindow}>取消</Button>
                    </Show>
              </Row>
              <Text class="text-[12px] text-tertiary py-0 pr-0 pl-[13px]">
                {w.class}
                 · 
                {w.width}
                ×
                {w.height}
              </Text>
              <Divider class="text-divider" />
            </Column>
              )}
            </For>
            <For each={state.apps} key={(a) => a.pid}>
              {(a) => (
                <Column class="gap-0 py-[5px] px-0">
              <Row class="gap-1.5 items-center">
                <Row class={() => "w-[7px] h-[7px] rounded" + ((a.running) ? " bg-success" : " bg-tertiary")} />
                <Text class="text-[12px] truncate grow basis-0 min-w-0 text-fg">{appName(a)}</Text>
                <Show when={a.running}>
                  <Button disabled={state.busyAction !== ''} onClick={() => { askStopApp(a) }}>停止</Button>
                </Show>
              </Row>
              <Text class="text-[12px] text-tertiary py-0 pr-0 pl-[13px]">
                {a.running ? '运行中' : '已退出'}
                 · PID 
                {a.pid}
              </Text>
              <Divider class="text-divider" />
            </Column>
              )}
            </For>
            <Row class="gap-1.5 items-center pt-1.5 px-0 pb-0">
              <Button onClick={toggleLaunch}>启动应用</Button>
              <Button disabled={!state.statusLoaded || state.busyAction !== ''} onClick={askReset}>重置桌面</Button>
            </Row>
          </Column>
        </ScrollView>
        </Show>
        <Show when={state.bottomTab === '脚本'}>
          <ScrollView scrollKey="computer-use-script-narrow" class="h-[190px] min-h-0">
          <Column class="gap-1.5 py-0.5 px-0">
            <TextInput disabled={state.scriptBusy} label="操作脚本 JSON" placeholder={'[{"method":"app.launch","params":{"path":"notepad.exe"}}]'} value={state.scriptInput} onChange={(v) => { state.scriptInput = v; state.confirmScript = false }} />
            <Row class="gap-1.5 items-center">
              <PrimaryButton disabled={!state.statusLoaded || state.scriptBusy} onClick={askRunScript}>{state.scriptBusy ? '运行中…' : '运行脚本'}</PrimaryButton>
              <Button disabled={state.scriptBusy} onClick={() => { fillScriptExample('launch') }}>示例：启动记事本</Button>
              <Button disabled={state.scriptBusy} onClick={() => { fillScriptExample('shot') }}>示例：状态+截图</Button>
            </Row>
            <Show when={state.confirmScript}>
                    <Row class="gap-2 items-center">
                      <Text class="text-[12px] grow basis-0 min-w-0 text-error-text">{state.scriptSummary}</Text>
                      <Button disabled={state.scriptBusy} onClick={runScript}>确认运行</Button>
                      <Button disabled={state.scriptBusy} onClick={() => { state.confirmScript = false }}>取消</Button>
                    </Row>
                  </Show>
                  <Show when={state.scriptError !== ''}>
              <Text class="text-[12px] text-error-text">{state.scriptError}</Text>
            </Show>
            <Text class="text-[12px] text-tertiary">method 写端点名（mouse.click），不要写 computer_ 工具名；运行前会校验 JSON 与方法名。</Text>
            <For each={state.scripts} key={(s) => s.at + s.name}>
              {(s) => (
                <Column class="gap-px py-1 px-0">
              <Row class="gap-1.5 items-center">
                <Row class={() => "w-[7px] h-[7px] rounded" + ((s.ok) ? " bg-success" : " bg-error")} />
                <Text class="text-[12px] text-fg">{s.name || '未命名脚本'}</Text>
                <Text class="text-[12px] text-tertiary">{s.at}</Text>
              </Row>
              <Text class="text-[12px] truncate text-tertiary py-0 pr-0 pl-[13px]">{scriptText(s)}</Text>
              <Show when={!!s.error}>
                <Text class="text-[12px] text-error-text py-0 pr-0 pl-[13px]">{s.error}</Text>
              </Show>
            </Column>
              )}
            </For>
          </Column>
        </ScrollView>
        </Show>
      </Column>
      </Show>
      <Row class="gap-2 items-center pt-1.5 px-3.5 pb-2.5">
        <Text class="text-[12px] truncate grow basis-0 min-w-0 text-tertiary">{footerText()}</Text>
        <Show when={noticeText() !== ''}>
          <Text class="text-[12px] truncate max-w-[420px] text-error-text">{noticeText()}</Text>
        </Show>
      </Row>
      <AlertDialog title={state.confirmTitle} message={state.confirmMessage} buttons={'取消,' + state.confirmVerb} open={state.confirmOpen} onChange={(v) => { state.confirmOpen = v }} onAction={confirmAction} />
    </Column>
  )
}

