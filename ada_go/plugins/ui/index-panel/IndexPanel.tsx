import { Button, Column, Divider, For, Icon, PrimaryButton, ProgressBar, Row, ScrollView, Segmented, Show, Spacer, Switch, Text, TextInput, onUnmount, reactive, watch } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function IndexPanel(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    loaded: false,
    error: '',
    notice: '',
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

  function refreshNow() {
    state.notice = ''
    refresh(false)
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
    state.error = ''
    state.notice = ''
    try {
      const result = await host.dispatch("host.indexPanel.setModel", { enabled: enabled })
      state.modelBusy = false
      applyActionResult(result)
      state.notice = enabled ? '语义索引模型已开启' : '语义索引模型已关闭,索引回落到纯 BM25'
    } catch (err) {
      state.modelBusy = false
      state.error = '切换语义索引模型失败:' + errorText(err)
      refresh(true)
    }
  }

  async function retryModel() {
    if (state.modelBusy) return
    state.modelBusy = true
    state.error = ''
    state.notice = ''
    try {
      const result = await host.dispatch("host.indexPanel.retryModel", {})
      state.modelBusy = false
      applyActionResult(result)
      state.notice = '已重新开始下载语义索引模型'
    } catch (err) {
      state.modelBusy = false
      state.error = '重试下载失败:' + errorText(err)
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
  }

  // rootAction 是每行动作的共用壳:忙碌标记、错误明示、成功后刷新。
  async function rootAction(r, action, method, doneText, failText) {
    if (state.busyRoot !== '') return
    state.busyRoot = r.root
    state.busyAction = action
    state.error = ''
    state.notice = ''
    try {
      const result = await host.dispatch('host.' + method, { root: r.root })
      state.busyRoot = ''
      state.busyAction = ''
      state.confirmRoot = ''
      state.expandedRoot = ''
      applyActionResult(result)
      state.notice = doneText
    } catch (err) {
      state.busyRoot = ''
      state.busyAction = ''
      state.error = failText + ':' + errorText(err)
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
    if (!state.selectedRoot) {
      state.error = '没有可试搜的工作区:先在机器人会话里用一次 search_code 打开索引'
      return
    }
    if (query === '') {
      state.error = '先输入要试搜的关键词或符号'
      return
    }
    state.searching = true
    state.error = ''
    state.notice = ''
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
      state.notice = hits.length > 0 ? '找到 ' + hits.length + ' 条结果,点一条复制路径' : ''
    } catch (err) {
      state.hits = []
      state.searchMeta = ''
      state.searched = true
      state.error = '试搜失败:' + errorText(err)
    } finally {
      state.searching = false
    }
  }

  async function copyHit(h) {
    state.error = ''
    try {
      await host.dispatch("host.indexPanel.copyPath", {
        root: state.hitsRoot || state.selectedRoot,
        path: h.path,
      })
      state.notice = '已复制路径:' + h.path
    } catch (err) {
      state.notice = ''
      state.error = '复制路径失败:' + errorText(err)
    }
  }

  // ---- 展示派生 ----

  function processLabel() {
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
    <Column style={{ width: "fill", height: "fill", gap: 0 }}>
      <ScrollView style={{ height: "fill", flexGrow: 1, minHeight: 0 }}>
        <Column style={{ padding: "16,24", gap: 16 }}>
          <Row style={{ gap: 8, alignItems: "center" }}>
            <Text style={{ fontSize: 13, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().muted }}>

            ada_index 进程、语义模型与各工作区索引状态 · 增量更新，不全量重建

            </Text>
            <Button onClick={refreshNow}>刷新</Button>
          </Row>
          <Show when={state.error !== ''}>
            <Text style={{ fontSize: 13, color: theme().errorText }}>{state.error}</Text>
          </Show>
          <Show when={state.notice !== ''}>
            <Text style={{ fontSize: 13, color: theme().successText }}>{state.notice}</Text>
          </Show>
          <Column style={{ gap: 10 }}>
            <Row style={{ gap: 8, alignItems: "center" }}>
              <Icon name="search" style={{ fontSize: 14, color: theme().tertiary }} />
              <Text style={{ fontSize: 13, fontWeight: 600, singleLine: true, color: theme().fg }}>索引进程</Text>
              <Text style={{ fontSize: 12, fontWeight: 600, color: processColor() }}>{processLabel()}</Text>
              <Spacer />
              <Show when={state.currentBotName !== ''}>
                <Text style={{ fontSize: 12, singleLine: true, color: theme().tertiary }}>

              当前机器人:
                {state.currentBotName}
              </Text>
              </Show>
            </Row>
            <Divider style={{ color: theme().divider }} />
            <Text style={{ fontSize: 12, color: theme().muted }}>{processMeta()}</Text>
            <Show when={state.process.detail}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>{state.process.detail}</Text>
            </Show>
            <Show when={state.process.inBackoff && state.process.backoffUntil}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>

            崩溃退避中,预计 
              {fmtTime(state.process.backoffUntil)}
               后重试

            </Text>
            </Show>
            <Show when={state.process.lastExitError}>
              <Text style={{ fontSize: 12, color: theme().errorText }}>

            最近退出错误:
              {state.process.lastExitError}
            </Text>
            </Show>
            <Show when={state.process.lastExitAt}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>

            最近退出时间:
              {fmtTime(state.process.lastExitAt)}
            </Text>
            </Show>
            <Show when={!state.process.running && !state.process.inBackoff}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>

            进程未启动时不占用资源;机器人会话首次 search_code 时会自动拉起。

            </Text>
            </Show>
            <Divider style={{ color: theme().divider }} />
            <Row style={{ gap: 8, alignItems: "center" }}>
              <Column style={{ flexGrow: 1, flexBasis: 0, minWidth: 0, gap: 2 }}>
                <Text style={{ fontSize: 13, fontWeight: 600, singleLine: true, color: theme().fg }}>语义索引模型</Text>
                <Text style={{ fontSize: 12, color: theme().tertiary }}>

                开启后下载 potion-code-16M-v2(约 33MB,支持断点续传),索引可做语义检索;关闭时纯 BM25 关键词检索。

                </Text>
              </Column>
              <Switch checked={state.modelEnabled} onChange={(v) => { state.modelEnabled = v }} />
            </Row>
            <Show when={state.model.label}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>
              模型状态:
              {state.model.label}
            </Text>
            </Show>
            <Show when={state.modelBusy}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>正在应用模型开关…</Text>
            </Show>
            <Show when={modelDownloading()}>
              <Column style={{ gap: 4 }}>
              <Row style={{ gap: 8, alignItems: "center" }}>
                <ProgressBar value={modelRatio()} style={{ flexGrow: 1 }} />
                <Text style={{ fontSize: 12, color: theme().tertiary }}>{modelProgressText()}</Text>
              </Row>
            </Column>
            </Show>
            <Show when={state.model.error}>
              <Text style={{ fontSize: 12, color: theme().errorText }}>

            模型下载失败:
              {state.model.error}
            </Text>
            </Show>
            <Show when={state.modelError !== '' && state.modelError !== state.model.error}>
              <Text style={{ fontSize: 12, color: theme().errorText }}>

            索引模型错误:
              {state.modelError}
            </Text>
            </Show>
            <Show when={modelFailed() && state.modelEnabled}>
              <Row style={{ gap: 8, alignItems: "center" }}>
              <Button onClick={retryModel}>重试下载</Button>
              <Show when={state.modelBusy}>
                <Text style={{ fontSize: 12, color: theme().tertiary }}>处理中…</Text>
              </Show>
            </Row>
            </Show>
            <Show when={state.model.dir}>
              <Text style={{ fontSize: 11, singleLine: true, color: theme().tertiary }}>
              模型目录:
              {state.model.dir}
            </Text>
            </Show>
            <Show when={state.dataDir !== ''}>
              <Text style={{ fontSize: 11, singleLine: true, color: theme().tertiary }}>
              索引数据目录:
              {state.dataDir}
            </Text>
            </Show>
          </Column>
          <Column style={{ gap: 10 }}>
            <Row style={{ gap: 8, alignItems: "center" }}>
              <Icon name="folder" style={{ fontSize: 14, color: theme().tertiary }} />
              <Text style={{ fontSize: 13, fontWeight: 600, singleLine: true, color: theme().fg }}>工作区索引</Text>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>
                已打开 
                {state.roots.length}
                 个
              </Text>
            </Row>
            <Divider style={{ color: theme().divider }} />
            <Show when={state.loaded && state.roots.length === 0}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>

            还没有已打开的工作区索引。机器人会话首次 search_code 时会自动打开当前工作区,之后会出现在这里。

            </Text>
            </Show>
            <For each={state.roots} key={(r) => r.root}>
              {(r) => (
                <Column style={{ gap: 6, padding: "9,8", borderRadius: 6, hover: { background: theme().fillHover } }}>
              <Text style={{ fontSize: 13, fontWeight: 600, singleLine: true, color: theme().fg }}>{r.root}</Text>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>{rootStats(r)}</Text>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>{rootCacheLine(r)}</Text>
              <Show when={r.cacheDir}>
                <Text style={{ fontSize: 11, singleLine: true, color: theme().tertiary }}>
                缓存目录:
                {r.cacheDir}
              </Text>
              </Show>
              <Show when={r.building}>
                <Column style={{ gap: 4 }}>
                <Row style={{ gap: 8, alignItems: "center" }}>
                  <ProgressBar value={buildRatio(r)} style={{ flexGrow: 1 }} />
                  <Text style={{ fontSize: 12, color: theme().tertiary }}>{buildText(r)}</Text>
                </Row>
              </Column>
              </Show>
              <Row style={{ gap: 8, alignItems: "center" }}>
                <Button onClick={() => { askRebuild(r) }}>重建索引</Button>
                <Button onClick={() => { toggleMore(r) }}>更多操作</Button>
                <Show when={busyText(r) !== ''}>
                  <Text style={{ fontSize: 12, color: theme().tertiary }}>{busyText(r)}</Text>
                </Show>
              </Row>
              <Show when={state.confirmRoot === r.root}>
                <Column style={{ gap: 8, padding: "6,0,4,0" }}>
                <Text style={{ fontSize: 12, color: theme().fg }}>

                确定重建这个工作区的索引吗?重建期间检索结果可能不完整,缓存会重新生成。

                </Text>
                <Row style={{ gap: 8, alignItems: "center" }}>
                  <PrimaryButton onClick={() => { rebuildRoot(r) }}>确认重建</PrimaryButton>
                  <Button onClick={cancelRebuild}>取消</Button>
                </Row>
              </Column>
              </Show>
              <Show when={state.expandedRoot === r.root}>
                <Column style={{ gap: 8, padding: "6,0,4,0" }}>
                <Row style={{ gap: 8, alignItems: "center" }}>
                  <Button onClick={() => { closeRoot(r) }}>关闭索引</Button>
                  <Button onClick={() => { openCacheDir(r) }}>打开缓存目录</Button>
                </Row>
                <Text style={{ fontSize: 11, color: theme().tertiary }}>

                关闭只是让索引进程放下这个工作区,缓存保留;下次 search_code 会重新打开。

                </Text>
              </Column>
              </Show>
              <Divider style={{ color: theme().divider }} />
            </Column>
              )}
            </For>
          </Column>
          <Column style={{ gap: 10 }}>
            <Row style={{ gap: 8, alignItems: "center" }}>
              <Icon name="search" style={{ fontSize: 14, color: theme().tertiary }} />
              <Text style={{ fontSize: 13, fontWeight: 600, singleLine: true, color: theme().fg }}>试搜</Text>
              <Text style={{ fontSize: 12, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().tertiary }}>

              hybrid 混合 · bm25 关键词 · vector 语义

              </Text>
            </Row>
            <Divider style={{ color: theme().divider }} />
            <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>工作区</Text>
            <Show when={state.rootChoices.length === 0}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>

            没有可试搜的工作区:先在机器人会话里用一次 search_code 打开索引。

            </Text>
            </Show>
            <For each={state.rootChoices} key={(c) => c.root}>
              {(c) => (
                <Column role="button" focusable label={c.root} selected={state.selectedRoot === c.root} onClick={() => { chooseRoot(c) }} style={{ gap: 2, padding: "8,8", borderRadius: 6, cursor: "pointer", background: state.selectedRoot === c.root ? theme().fillSelected : theme().panel, hover: { background: theme().fillHover } }}>
              <Row style={{ gap: 6, alignItems: "center" }}>
                <Show when={state.selectedRoot === c.root}>
                  <Icon name="check" style={{ fontSize: 12, color: theme().successText }} />
                </Show>
                <Show when={state.selectedRoot !== c.root}>
                  <Icon name="circle" style={{ fontSize: 12, color: theme().tertiary }} />
                </Show>
                <Text style={{ fontSize: 12, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().fg }}>{c.root}</Text>
                <Text style={{ fontSize: 11, color: theme().tertiary }}>{c.tag}</Text>
              </Row>
            </Column>
              )}
            </For>
            <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>模式</Text>
            <Segmented options="hybrid,bm25,vector" value={state.mode} onChange={(v) => { state.mode = v }} />
            <Row style={{ gap: 8, alignItems: "center" }}>
              <TextInput placeholder="输入关键词或符号,如 search_code" value={state.query} onChange={(v) => { state.query = v }} onSubmit={search} style={{ flexGrow: 1 }} />
              <PrimaryButton onClick={search}>试搜</PrimaryButton>
            </Row>
            <Show when={state.searching}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>正在搜索…</Text>
            </Show>
            <Show when={state.searchMeta !== ''}>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>{state.searchMeta}</Text>
            </Show>
            <Show when={state.searched && !state.searching && state.hits.length === 0}>
              <Text style={{ fontSize: 12, color: theme().tertiary }}>

            未找到匹配结果。可以换个关键词,或确认该工作区索引已构建完成。

            </Text>
            </Show>
            <For each={state.hits} key={(h) => hitLoc(h)}>
              {(h) => (
                <Column role="button" focusable label={hitLoc(h)} onClick={() => { copyHit(h) }} style={{ gap: 3, padding: "8,8", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}>
              <Row style={{ gap: 8, alignItems: "center" }}>
                <Text style={{ fontSize: 12, fontWeight: 600, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().fg }}>{hitLoc(h)}</Text>
                <Text style={{ fontSize: 11, color: theme().tertiary }}>{hitMeta(h)}</Text>
              </Row>
              <Show when={h.snippet}>
                <Text style={{ fontSize: 12, maxLines: 3, color: theme().tertiary }}>{h.snippet}</Text>
              </Show>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>点击复制路径</Text>
              <Divider style={{ color: theme().divider }} />
            </Column>
              )}
            </For>
          </Column>
        </Column>
      </ScrollView>
    </Column>
  )
}

