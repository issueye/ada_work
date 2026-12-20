import { reactive } from 'ada:surface'

export default {
  name: 'TodoCard',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      sessionId: 0,
      title: '',
      steps: [],
      done: 0,
      total: 0,
      progress: '',
      open: true,
      openBySession: {},
    })

    function apply(todo) {
      if (!todo || !todo.sessionId) {
        state.sessionId = 0
        state.title = ''
        state.steps = []
        state.done = 0
        state.total = 0
        state.progress = ''
        return
      }
      state.sessionId = todo.sessionId
      state.title = todo.title || ''
      state.steps = todo.steps || []
      state.done = todo.done || 0
      state.total = todo.total || 0
      state.progress = String(state.done) + '/' + String(state.total)
      const saved = state.openBySession[state.sessionId]
      state.open = typeof saved === 'boolean' ? saved : true
    }

    apply(ctx.api.call('host', 'todo.get'))
    ctx.on('todo', apply)

    function toggle() {
      state.open = !state.open
      state.openBySession[state.sessionId] = state.open
    }

    function stepIcon(status) {
      if (status === 'completed') return 'check-circle-2'
      if (status === 'in_progress') return 'circle-dot'
      return 'circle'
    }

    function stepColor(status) {
      if (status === 'completed') return theme.muted || '#666'
      if (status === 'in_progress') return theme.info || theme.accent || '#175CD3'
      return theme.tertiary || '#999'
    }

    function stepTextColor(status) {
      if (status === 'completed') return theme.muted || '#666'
      if (status === 'in_progress') return theme.fg || '#111'
      return theme.tertiary || '#999'
    }

    function progressColor() {
      if (state.total > 0 && state.done === state.total) return theme.successText || theme.success || '#047857'
      for (const step of state.steps) {
        if (step.status === 'in_progress') return theme.info || theme.accent || '#BD481B'
      }
      return theme.tertiary || '#72726A'
    }

    return { state, theme, toggle, stepIcon, stepColor, stepTextColor, progressColor }
  },
}

export const template = (
/* 没有计划时整张卡不渲染。
       它现在占的是对话消息区右上角的浮动插槽 chat.overlay.top_right；宿主不再替它判断
       「当前会话有没有计划」——那条判断本来就该归组件自己:
       否则一个没有计划的会话会永远挂着一个「任务 0/0」的空胶囊。
       条件必须写在内层:编译器不允许根元素带 a-if(a-if 会替换掉整个根)。 */
  /* 停靠右侧:展开显示完整任务列表;收起只保留一枚靠右的 36×36 图标,
       图标颜色随进度/进行中状态变化。 */
  <Column gap="0" width="100%" align="end">
    <Column a-if={state.total > 0} gap="0" width="100%" align="end">
    <Column a-if={state.open} width="100%" gap="0" radius="12" clip border="1" a-bind:border-color={theme.border} shadow="2" shadow-y="1" shadow2="32" shadow2-y="12" a-bind:background={theme.elevated}>
      <Row a-on:click={toggle} padding="10,12,10,12" gap="6" align="center" cursor="pointer" animate="160" animate-ease="out" a-bind:background={theme.elevated} a-bind:hover-background={theme.bg}>
        <Icon name="list-todo" font-size="14" a-bind:color={theme.muted} />
        <Text font-size="12" font-weight="600" a-bind:color={theme.muted}>任务</Text>
        <Text a-if={state.title !== ''} font-size="12" grow single-line min-width="0" a-bind:color={theme.tertiary}>{state.title}</Text>
        <Text font-size="12" a-bind:color={progressColor()}>{state.progress}</Text>
        <Icon name="chevron-down" font-size="12" a-bind:color={theme.tertiary} />
      </Row>
      <Divider a-bind:color={theme.border} />
      <Scroll a-if={state.open} max-height="200">
        <Column gap="6" padding="12" stagger="26" stagger-from="start">
          <Row a-for="step in state.steps" a-key={step.content} gap="8" align="start" transition="180" transition-ease="out" enter exit>
            <Icon a-if={step.status !== 'in_progress'} a-bind:name={stepIcon(step.status)} font-size="13" animate="200" animate-ease="out" a-bind:color={stepColor(step.status)} />
            <Icon a-if={step.status === 'in_progress'} name="circle-dot" font-size="13" animate="200" animate-ease="out" a-bind:color={stepColor(step.status)}
              keyframes="0%:1;50%:0.35;100%:1" keyframes-property="opacity" keyframes-duration="1200" keyframes-repeat="forever" />
            <Text font-size="12" grow line-height="1.45" animate="200" animate-ease="out" a-bind:color={stepTextColor(step.status)}>{step.content}</Text>
            <Text a-if={step.priority === 'high'} font-size="12" a-bind:color={theme.warningText || '#B54708'}>高</Text>
          </Row>
          <Spacer height="10" />
        </Column>
      </Scroll>
    </Column>
    <Row a-if={!state.open} a-on:click={toggle} width="36" height="36" radius="10"
         align="center" justify="center" cursor="pointer" border="1"
         a-bind:border-color={theme.border} a-bind:background={theme.elevated} a-bind:hover-background={theme.bg}
         shadow="2" shadow-y="1" shadow2="32" shadow2-y="12" animate="160" animate-ease="out">
      <Icon name="list-todo" font-size="16" a-bind:color={progressColor()} />
    </Row>
    </Column>
  </Column>
)
