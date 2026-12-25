import { reactive, watch, onUnmount } from 'ada:surface'

// 项目索引面板:纯 UI 插件,只经 host.indexPanel.* 读宿主快照与发动作,
// 不自己起进程、不读磁盘。语义模型开关的唯一入口在这里(设置页不再重复)。
// 危险操作(重建)行内展开确认,不用弹窗;次要操作行内展开,窄窗纵向堆叠。

function errorText(e) {
  if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
  return String(e)
}

function num(v) {
  const n = Number(v)
  return isFinite(n) ? n : 0
}

function fmtBytes(v) {
  const n = num(v)
  if (n <= 0) return '0 B'
  if (n < 1024) return String(Math.round(n)) + ' B'
  if (n < 1024 * 1024) return (n / 1024).toFixed(1).replace(/\.0$/, '') + ' KiB'
  if (n < 1024 * 1024 * 1024) return (n / 1024 / 1024).toFixed(1).replace(/\.0$/, '') + ' MiB'
  return (n / 1024 / 1024 / 1024).toFixed(2).replace(/0$/, '').replace(/\.0$/, '') + ' GiB'
}

// fmtTime 把宿主给的时间收成可读形态:updatedAt 是 Unix 毫秒数,
// 进程的 backoffUntil/lastExitAt 是 RFC3339 串(T 与时区尾巴去掉);
// 宿主已格式化的串原样透传。
function fmtTime(v) {
  if (v === null || v === undefined || v === '' || v === 0) return '—'
  if (typeof v === 'number') {
    try {
      const d = new Date(v)
      const pad = function (n) { return (n < 10 ? '0' : '') + n }
      return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()) +
        ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds())
    } catch (_e) {
      return String(v)
    }
  }
  let s = String(v)
  const t = s.indexOf('T')
  if (t > 0) {
    s = s.slice(0, t) + ' ' + s.slice(t + 1)
    s = s.replace(/\.\d+/, '').replace(/Z$/, '').replace(/[+-]\d{2}:\d{2}$/, '')
  }
  return s
}

export default {
  name: 'IndexPanel',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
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
    // lastHostModelEnabled 是宿主最近一次给的开关值:Switch 的 a-model 已占用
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

    function refresh(silent) {
      try {
        applyInfo(ctx.api.call('host', 'indexPanel.get', {}))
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
        const result = await ctx.api.callAsync('host', 'indexPanel.setModel', { enabled: enabled })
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
        const result = await ctx.api.callAsync('host', 'indexPanel.retryModel', {})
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
        const result = await ctx.api.callAsync('host', method, { root: r.root })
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
        const result = await ctx.api.callAsync('host', 'indexPanel.search', {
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
        await ctx.api.callAsync('host', 'indexPanel.copyPath', {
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
      if (label === '运行中') return theme.successText || theme.fg
      if (label === '退避中' || label === '启动中') return theme.warningText || theme.tertiary
      return theme.tertiary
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
        const info = await ctx.api.callAsync('host', 'indexPanel.get', {})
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
    ctx.on('session', function () { refresh(true) })
    ctx.on('open', function () {
      refresh(false)
      startPolling()
    })
    ctx.on('page.close', stopPolling)
    onUnmount(function () {
      alive = false
      stopPolling()
    })
    refresh(false)

    return {
      state, theme, refreshNow, retryModel,
      askRebuild, cancelRebuild, toggleMore, rebuildRoot, closeRoot, openCacheDir,
      chooseRoot, search, copyHit,
      processLabel, processColor, processMeta,
      modelDownloading, modelFailed, modelRatio, modelProgressText,
      rootStats, rootCacheLine, buildRatio, buildText, hitLoc, hitMeta, busyText,
      fmtTime,
    }
  },
}

export const template = (
<Column fill gap="0" padding="16,22,14,22">
    <Row gap="10" align="center">
      <Icon name="folder" font-size="18" a-bind:color={theme.tertiary} />
      <Text font-size="20" font-weight="600" single-line a-bind:color={theme.fg}>项目索引</Text>
      <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>
        ada_index 进程、语义模型与各工作区索引状态
      </Text>
      <Button a-on:click={refreshNow}>刷新</Button>
    </Row>
    <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B4444C'} padding="6,0,0,0">{state.error}</Text>
    <Text a-if={state.notice !== ''} font-size="12" a-bind:color={theme.successText || theme.tertiary} padding="6,0,0,0">{state.notice}</Text>

    <Scroll fill-y grow min-height="0" radius="10" border="1"
            a-bind:border-color={theme.border} a-bind:background={theme.panel}>
      <Column padding="12" gap="10">

        <Column gap="8" padding="10,12" radius="8" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Icon name="search" font-size="14" a-bind:color={theme.tertiary} />
            <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>索引进程</Text>
            <Text font-size="12" font-weight="600" a-bind:color={processColor()}>{processLabel()}</Text>
            <Spacer />
            <Text a-if={state.currentBotName !== ''} font-size="12" single-line a-bind:color={theme.tertiary}>
              当前机器人:{state.currentBotName}
            </Text>
          </Row>
          <Text font-size="12" a-bind:color={theme.tertiary}>{processMeta()}</Text>
          <Text a-if={state.process.detail} font-size="12" a-bind:color={theme.tertiary}>{state.process.detail}</Text>
          <Text a-if={state.process.inBackoff && state.process.backoffUntil} font-size="12" a-bind:color={theme.tertiary}>
            崩溃退避中,预计 {fmtTime(state.process.backoffUntil)} 后重试
          </Text>
          <Text a-if={state.process.lastExitError} font-size="12" a-bind:color={theme.errorText || '#B4444C'}>
            最近退出错误:{state.process.lastExitError}
          </Text>
          <Text a-if={state.process.lastExitAt} font-size="12" a-bind:color={theme.tertiary}>
            最近退出时间:{fmtTime(state.process.lastExitAt)}
          </Text>
          <Text a-if={!state.process.running && !state.process.inBackoff} font-size="12" a-bind:color={theme.tertiary}>
            进程未启动时不占用资源;机器人会话首次 search_code 时会自动拉起。
          </Text>

          <Divider a-bind:color={theme.border} />

          <Row gap="8" align="center">
            <Column grow basis="0" min-width="0" gap="2">
              <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>语义索引模型</Text>
              <Text font-size="12" a-bind:color={theme.tertiary}>
                开启后下载 potion-code-16M-v2(约 33MB,支持断点续传),索引可做语义检索;关闭时纯 BM25 关键词检索。
              </Text>
            </Column>
            <Switch a-model={state.modelEnabled} />
          </Row>
          <Text a-if={state.model.label} font-size="12" a-bind:color={theme.tertiary}>模型状态:{state.model.label}</Text>
          <Text a-if={state.modelBusy} font-size="12" a-bind:color={theme.tertiary}>正在应用模型开关…</Text>
          <Column a-if={modelDownloading()} gap="4">
            <Row gap="8" align="center">
              <Progress a-bind:value={modelRatio()} grow />
              <Text font-size="12" a-bind:color={theme.tertiary}>{modelProgressText()}</Text>
            </Row>
          </Column>
          <Text a-if={state.model.error} font-size="12" a-bind:color={theme.errorText || '#B4444C'}>
            模型下载失败:{state.model.error}
          </Text>
          <Text a-if={state.modelError !== '' && state.modelError !== state.model.error} font-size="12"
                a-bind:color={theme.errorText || '#B4444C'}>
            索引模型错误:{state.modelError}
          </Text>
          <Row a-if={modelFailed() && state.modelEnabled} gap="8" align="center">
            <Button a-on:click={retryModel}>重试下载</Button>
            <Text a-if={state.modelBusy} font-size="12" a-bind:color={theme.tertiary}>处理中…</Text>
          </Row>
          <Text a-if={state.model.dir} font-size="11" single-line a-bind:color={theme.tertiary}>模型目录:{state.model.dir}</Text>
          <Text a-if={state.dataDir !== ''} font-size="11" single-line a-bind:color={theme.tertiary}>索引数据目录:{state.dataDir}</Text>
        </Column>

        <Column gap="8" padding="10,12" radius="8" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Icon name="folder" font-size="14" a-bind:color={theme.tertiary} />
            <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>工作区索引</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>已打开 {state.roots.length} 个</Text>
          </Row>
          <Text a-if={state.loaded && state.roots.length === 0} font-size="12" a-bind:color={theme.tertiary}>
            还没有已打开的工作区索引。机器人会话首次 search_code 时会自动打开当前工作区,之后会出现在这里。
          </Text>
          <Column a-for="r in state.roots" a-key={r.root} gap="6" padding="10,12" radius="8"
                  border="1" a-bind:border-color={theme.border} a-bind:background={theme.panel}>
            <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>{r.root}</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>{rootStats(r)}</Text>
            <Text font-size="12" a-bind:color={theme.tertiary}>{rootCacheLine(r)}</Text>
            <Text a-if={r.cacheDir} font-size="11" single-line a-bind:color={theme.tertiary}>缓存目录:{r.cacheDir}</Text>
            <Column a-if={r.building} gap="4">
              <Row gap="8" align="center">
                <Progress a-bind:value={buildRatio(r)} grow />
                <Text font-size="12" a-bind:color={theme.tertiary}>{buildText(r)}</Text>
              </Row>
            </Column>
            <Row gap="8" align="center">
              <Button a-on:click={askRebuild(r)}>重建索引</Button>
              <Button a-on:click={toggleMore(r)}>更多操作</Button>
              <Text a-if={busyText(r) !== ''} font-size="12" a-bind:color={theme.tertiary}>{busyText(r)}</Text>
            </Row>
            <Column a-if={state.confirmRoot === r.root} gap="6" padding="8,10" radius="8" border="1"
                    a-bind:border-color={theme.border} a-bind:background={theme.bg}>
              <Text font-size="12" a-bind:color={theme.fg}>
                确定重建这个工作区的索引吗?重建期间检索结果可能不完整,缓存会重新生成。
              </Text>
              <Row gap="8" align="center">
                <PrimaryButton a-on:click={rebuildRoot(r)}>确认重建</PrimaryButton>
                <Button a-on:click={cancelRebuild}>取消</Button>
              </Row>
            </Column>
            <Column a-if={state.expandedRoot === r.root} gap="6" padding="8,10" radius="8" border="1"
                    a-bind:border-color={theme.border} a-bind:background={theme.bg}>
              <Row gap="8" align="center">
                <Button a-on:click={closeRoot(r)}>关闭索引</Button>
                <Button a-on:click={openCacheDir(r)}>打开缓存目录</Button>
              </Row>
              <Text font-size="11" a-bind:color={theme.tertiary}>
                关闭只是让索引进程放下这个工作区,缓存保留;下次 search_code 会重新打开。
              </Text>
            </Column>
          </Column>
        </Column>

        <Column gap="8" padding="10,12" radius="8" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.bg}>
          <Row gap="8" align="center">
            <Icon name="search" font-size="14" a-bind:color={theme.tertiary} />
            <Text font-size="13" font-weight="600" single-line a-bind:color={theme.fg}>试搜</Text>
            <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>
              hybrid 混合 · bm25 关键词 · vector 语义
            </Text>
          </Row>
          <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>工作区</Text>
          <Text a-if={state.rootChoices.length === 0} font-size="12" a-bind:color={theme.tertiary}>
            没有可试搜的工作区:先在机器人会话里用一次 search_code 打开索引。
          </Text>
          <Column a-for="c in state.rootChoices" a-key={c.root} gap="2" padding="8,10" radius="8" border="1"
                  role="button" focusable a-bind:label={c.root} a-bind:selected={state.selectedRoot === c.root}
                  cursor="pointer" a-on:click={chooseRoot(c)}
                  a-bind:border-color={theme.border} a-bind:background={theme.panel}>
            <Row gap="6" align="center">
              <Icon a-if={state.selectedRoot === c.root} name="check" font-size="12" a-bind:color={theme.successText || theme.fg} />
              <Icon a-if={state.selectedRoot !== c.root} name="circle" font-size="12" a-bind:color={theme.tertiary} />
              <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.fg}>{c.root}</Text>
              <Text font-size="11" a-bind:color={theme.tertiary}>{c.tag}</Text>
            </Row>
          </Column>
          <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>模式</Text>
          <Segmented a-model={state.mode} options="hybrid,bm25,vector" />
          <Row gap="8" align="center">
            <TextInput a-model={state.query} grow placeholder="输入关键词或符号,如 search_code" a-on:submit={search} />
            <PrimaryButton a-on:click={search}>试搜</PrimaryButton>
          </Row>
          <Text a-if={state.searching} font-size="12" a-bind:color={theme.tertiary}>正在搜索…</Text>
          <Text a-if={state.searchMeta !== ''} font-size="11" a-bind:color={theme.tertiary}>{state.searchMeta}</Text>
          <Text a-if={state.searched && !state.searching && state.hits.length === 0} font-size="12"
                a-bind:color={theme.tertiary}>
            未找到匹配结果。可以换个关键词,或确认该工作区索引已构建完成。
          </Text>
          <Column a-for="h in state.hits" a-key={hitLoc(h)} gap="3" padding="8,10" radius="8" border="1"
                  role="button" focusable a-bind:label={hitLoc(h)} cursor="pointer" a-on:click={copyHit(h)}
                  a-bind:border-color={theme.border} a-bind:background={theme.panel}>
            <Row gap="8" align="center">
              <Text font-size="12" font-weight="600" single-line grow basis="0" min-width="0"
                    a-bind:color={theme.fg}>{hitLoc(h)}</Text>
              <Text font-size="11" a-bind:color={theme.tertiary}>{hitMeta(h)}</Text>
            </Row>
            <Text a-if={h.snippet} font-size="12" max-lines="3" a-bind:color={theme.tertiary}>{h.snippet}</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>点击复制路径</Text>
          </Column>
        </Column>

      </Column>
    </Scroll>
  </Column>
)
