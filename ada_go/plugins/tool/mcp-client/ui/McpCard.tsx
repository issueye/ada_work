import { Button, Column, Divider, For, PrimaryButton, Row, ScrollView, Show, Spacer, Text, TextInput, reactive, toast } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function McpCard(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    available: false,
    workspace: '',
    path: '',
    pathText: '',
    error: '',
    servers: [],
    newName: '',
    newCommand: '',
    newArgs: '',
    newURL: '',
    status: '',
    testName: '',
    testText: '',
    testOK: true,
    newHeaders: [],
    editHeader: '',
    editHeaders: [],
    editHeaderError: '',
    headerSeq: 1,
    savedSnapshot: '[]',
    confirmKind: '', // '' | 'refresh' | 'save-delete' | 'delete:<name>'
    showHeaderValues: false,
    staleSession: false,
    // 批2:loaded 前不显假空态、主控件不可点;busy 动作键防重复
    // (refresh/save/test:<name>);新增校验错误贴新增表单(formError),
    // 保存/刷新状态贴页顶触发键(status),成功统一 toast(测试结果
    // 本身是行内内容,只报行内不与 toast 双份)。
    loaded: false,
    busy: '',
    formError: '',
  })

  function apply(info) {
    state.confirmKind = ''
    state.staleSession = false
    state.editHeader = ''
    state.editHeaders = []
    state.editHeaderError = ''
    if (!info) {
      state.available = false
      state.pathText = ''
      state.error = '宿主没有返回 MCP 配置'
      return
    }
    state.available = !!info.available
    state.workspace = info.workspace || ''
    state.path = info.path || ''
    state.pathText = state.available ? state.path : '先选择一个会话'
    state.error = info.error || ''
    state.servers = info.servers || []
    state.savedSnapshot = JSON.stringify(state.servers)
  }

  // dirty:服务器列表与上次读盘/保存的快照不一致,或请求头编辑区/
  // 新增表单里有未落盘内容。刷新/重进/切会话前据此拦截,不静默丢弃。
  function dirty() {
    if (JSON.stringify(state.servers) !== state.savedSnapshot) return true
    if (state.editHeader !== '') return true
    if (state.newName.trim() !== '' || state.newCommand.trim() !== '' ||
      state.newArgs.trim() !== '' || state.newURL.trim() !== '') return true
    for (const h of state.newHeaders) {
      if (String(h.key || '').trim() !== '' || String(h.value || '').trim() !== '') return true
    }
    return false
  }

  // pendingDeletions:快照里有、当前列表没有的服务器名;保存会把
  // 删除落盘覆盖 .ada/mcp.json,保存前须内联确认。
  function pendingDeletions() {
    let saved = []
    try { saved = JSON.parse(state.savedSnapshot || '[]') } catch (e) { saved = [] }
    const names = state.servers.map((x) => x.name)
    return saved.filter((x) => names.indexOf(x.name) < 0).map((x) => x.name)
  }

  async function reload() {
    try {
      apply(await host.dispatch("host.mcp.get"))
      return true
    } catch (e) {
      state.error = '读取 MCP 配置失败: ' + String(e)
      return false
    } finally {
      state.loaded = true
    }
  }

  async function refresh() {
    if (state.busy !== '') return
    if (dirty() && state.confirmKind !== 'refresh') {
      state.confirmKind = 'refresh'
      state.status = '有未保存修改,刷新会丢弃它们'
      return
    }
    state.confirmKind = ''
    state.status = ''
    state.testName = ''
    state.busy = 'refresh'
    const ok = await reload()
    state.busy = ''
    if (ok) toast('MCP 配置已刷新')
  }

  function cancelConfirm() {
    state.confirmKind = ''
    state.status = dirty() ? '未保存' : ''
  }

  function enabled(s) {
    return s.enabled !== false
  }

  function toggle(s) {
    s.enabled = !enabled(s)
    state.status = '未保存'
    state.testName = ''
  }

  function headerCount(s) {
    return Object.keys(s.headers || {}).length
  }

  function headerNames(s) {
    return Object.keys(s.headers || {}).join(', ')
  }

  function newHeaderRow() {
    const row = { id: state.headerSeq, key: '', value: '' }
    state.headerSeq++
    return row
  }

  // headersFromRows 汇总键值行；全空行忽略，空值允许（HTTP 允许空值请求头）。
  function headersFromRows(rows) {
    const headers = Object.create(null)
    const seen = Object.create(null)
    for (const row of rows) {
      const key = String(row.key || '').trim()
      const value = String(row.value || '').trim()
      if (key === '' && value === '') continue
      if (key === '') return { error: '请求头名称不能为空', headers: null }
      if (!/^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/.test(key)) {
        return { error: '请求头名称不合法: ' + key, headers: null }
      }
      if (/[\r\n]/.test(value)) return { error: '请求头值不能包含换行: ' + key, headers: null }
      const lower = key.toLowerCase()
      if (seen[lower]) return { error: '请求头名称重复: ' + key, headers: null }
      seen[lower] = true
      headers[key] = value
    }
    return { error: '', headers: headers }
  }

  function addNewHeader() {
    state.newHeaders = state.newHeaders.concat([newHeaderRow()])
  }

  function removeNewHeader(id) {
    state.newHeaders = state.newHeaders.filter((h) => h.id !== id)
  }

  function toggleHeaders(s) {
    if (state.editHeader === s.name) {
      state.editHeader = ''
      state.editHeaders = []
      state.editHeaderError = ''
      return
    }
    state.editHeader = s.name
    state.editHeaderError = ''
    state.editHeaders = Object.keys(s.headers || {}).map((key) => {
      const row = newHeaderRow()
      row.key = key
      row.value = String((s.headers || {})[key] ?? '')
      return row
    })
  }

  function addEditHeader() {
    state.editHeaders = state.editHeaders.concat([newHeaderRow()])
  }

  function removeEditHeader(id) {
    state.editHeaders = state.editHeaders.filter((h) => h.id !== id)
  }

  function cancelHeaders() {
    state.editHeader = ''
    state.editHeaders = []
    state.editHeaderError = ''
  }

  function applyHeaders(s) {
    const result = headersFromRows(state.editHeaders)
    if (result.error !== '') {
      state.editHeaderError = result.error
      return
    }
    s.headers = result.headers
    state.editHeader = ''
    state.editHeaders = []
    state.editHeaderError = ''
    state.status = '未保存'
    toast('请求头已更新，点击保存后生效')
  }

  function testColor() {
    return state.testOK ? (theme().muted) : (theme().errorText)
  }

  async function probe(s) {
    if (state.busy !== '') return
    state.busy = 'test:' + s.name
    state.testName = s.name
    state.testText = '测试中…'
    state.testOK = true
    try {
      const r = await host.dispatch("host.mcp.test", s)
      state.testOK = !!r.ok
      const server = r.serverName || s.name
      const version = r.serverVersion ? ' ' + r.serverVersion : ''
      const message = r.ok
        ? '连接成功 · ' + server + version + ' · ' + r.tools + ' 个工具 · ' + r.milliseconds + 'ms'
        : '连接失败 · ' + (r.error || '未知错误')
      state.testText = message
    } catch (e) {
      state.testOK = false
      state.testText = '测试失败: ' + String(e)
    } finally {
      state.busy = ''
    }
  }

  function add() {
    if (state.busy !== '' || !state.loaded) return
    state.formError = ''
    const name = state.newName.trim()
    if (name === '') {
      state.formError = '先填名称'
      return
    }
    for (const s of state.servers) {
      if (s.name === name) {
        state.formError = '名称已存在'
        return
      }
    }
    const headerResult = headersFromRows(state.newHeaders)
    if (headerResult.error !== '') {
      state.formError = headerResult.error
      return
    }
    if (Object.keys(headerResult.headers).length > 0 && state.newURL.trim() === '') {
      state.formError = '请求头只用于 HTTP 服务器，请填 HTTP URL'
      return
    }
    const args = state.newArgs.trim() === '' ? [] : state.newArgs.trim().split(/\s+/)
    // servers 是数组,reactive 不包装:整体重赋值
    state.servers = state.servers.concat([{
      name: name,
      command: state.newCommand.trim(),
      args: args,
      env: {},
      url: state.newURL.trim(),
      headers: headerResult.headers,
      timeoutMs: 0,
      enabled: true,
    }])
    state.newName = ''
    state.newCommand = ''
    state.newArgs = ''
    state.newURL = ''
    state.newHeaders = []
    state.status = '未保存'
  }

  // 删除先内联武装确认;删掉后仍只是未保存状态,真正落盘在保存时
  // 还会就「保存将删除 X」再确认一次。
  function remove(name) {
    if (state.confirmKind !== 'delete:' + name) {
      state.confirmKind = 'delete:' + name
      return
    }
    state.confirmKind = ''
    state.servers = state.servers.filter((s) => s.name !== name)
    if (state.testName === name) state.testName = ''
    if (state.editHeader === name) {
      state.editHeader = ''
      state.editHeaders = []
      state.editHeaderError = ''
    }
    state.status = '未保存'
  }

  async function save() {
    if (state.busy !== '' || !state.loaded) return
    if (state.staleSession) {
      state.status = '会话已切换,当前列表是上一个机器人的未保存编辑;请先刷新丢弃,再编辑当前机器人'
      return
    }
    const deletions = pendingDeletions()
    if (deletions.length > 0 && state.confirmKind !== 'save-delete') {
      state.confirmKind = 'save-delete'
      state.status = '保存将删除服务器:' + deletions.join('、')
      return
    }
    state.confirmKind = ''
    if (state.editHeader !== '') {
      const editing = state.servers.find((s) => s.name === state.editHeader)
      if (editing) {
        const result = headersFromRows(state.editHeaders)
        if (result.error !== '') {
          state.editHeaderError = result.error
          state.status = result.error
          return
        }
        editing.headers = result.headers
        state.editHeader = ''
        state.editHeaders = []
        state.editHeaderError = ''
      }
    }
    state.busy = 'save'
    try {
      apply(await host.dispatch("host.mcp.save", state.servers))
      state.status = ''
      toast('MCP 配置已保存,重启机器人进程生效')
    } catch (e) {
      state.status = '保存失败: ' + String(e)
    } finally {
      state.busy = ''
    }
  }

  function transport(s) {
    if (s.url) return 'HTTP · ' + s.url
    let text = 'stdio · ' + (s.command || '')
    if (s.args && s.args.length > 0) text += ' ' + s.args.join(' ')
    return text
  }

  reload()
  onEvent("plugin.mcp-client.session", function () {
    if (dirty()) {
      // 切会话不静默丢弃编辑,但旧列表绝不能保存进新机器人:
      // 标记过期并拦保存,用户确认刷新后才读新会话配置。
      state.staleSession = true
      state.confirmKind = 'refresh'
      state.status = '会话已切换,有未保存修改;刷新将丢弃它们并读取当前机器人配置'
      return
    }
    reload()
  })
  // 整页(page.main)由宿主统一开关与返回;保存后留在本页继续编辑。
  // 重进页面时有未保存修改则保留编辑不重读,避免静默丢弃。
  onEvent("plugin.mcp-client.open", function () {
    if (dirty()) {
      state.status = '有未保存修改,已保留;点保存落盘,或刷新丢弃'
      return
    }
    state.status = ''
    state.testName = ''
    reload()
  })
  return (
    /* MCP 客户端整页(page.main):页头与返回栏由宿主画,这里画当前机器人的服务器列表。
    配置保存在当前机器人的 .ada/mcp.json;保存后重启机器人进程生效。
    统一骨架:行式列表 + 发丝线,不套卡片。 */
    <Column class="w-full h-full gap-0">
      <ScrollView class="h-full grow min-h-0">
        <Column class="py-4 px-4 gap-4 w-full max-w-[860px]">
          <Row class="gap-2 items-center">
            <Text tooltip={state.pathText} class="text-[12px] truncate grow basis-0 min-w-0 text-tertiary">{state.loaded ? state.pathText : '正在读取 MCP 配置…'}</Text>
            <Button disabled={!state.loaded || state.busy !== ''} onClick={refresh}>{state.busy === 'refresh' ? '刷新中…' : '刷新'}</Button>
            <PrimaryButton disabled={!state.loaded || state.busy !== ''} onClick={save}>{state.busy === 'save' ? '保存中…' : '保存'}</PrimaryButton>
          </Row>
          <Show when={state.error !== ''}>
            <Text class="text-[13px] text-error-text">{state.error}</Text>
          </Show>
          <Show when={state.status !== ''}>
            <Text class="text-[13px] text-muted">{state.status}</Text>
          </Show>
          <Show when={state.confirmKind === 'refresh'}>
            <Row class="gap-2 items-center flex-wrap">
              <Text class="text-[13px] text-error-text">未保存修改将被丢弃,确认刷新?</Text>
              <Button disabled={state.busy !== ''} onClick={refresh}>确认刷新</Button>
              <Button disabled={state.busy !== ''} onClick={cancelConfirm}>取消</Button>
            </Row>
          </Show>
          <Show when={state.confirmKind === 'save-delete'}>
            <Row class="gap-2 items-center flex-wrap">
              <Text class="text-[13px] text-error-text">保存后删除将落盘且无法撤销,确认保存?</Text>
              <Button disabled={state.busy !== ''} onClick={save}>确认保存</Button>
              <Button disabled={state.busy !== ''} onClick={cancelConfirm}>取消</Button>
            </Row>
          </Show>
          <Show when={state.loaded && !state.available && state.error === ''}>
            <Text class="text-[13px] text-muted">先在主界面选择一个会话，再回来配置它的 MCP 服务器。</Text>
          </Show>
          <Show when={state.loaded && state.available}>
            <Column class="gap-4">
            <Column class="gap-0">
              <Row class="gap-2 items-center pt-0 px-0 pb-2">
                <Text class="text-[13px] font-semibold text-fg">服务器</Text>
                <Spacer />
                <Text class="text-[12px] text-tertiary">
                  {state.servers.length}
                   个
                </Text>
              </Row>
              <Divider class="text-divider" />
              <Show when={state.servers.length === 0}>
                <Text class="text-[13px] text-muted py-2.5 px-0">还没有配置 MCP 服务器。</Text>
              </Show>
              <Show when={state.servers.length > 0}>
                <Column class="gap-0">
                <For each={state.servers} key={(s) => s.name}>
                  {(s) => (
                    <Column class="gap-0">
                  <Row class="gap-2.5 items-center flex-wrap py-[9px] px-2 rounded-md hover:bg-fill-hover">
                    <Text class={() => "text-[13px]" + ((enabled(s)) ? " text-success-text" : " text-tertiary")}>●</Text>
                    <Column class="gap-0.5 grow basis-[220px] min-w-0">
                      <Row class="gap-1.5 items-center">
                        <Text class="text-[13px] font-semibold text-fg">{s.name}</Text>
                        <Show when={!enabled(s)}>
                          <Text class="text-[13px] text-error-text">已停用</Text>
                        </Show>
                      </Row>
                      <Text tooltip={transport(s)} class="text-[12px] truncate text-muted">{transport(s)}</Text>
                      <Show when={headerCount(s) > 0}>
                        <Text tooltip={'请求头 ' + headerCount(s) + ' 项：' + headerNames(s)} class="text-[12px] truncate text-tertiary">
                        请求头 
                        {headerCount(s)}
                         项：
                        {headerNames(s)}
                      </Text>
                      </Show>
                      <Show when={state.testName === s.name}>
                        <Text class="text-[12px]" style={{ color: testColor() }}>{state.testText}</Text>
                      </Show>
                    </Column>
                    <Row role="button" focusable disabled={state.busy !== ''} label={'测试 ' + s.name} onClick={() => { probe(s) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-muted">{state.busy === 'test:' + s.name ? '测试中…' : '测试'}</Text></Row>
                    <Show when={!!s.url}>
                      <Row role="button" focusable disabled={state.busy !== ''} label={'编辑请求头 ' + s.name} onClick={() => { toggleHeaders(s) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-muted">编辑请求头</Text></Row>
                    </Show>
                    <Show when={enabled(s)}>
                      <Row role="button" focusable disabled={state.busy !== ''} label={'停用 ' + s.name} onClick={() => { toggle(s) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-muted">停用</Text></Row>
                    </Show>
                    <Show when={!enabled(s)}>
                      <Row role="button" focusable disabled={state.busy !== ''} label={'启用 ' + s.name} onClick={() => { toggle(s) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-muted">启用</Text></Row>
                    </Show>
                    <Show when={state.confirmKind !== 'delete:' + s.name}>
                      <Row role="button" focusable disabled={state.busy !== ''} label={'删除 ' + s.name} onClick={() => { remove(s.name) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-error-text">删除</Text></Row>
                    </Show>
                    <Show when={state.confirmKind === 'delete:' + s.name}>
                      <Row role="button" focusable disabled={state.busy !== ''} label={'确认删除 ' + s.name} onClick={() => { remove(s.name) }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] font-semibold text-error-text">确认删除</Text></Row>
                      <Row role="button" focusable disabled={state.busy !== ''} label="取消删除" onClick={cancelConfirm} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[13px] text-muted">取消</Text></Row>
                    </Show>
                  </Row>
                  <Show when={state.editHeader === s.name}>
                    <Column class="gap-2 pt-2.5 pr-2 pb-3 pl-7">
                    <Row class="gap-2 items-center">
                      <Text class="text-[13px] font-semibold text-fg">HTTP 请求头</Text>
                      <Row role="button" focusable label={state.showHeaderValues ? '隐藏请求头值' : '显示请求头值'} onClick={() => { state.showHeaderValues = !state.showHeaderValues }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[12px] text-muted">{state.showHeaderValues ? '隐藏值' : '显示值'}</Text></Row>
                    </Row>
                    <Text class="text-[12px] text-muted">值可写 $&#123;MCP_TOKEN&#125; 引用环境变量；保存后需重启机器人进程。</Text>
                    <Show when={state.editHeaders.length > 0}>
                      <Column class="gap-1.5">
                      <For each={state.editHeaders} key={(h) => h.id}>
                        {(h) => (
                          <Row class="gap-1.5 items-center flex-wrap">
                        <Text class="text-[12px] text-muted">名称</Text>
                  <TextInput label="请求头名称" placeholder="请求头名称，如 X-API-Key" value={h.key} onChange={(v) => { h.key = v }} class="grow basis-[150px] min-w-0" />
                        <Text class="text-[12px] text-muted">值</Text>
                        <TextInput password={!state.showHeaderValues} label="请求头值（可含令牌，可用 ${VAR}）" placeholder="请求头值，可用 ${VAR}" value={h.value} onChange={(v) => { h.value = v }} class="grow basis-[150px] min-w-0" />
                        <Button onClick={() => { removeEditHeader(h.id) }}>移除</Button>
                      </Row>
                        )}
                      </For>
                    </Column>
                    </Show>
                    <Show when={state.editHeaders.length === 0}>
                      <Text class="text-[13px] text-muted">还没有请求头，点「新增一行」填写名称与值。</Text>
                    </Show>
                    <Show when={state.editHeaderError !== ''}>
                      <Text class="text-[13px] text-error-text">{state.editHeaderError}</Text>
                    </Show>
                    <Row class="gap-1.5 items-center">
                      <Button onClick={addEditHeader}>新增一行</Button>
                      <Spacer />
                      <Button onClick={cancelHeaders}>取消</Button>
                      <PrimaryButton onClick={() => { applyHeaders(s) }}>完成</PrimaryButton>
                    </Row>
                  </Column>
                  </Show>
                  <Divider class="text-divider" />
                </Column>
                  )}
                </For>
              </Column>
              </Show>
            </Column>
            <Column class="gap-2.5">
              <Column class="gap-0">
                <Text class="text-[13px] font-semibold text-fg pt-0 px-0 pb-2">新增服务器</Text>
                <Divider class="text-divider" />
              </Column>
              <Row class="gap-2 items-start flex-wrap">
                <Column class="gap-1.5 grow basis-[240px] min-w-0">
                  <Text class="text-[13px] font-semibold text-fg">名称</Text>
                  <TextInput label="服务器名称" placeholder="名称,如 filesystem" value={state.newName} onChange={(v) => { state.newName = v }} />
                </Column>
                <Column class="gap-1.5 grow basis-[240px] min-w-0">
                  <Text class="text-[13px] font-semibold text-fg">命令</Text>
                  <TextInput label="stdio 命令" placeholder="stdio 命令,如 npx" value={state.newCommand} onChange={(v) => { state.newCommand = v }} />
                </Column>
              </Row>
              <Row class="gap-2 items-end flex-wrap">
                <Column class="gap-1.5 grow basis-[240px] min-w-0">
                  <Text class="text-[13px] font-semibold text-fg">stdio 参数</Text>
                  <TextInput label="stdio 参数（空格分隔）" placeholder="stdio 参数,空格分隔" value={state.newArgs} onChange={(v) => { state.newArgs = v }} />
                </Column>
                <Column class="gap-1.5 grow basis-[240px] min-w-0">
                  <Text class="text-[13px] font-semibold text-fg">URL</Text>
                  <TextInput label="HTTP URL" placeholder="HTTP URL" value={state.newURL} onChange={(v) => { state.newURL = v }} />
                </Column>
                <Button disabled={state.busy !== ''} onClick={add}>添加</Button>
              </Row>
              <Show when={state.formError !== ''}>
                <Text class="text-[13px] text-error-text">{state.formError}</Text>
              </Show>
              <Row class="gap-1.5 items-center">
                <Text class="text-[13px] text-muted">HTTP 请求头（可选）</Text>
                <Row role="button" focusable label={state.showHeaderValues ? '隐藏请求头值' : '显示请求头值'} onClick={() => { state.showHeaderValues = !state.showHeaderValues }} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[12px] text-muted">{state.showHeaderValues ? '隐藏值' : '显示值'}</Text></Row>
                <Spacer />
                <Button onClick={addNewHeader}>添加请求头</Button>
              </Row>
              <Show when={state.newHeaders.length > 0}>
                <Column class="gap-1.5">
                <For each={state.newHeaders} key={(h) => h.id}>
                  {(h) => (
                    <Row class="gap-1.5 items-center flex-wrap">
                  <Text class="text-[12px] text-muted">名称</Text>
                  <TextInput label="请求头名称" placeholder="请求头名称，如 X-API-Key" value={h.key} onChange={(v) => { h.key = v }} class="grow basis-[150px] min-w-0" />
                  <Text class="text-[12px] text-muted">值</Text>
                  <TextInput password={!state.showHeaderValues} label="请求头值（可含令牌，可用 ${VAR}）" placeholder="请求头值，可用 ${VAR}" value={h.value} onChange={(v) => { h.value = v }} class="grow basis-[150px] min-w-0" />
                  <Button onClick={() => { removeNewHeader(h.id) }}>移除</Button>
                </Row>
                  )}
                </For>
              </Column>
              </Show>
            </Column>
          </Column>
          </Show>
        </Column>
      </ScrollView>
    </Column>
  )
}

