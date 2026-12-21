import { reactive } from 'ada:surface'

export default {
  name: 'ComputerUse',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      history: [],
      scripts: [],
      scriptInput: '',
      message: '',
      loaded: false,
    })

    function errorText(e) {
      if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
      return String(e)
    }

    function reload() {
      try {
        const h = ctx.api.call('host', 'computer.history.list', { limit: 100 }) || []
        const s = ctx.api.call('host', 'computer.script.list', {}) || []
        state.history = Array.isArray(h) ? h : []
        state.scripts = Array.isArray(s) ? s : []
        state.loaded = true
      } catch (e) {
        state.message = errorText(e)
      }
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
        reload()
      } catch (e) {
        state.message = errorText(e)
      }
    }

    function clearHistory() {
      try {
        ctx.api.call('host', 'computer.history.clear', {})
        reload()
      } catch (e) {
        state.message = errorText(e)
      }
    }

    reload()
    return { state, theme, reload, scriptText, runScript, clearHistory }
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
        <Text font-size="16" font-weight="600" a-bind:color={theme.fg}>computer_use</Text>
        <Text font-size="11" a-bind:color={theme.tertiary}>独立进程 · 截图 / 鼠标 / 键盘 / 无障碍 / 后台窗口 / 脚本</Text>
      </Column>
      <Spacer />
      <Text font-size="12" a-bind:color={theme.tertiary}>{state.history.length} 条记录 · {state.scripts.length} 个脚本</Text>
      <Button a-on:click={reload}>刷新</Button>
      <Button a-on:click={clearHistory}>清空记录</Button>
    </Row>
    <Row gap="6" align="center" padding="0,16,8,16">
      <TextInput a-model={state.scriptInput} grow placeholder='脚本 JSON 数组：[{"method":"mouse.click","params":{"x":10,"y":10}}]' />
      <PrimaryButton a-on:click={runScript}>运行脚本</PrimaryButton>
    </Row>
    <Text a-if={state.message !== ''} font-size="12" padding="0,16,6,16" a-bind:color={theme.tertiary}>{state.message}</Text>
    <Row grow basis="0" min-height="0" gap="14" padding="0,16,12,16" align="stretch">
      <Column grow basis="0" min-width="0" gap="4">
        <Text font-size="11" font-weight="600" a-bind:color={theme.muted}>操作记录</Text>
        <Scroll grow min-height="0" radius="10" border="1"
                a-bind:border-color={theme.border} a-bind:background={theme.panel}>
          <Column padding="6" gap="4">
            <Text a-if={state.loaded && state.history.length === 0} font-size="12" a-bind:color={theme.tertiary} padding="8">还没有操作记录。可以让模型调用 computer_* 工具，或在上方运行脚本。</Text>
            <Column a-for="h in state.history" a-key={h.time + h.method}
                    padding="7,9" gap="2" radius="8" a-bind:background={theme.bg}>
              <Row gap="6" align="center">
                <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>{h.method}</Text>
                <Text font-size="11" a-bind:color={h.ok ? theme.accent : (theme.errorText || '#B4444C')}>{h.ok ? '成功' : '失败'}</Text>
                <Spacer />
                <Text font-size="10" a-bind:color={theme.tertiary}>{h.time} · {h.durationMs}ms</Text>
              </Row>
              <Text a-if={!!h.input} font-size="11" single-line a-bind:color={theme.tertiary}>{h.input}</Text>
              <Text a-if={!!h.error} font-size="11" a-bind:color={theme.errorText || '#B4444C'}>{h.error}</Text>
            </Column>
          </Column>
        </Scroll>
      </Column>
      <Column width="340" min-height="0" gap="4">
        <Text font-size="11" font-weight="600" a-bind:color={theme.muted}>脚本记录</Text>
        <Scroll grow min-height="0" radius="10" border="1"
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
              <Text font-size="11" a-bind:color={theme.tertiary}>{scriptText(s)}</Text>
              <Text a-if={!!s.error} font-size="11" a-bind:color={theme.errorText || '#B4444C'}>{s.error}</Text>
            </Column>
          </Column>
        </Scroll>
      </Column>
    </Row>
  </Column>
)
