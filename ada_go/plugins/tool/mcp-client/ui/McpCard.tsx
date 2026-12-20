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
    })

    function apply(info) {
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

    function testColor() {
      return state.testOK ? (theme.tertiary || '#6E6E6E') : (theme.errorText || '#B93B12')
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
      const args = state.newArgs.trim() === '' ? [] : state.newArgs.trim().split(/\s+/)
      state.servers.push({
        name: name,
        command: state.newCommand.trim(),
        args: args,
        env: {},
        url: state.newURL.trim(),
        headers: {},
        timeoutMs: 0,
        enabled: true,
      })
      state.newName = ''
      state.newCommand = ''
      state.newArgs = ''
      state.newURL = ''
      state.status = '未保存'
    }

    function remove(name) {
      state.servers = state.servers.filter((s) => s.name !== name)
      if (state.testName === name) state.testName = ''
      state.status = '未保存'
    }

    function save() {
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
    return { state, theme, refresh, add, remove, save, transport, enabled, toggle, probe, testColor }
  },
}

export const template = (
/* MCP 客户端整页(page.main):页头与返回栏由宿主画,这里画当前机器人的服务器列表。
       配置保存在当前机器人的 .ada/mcp.json;保存后重启机器人进程生效。 */
  <Column fill gap="0">
    <Scroll fill-y grow>
      <Column padding="16,24" gap="12">
        <Row justify="space-between" align="center" gap="8">
          <Text font-size="12" single-line grow basis="0" min-width="0" a-bind:color={theme.tertiary}>{state.pathText}</Text>
          <Button a-on:click={refresh}>刷新</Button>
          <PrimaryButton a-on:click={save}>保存</PrimaryButton>
        </Row>
        <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B93B12'}>{state.error}</Text>
        <Text a-if={state.status !== ''} font-size="12" a-bind:color={theme.tertiary}>{state.status}</Text>

        <Column a-if={state.available} gap="12">
          <Text a-if={state.servers.length === 0} font-size="12" a-bind:color={theme.tertiary}>还没有配置 MCP 服务器。</Text>
          <Column a-if={state.servers.length > 0} gap="8">
            <Row a-for="s in state.servers" a-key={s.name} gap="8" align="center" padding="10,12" radius="12" border="1"
                 a-bind:border-color={theme.border} a-bind:background={theme.elevated}
                 transition="150" transition-ease="out" enter exit>
              <Column gap="2" grow basis="0" min-width="0">
                <Row gap="6" align="center">
                  <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>{s.name}</Text>
                  <Text a-if={!enabled(s)} font-size="12" a-bind:color={theme.errorText || '#B93B12'}>已停用</Text>
                </Row>
                <Text font-size="12" single-line a-bind:color={theme.tertiary}>{transport(s)}</Text>
                <Text a-if={state.testName === s.name} font-size="12" a-bind:color={testColor()}>{state.testText}</Text>
              </Column>
              <Button a-on:click={probe(s)}>测试</Button>
              <Button a-if={enabled(s)} a-on:click={toggle(s)}>停用</Button>
              <Button a-if={!enabled(s)} a-on:click={toggle(s)}>启用</Button>
              <Button a-on:click={remove(s.name)}>删除</Button>
            </Row>
          </Column>
          <Divider a-bind:color={theme.border} />
          <Column gap="8">
            <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>新增服务器</Text>
            <Row gap="6" align="center">
              <TextInput a-model={state.newName} placeholder="名称,如 filesystem" grow />
              <TextInput a-model={state.newCommand} placeholder="stdio 命令,如 npx" grow />
            </Row>
            <Row gap="6" align="center">
              <TextInput a-model={state.newArgs} placeholder="stdio 参数,空格分隔" grow />
              <TextInput a-model={state.newURL} placeholder="HTTP URL" grow />
              <Button a-on:click={add}>添加</Button>
            </Row>
          </Column>
        </Column>
      </Column>
    </Scroll>
  </Column>
)
