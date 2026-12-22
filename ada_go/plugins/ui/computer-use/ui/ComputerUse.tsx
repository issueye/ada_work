import { reactive, onUnmount } from 'ada:surface'

const PREVIEW_INTERVAL = 200
const PREVIEW_EDGE = 2560

export default {
  name: 'ComputerUse',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      history: [],
      scripts: [],
      scriptInput: '',
      message: '',
      listsError: '',
      loaded: false,
      // 操作台状态：虚拟桌面预览 + 后端/活动窗口/虚拟指针，仅独立窗口打开时轮询。
      mode: '',
      backend: '',
      isolated: false,
      created: false,
      desktopName: '',
      activeHwnd: 0,
      pointer: null,
      apps: [],
      windows: [],
      statusError: '',
      preview: '',
      previewError: '',
      previewMeta: '',
      autoRefresh: true,
      polling: false,
      historyQuery: '',
      onlyFailed: false,
      confirmClear: false,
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

    function reloadLists() {
      try {
        const h = ctx.api.call('host', 'computer.history.list', { limit: 100 }) || []
        const s = ctx.api.call('host', 'computer.script.list', {}) || []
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
      state.mode = ''
      state.backend = ''
      state.isolated = false
      state.created = false
      state.desktopName = ''
      state.activeHwnd = 0
      state.pointer = null
      state.apps = []
      state.windows = []
      state.preview = ''
      state.previewError = ''
      state.previewMeta = ''
    }

    // 预览聚焦当前活动窗口（连同少量边距，限制在所在显示器内），避免整屏缩到
    // 720px 后应用窗口太小看不清；多显示器时按窗口与哪块屏重叠最多来选。
    function previewRegionForActiveWindow() {
      let win = null
      for (let i = 0; i < state.windows.length; i++) {
        if (state.windows[i].hwnd === state.activeHwnd) {
          win = state.windows[i]
          break
        }
      }
      if (!win && state.windows.length > 0) win = state.windows[0]
      if (!win || monitors.length === 0) return null
      const wx = Number(win.x) || 0
      const wy = Number(win.y) || 0
      const ww = Number(win.width) || 0
      const wh = Number(win.height) || 0
      if (ww <= 0 || wh <= 0) return null
      let best = null
      let bestArea = 0
      for (let i = 0; i < monitors.length; i++) {
        const m = monitors[i]
        const mx = Number(m.x) || 0
        const my = Number(m.y) || 0
        const mw = Number(m.width) || 0
        const mh = Number(m.height) || 0
        const left = Math.max(wx, mx)
        const top = Math.max(wy, my)
        const right = Math.min(wx + ww, mx + mw)
        const bottom = Math.min(wy + wh, my + mh)
        const area = Math.max(0, right - left) * Math.max(0, bottom - top)
        if (area > bestArea) {
          best = m
          bestArea = area
        }
      }
      if (!best || bestArea <= 0) return null
      const mx = Number(best.x) || 0
      const my = Number(best.y) || 0
      const pad = 24
      const left = Math.max(mx, wx - pad)
      const top = Math.max(my, wy - pad)
      const right = Math.min(mx + (Number(best.width) || 0), wx + ww + pad)
      const bottom = Math.min(my + (Number(best.height) || 0), wy + wh + pad)
      const rw = Math.round(right - left)
      const rh = Math.round(bottom - top)
      if (rw <= 0 || rh <= 0) return null
      return {
        monitor: Number(best.index) || 0,
        region: { x: Math.round(left - mx), y: Math.round(top - my), width: rw, height: rh },
      }
    }

    async function refreshPreview(my) {
      let st = null
      try {
        st = await ctx.api.callAsync('host', 'computer.desktop.status', {})
      } catch (e) {
        if (my !== session || !alive) return
        clearDesktopState()
        state.statusError = errorText(e)
        return
      }
      if (my !== session || !alive) return
      if (!st || typeof st !== 'object') {
        clearDesktopState()
        state.statusError = '后端没有返回桌面状态'
        return
      }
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

      // 只自动预览 virtual 私有桌面；交互模式不偷偷截取用户真实屏幕。
      if (state.mode !== 'virtual' || !state.created || state.windows.length === 0) {
        state.preview = ''
        state.previewError = ''
        state.previewMeta = ''
        return
      }
      try {
        if (monitors.length === 0) {
          const ds = await ctx.api.callAsync('host', 'computer.displays', {})
          if (my !== session || !alive) return
          if (Array.isArray(ds)) monitors = ds
        }
        const req = { monitor: 'active', maxEdge: PREVIEW_EDGE, format: 'png' }
        const focus = previewRegionForActiveWindow()
        if (focus) {
          req.monitor = focus.monitor
          req.region = focus.region
        }
        const shot = await ctx.api.callAsync('host', 'computer.preview', req)
        if (my !== session || !alive) return
        if (!shot || !shot.imageBase64) {
          state.preview = ''
          state.previewError = '预览响应不含图片'
          state.previewMeta = ''
          return
        }
        state.preview = 'data:' + String(shot.mimeType || 'image/png') + ';base64,' + String(shot.imageBase64)
        state.previewError = ''
        state.previewMeta = '私有桌面无损 PNG 合成 · 输出 ' + String(shot.imageWidth || 0) + '×' + String(shot.imageHeight || 0) +
          ' · 原区域 ' + String(shot.sourceWidth || 0) + '×' + String(shot.sourceHeight || 0) +
          ' · 捕获窗口 ' + String(shot.capturedWindows || 0) + ' · 目标每 ' + String(PREVIEW_INTERVAL) + 'ms 刷新'
      } catch (e) {
        if (my !== session || !alive) return
        state.preview = ''
        state.previewError = errorText(e)
        state.previewMeta = ''
      }
    }

    async function refreshCycle(my) {
      if (my !== session || !alive || busy) return
      const startedAt = Date.now()
      busy = true
      try {
        // 列表/脚本记录不需要 5Hz，降到约 1 秒一次；状态与预览才按 200ms 目标节拍。
        if (startedAt - lastListsAt >= 1000) reloadLists()
        await refreshPreview(my)
      } finally {
        const elapsed = Date.now() - startedAt
        if (my === session) busy = false
        if (my === session && alive && state.autoRefresh) {
          if (timer !== null) clearTimeout(timer)
          // 按「两次抓取开始时间」的 200ms 节拍补足剩余时间；截图/解码本身耗时
          // 已计入周期，不把间隔叠在耗时之后。机器较慢时最快完成即立刻下一帧。
          const wait = Math.max(0, PREVIEW_INTERVAL - elapsed)
          timer = setTimeout(function () { refreshCycle(my) }, wait)
        }
      }
    }

    function stopPolling() {
      session++
      alive = false
      state.polling = false
      // 在途请求以旧 session 返回后不会再写状态；新会话可以立即开始。
      busy = false
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
    }

    function startPolling() {
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
      session++
      alive = true
      busy = false
      state.polling = true
      // 每次开窗都重新抓取，避免先闪一下上次关窗前的旧画面。
      state.preview = ''
      state.previewMeta = ''
      const my = session
      refreshCycle(my)
    }

    function manualRefresh() {
      state.message = ''
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
      reloadLists()
      if (!alive || busy) return
      refreshCycle(session)
    }

    function toggleAuto() {
      state.autoRefresh = !state.autoRefresh
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
      if (state.autoRefresh && alive && !busy) refreshCycle(session)
    }

    function scriptText(s) {
      try { return JSON.stringify(s.steps || []) } catch (e) { return '' }
    }

    function runScript() {
      state.message = ''
      todo: try {
        const parsed = JSON.parse(state.scriptInput || '[]')
        const steps = Array.isArray(parsed) ? parsed : parsed.steps
        if (!Array.isArray(steps) || steps.length === 0) {
          state.message = '请输入非空的脚本步骤 JSON 数组。'
          break todo
        }
        const clean = steps.map(function (s) {
          return { method: s.method, params: s.params || {} }
        })
        const out = ctx.api.call('host', 'computer.script.run', { name: 'window-script', steps: clean })
        state.message = out && out.ok ? '脚本执行完成。' : ('脚本失败: ' + String((out && out.error) || '未知错误'))
        reloadLists()
        if (alive && !busy) refreshCycle(session)
      } catch (e) {
        state.message = errorText(e)
      }
    }

    function clearHistory() {
      try {
        ctx.api.call('host', 'computer.history.clear', {})
        reloadLists()
      } catch (e) {
        state.message = errorText(e)
      }
    }

    function historyMatches(h) {
      if (state.onlyFailed && h.ok) return false
      const q = String(state.historyQuery || '').trim().toLowerCase()
      if (q === '') return true
      const hay = [h.method, h.input, h.error, h.time].join(' ').toLowerCase()
      return hay.indexOf(q) >= 0
    }

    function historyShownCount() {
      let n = 0
      for (let i = 0; i < state.history.length; i++) {
        if (historyMatches(state.history[i])) n++
      }
      return n
    }

    function historyFiltered() {
      return String(state.historyQuery || '').trim() !== '' || state.onlyFailed
    }

    // 清空记录会丢掉排障依据，先从普通样式按钮进入二次确认；确认后才写宿主。
    function askClearHistory() {
      state.message = ''
      state.confirmClear = true
    }

    function clearConfirmed(e) {
      if (!e || e.index !== 1) return
      state.confirmClear = false
      clearHistory()
    }

    function modeText() {
      if (state.mode === 'virtual') return '虚拟桌面 · virtual'
      if (state.mode === 'interactive') return '交互桌面 · interactive'
      if (state.statusError !== '') return '宿主不可用'
      return '等待后端状态…'
    }

    function desktopSummary() {
      if (state.statusError !== '') return '无法读取 computer_use 进程状态'
      if (state.mode === 'interactive') return state.backend + ' · 不自动预览真实屏幕'
      if (state.mode !== 'virtual') return '正在连接独立 computer_use 进程'
      if (!state.created) return '私有 Desktop 尚未创建 · 等待 computer_app_launch'
      return state.desktopName + ' · ' + (state.isolated ? '输入隔离' : '') +
        ' · ' + String(state.windows.length) + ' 个可见窗口'
    }

    function previewPlaceholder() {
      if (!state.polling) return '预览已停止；重新打开独立窗口后继续刷新。'
      if (state.statusError !== '') return '无法读取 computer_use 状态：' + state.statusError
      if (state.mode === '') return '正在连接 computer_use 独立进程…'
      if (state.mode === 'interactive') return '当前是 interactive 交互桌面模式。为避免截取用户真实屏幕，操作台只自动预览私有虚拟桌面；这里的操作记录仍然可用。'
      if (!state.created) return '私有虚拟桌面尚未启动应用。机器人调用 computer_app_launch（或在上方运行脚本）后，这里会显示实时画面。'
      if (state.windows.length === 0) return '私有桌面暂无可见应用窗口；等待应用窗口出现。'
      if (state.previewError !== '') return '预览暂不可用：' + state.previewError
      return '正在读取私有虚拟桌面画面…'
    }

    function activeTitle() {
      for (let i = 0; i < state.windows.length; i++) {
        const w = state.windows[i]
        if (w.hwnd === state.activeHwnd) return w.title || w.class || '未命名窗口'
      }
      return ''
    }

    function windowSummary() {
      const title = activeTitle()
      if (title !== '') return '活动窗口：' + title
      if (state.mode === 'interactive') return '活动窗口：由用户真实桌面管理'
      if (state.mode === 'virtual' && !state.created) return '活动窗口：尚未创建私有桌面'
      return '活动窗口：暂无'
    }

    function pointerSummary() {
      if (!state.pointer) return '虚拟指针：未设置（mouse_move 后显示）'
      return '虚拟指针：(' + String(state.pointer.x) + ', ' + String(state.pointer.y) + ')'
    }

    function appSummary() {
      if (state.mode === 'interactive') return '应用：交互模式不托管应用进程'
      if (state.apps.length === 0) return '应用：尚未启动'
      const parts = []
      for (let i = 0; i < state.apps.length && i < 2; i++) {
        const a = state.apps[i]
        const name = a.title || a.path || ('PID ' + String(a.pid || 0))
        parts.push(name + (a.running ? ' · 运行中' : ' · 已退出'))
      }
      const suffix = state.apps.length > 2 ? (' 等 ' + String(state.apps.length) + ' 个') : ''
      return '应用：' + parts.join('；') + suffix
    }

    function previewStatusText() {
      if (!state.polling) return '预览已停止'
      if (state.statusError !== '') return '后端不可用'
      if (state.mode === 'interactive') return '交互模式不自动预览'
      if (state.mode !== 'virtual') return '连接中'
      if (!state.created) return '等待启动'
      if (state.windows.length === 0) return '等待窗口'
      if (state.preview !== '') return state.autoRefresh ? '实时预览中' : '已暂停 · 显示最后画面'
      if (state.previewError !== '') return '预览失败'
      return '读取画面中'
    }

    function noticeText() {
      if (state.message !== '') return state.message
      return state.listsError
    }

    function onWindowClose() {
      stopPolling()
      // 窗口已关闭：释放最后一帧内联图片，避免组件仍挂载时保留大字符串。
      state.preview = ''
      state.previewMeta = ''
      state.previewError = ''
    }

    ctx.on('open', startPolling)
    ctx.on('window.close', onWindowClose)
    onUnmount(stopPolling)
    reloadLists()

    return {
      state, theme, reload: manualRefresh, toggleAuto, scriptText, runScript, askClearHistory, clearConfirmed,
      modeText, desktopSummary, previewPlaceholder, windowSummary, pointerSummary, appSummary,
      previewStatusText, noticeText, historyMatches, historyShownCount, historyFiltered,
    }
  },
}

export const template = (
<Column fill gap="0">
    <Row gap="10" align="center" padding="14,16,8,16">
      <Row width="32" height="32" radius="8" align="center" justify="center"
           a-bind:background={theme.accentBg}>
        <Icon name="eye" font-size="16" a-bind:color={theme.accent} />
      </Row>
      <Column gap="1">
        <Text font-size="16" font-weight="600" a-bind:color={theme.fg}>computer_use 操作界面</Text>
        <Text font-size="11" a-bind:color={theme.tertiary}>独立进程 · 私有 Desktop 实时预览 · 定向输入不抢用户鼠标键盘</Text>
      </Column>
      <Spacer />
      <Text font-size="12" a-bind:color={theme.tertiary}>{state.history.length} 条记录 · {state.scripts.length} 个脚本</Text>
      <Button a-on:click={reload}>刷新</Button>
      <Button a-on:click={toggleAuto}>{state.autoRefresh ? '暂停预览' : '继续预览'}</Button>
      <Button a-on:click={askClearHistory}>清空记录</Button>
    </Row>
    <Row grow basis="0" min-height="0" gap="14" padding="0,16,12,16" align="stretch">
      <Column grow basis="0" min-width="0" min-height="0" gap="8">
        <Row gap="8" align="center" padding="8,10" radius="10" border="1"
             a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Row padding="3,8" radius="12" a-bind:background={theme.accentBg}>
            <Text font-size="11" font-weight="600" a-bind:color={theme.fg}>{modeText()}</Text>
          </Row>
          <Text font-size="11" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>{desktopSummary()}</Text>
          <Text font-size="11" font-weight="600" a-bind:color={theme.accent}>{previewStatusText()}</Text>
        </Row>
        <Column grow basis="0" min-height="0" radius="12" border="1" clip padding="0"
                a-bind:border-color={theme.border} background="#15171d">
          <Image a-if={state.preview !== ''} src={state.preview} width="100%" height="100%" fit="contain"
                 label="私有虚拟桌面实时预览" />
          <Column a-if={state.preview === ''} fill grow align="center" justify="center" gap="8" padding="28">
            <Icon name="eye" font-size="26" color="#8f9bb0" />
            <Text font-size="13" align="center" line-height="1.5" color="#d6dce8">{previewPlaceholder()}</Text>
            <Text font-size="11" align="center" color="#8f9bb0">画面来自私有 Desktop 内应用窗口的 PrintWindow 合成；不会切走或截取用户真实屏幕。</Text>
          </Column>
        </Column>
        <Row gap="8" align="center" min-height="0">
          <Text font-size="11" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>{state.previewMeta || '尚无预览帧'}</Text>
          <Text a-if={noticeText() !== ''} font-size="12" a-bind:color={theme.errorText || '#B4444C'}>{noticeText()}</Text>
        </Row>
        <Row gap="6" align="center">
          <TextInput a-model={state.scriptInput} grow placeholder='脚本 JSON 数组：[{"method":"app.launch","params":{"path":"notepad.exe"}}]' />
          <PrimaryButton a-on:click={runScript}>运行脚本</PrimaryButton>
        </Row>
      </Column>
      <Column width="340" min-height="0" gap="8">
        <Column gap="5" padding="10,12" radius="10" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Row gap="6" align="center">
            <Text font-size="11" font-weight="600" a-bind:color={theme.muted}>后端与窗口</Text>
            <Spacer />
            <Text font-size="11" a-bind:color={theme.accent}>{state.backend || '—'}</Text>
          </Row>
          <Text font-size="12" single-line a-bind:color={theme.fg}>{windowSummary()}</Text>
          <Text font-size="11" single-line a-bind:color={theme.tertiary}>{pointerSummary()}</Text>
          <Text font-size="11" single-line a-bind:color={theme.tertiary}>{appSummary()}</Text>
          <Text a-if={state.statusError !== ''} font-size="11" a-bind:color={theme.errorText || '#B4444C'}>{state.statusError}</Text>
        </Column>
        <Row gap="6" align="center">
          <Text font-size="12" font-weight="600" a-bind:color={theme.muted}>操作记录（最近 100 条）</Text>
          <Spacer />
          <Text a-if={historyFiltered()} font-size="11" a-bind:color={theme.tertiary}>{historyShownCount()} / {state.history.length} 条</Text>
        </Row>
        <Row gap="6" align="center">
          <TextInput a-model={state.historyQuery} grow placeholder="搜索方法、参数或错误…" />
          <Checkbox a-model={state.onlyFailed}>仅失败</Checkbox>
        </Row>
        <Scroll grow min-height="0" radius="10" border="1" scroll-key="computer-use-history" follow-end
                a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Column padding="6" gap="4">
            <Text a-if={state.loaded && state.history.length === 0} font-size="12" a-bind:color={theme.tertiary} padding="8">还没有操作记录。可以让模型调用 computer_* 工具，或在上方运行脚本。</Text>
            <Text a-if={state.loaded && state.history.length > 0 && historyShownCount() === 0} font-size="12" a-bind:color={theme.tertiary} padding="8">没有符合条件的操作记录。</Text>
            <Column a-for="h in state.history" a-key={h.time + h.method}>
              <Column a-if={historyMatches(h)} padding="7,9" gap="2" radius="8" a-bind:background={theme.bg}>
                <Row gap="6" align="center">
                  <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>{h.method}</Text>
                  <Text font-size="11" a-bind:color={h.ok ? theme.accent : (theme.errorText || '#B4444C')}>{h.ok ? '成功' : '失败'}</Text>
                  <Spacer />
                  <Text font-size="11" a-bind:color={theme.tertiary}>{h.time} · {h.durationMs}ms</Text>
                </Row>
                <Text a-if={!!h.input} font-size="12" single-line a-bind:color={theme.tertiary}>{h.input}</Text>
                <Text a-if={!!h.error} font-size="12" a-bind:color={theme.errorText || '#B4444C'}>{h.error}</Text>
              </Column>
            </Column>
          </Column>
        </Scroll>
        <Text font-size="11" font-weight="600" a-bind:color={theme.muted}>脚本记录</Text>
        <Scroll max-height="140" min-height="0" radius="10" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Column padding="6" gap="4">
            <Text a-if={state.scripts.length === 0} font-size="12" a-bind:color={theme.tertiary} padding="8">还没有脚本记录。</Text>
            <Column a-for="s in state.scripts" a-key={s.at + s.name}
                    padding="7,9" gap="3" radius="8" a-bind:background={theme.bg}>
              <Row gap="6" align="center">
                <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>{s.name || '未命名脚本'}</Text>
                <Text font-size="11" a-bind:color={s.ok ? theme.accent : (theme.errorText || '#B4444C')}>{s.ok ? '成功' : '失败'}</Text>
              </Row>
              <Text font-size="10" a-bind:color={theme.tertiary}>{s.at}</Text>
              <Text font-size="11" single-line a-bind:color={theme.tertiary}>{scriptText(s)}</Text>
              <Text a-if={!!s.error} font-size="11" a-bind:color={theme.errorText || '#B4444C'}>{s.error}</Text>
            </Column>
          </Column>
        </Scroll>
      </Column>
    </Row>
    <AlertDialog a-model={state.confirmClear} title="清空操作记录"
                 message="将清空全部操作记录（最近 300 条），无法恢复。"
                 buttons="取消,清空记录" a-on:action={clearConfirmed} />
  </Column>
)
