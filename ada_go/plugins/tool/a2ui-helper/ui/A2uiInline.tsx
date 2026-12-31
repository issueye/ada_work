import { Button, Canvas, Checkbox, Column, Divider, Dynamic, For, Icon, Image, NumberInput, PrimaryButton, ProgressBar, Row, ScrollView, Show, Tabs, Text, TextInput, createPath, onMount, reactive, toast } from "mygo/ui"
import { host } from "mygo/go"

// A2uiInline 是 A2UI v1.0 的主对话内联渲染器:直接嵌在该轮助手消息的对话流里,
// 不用 Modal 弹窗、不订阅全局弹窗事件。宿主按 surface.id 挂载本组件并传入
// props.surface(A2UIPending 形状),用户动作经 host.a2ui.action 回送给
// 正在阻塞的 a2ui_render 工具调用,结果仍走原工具结果回模型。
// 细粒度绑定(批5):reactive per-key 信号+每组件 Dynamic 段+
// setPath 原地写,倒计时/每键输入只重建相关段,图表不被牵连。
export default function A2uiInline(props: any) {
  const initial = (props && props.surface) || {}
  const initialComps = typeof initial.components === 'string'
    ? (() => { try { return JSON.parse(initial.components) } catch (e) { return [] } })()
    : (initial.components || [])
  const initialModel = typeof initial.dataModel === 'string'
    ? (() => { try { return JSON.parse(initial.dataModel) } catch (e) { return {} } })()
    : (initial.dataModel || {})
  const state = reactive({
    id: initial.id || '', title: initial.title || initial.surfaceId || '界面',
    components: Array.isArray(initialComps) ? initialComps : [] as any[],
    model: initialModel && typeof initialModel === 'object' ? initialModel : {} as any,
    busy: false, error: '', hint: '', done: '', doneLabel: '',
    showErrors: false, tabSel: {} as any,
  })
  let deadlineAt = 0
  let tickTimer = null
  function stopCountdown() {
    if (tickTimer !== null) { clearTimeout(tickTimer); tickTimer = null }
    deadlineAt = 0
  }
  function tickCountdown() {
    if (deadlineAt === 0 || state.done !== '') return
    const left = Math.max(0, Math.ceil((deadlineAt - Date.now()) / 1000))
    state.hint = left > 0 ? '还剩 ' + left + ' 秒，超时未操作会按取消处理。'
      : '等待超时，已按取消处理。'
    if (left > 0) tickTimer = setTimeout(tickCountdown, 1000)
  }
  // getPath 解析 @path:绝对 /a/b/0 从 dataModel 根走;相对 a/b 在
  // 模板作用域内指当前项字段,无作用域时指 dataModel 顶层。
  function byId(id: string) {
    for (const c of state.components) if (c.id === id) return c
    return null
  }
  function getPath(path: string, scope: any) {
    let cur = path.charAt(0) === '/' ? state.model : (scope && scope.item !== undefined ? scope.item : state.model)
    const parts = path.split('/').filter((s) => s !== '')
    for (const p of parts) {
      if (cur === null || cur === undefined) return undefined
      cur = cur[p]
    }
    return cur
  }
  // setPath 两向绑定写回(批5 细粒度):原地写 reactive 代理,
  // 只 bump 叶子键信号——每键输入只重建读该路径的组件段,
  // 不再整模深拷贝+整树重建。中间层缺失时建对象(写中间键
  // 通知读中间层的段);穿过数组时复制数组整体回写父键
  // (数组不进 reactive 代理,父键 bump 通知模板段)。
  function setPath(path: string, value: any) {
    // 两向绑定只写绝对路径;相对路径(模板项)写回数组项需定位下标,
    // MVP 明示不支持:模板内输入请绑绝对路径。
    if (path.charAt(0) !== '/') { toast('模板内相对路径不支持两向绑定，请绑绝对路径'); return }
    const parts = path.split('/').filter((s) => s !== '')
    if (parts.length === 0) return
    const write = (cur: any, i: number): any => {
      const key = parts[i]
      const last = i === parts.length - 1
      if (Array.isArray(cur)) {
        const next = cur.slice()
        next[key] = last ? value : write(cur[key], i + 1)
        return next
      }
      const base = cur !== null && typeof cur === 'object' ? cur : {}
      if (last) {
        base[key] = value
      } else {
        const child = base[key]
        const nextChild = write(child, i + 1)
        if (nextChild !== child) base[key] = nextChild
      }
      return base
    }
    const nextModel = write(state.model, 0)
    if (nextModel !== state.model) state.model = nextModel
  }
  // modelSnapshot 给回送用:reactive 代理转纯数据快照。
  function modelSnapshot(): any {
    return JSON.parse(JSON.stringify(state.model || {}))
  }
  function truthy(v: any) {
    if (v === null || v === undefined || v === false || v === '') return false
    if (Array.isArray(v)) return v.length > 0
    return true
  }
  // evalCall 只认白名单纯函数;未知函数返回 undefined 并由校验期拦截,
  // 渲染期兜底不执行。
  function evalCall(v: any, scope: any): any {
    const fn = v['@call']
    const args = v.args || {}
    const val = () => evalValue(args.value, scope)
    switch (fn) {
      case '@index': return scope ? scope.index : undefined
      case 'required': return truthy(val())
      case 'email': return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(String(val() || ''))
      case 'regex': {
        try { return new RegExp(String(args.pattern || '')).test(String(val() || '').slice(0, 4000)) }
        catch (e) { return false }
      }
      case 'formatString':
        return String(args.template || '').replace(/\$\{([^}]+)\}/g, (_m, p) => {
          const got = getPath(String(p).trim(), scope)
          return got === undefined || got === null ? '' : String(got)
        })
      case 'and': return (args.values || []).every((x) => truthy(evalValue(x, scope)))
      case 'or': return (args.values || []).some((x) => truthy(evalValue(x, scope)))
      case 'not': return !truthy(val())
      default: return undefined
    }
  }
  function evalValue(v: any, scope: any): any {
    if (Array.isArray(v)) return v.map((x) => evalValue(x, scope))
    if (v !== null && typeof v === 'object') {
      if ('@path' in v) return getPath(String(v['@path']), scope)
      if ('@call' in v) return evalCall(v, scope)
      const out = {}
      for (const k of Object.keys(v)) out[k] = evalValue(v[k], scope)
      return out
    }
    return v
  }
  // textOf 防御模型形态:label/text 写成 {text}/{name} 包装对象时解包,
  // 永不渲染 undefined/[object Object](校验层已归一,这里是第二道)。
  function textOf(v: any, scope: any): string {
    const got = evalValue(v, scope)
    if (got === undefined || got === null) return ''
    if (typeof got === 'object') {
      if (Array.isArray(got)) return got.map((x) => textOf(x, scope)).filter((x) => x !== '').join('、')
      for (const k of ['label', 'text', 'name', 'title', 'value']) {
        if (k in got) { const inner = textOf(got[k], scope); if (inner !== '') return inner }
      }
      return ''
    }
    return String(got)
  }
  // normOptions 把选项归一成 {label,value,description}:字符串项、
  // {text}/{name} 别名、只有 value 等形态都认,兜底「选项 N」。
  function normOptions(c: any, scope: any): any[] {
    let raw = c.options !== undefined ? c.options : (c.choices !== undefined ? c.choices : c.items)
    if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
      raw = Object.keys(raw).map((k) => ({ label: raw[k], value: k }))
    }
    if (!Array.isArray(raw)) return []
    return raw.map((o, i) => {
      if (o === null || o === undefined || typeof o !== 'object') {
        const text = o === null || o === undefined ? '' : String(o)
        return { label: text === '' ? '选项 ' + (i + 1) : text, value: text === '' ? i : o, description: '' }
      }
      let value = o.value !== undefined ? o.value : (o.id !== undefined ? o.id : o.key)
      let label = textOf(o.label !== undefined ? o.label : (o.text !== undefined ? o.text : (o.name !== undefined ? o.name : o.title)), scope)
      if (label === '' && value !== undefined && typeof value !== 'object') label = String(value)
      if (value === undefined) value = label
      if (label === '') label = '选项 ' + (i + 1)
      if (value === undefined || value === '') value = label
      return { label, value, description: textOf(o.description, scope) }
    })
  }
  function isMultiple(c: any): boolean {
    return !!(c.multiple || c.multiSelect || c.multi || c.selectionMode === 'multiple' || c.variant === 'checkbox' || c.variant === 'multi')
  }
  // checkErrors 求值一个组件的 @checks,返回未过项的 message 列表。
  function checkErrors(c: any, scope: any): string[] {
    const out: string[] = []
    for (const chk of c['@checks'] || []) {
      if (!truthy(evalValue(chk.condition, scope))) out.push(String(chk.message || '校验未通过'))
    }
    return out
  }
  function allCheckErrors(): string[] {
    const out: string[] = []
    for (const c of state.components) out.push.apply(out, checkErrors(c, null))
    return out
  }
  async function sendAction(c: any, scope: any) {
    if (state.busy || state.id === '' || state.done !== '') return
    const errs = allCheckErrors()
    if (errs.length > 0) {
      state.showErrors = true
      state.error = '有 ' + errs.length + ' 项校验未通过，请修正标红处后再提交'
        return
    }
    const action = c.action || {}
    const payload = {
      name: String(action.name || c.id),
      sourceComponentId: c.id,
      context: evalValue(action.context || {}, scope),
    }
    const id = state.id
    state.busy = true
    state.error = ''
    try {
      await host.dispatch('host.a2ui.action', id, payload, modelSnapshot())
      finish('已提交：' + payload.name, false)
      toast('已提交')
    } catch (e) {
      state.error = '动作没有送达：' + String(e) + '。填写内容还保留着，请重试。'
      } finally { state.busy = false }
  }
  async function cancel() {
    if (state.busy || state.id === '' || state.done !== '') return
    const id = state.id
    state.busy = true
    try {
      await host.dispatch('host.a2ui.cancel', id)
      finish('已取消', false)
    } catch (e) {
      state.error = '取消没有送达：' + String(e) + '。请重试，或直接继续填写提交。'
      } finally { state.busy = false }
  }
  // renderChildren 展开 ChildList:静态 id 数组,或模板 {path,componentId}
  // 对数组逐项实例化(项作用域带 item/index)。
  function renderChildren(c: any, scope: any): any[] {
    const list = c.children
    if (Array.isArray(list)) return list.map((id) => renderComp(String(id), scope))
    if (list && typeof list === 'object' && list.componentId) {
      const items = getPath(String(list.path || ''), scope)
      if (!Array.isArray(items)) return [<Text class="text-[12px] text-tertiary">{'模板路径无数据: ' + String(list.path || '')}</Text>]
      return items.map((item, index) => renderComp(String(list.componentId), { item, index }))
    }
    if (typeof c.child === 'string') return [renderComp(c.child, scope)]
    return []
  }
  // isRequired 从 @checks 里认 required 条件,标签后标必填星号,
  // 不让用户提交时才发现必填。
  function isRequired(c: any): boolean {
    for (const chk of c['@checks'] || []) {
      const cond = chk && chk.condition
      if (cond && cond['@call'] === 'required') return true
    }
    return !!(c.required)
  }
  function labelRow(c: any, scope: any) {
    const label = textOf(c.label !== undefined ? c.label : (c.text !== undefined ? c.text : (c.title !== undefined ? c.title : c.name)), scope)
    const desc = textOf(c.description !== undefined ? c.description : c.helperText, scope)
    if (label === '' && desc === '') return null
    return (
      <Column class="gap-0.5">
        <Show when={label !== ''}>
          <Row class="gap-1 items-center">
            <Text class="text-[12px] font-medium text-fg">{label}</Text>
            <Show when={isRequired(c)}>
              <Text class="text-[12px] text-error-text">*</Text>
            </Show>
          </Row>
        </Show>
        <Show when={desc !== ''}>
          <Text class="text-[12px] leading-[1.45] text-tertiary">{desc}</Text>
        </Show>
      </Column>
    )
  }
  function errorsRow(c: any, scope: any) {
    if (!state.showErrors) return null
    const errs = checkErrors(c, scope)
    if (errs.length === 0) return null
    return (
      <Row class="gap-1.5 items-center">
        <Icon name="circle" class="text-[12px] shrink-0 text-error-text" />
        <Text class="text-[12px] leading-[1.45] text-error-text">{errs.join('；')}</Text>
      </Row>
    )
  }
  // boundPath 取两向绑定路径:value 是 @path 时返回路径,否则空串(只读展示)。
  function boundPath(c: any): string {
    const v = c.value !== undefined ? c.value : (c.checked !== undefined ? c.checked : (c.selected !== undefined ? c.selected : c.model))
    return v && typeof v === 'object' && '@path' in v ? String(v['@path']) : ''
  }

  // —— Chart(宿主扩展组件):Canvas 自绘 bar/line/pie/donut ——
  // 颜色只用主题令牌名(accent 中性灰阶+语义色),深色/皮肤自动跟随;
  // 多系列靠令牌序区分,图例带数值,不依赖 hover tooltip。
  const CHART_COLORS = ['accent', 'muted', 'success', 'warning', 'error', 'borderStrong']
  function fmtNum(v: number): string {
    if (!Number.isFinite(v)) return '0'
    const abs = Math.abs(v)
    if (abs >= 10000) return (Math.round(v / 100) / 10) + '万'
    return String(Math.round(v * 100) / 100)
  }
  // normChartData 与校验层同一口径归一(@path 运行时数据形态防御):
  // 归一不了返回 null 由空/错态明示,不渲染 NaN 图形。
  function normChartData(raw: any): any {
    if (!raw || typeof raw !== 'object') return null
    let labels: string[] = []
    let series: any[] = []
    const num = (v: any) => {
      const n = typeof v === 'string' && v.trim() !== '' ? Number(v) : v
      return typeof n === 'number' && Number.isFinite(n) ? n : null
    }
    const fromPoints = (points: any[], name: string): any => {
      const vals: number[] = []
      for (let i = 0; i < points.length; i++) {
        const pt = points[i]
        if (typeof pt === 'number' || typeof pt === 'string') {
          const n = num(pt); if (n === null) return null
          vals.push(n)
          if (labels.length <= i) labels.push(String(i + 1))
        } else if (pt && typeof pt === 'object') {
          const n = num(pt.value !== undefined ? pt.value : (pt.y !== undefined ? pt.y : pt.amount))
          if (n === null) return null
          vals.push(n)
          if (labels.length <= i) labels.push(textOf(pt.label !== undefined ? pt.label : (pt.name !== undefined ? pt.name : pt.x), null) || String(i + 1))
        } else return null
      }
      return { name, values: vals }
    }
    if (Array.isArray(raw)) {
      if (raw.length === 0) return { labels: [], series: [] }
      const first = raw[0]
      if (first && typeof first === 'object' && (Array.isArray(first.data) || Array.isArray(first.values))) {
        for (let i = 0; i < raw.length; i++) {
          const sr = fromPoints(raw[i].data !== undefined ? raw[i].data : raw[i].values,
            textOf(raw[i].name !== undefined ? raw[i].name : raw[i].label, null) || '系列 ' + (i + 1))
          if (!sr) return null
          series.push(sr)
        }
      } else {
        const sr = fromPoints(raw, '数值')
        if (!sr) return null
        series = [sr]
      }
    } else {
      const rawLabels = raw.labels !== undefined ? raw.labels : raw.categories
      if (Array.isArray(rawLabels)) labels = rawLabels.map((x, i) => textOf(x, null) || String(i + 1))
      const rawSeries = raw.series !== undefined ? raw.series : raw.datasets
      if (Array.isArray(rawSeries)) {
        for (let i = 0; i < rawSeries.length; i++) {
          const pts = rawSeries[i] && (rawSeries[i].data !== undefined ? rawSeries[i].data : rawSeries[i].values)
          if (!Array.isArray(pts)) return null
          const sr = fromPoints(pts, textOf(rawSeries[i].name !== undefined ? rawSeries[i].name : rawSeries[i].label, null) || '系列 ' + (i + 1))
          if (!sr) return null
          series.push(sr)
        }
      } else if (Array.isArray(raw.values) || Array.isArray(raw.data)) {
        const sr = fromPoints(raw.values !== undefined ? raw.values : raw.data, '数值')
        if (!sr) return null
        series = [sr]
      } else {
        const keys = Object.keys(raw)
        if (keys.length === 0) return { labels: [], series: [] }
        labels = keys
        const vals: number[] = []
        for (const k of keys) { const n = num(raw[k]); if (n === null) return null; vals.push(n) }
        series = [{ name: '数值', values: vals }]
      }
    }
    series = series.slice(0, 6)
    const points = Math.min(60, Math.max(labels.length, ...series.map((sr) => sr.values.length), 0))
    while (labels.length < points) labels.push(String(labels.length + 1))
    labels = labels.slice(0, points)
    for (const sr of series) {
      while (sr.values.length < points) sr.values.push(0)
      sr.values = sr.values.slice(0, points)
    }
    return { labels, series }
  }
  function drawChart(c: any, data: any, p: any, r: any) {
    const variant = c.variant || 'bar'
    const labels = data.labels
    const series = data.series
    const x0 = r.x, y0 = r.y, w = r.width, h = r.height
    if (variant === 'pie' || variant === 'donut') {
      const vals = series.length > 0 ? series[0].values.map((v: number) => Math.max(0, v)) : []
      const total = vals.reduce((a: number, b: number) => a + b, 0)
      if (total <= 0) return
      const cx = x0 + w / 2, cy = y0 + h / 2
      const rad = Math.max(30, Math.min(w, h) / 2 - 14)
      let angle = -Math.PI / 2
      vals.forEach((v: number, i: number) => {
        if (v <= 0) return
        const sweep = v / total * Math.PI * 2
        const path = createPath().moveTo(cx, cy)
        const steps = Math.max(2, Math.ceil(sweep / 0.15))
        for (let k = 0; k <= steps; k++) {
          const a = angle + sweep * k / steps
          path.lineTo(cx + Math.cos(a) * rad, cy + Math.sin(a) * rad)
        }
        path.close()
        p.fillPath(path, CHART_COLORS[i % CHART_COLORS.length])
        angle += sweep
      })
      if (variant === 'donut') {
        p.fillCircle(cx, cy, rad * 0.58, 'surface')
        p.text(fmtNum(total), cx - 18, cy - 8, { color: 'text', fontSize: 15, fontWeight: 600 })
        p.text('总计', cx - 12, cy + 10, { color: 'muted', fontSize: 11 })
      }
      return
    }
    // bar/line:左轴刻度 + 网格 + 类目标签(过密抽稀)。
    const padL = 44, padR = 10, padT = 18, padB = 26
    const plotW = Math.max(40, w - padL - padR)
    const plotH = Math.max(40, h - padT - padB)
    let min = 0, max = 0
    for (const sr of series) for (const v of sr.values) { min = Math.min(min, v); max = Math.max(max, v) }
    if (max === min) max = min + 1
    const yOf = (v: number) => y0 + padT + (max - v) / (max - min) * plotH
    for (let g = 0; g <= 4; g++) {
      const v = min + (max - min) * g / 4
      const y = yOf(v)
      p.line(x0 + padL, y, x0 + padL + plotW, y, 1, 'border')
      p.text(fmtNum(v), x0 + 2, y - 6, { color: 'muted', fontSize: 11 })
    }
    const n = Math.max(1, labels.length)
    const slot = plotW / n
    const labelEvery = Math.max(1, Math.ceil(n / Math.max(4, Math.floor(plotW / 56))))
    labels.forEach((lab: string, i: number) => {
      if (i % labelEvery !== 0) return
      const cx = x0 + padL + slot * (i + 0.5)
      p.text(lab.length > 8 ? lab.slice(0, 8) + '…' : lab, cx - 20, y0 + padT + plotH + 6,
        { color: 'muted', fontSize: 11, maxWidth: 52 })
    })
    if (variant === 'line') {
      series.forEach((sr: any, si: number) => {
        const color = CHART_COLORS[si % CHART_COLORS.length]
        const pts = sr.values.map((v: number, i: number) => [x0 + padL + slot * (i + 0.5), yOf(v)])
        if (pts.length > 1) p.polyline(pts, 2, color)
        pts.forEach((pt: any, i: number) => {
          p.fillCircle(pt[0], pt[1], 3, color)
          if (c.showValues) p.text(fmtNum(sr.values[i]), pt[0] - 12, pt[1] - 18, { color: 'muted', fontSize: 11 })
        })
      })
      return
    }
    const groupW = Math.min(slot * 0.72, 56)
    const barW = Math.max(3, groupW / Math.max(1, series.length) - 2)
    const zeroY = yOf(0)
    series.forEach((sr: any, si: number) => {
      const color = CHART_COLORS[si % CHART_COLORS.length]
      sr.values.forEach((v: number, i: number) => {
        const gx = x0 + padL + slot * (i + 0.5) - groupW / 2 + si * (barW + 2)
        const y = yOf(v)
        const top = Math.min(y, zeroY)
        const bh = Math.max(1, Math.abs(zeroY - y))
        p.fill(gx, top, barW, bh, color, 3)
        if (c.showValues && barW >= 14) {
          p.text(fmtNum(v), gx - 4, (v >= 0 ? top - 16 : top + bh + 3), { color: 'muted', fontSize: 11 })
        }
      })
    })
  }
  function renderChart(c: any, scope: any, key: string): any {
    const data = normChartData(evalValue(c.data, scope))
    const title = textOf(c.title !== undefined ? c.title : c.label, scope)
    const variant = c.variant || 'bar'
    const isPie = variant === 'pie' || variant === 'donut'
    const empty = !data || data.series.length === 0 || data.labels.length === 0 ||
      (isPie && data.series[0].values.every((v: number) => v <= 0))
    const legendItems: any[] = []
    if (!empty && c.showLegend !== false) {
      if (isPie) {
        const vals = data.series[0].values
        const total = vals.reduce((a: number, b: number) => a + Math.max(0, b), 0)
        vals.forEach((v: number, i: number) => {
          legendItems.push({ name: data.labels[i], color: CHART_COLORS[i % CHART_COLORS.length],
            value: fmtNum(v) + (total > 0 ? ' · ' + Math.round(Math.max(0, v) / total * 100) + '%' : '') })
        })
      } else if (data.series.length > 1 || data.series[0].name !== '数值') {
        data.series.forEach((sr: any, i: number) => {
          legendItems.push({ name: sr.name, color: CHART_COLORS[i % CHART_COLORS.length], value: '' })
        })
      }
    }
    return (
      <Column key={key} class="gap-2 p-3 rounded-md border border-border bg-panel">
        <Show when={title !== ''}>
          <Text class="text-[13px] font-semibold leading-[1.45] text-fg">{title}</Text>
        </Show>
        {empty
          ? <Column class="gap-1 py-6 items-center">
              <Icon name="circle" class="text-[16px] text-tertiary" />
              <Text class="text-[12px] text-tertiary">{data ? '暂无数据' : '图表数据形态无法识别'}</Text>
            </Column>
          : <Canvas label={title || '图表'} style={{ width: 'fill', height: Number(c.height) || 220 }}
              onDraw={(p, r) => { drawChart(c, data, p, r) }} />}
        <Show when={legendItems.length > 0}>
          <Row class="gap-3 flex-wrap">
            <For each={legendItems} key={(it, i) => i + ':' + it.name}>
              {(it) => (
                <Row class="gap-1.5 items-center">
                  <Canvas style={{ width: 10, height: 10 }} onDraw={(p, r) => { p.fill(r.x, r.y, 10, 10, it.color, 3) }} />
                  <Text class="text-[12px] text-fg">{it.name}</Text>
                  <Show when={it.value !== ''}>
                    <Text class="text-[12px] text-tertiary">{it.value}</Text>
                  </Show>
                </Row>
              )}
            </For>
          </Row>
        </Show>
        {errorsRow(c, scope)}
      </Column>
    )
  }

  // renderComp 每组件一段 Dynamic(批5 细粒度绑定):段内读到
  // 的 reactive 键变化才重建该段——倒计时 hint、单字段输入、
  // tab 切换互不牵连,图表段不被无关按键反复重建。容器段只
  // 读子 id 列表/模板数组键,不读叶子值。
  function renderComp(id: string, scope: any): any {
    return <Dynamic>{() => renderCompInner(id, scope)}</Dynamic>
  }
  function renderCompInner(id: string, scope: any): any {
    const c = byId(id)
    if (!c) return <Text class="text-[12px] text-error-text">{'组件不存在: ' + id}</Text>
    const key = id + ':' + (scope ? scope.index : '')
    switch (c.component) {
      case 'Text': {
        const sizes = { h1: 'text-[20px] font-semibold leading-[1.3]', h2: 'text-[17px] font-semibold leading-[1.35]', h3: 'text-[15px] font-semibold leading-[1.4]', h4: 'text-[14px] font-semibold leading-[1.45]', h5: 'text-[13px] font-semibold leading-[1.5]', caption: 'text-[12px] leading-[1.5] text-tertiary' }
        const cls = (sizes[c.variant] || 'text-[13px] leading-[1.6]') + (c.variant === 'caption' ? '' : ' text-fg')
        return <Text key={key} class={cls}>{textOf(c.text, scope)}</Text>
      }
      case 'Image':
        return <Image key={key} src={textOf(c.url, scope)} fit={c.fit === 'cover' ? 'cover' : 'contain'} label={textOf(c.alt || c.description, scope)} class="max-w-[100%] h-[180px] rounded-md" />
      case 'Icon':
        return c.name
          ? <Icon key={key} name={String(c.name)} class="text-[16px] text-fg" />
          : <Text key={key} class="text-[12px] text-tertiary">[图标缺名]</Text>
      case 'Divider': return <Divider key={key} class="text-divider" />
      case 'Row':
        return <Row key={key} class="gap-2.5 items-center flex-wrap">{renderChildren(c, scope)}</Row>
      case 'Column':
        return <Column key={key} class="gap-3">{renderChildren(c, scope)}</Column>
      case 'List':
        return c.direction === 'horizontal'
          ? <Row key={key} class="gap-2 flex-wrap">{renderChildren(c, scope)}</Row>
          : <Column key={key} class="gap-2">{renderChildren(c, scope)}</Column>
      case 'Card':
        return <Column key={key} class="gap-3 p-4 rounded-md border border-border bg-panel">{renderChildren(c, scope)}</Column>
      case 'Tabs': {
        const tabs = Array.isArray(c.tabs) ? c.tabs : []
        const titles = tabs.map((t) => String(t.title || ''))
        let sel = state.tabSel[c.id] || 0
        if (sel >= tabs.length) sel = 0
        return (
          <Column key={key} class="gap-2">
            <Tabs options={titles.join(',')} value={titles[sel] || ''} onChange={(v) => {
              const at = titles.indexOf(v)
              const next = Object.assign({}, state.tabSel)
              next[c.id] = at < 0 ? 0 : at
              state.tabSel = next
                      }} />
            {tabs[sel] ? renderComp(String(tabs[sel].child), scope) : null}
          </Column>
        )
      }
      case 'Button': {
        const label = textOf(c.text !== undefined ? c.text : c.label, scope) || '确定'
        const actName = c.action && typeof c.action.name === 'string' ? c.action.name : ''
        const primary = !!(c.primary || c.variant === 'primary' || c.variant === 'contained' ||
          /^(submit|confirm|ok|save|apply)$/i.test(actName) ||
          (/提交|确定|保存|完成|报名|确认/.test(label) && !/取消|稍后/.test(label)))
        const disabled = state.busy || state.done !== '' || truthy(evalValue(c.disabled, scope))
        const onClick = () => { sendAction(c, scope) }
        return (
          <Column key={key} class="gap-1 grow min-w-[120px]">
            {primary
              ? <PrimaryButton disabled={disabled} onClick={onClick}>{state.busy ? '提交中…' : label}</PrimaryButton>
              : <Button disabled={disabled} onClick={onClick}>{label}</Button>}
            {errorsRow(c, scope)}
          </Column>
        )
      }
      case 'CheckBox': {
        const path = boundPath(c)
        const checked = truthy(evalValue(c.value !== undefined ? c.value : c.checked, scope))
        const cbLabel = textOf(c.label !== undefined ? c.label : (c.text !== undefined ? c.text : c.title), scope) || '选项'
        return (
          <Column key={key} class="gap-1 py-1 px-2.5 rounded-md border border-border bg-elevated">
            <Checkbox checked={checked} onChange={(v) => { if (path) setPath(path, !!v) }}>{cbLabel}</Checkbox>
            {errorsRow(c, scope)}
          </Column>
        )
      }
      case 'TextField': {
        const path = boundPath(c)
        return (
          <Column key={key} class="gap-1.5">
            {labelRow(c, scope)}
            <TextInput disabled={state.busy} label={textOf(c.label, scope)} placeholder={textOf(c.placeholder, scope)}
              value={textOf(c.value, scope)} onChange={(v) => { if (path) setPath(path, c.variant === 'number' ? Number(v) : v) }} />
            {errorsRow(c, scope)}
          </Column>
        )
      }
      case 'ChoicePicker': {
        const path = boundPath(c)
        const options = normOptions(c, scope)
        const multiple = isMultiple(c)
        const cur = evalValue(c.value !== undefined ? c.value : c.selected, scope)
        const picked = (v: any) => multiple ? (Array.isArray(cur) && cur.indexOf(v) >= 0) : cur === v
        const toggle = (v: any) => {
          if (!path) return
          if (multiple) {
            const arr = Array.isArray(cur) ? cur.slice() : []
            const at = arr.indexOf(v)
            if (at >= 0) arr.splice(at, 1); else arr.push(v)
            setPath(path, arr)
          } else setPath(path, v)
        }
        return (
          <Column key={key} role={multiple ? 'listbox' : 'radiogroup'} focusGroup="vertical" label={textOf(c.label, scope)} class="gap-1.5">
            {labelRow(c, scope)}
            <Show when={multiple}>
              <Text class="text-[12px] text-tertiary">可多选</Text>
            </Show>
            <For each={options} key={(o, i) => i + ':' + String(o.value)}>
              {(o) => (
                <Row role={multiple ? 'checkbox' : 'radio'} focusable disabled={state.busy} label={o.label} selected={picked(o.value)}
                  onClick={() => { toggle(o.value) }}
                  class={() => 'gap-2.5 items-center min-h-[40px] py-2 px-3 rounded-md border cursor-pointer' + (picked(o.value) ? ' border-accent bg-fill-selected' : ' border-border bg-elevated hover:bg-fill-hover')}>
                  <Icon name={picked(o.value) ? 'check-circle-2' : 'circle'} class={() => 'text-[14px] shrink-0' + (picked(o.value) ? ' text-accent' : ' text-tertiary')} />
                  <Column class="gap-0.5 grow min-w-0">
                    <Text class={() => 'text-[13px] leading-[1.45] text-fg' + (picked(o.value) ? ' font-medium' : '')}>{o.label}</Text>
                    <Show when={o.description !== ''}>
                      <Text class="text-[12px] leading-[1.4] text-tertiary">{o.description}</Text>
                    </Show>
                  </Column>
                </Row>
              )}
            </For>
            {errorsRow(c, scope)}
          </Column>
        )
      }
      case 'Slider': {
        // 宿主无原生 Slider:步进按钮 + 数字输入组合,明示非拖拽。
        const path = boundPath(c)
        const min = Number(c.min !== undefined ? c.min : 0)
        const max = Number(c.max !== undefined ? c.max : 100)
        const step = Number(c.step !== undefined ? c.step : 1) || 1
        const value = Number(evalValue(c.value, scope) || min)
        const clamp = (v: number) => Math.max(min, Math.min(max, v))
        return (
          <Column key={key} class="gap-1.5">
            {labelRow(c, scope)}
            <ProgressBar value={max > min ? (clamp(value) - min) / (max - min) : 0} class="w-[100%]" />
            <Row class="gap-2 items-center flex-wrap">
              <Button disabled={state.busy} onClick={() => { if (path) setPath(path, clamp(value - step)) }}>−</Button>
              <NumberInput label={textOf(c.label, scope)} value={value} onChange={(v) => { if (path) setPath(path, clamp(Number(v))) }} class="w-[90px]" />
              <Button disabled={state.busy} onClick={() => { if (path) setPath(path, clamp(value + step)) }}>+</Button>
              <Text class="text-[12px] text-tertiary">{min + ' – ' + max}</Text>
            </Row>
            {errorsRow(c, scope)}
          </Column>
        )
      }
      case 'Chart':
        return renderChart(c, scope, key)
      default:
        return <Text key={key} class="text-[12px] text-tertiary">{'[不支持的组件: ' + String(c.component) + ']'}</Text>
    }
  }
  onMount(() => {
    if (initial.timeoutMs > 0) {
      deadlineAt = Date.now() + initial.timeoutMs
      tickCountdown()
    } else {
      state.hint = '直接在下方填写并提交，机器人会接着处理。'
    }
  })

  function finish(label: string, isTimeout: boolean) {
    state.done = isTimeout ? 'timeout' : 'done'
    state.doneLabel = label
    state.hint = ''
    stopCountdown()
  }

  return (
    <Column class="w-full gap-0 rounded-lg border border-border bg-panel overflow-hidden" style={{ maxWidth: 680 }}>
      <Row class="min-h-[42px] py-2.5 px-4 justify-between items-center gap-3 bg-elevated">
        <Row class="gap-2 items-center min-w-0">
          <Text class="text-[13px] font-semibold leading-[1.4] text-fg">{state.title}</Text>
        </Row>
        <Show when={state.done !== ''}>
          <Text class="text-[12px] text-tertiary shrink-0">{state.doneLabel}</Text>
        </Show>
      </Row>
      <Divider class="text-divider" />
      <ScrollView class="max-h-[420px] min-h-0">
        <Column class="p-4 gap-4">
          {state.components.length > 0 ? renderComp('root', null) : <Text class="text-[12px] text-tertiary">界面没有可显示的组件</Text>}
          <Show when={state.error !== ''}>
            <Row class="gap-2 items-center py-2 px-3 rounded-md border border-border bg-elevated">
              <Icon name="circle" class="text-[12px] shrink-0 text-error-text" />
              <Text class="text-[12px] leading-[1.5] text-error-text grow min-w-0">{state.error}</Text>
            </Row>
          </Show>
          <Show when={state.done !== ''}>
            <Row class="gap-2 items-center py-1.5 px-3 rounded-md bg-elevated">
              <Text class="text-[12px] leading-[1.5] text-tertiary">{'界面已结束（' + state.doneLabel + '），结果已送回机器人。'}</Text>
            </Row>
          </Show>
        </Column>
      </ScrollView>
      <Divider class="text-divider" />
      <Row class="py-2.5 px-4 justify-between gap-3 items-center flex-wrap">
        <Text class="text-[12px] leading-[1.45] text-tertiary grow min-w-[160px]">{state.hint}</Text>
        <Button disabled={state.busy || state.done !== ''} onClick={cancel}>{state.busy ? '处理中…' : '取消'}</Button>
      </Row>
    </Column>
  )
}