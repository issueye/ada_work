import { Button, Column, Divider, For, Icon, PrimaryButton, ProgressBar, Row, ScrollView, Segmented, Show, Spacer, Switch, Text, TextInput, onUnmount, reactive, toast, watch } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function IndexPanel(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    loaded: false,
    // 批2:error 只留读取失败(页顶);模型/root/试搜错误贴各自触发区;
    // 成功统一 toast,不再页顶绿字 notice;busy 期间控件 disabled。
    error: '',
    modelActionError: '',
    rootErrorRoot: '',
    rootError: '',
    searchError: '',
    refreshing: false,
    copyBusy: '',
    confirmCloseRoot: '',
    process: {},
    model: {},
    roots: [],
    dataDir: '',
    modelError: '',
    currentRoot: '',
    currentBotName: '',
    modelEnabled: false,
    modelBusy: false,
    confirmRoot: '',
    expandedRoot: '',
    busyRoot: '',
    busyAction: '',
    rootChoices: [],
    selectedRoot: '',
    query: '',
    mode: 'hybrid',
    searching: false,
    searched: false,
    hits: [],
    hitsRoot: '',
    searchMeta: '',
  })

  let pollTimer = null
  let pollEpoch = 0
  let alive = true
  // lastHostModelEnabled 是宿主最近一次给的开关值:Switch 的两向绑定已占用
  // change 事件,只能 watch 状态变化;与宿主值相同的是回写,不是用户拨动。
  let lastHostModelEnabled = false

  function rootsOf(info) {
    const idx = info && info.index ? info.index : {}
    return Array.isArray(idx.roots) ? idx.roots : []
  }

  // rebuildChoices 试搜的 root 只能从当前机器人工作区与已打开列表里选,
  // 不手填路径;当前工作区还没打开时也列出来(标注未打开),由宿主决定
  // 试搜时是否顺带打开。已选 root 消失(被关闭)时回落到当前/第一个。
  function rebuildChoices() {
    const seen = {}
    const out = []
    if (state.currentRoot) {
      seen[state.currentRoot] = true
      let opened = false
      for (const r of state.roots) {
        if (r && r.root === state.currentRoot) opened = true
      }
      out.push({
        root: state.currentRoot,
        tag: opened ? '当前工作区 · 已打开' : '当前工作区 · 未打开',
      })
    }
    for (const r of state.roots) {
      if (r && r.root && !seen[r.root]) {
        seen[r.root] = true
        out.push({ root: r.root, tag: '已打开' })
      }
    }
    state.rootChoices = out
    let stillThere = false
    for (const c of out) {
      if (c.root === state.selectedRoot) stillThere = true
    }
    if (!stillThere) {
      state.selectedRoot = out.length > 0 ? out[0].root : ''
    }
  }

  function applyInfo(info) {
    if (!info || typeof info !== 'object') return false
    state.process = info.process || {}
    state.model = info.model || {}
    const idx = info.index || {}
    state.roots = rootsOf(info)
    state.dataDir = idx.dataDir || ''
    state.modelError = idx.modelError || ''
    state.currentRoot = info.currentRoot || ''
    state.currentBotName = info.currentBotName || ''
    // 开关动作在途时不让轮询把刚拨的开关拨回去;动作完成后再以宿主为准。
    if (!state.modelBusy) {
      lastHostModelEnabled = !!(info.model && info.model.enabled)
      state.modelEnabled = lastHostModelEnabled
    }
    rebuildChoices()
    state.loaded = true
    return true
  }

  async function refresh(silent) {
    try {
      applyInfo(await host.dispatch("host.indexPanel.get", {}))
      if (!silent) state.error = ''
    } catch (e) {
      if (!silent) state.error = errorText(e)
      state.loaded = true
    }
  }

  async function refreshNow() {
    if (state.refreshing) return
    state.refreshing = true
    await refresh(false)
    state.refreshing = false
    if (state.error === '') toast('索引状态已刷新')
  }

  // applyActionResult 动作接口可能回新快照、也可能只回确认;有快照就
  // 直接用,没有就重新拉一次,两种形状都不假设。
  function applyActionResult(result) {
    if (result && typeof result === 'object' && (result.process || result.index)) {
      applyInfo(result)
    } else {
      refresh(true)
    }
  }

  async function onModelToggle(enabled) {
    if (state.modelBusy) return
    lastHostModelEnabled = enabled
    state.modelBusy = true
    state.modelActionError = ''
    try {
      const result = await host.dispatch("host.indexPanel.setModel", { enabled: enabled })
      state.modelBusy = false
      applyActionResult(result)
      toast(enabled ? '语义索引模型已开启' : '语义索引模型已关闭,索引回落到纯 BM25')
    } catch (err) {
      state.modelBusy = false
      state.modelActionError = '切换语义索引模型失败:' + errorText(err)
      refresh(true)
    }
  }

  async function retryModel() {
    if (state.modelBusy) return
    state.modelBusy = true
    state.modelActionError = ''
    try {
      const result = await host.dispatch("host.indexPanel.retryModel", {})
      state.modelBusy = false
      applyActionResult(result)
      toast('已重新开始下载语义索引模型')
    } catch (err) {
      state.modelBusy = false
      state.modelActionError = '重试下载失败:' + errorText(err)
      refresh(true)
    }
  }

  function askRebuild(r) {
    state.confirmRoot = state.confirmRoot === r.root ? '' : r.root
    state.expandedRoot = ''
  }

  function cancelRebuild() {
    state.confirmRoot = ''
  }

  function toggleMore(r) {
    state.expandedRoot = state.expandedRoot === r.root ? '' : r.root
    state.confirmRoot = ''
    state.confirmCloseRoot = ''
  }
  // 关闭索引虽可逆,但会让该工作区检索暂时不可用:内联武装确认。
  let closeTimer = null
  function askCloseRoot(r) {
    state.confirmCloseRoot = r.root
    if (closeTimer !== null) clearTimeout(closeTimer)
    closeTimer = setTimeout(function () { state.confirmCloseRoot = '' }, 15000)
  }
  function disarmCloseRoot() {
    state.confirmCloseRoot = ''
    if (closeTimer !== null) { clearTimeout(closeTimer); closeTimer = null }
  }

  // rootAction 是每行动作的共用壳:忙碌标记、错误明示、成功后刷新。
  async function rootAction(r, action, method, doneText, failText) {
    if (state.busyRoot !== '') return
    state.busyRoot = r.root
    state.busyAction = action
    state.rootError = ''
    disarmCloseRoot()
    try {
      const result = await host.dispatch('host.' + method, { root: r.root })
      state.busyRoot = ''
      state.busyAction = ''
      state.confirmRoot = ''
      state.expandedRoot = ''
      applyActionResult(result)
      toast(doneText)
    } catch (err) {
      state.busyRoot = ''
      state.busyAction = ''
      state.rootErrorRoot = r.root
      state.rootError = failText + ':' + errorText(err)
      refresh(true)
    }
  }

  function rebuildRoot(r) {
    rootAction(r, 'rebuild', 'indexPanel.rebuild', '已开始重建索引', '重建索引失败')
  }

  function closeRoot(r) {
    rootAction(r, 'close', 'indexPanel.closeRoot', '已关闭该工作区索引', '关闭索引失败')
  }

  function openCacheDir(r) {
    rootAction(r, 'cache', 'indexPanel.openCacheDir', '已打开缓存目录', '打开缓存目录失败')
  }

  function chooseRoot(c) {
    state.selectedRoot = c.root
  }

  async function search() {
    if (state.searching) return
    const query = String(state.query || '').trim()
    if (!state.loaded) return
    if (!state.selectedRoot) {
      state.searchError = '没有可试搜的工作区:先在机器人会话里用一次 search_code 打开索引'
      return
    }
    if (query === '') {
      state.searchError = '先输入要试搜的关键词或符号'
      return
    }
    state.searching = true
    state.searchError = ''
    try {
      const result = await host.dispatch("host.indexPanel.search", {
        root: state.selectedRoot,
        query: query,
        mode: state.mode,
        limit: 20,
      })
      const hits = result && Array.isArray(result.hits) ? result.hits : []
      state.hits = hits
      state.hitsRoot = state.selectedRoot
      state.searchMeta = searchMetaText(result)
      state.searched = true
      if (hits.length > 0) toast('找到 ' + hits.length + ' 条结果,点一条复制路径')
    } catch (err) {
      state.hits = []
      state.searchMeta = ''
      state.searched = true
      state.searchError = '试搜失败:' + errorText(err)
    } finally {
      state.searching = false
    }
  }

  async function copyHit(h) {
    if (state.copyBusy !== '') return
    state.copyBusy = hitLoc(h)
    state.searchError = ''
    try {
      await host.dispatch("host.indexPanel.copyPath", {
        root: state.hitsRoot || state.selectedRoot,
        path: h.path,
      })
      toast('已复制路径:' + h.path)
    } catch (err) {
      state.searchError = '复制路径失败:' + errorText(err)
    } finally {
      state.copyBusy = ''
    }
  }

  // ---- 展示派生 ----

  function processLabel() {
    if (!state.loaded) return '正在读取…'
    const p = state.process || {}
    if (p.label) return String(p.label)
    if (p.inBackoff) return '退避中'
    if (p.running) return '运行中'
    const s = String(p.state || '')
    if (s === 'running') return '运行中'
    if (s === 'backoff' || s === 'restarting') return '退避中'
    if (s === 'starting') return '启动中'
    if (s === 'unconfigured') return '未配置'
    if (s === 'idle' || s === 'stopped' || s === 'not-started' || s === '') return '未启动'
    return s
  }

  function processColor() {
    const label = processLabel()
    if (label === '运行中') return theme().successText
    if (label === '退避中' || label === '启动中') return theme().warningText || theme().tertiary
    return theme().tertiary
  }

  function num(v) { const n = Number(v); return isFinite(n) ? n : 0 }
  function processMeta() {
    const p = state.process || {}
    const parts = []
    parts.push('PID ' + (num(p.pid) > 0 ? String(num(p.pid)) : '—'))
    parts.push('协议 ' + (p.protocol ? String(p.protocol) : '—'))
    parts.push('sidecar 版本 ' + (p.version ? String(p.version) : '—'))
    parts.push('重启 ' + num(p.restartCount) + ' 次')
    parts.push('连续崩溃 ' + num(p.consecutiveCrashes) + ' 次')
    return parts.join(' · ')
  }

  function modelStateText() {
    return String((state.model || {}).state || '').toLowerCase()
  }

  function modelDownloading() {
    const m = state.model || {}
    if (modelStateText().indexOf('download') >= 0) return true
    return !!m.enabled && num(m.totalBytes) > 0 && num(m.doneBytes) < num(m.totalBytes) && !modelFailed()
  }

  function modelFailed() {
    const m = state.model || {}
    const s = modelStateText()
    return s.indexOf('fail') >= 0 || s.indexOf('error') >= 0 || !!m.error
  }

  function modelRatio() {
    const m = state.model || {}
    if (num(m.totalBytes) > 0) {
      const r = num(m.doneBytes) / num(m.totalBytes)
      return r < 0 ? 0 : r > 1 ? 1 : r
    }
    // percent 可能是 0-100 也可能是 0-1;没有字节进度时按量级折算。
    const pct = num(m.percent)
    const r = pct > 1 ? pct / 100 : pct
    return r < 0 ? 0 : r > 1 ? 1 : r
  }

  function modelPercentText() {
    return String(Math.round(modelRatio() * 100)) + '%'
  }

  function modelProgressText() {
    const m = state.model || {}
    const parts = []
    if (m.file) parts.push(String(m.file))
    if (num(m.totalBytes) > 0) parts.push(fmtBytes(m.doneBytes) + ' / ' + fmtBytes(m.totalBytes))
    parts.push(modelPercentText())
    return parts.join(' · ')
  }

  function coverageText(r) {
    // coverage 可能是 0-1 分数也可能是 0-100 百分数;按量级折算。
    const c = num(r.coverage)
    const pct = c <= 1 ? c * 100 : c
    return String(Math.round(pct * 10) / 10).replace(/\.0$/, '') + '%'
  }

  function rootStats(r) {
    const parts = []
    parts.push('覆盖率 ' + coverageText(r))
    parts.push('文件 ' + num(r.files))
    parts.push('块 ' + num(r.chunks))
    parts.push('generation ' + num(r.generation))
    parts.push('待处理 ' + num(r.pending))
    if (num(r.refs) > 0) parts.push('引用 ' + num(r.refs))
    return parts.join(' · ')
  }

  function rootCacheLine(r) {
    const parts = []
    parts.push('缓存 ' + fmtBytes(r.cacheBytes))
    parts.push('最近更新 ' + fmtTime(r.updatedAt))
    if (r.model) parts.push('模型 ' + String(r.model))
    return parts.join(' · ')
  }

  function buildRatio(r) {
    if (num(r.buildTotal) <= 0) return 0
    const ratio = num(r.buildDone) / num(r.buildTotal)
    return ratio < 0 ? 0 : ratio > 1 ? 1 : ratio
  }

  function buildText(r) {
    if (num(r.buildTotal) > 0) {
      return '正在构建 ' + num(r.buildDone) + ' / ' + num(r.buildTotal) +
        '(' + Math.round(buildRatio(r) * 100) + '%)'
    }
    return '正在构建…'
  }

  // searchMetaText 是试搜结果所基于的快照状态(sidecar 随结果回传)。
  function searchMetaText(result) {
    if (!result || typeof result !== 'object') return ''
    const parts = []
    if (result.generation !== undefined) parts.push('generation ' + num(result.generation))
    if (result.coverage !== undefined) parts.push('覆盖率 ' + coverageText(result))
    if (result.pending !== undefined) parts.push('待处理 ' + num(result.pending))
    if (result.model) parts.push('模型 ' + String(result.model))
    return parts.length > 0 ? '结果基于快照:' + parts.join(' · ') : ''
  }

  function hitLoc(h) {
    let loc = String(h.path || '')
    if (num(h.line) > 0) {
      loc += ':' + num(h.line)
      if (num(h.endLine) > num(h.line)) loc += '-' + num(h.endLine)
    }
    return loc
  }

  function hitMeta(h) {
    const parts = []
    if (h.symbol) parts.push(String(h.symbol))
    else if (h.kind) parts.push(String(h.kind))
    parts.push('分数 ' + (Math.round(num(h.score) * 1000) / 1000))
    return parts.join(' · ')
  }

  function busyText(r) {
    if (state.busyRoot !== r.root) return ''
    if (state.busyAction === 'rebuild') return '正在发起重建…'
    if (state.busyAction === 'close') return '正在关闭…'
    if (state.busyAction === 'cache') return '正在打开缓存目录…'
    return '处理中…'
  }

  // ---- 轮询:打开页面才启动(约 800ms),关闭/卸载即停,照 rpc-link ----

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
      const info = await host.dispatch("host.indexPanel.get", {})
      if (!alive || my !== pollEpoch) return
      applyInfo(info)
    } catch (_e) {
      // 轮询失败不覆盖用户正在看的提示;下一次请求会重新尝试。
    }
    if (alive && my === pollEpoch) {
      pollTimer = setTimeout(function () { poll(my) }, 800)
    }
  }

  function startPolling() {
    stopPolling()
    const my = pollEpoch
    pollTimer = setTimeout(function () { poll(my) }, 800)
  }

  watch(
    function () { return state.modelEnabled },
    function (enabled) {
      if (enabled !== lastHostModelEnabled) onModelToggle(!!enabled)
    },
  )
  onEvent("plugin.index-panel.session", function () { refresh(true) })
  onEvent("plugin.index-panel.open", function () {
    refresh(false)
    startPolling()
  })
  onEvent("plugin.index-panel.page.close", stopPolling)
  onUnmount(function () {
    alive = false
    stopPolling()
  })
  refresh(false)
  return (
    <Column class="w-full h-full gap-0">
      <ScrollView class="h-full grow min-h-0">
        <Column class="py-4 px-4 gap-4 w-full max-w-[860px]">
          <Row class="gap-2 items-center">
            <Text tooltip="ada_index 进程、语义模型与各工作区索引状态 · 增量更新，不全量重建" class="text-[13px] truncate grow basis-0 min-w-0 text-muted">

            ada_index 进程、语义模型与各工作区索引状态 · 增量更新，不全量重建

            </Text>
            <Button disabled={!state.loaded || state.refreshing} onClick={refreshNow}>{state.refreshing ? '刷新中…' : '刷新'}</Button>
          </Row>
          <Show when={state.error !== ''}>
            <Text class="text-[13px] text-error-text">{state.error}</Text>
          </Show>
          <Column class="gap-2.5">
            <Row class="gap-2 items-center">
              <Icon name="search" class="text-[14px] text-tertiary" />
              <Text class="text-[13px] font-semibold truncate text-fg">索引进程</Text>
              <Text class="text-[13px] font-semibold" style={{ color: processColor() }}>{processLabel()}</Text>
              <Spacer />
              <Show when={state.currentBotName !== ''}>
                <Text tooltip={'当前机器人:' + state.currentBotName} class="text-[12px] truncate text-tertiary">

              当前机器人:
                {state.currentBotName}
              </Text>
              </Show>
            </Row>
            <Divider class="text-divider" />
            <Text class="text-[12px] text-muted">{processMeta()}</Text>
            <Show when={state.process.detail}>
              <Text class="text-[12px] text-tertiary">{state.process.detail}</Text>
            </Show>
            <Show when={state.process.inBackoff && state.process.backoffUntil}>
              <Text class="text-[12px] text-tertiary">

            崩溃退避中,预计 
              {fmtTime(state.process.backoffUntil)}
               后重试

            </Text>
            </Show>
            <Show when={state.process.lastExitError}>
              <Text class="text-[13px] text-error-text">

            最近退出错误:
              {state.process.lastExitError}
            </Text>
            </Show>
            <Show when={state.process.lastExitAt}>
              <Text class="text-[12px] text-tertiary">

            最近退出时间:
              {fmtTime(state.process.lastExitAt)}
            </Text>
            </Show>
            <Show when={!state.process.running && !state.process.inBackoff}>
              <Text class="text-[12px] text-tertiary">

            进程未启动时不占用资源;机器人会话首次 search_code 时会自动拉起。

            </Text>
            </Show>
            <Divider class="text-divider" />
            <Row class="gap-2 items-center">
              <Column class="grow basis-0 min-w-0 gap-0.5">
                <Text class="text-[13px] font-semibold truncate text-fg">语义索引模型</Text>
                <Text class="text-[12px] text-tertiary">

                开启后下载 potion-code-16M-v2(约 33MB,支持断点续传),索引可做语义检索;关闭时纯 BM25 关键词检索。

                </Text>
              </Column>
              <Switch label="语义索引模型" tooltip="语义索引模型开关" disabled={!state.loaded || state.modelBusy} checked={state.modelEnabled} onChange={(v) => { state.modelEnabled = v }} />
            </Row>
            <Show when={state.model.label}>
              <Text class="text-[12px] text-tertiary">
              模型状态:
              {state.model.label}
            </Text>
            </Show>
            <Show when={state.modelBusy}>
              <Text class="text-[12px] text-tertiary">正在应用模型开关…</Text>
            </Show>
            <Show when={state.modelActionError !== ''}>
              <Text class="text-[13px] text-error-text">{state.modelActionError}</Text>
            </Show>
            <Show when={modelDownloading()}>
              <Column class="gap-1">
              <Row class="gap-2 items-center">
                <ProgressBar value={modelRatio()} class="grow" />
                <Text class="text-[12px] text-tertiary">{modelProgressText()}</Text>
              </Row>
            </Column>
            </Show>
            <Show when={state.model.error}>
              <Text class="text-[13px] text-error-text">

            模型下载失败:
              {state.model.error}
            </Text>
            </Show>
            <Show when={state.modelError !== '' && state.modelError !== state.model.error}>
              <Text class="text-[13px] text-error-text">

            索引模型错误:
              {state.modelError}
            </Text>
            </Show>
            <Show when={modelFailed() && state.modelEnabled}>
              <Row class="gap-2 items-center">
              <Button disabled={!state.loaded || state.modelBusy} onClick={retryModel}>{state.modelBusy ? '处理中…' : '重试下载'}</Button>
            </Row>
            </Show>
            <Show when={state.model.dir}>
              <Text tooltip={'模型目录:' + state.model.dir} class="text-[12px] truncate text-tertiary">
              模型目录:
              {state.model.dir}
            </Text>
            </Show>
            <Show when={state.dataDir !== ''}>
              <Text tooltip={'索引数据目录:' + state.dataDir} class="text-[12px] truncate text-tertiary">
              索引数据目录:
              {state.dataDir}
            </Text>
            </Show>
          </Column>
          <Column class="gap-2.5">
            <Row class="gap-2 items-center">
              <Icon name="folder" class="text-[14px] text-tertiary" />
              <Text class="text-[13px] font-semibold truncate text-fg">工作区索引</Text>
              <Text class="text-[12px] text-tertiary">
                已打开 
                {state.roots.length}
                 个
              </Text>
            </Row>
            <Divider class="text-divider" />
            <Show when={state.loaded && state.roots.length === 0}>
              <Text class="text-[12px] text-tertiary">

            还没有已打开的工作区索引。机器人会话首次 search_code 时会自动打开当前工作区,之后会出现在这里。

            </Text>
            </Show>
            <For each={state.roots} key={(r) => r.root}>
              {(r) => (
                <Column class="gap-1.5 py-[9px] px-2 rounded-md hover:bg-fill-hover">
              <Text tooltip={r.root} class="text-[13px] font-semibold truncate text-fg">{r.root}</Text>
              <Text class="text-[12px] text-tertiary">{rootStats(r)}</Text>
              <Text class="text-[12px] text-tertiary">{rootCacheLine(r)}</Text>
              <Show when={r.cacheDir}>
                <Text tooltip={'缓存目录:' + r.cacheDir} class="text-[12px] truncate text-tertiary">
                缓存目录:
                {r.cacheDir}
              </Text>
              </Show>
              <Show when={r.building}>
                <Column class="gap-1">
                <Row class="gap-2 items-center">
                  <ProgressBar value={buildRatio(r)} class="grow" />
                  <Text class="text-[12px] text-tertiary">{buildText(r)}</Text>
                </Row>
              </Column>
              </Show>
              <Row class="gap-2 items-center flex-wrap">
                <Button disabled={!state.loaded || state.busyRoot !== ''} onClick={() => { askRebuild(r) }}>重建索引</Button>
                <Button disabled={!state.loaded || state.busyRoot !== ''} onClick={() => { toggleMore(r) }}>更多操作</Button>
                <Show when={busyText(r) !== ''}>
                  <Text class="text-[12px] text-tertiary">{busyText(r)}</Text>
                </Show>
              </Row>
              <Show when={state.rootErrorRoot === r.root && state.rootError !== ''}>
                <Text class="text-[12px] text-error-text">{state.rootError}</Text>
              </Show>
              <Show when={state.confirmRoot === r.root}>
                <Column class="gap-2 pt-1.5 px-0 pb-1">
                <Text class="text-[13px] text-fg">

                确定重建这个工作区的索引吗?重建期间检索结果可能不完整,缓存会重新生成。

                </Text>
                <Row class="gap-2 items-center">
                  <PrimaryButton disabled={state.busyRoot !== ''} onClick={() => { rebuildRoot(r) }}>{state.busyRoot === r.root ? '处理中…' : '确认重建'}</PrimaryButton>
                  <Button disabled={state.busyRoot !== ''} onClick={cancelRebuild}>取消</Button>
                </Row>
              </Column>
              </Show>
              <Show when={state.expandedRoot === r.root}>
                <Column class="gap-2 pt-1.5 px-0 pb-1">
                <Row class="gap-2 items-center flex-wrap">
                  <Show when={state.confirmCloseRoot !== r.root}>
                    <Button disabled={state.busyRoot !== ''} onClick={() => { askCloseRoot(r) }}>关闭索引</Button>
                  </Show>
                  <Show when={state.confirmCloseRoot === r.root}>
                    <Button disabled={state.busyRoot !== ''} onClick={() => { closeRoot(r) }}>确认关闭</Button>
                    <Button disabled={state.busyRoot !== ''} onClick={disarmCloseRoot}>取消</Button>
                  </Show>
                  <Button disabled={state.busyRoot !== ''} onClick={() => { openCacheDir(r) }}>打开缓存目录</Button>
                </Row>
                <Text class="text-[12px] text-tertiary">

                关闭只是让索引进程放下这个工作区,缓存保留;下次 search_code 会重新打开。

                </Text>
              </Column>
              </Show>
              <Divider class="text-divider" />
            </Column>
              )}
            </For>
          </Column>
          <Column class="gap-2.5">
            <Row class="gap-2 items-center">
              <Icon name="search" class="text-[14px] text-tertiary" />
              <Text class="text-[13px] font-semibold truncate text-fg">试搜</Text>
              <Text tooltip="hybrid 混合 · bm25 关键词 · vector 语义" class="text-[12px] truncate grow basis-0 min-w-0 text-tertiary">

              hybrid 混合 · bm25 关键词 · vector 语义

              </Text>
            </Row>
            <Divider class="text-divider" />
            <Text class="text-[13px] font-semibold text-fg">工作区</Text>
            <Show when={!state.loaded}>
              <Text class="text-[12px] text-tertiary">正在读取工作区索引…</Text>
            </Show>
            <Show when={state.loaded && state.rootChoices.length === 0}>
              <Text class="text-[12px] text-tertiary">

            没有可试搜的工作区:先在机器人会话里用一次 search_code 打开索引。

            </Text>
            </Show>
            <For each={state.rootChoices} key={(c) => c.root}>
              {(c) => (
                <Column role="button" focusable disabled={!state.loaded || state.searching} label={c.root} selected={state.selectedRoot === c.root} onClick={() => { chooseRoot(c) }} class={() => "gap-0.5 p-2 rounded-md cursor-pointer" + ((state.selectedRoot === c.root) ? " bg-fill-selected" : " bg-panel") + " hover:bg-fill-hover"}>
              <Row class="gap-1.5 items-center">
                <Show when={state.selectedRoot === c.root}>
                  <Icon name="check" class="text-[13px] text-success-text" />
                </Show>
                <Show when={state.selectedRoot !== c.root}>
                  <Icon name="circle" class="text-[12px] text-tertiary" />
                </Show>
                <Text tooltip={c.root} class="text-[13px] truncate grow basis-0 min-w-0 text-fg">{c.root}</Text>
                <Text class="text-[12px] text-tertiary">{c.tag}</Text>
              </Row>
            </Column>
              )}
            </For>
            <Text class="text-[13px] font-semibold text-fg">模式</Text>
            <Segmented label="试搜模式" tooltip="试搜模式：hybrid 混合 / bm25 关键词 / vector 语义" disabled={!state.loaded || state.searching} options="hybrid,bm25,vector" value={state.mode} onChange={(v) => { state.mode = v }} />
            <Row class="gap-2 items-center flex-wrap">
              <TextInput label="搜索关键词或符号" placeholder="输入关键词或符号,如 search_code" disabled={!state.loaded || state.searching} value={state.query} onChange={(v) => { state.query = v }} onSubmit={search} class="grow basis-[200px] min-w-0" />
              <PrimaryButton disabled={!state.loaded || state.searching} onClick={search}>{state.searching ? '搜索中…' : '试搜'}</PrimaryButton>
            </Row>
            <Show when={state.searchError !== ''}>
              <Text class="text-[13px] text-error-text">{state.searchError}</Text>
            </Show>
            <Show when={state.searchMeta !== ''}>
              <Text class="text-[12px] text-tertiary">{state.searchMeta}</Text>
            </Show>
            <Show when={state.searched && !state.searching && state.hits.length === 0}>
              <Text class="text-[12px] text-tertiary">

            未找到匹配结果。可以换个关键词,或确认该工作区索引已构建完成。

            </Text>
            </Show>
            <For each={state.hits} key={(h) => hitLoc(h)}>
              {(h) => (
                <Column role="button" focusable disabled={state.copyBusy !== ''} label={hitLoc(h)} onClick={() => { copyHit(h) }} class="gap-[3px] p-2 rounded-md cursor-pointer hover:bg-fill-hover">
              <Row class="gap-2 items-center flex-wrap">
                <Text tooltip={hitLoc(h)} class="text-[13px] font-semibold truncate grow basis-0 min-w-0 text-fg">{hitLoc(h)}</Text>
                <Text class="text-[12px] text-tertiary">{hitMeta(h)}</Text>
              </Row>
              <Show when={h.snippet}>
                <Text class="text-[12px] text-tertiary" style={{ maxLines: 3 }}>{h.snippet}</Text>
              </Show>
              <Text class="text-[12px] text-tertiary">点击复制路径</Text>
              <Divider class="text-divider" />
            </Column>
              )}
            </For>
          </Column>
        </Column>
      </ScrollView>
    </Column>
  )
}

