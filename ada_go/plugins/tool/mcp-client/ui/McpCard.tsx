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
  })

  function apply(info) {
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
  }

  async function reload() {
    apply(await host.dispatch("host.mcp.get"))
  }

  function refresh() {
    state.status = ''
    state.testName = ''
    reload()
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
    state.status = '请求头已更新，点击保存后生效'
  }

  function testColor() {
    return state.testOK ? (theme().muted) : (theme().errorText)
  }

  async function probe(s) {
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
      // 状态在异步回调里可能来不及触发重绘;toast 由宿主直接画,保证结果可见。
      toast(message)
    } catch (e) {
      state.testOK = false
      state.testText = '测试失败: ' + String(e)
      toast('测试失败: ' + String(e))
    }
  }

  function add() {
    const name = state.newName.trim()
    if (name === '') {
      state.status = '先填名称'
      return
    }
    for (const s of state.servers) {
      if (s.name === name) {
        state.status = '名称已存在'
        return
      }
    }
    const headerResult = headersFromRows(state.newHeaders)
    if (headerResult.error !== '') {
      state.status = headerResult.error
      return
    }
    if (Object.keys(headerResult.headers).length > 0 && state.newURL.trim() === '') {
      state.status = '请求头只用于 HTTP 服务器，请填 HTTP URL'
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

  function remove(name) {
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
    try {
      apply(await host.dispatch("host.mcp.save", state.servers))
      state.status = ''
      toast('MCP 配置已保存,重启机器人进程生效')
    } catch (e) {
      state.status = '保存失败: ' + String(e)
    }
  }

  function transport(s) {
    if (s.url) return 'HTTP · ' + s.url
    let text = 'stdio · ' + (s.command || '')
    if (s.args && s.args.length > 0) text += ' ' + s.args.join(' ')
    return text
  }

  reload()
  onEvent("plugin.mcp-client.session", reload)
  // 整页(page.main)由宿主统一开关与返回;保存后留在本页继续编辑。
  onEvent("plugin.mcp-client.open", function () {
    state.status = ''
    state.testName = ''
    reload()
  })
  return (
    /* MCP 客户端整页(page.main):页头与返回栏由宿主画,这里画当前机器人的服务器列表。
    配置保存在当前机器人的 .ada/mcp.json;保存后重启机器人进程生效。
    统一骨架:行式列表 + 发丝线,不套卡片。 */
    <Column style={{ width: "fill", height: "fill", gap: 0 }}>
      <ScrollView style={{ height: "fill", flexGrow: 1, minHeight: 0 }}>
        <Column style={{ padding: "16,24", gap: 16 }}>
          <Row style={{ gap: 8, alignItems: "center" }}>
            <Text style={{ fontSize: 12, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: theme().tertiary }}>{state.pathText}</Text>
            <Button onClick={refresh}>刷新</Button>
            <PrimaryButton onClick={save}>保存</PrimaryButton>
          </Row>
          <Show when={state.error !== ''}>
            <Text style={{ fontSize: 13, color: theme().errorText }}>{state.error}</Text>
          </Show>
          <Show when={state.status !== ''}>
            <Text style={{ fontSize: 13, color: theme().muted }}>{state.status}</Text>
          </Show>
          <Show when={state.available}>
            <Column style={{ gap: 16 }}>
            <Column style={{ gap: 0 }}>
              <Row style={{ gap: 8, alignItems: "center", padding: "0,0,8,0" }}>
                <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>服务器</Text>
                <Spacer />
                <Text style={{ fontSize: 12, color: theme().tertiary }}>
                  {state.servers.length}
                   个
                </Text>
              </Row>
              <Divider style={{ color: theme().divider }} />
              <Show when={state.servers.length === 0}>
                <Text style={{ fontSize: 13, color: theme().muted, padding: "10,0" }}>还没有配置 MCP 服务器。</Text>
              </Show>
              <Show when={state.servers.length > 0}>
                <Column style={{ gap: 0 }}>
                <For each={state.servers} key={(s) => s.name}>
                  {(s) => (
                    <Column style={{ gap: 0 }}>
                  <Row style={{ gap: 10, alignItems: "center", padding: "9,8", borderRadius: 6, hover: { background: theme().fillHover } }}>
                    <Text style={{ fontSize: 13, color: enabled(s) ? theme().successText : theme().tertiary }}>●</Text>
                    <Column style={{ gap: 2, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
                      <Row style={{ gap: 6, alignItems: "center" }}>
                        <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>{s.name}</Text>
                        <Show when={!enabled(s)}>
                          <Text style={{ fontSize: 12, color: theme().errorText }}>已停用</Text>
                        </Show>
                      </Row>
                      <Text style={{ fontSize: 12, singleLine: true, color: theme().muted }}>{transport(s)}</Text>
                      <Show when={headerCount(s) > 0}>
                        <Text style={{ fontSize: 12, singleLine: true, color: theme().tertiary }}>
                        请求头 
                        {headerCount(s)}
                         项：
                        {headerNames(s)}
                      </Text>
                      </Show>
                      <Show when={state.testName === s.name}>
                        <Text style={{ fontSize: 12, color: testColor() }}>{state.testText}</Text>
                      </Show>
                    </Column>
                    <Row role="button" focusable label={'测试 ' + s.name} onClick={() => { probe(s) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>测试</Text></Row>
                    <Show when={!!s.url}>
                      <Row role="button" focusable label={'编辑请求头 ' + s.name} onClick={() => { toggleHeaders(s) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>编辑请求头</Text></Row>
                    </Show>
                    <Show when={enabled(s)}>
                      <Row role="button" focusable label={'停用 ' + s.name} onClick={() => { toggle(s) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>停用</Text></Row>
                    </Show>
                    <Show when={!enabled(s)}>
                      <Row role="button" focusable label={'启用 ' + s.name} onClick={() => { toggle(s) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().accentInk }}>启用</Text></Row>
                    </Show>
                    <Row role="button" focusable label={'删除 ' + s.name} onClick={() => { remove(s.name) }} style={{ padding: "4,6", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillSelected } }}><Text style={{ fontSize: 13, color: theme().muted }}>删除</Text></Row>
                  </Row>
                  <Show when={state.editHeader === s.name}>
                    <Column style={{ gap: 8, padding: "10,8,12,28" }}>
                    <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>HTTP 请求头</Text>
                    <Text style={{ fontSize: 12, color: theme().muted }}>值可写 $&#123;MCP_TOKEN&#125; 引用环境变量；保存后需重启机器人进程。</Text>
                    <Show when={state.editHeaders.length > 0}>
                      <Column style={{ gap: 6 }}>
                      <For each={state.editHeaders} key={(h) => h.id}>
                        {(h) => (
                          <Row style={{ gap: 6, alignItems: "center" }}>
                        <TextInput placeholder="请求头名称，如 X-API-Key" value={h.key} onChange={(v) => { h.key = v }} style={{ flexGrow: 1 }} />
                        <TextInput placeholder="请求头值，可用 ${VAR}" value={h.value} onChange={(v) => { h.value = v }} style={{ flexGrow: 1 }} />
                        <Button onClick={() => { removeEditHeader(h.id) }}>移除</Button>
                      </Row>
                        )}
                      </For>
                    </Column>
                    </Show>
                    <Show when={state.editHeaders.length === 0}>
                      <Text style={{ fontSize: 13, color: theme().muted }}>还没有请求头，点「新增一行」填写名称与值。</Text>
                    </Show>
                    <Show when={state.editHeaderError !== ''}>
                      <Text style={{ fontSize: 13, color: theme().errorText }}>{state.editHeaderError}</Text>
                    </Show>
                    <Row style={{ gap: 6, alignItems: "center" }}>
                      <Button onClick={addEditHeader}>新增一行</Button>
                      <Spacer />
                      <Button onClick={cancelHeaders}>取消</Button>
                      <PrimaryButton onClick={() => { applyHeaders(s) }}>完成</PrimaryButton>
                    </Row>
                  </Column>
                  </Show>
                  <Divider style={{ color: theme().divider }} />
                </Column>
                  )}
                </For>
              </Column>
              </Show>
            </Column>
            <Column style={{ gap: 10 }}>
              <Column style={{ gap: 0 }}>
                <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg, padding: "0,0,8,0" }}>新增服务器</Text>
                <Divider style={{ color: theme().divider }} />
              </Column>
              <Row style={{ gap: 8, alignItems: "center" }}>
                <TextInput placeholder="名称,如 filesystem" value={state.newName} onChange={(v) => { state.newName = v }} style={{ flexGrow: 1 }} />
                <TextInput placeholder="stdio 命令,如 npx" value={state.newCommand} onChange={(v) => { state.newCommand = v }} style={{ flexGrow: 1 }} />
              </Row>
              <Row style={{ gap: 8, alignItems: "center" }}>
                <TextInput placeholder="stdio 参数,空格分隔" value={state.newArgs} onChange={(v) => { state.newArgs = v }} style={{ flexGrow: 1 }} />
                <TextInput placeholder="HTTP URL" value={state.newURL} onChange={(v) => { state.newURL = v }} style={{ flexGrow: 1 }} />
                <Button onClick={add}>添加</Button>
              </Row>
              <Row style={{ gap: 6, alignItems: "center" }}>
                <Text style={{ fontSize: 13, color: theme().muted }}>HTTP 请求头（可选）</Text>
                <Spacer />
                <Button onClick={addNewHeader}>添加请求头</Button>
              </Row>
              <Show when={state.newHeaders.length > 0}>
                <Column style={{ gap: 6 }}>
                <For each={state.newHeaders} key={(h) => h.id}>
                  {(h) => (
                    <Row style={{ gap: 6, alignItems: "center" }}>
                  <TextInput placeholder="请求头名称，如 X-API-Key" value={h.key} onChange={(v) => { h.key = v }} style={{ flexGrow: 1 }} />
                  <TextInput placeholder="请求头值，可用 ${VAR}" value={h.value} onChange={(v) => { h.value = v }} style={{ flexGrow: 1 }} />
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

