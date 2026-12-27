import { reactive } from 'ada:surface'

export default {
  name: 'McpCard',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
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

    function reload() {
      apply(ctx.api.call('host', 'mcp.get'))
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
      return state.testOK ? (theme.muted) : (theme.errorText)
    }

    async function probe(s) {
      state.testName = s.name
      state.testText = '测试中…'
      state.testOK = true
      try {
        const r = await ctx.api.callAsync('host', 'mcp.test', s)
        state.testOK = !!r.ok
        const server = r.serverName || s.name
        const version = r.serverVersion ? ' ' + r.serverVersion : ''
        const message = r.ok
          ? '连接成功 · ' + server + version + ' · ' + r.tools + ' 个工具 · ' + r.milliseconds + 'ms'
          : '连接失败 · ' + (r.error || '未知错误')
        state.testText = message
        // 状态在异步回调里可能来不及触发重绘;toast 由宿主直接画,保证结果可见。
        ctx.toast(message)
      } catch (e) {
        state.testOK = false
        state.testText = '测试失败: ' + String(e)
        ctx.toast('测试失败: ' + String(e))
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
      state.servers.push({
        name: name,
        command: state.newCommand.trim(),
        args: args,
        env: {},
        url: state.newURL.trim(),
        headers: headerResult.headers,
        timeoutMs: 0,
        enabled: true,
      })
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

    function save() {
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
        apply(ctx.api.call('host', 'mcp.save', state.servers))
        state.status = ''
        ctx.toast('MCP 配置已保存,重启机器人进程生效')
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
    ctx.on('session', reload)
    // 整页(page.main)由宿主统一开关与返回;保存后留在本页继续编辑。
    ctx.on('open', function () {
      state.status = ''
      state.testName = ''
      reload()
    })
    return {
      state, theme, refresh, add, remove, save, transport, enabled, toggle, probe, testColor,
      headerCount, headerNames, addNewHeader, removeNewHeader,
      toggleHeaders, addEditHeader, removeEditHeader, cancelHeaders, applyHeaders,
    }
  },
}

export const template = (
/* MCP 客户端整页(page.main):页头与返回栏由宿主画,这里画当前机器人的服务器列表。
       配置保存在当前机器人的 .ada/mcp.json;保存后重启机器人进程生效。
       统一骨架:行式列表 + 发丝线,不套卡片。 */
  <Column fill gap="0">
    <Scroll fill-y grow min-height="0">
      <Column padding="16,24" gap="16">
        <Row gap="8" align="center">
          <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>{state.pathText}</Text>
          <Button a-on:click={refresh}>刷新</Button>
          <PrimaryButton a-on:click={save}>保存</PrimaryButton>
        </Row>
        <Text a-if={state.error !== ''} font-size="13" a-bind:color={theme.errorText}>{state.error}</Text>
        <Text a-if={state.status !== ''} font-size="13" a-bind:color={theme.muted}>{state.status}</Text>

        <Column a-if={state.available} gap="16">
          <Column gap="0">
            <Row gap="8" align="center" padding="0,0,8,0">
              <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>服务器</Text>
              <Spacer />
              <Text font-size="12" a-bind:color={theme.tertiary}>{state.servers.length} 个</Text>
            </Row>
            <Divider a-bind:color={theme.divider} />
            <Text a-if={state.servers.length === 0} font-size="13" a-bind:color={theme.muted} padding="10,0">还没有配置 MCP 服务器。</Text>
            <Column a-if={state.servers.length > 0} gap="0">
              <Column a-for="s in state.servers" a-key={s.name} gap="0"
                      transition="150" transition-ease="out" enter exit>
                <Row gap="10" align="center" padding="9,8" radius="6"
                     a-bind:hover-background={theme.fillHover}>
                  <Text font-size="13" a-bind:color={enabled(s) ? theme.successText : theme.tertiary}>●</Text>
                  <Column gap="2" grow basis="0" min-width="0">
                    <Row gap="6" align="center">
                      <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>{s.name}</Text>
                      <Text a-if={!enabled(s)} font-size="12" a-bind:color={theme.errorText}>已停用</Text>
                    </Row>
                    <Text font-size="12" single-line a-bind:color={theme.muted}>{transport(s)}</Text>
                    <Text a-if={headerCount(s) > 0} font-size="12" single-line a-bind:color={theme.tertiary}>请求头 {headerCount(s)} 项：{headerNames(s)}</Text>
                    <Text a-if={state.testName === s.name} font-size="12" a-bind:color={testColor()}>{state.testText}</Text>
                  </Column>
                  <Row a-on:click={probe(s)} role="button" focusable a-bind:label={'测试 ' + s.name} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.accentInk}>测试</Text>
                  </Row>
                  <Row a-if={!!s.url} a-on:click={toggleHeaders(s)} role="button" focusable a-bind:label={'编辑请求头 ' + s.name} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.accentInk}>编辑请求头</Text>
                  </Row>
                  <Row a-if={enabled(s)} a-on:click={toggle(s)} role="button" focusable a-bind:label={'停用 ' + s.name} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.accentInk}>停用</Text>
                  </Row>
                  <Row a-if={!enabled(s)} a-on:click={toggle(s)} role="button" focusable a-bind:label={'启用 ' + s.name} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.accentInk}>启用</Text>
                  </Row>
                  <Row a-on:click={remove(s.name)} role="button" focusable a-bind:label={'删除 ' + s.name} padding="4,6" radius="6" cursor="pointer"
                       a-bind:hover-background={theme.fillSelected}>
                    <Text font-size="13" a-bind:color={theme.muted}>删除</Text>
                  </Row>
                </Row>
                <Column a-if={state.editHeader === s.name} gap="8" padding="10,8,12,28">
                  <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>HTTP 请求头</Text>
                  <Text font-size="12" a-bind:color={theme.muted}>值可写 $&#123;MCP_TOKEN&#125; 引用环境变量；保存后需重启机器人进程。</Text>
                  <Column a-if={state.editHeaders.length > 0} gap="6">
                    <Row a-for="h in state.editHeaders" a-key={h.id} gap="6" align="center">
                      <TextInput a-model={h.key} placeholder="请求头名称，如 X-API-Key" grow />
                      <TextInput a-model={h.value} placeholder="请求头值，可用 ${VAR}" grow />
                      <Button a-on:click={removeEditHeader(h.id)}>移除</Button>
                    </Row>
                  </Column>
                  <Text a-if={state.editHeaders.length === 0} font-size="13" a-bind:color={theme.muted}>还没有请求头，点「新增一行」填写名称与值。</Text>
                  <Text a-if={state.editHeaderError !== ''} font-size="13" a-bind:color={theme.errorText}>{state.editHeaderError}</Text>
                  <Row gap="6" align="center">
                    <Button a-on:click={addEditHeader}>新增一行</Button>
                    <Spacer />
                    <Button a-on:click={cancelHeaders}>取消</Button>
                    <PrimaryButton a-on:click={applyHeaders(s)}>完成</PrimaryButton>
                  </Row>
                </Column>
                <Divider a-bind:color={theme.divider} />
              </Column>
            </Column>
          </Column>

          <Column gap="10">
            <Column gap="0">
              <Text font-size="13" font-weight="600" a-bind:color={theme.fg} padding="0,0,8,0">新增服务器</Text>
              <Divider a-bind:color={theme.divider} />
            </Column>
            <Row gap="8" align="center">
              <TextInput a-model={state.newName} placeholder="名称,如 filesystem" grow />
              <TextInput a-model={state.newCommand} placeholder="stdio 命令,如 npx" grow />
            </Row>
            <Row gap="8" align="center">
              <TextInput a-model={state.newArgs} placeholder="stdio 参数,空格分隔" grow />
              <TextInput a-model={state.newURL} placeholder="HTTP URL" grow />
              <Button a-on:click={add}>添加</Button>
            </Row>
            <Row gap="6" align="center">
              <Text font-size="13" a-bind:color={theme.muted}>HTTP 请求头（可选）</Text>
              <Spacer />
              <Button a-on:click={addNewHeader}>添加请求头</Button>
            </Row>
            <Column a-if={state.newHeaders.length > 0} gap="6">
              <Row a-for="h in state.newHeaders" a-key={h.id} gap="6" align="center">
                <TextInput a-model={h.key} placeholder="请求头名称，如 X-API-Key" grow />
                <TextInput a-model={h.value} placeholder="请求头值，可用 ${VAR}" grow />
                <Button a-on:click={removeNewHeader(h.id)}>移除</Button>
              </Row>
            </Column>
          </Column>
        </Column>
      </Column>
    </Scroll>
  </Column>
)
