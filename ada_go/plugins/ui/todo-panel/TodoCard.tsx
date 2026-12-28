import { Column, Divider, For, Icon, Row, ScrollView, Show, Spacer, Text, reactive } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function TodoCard(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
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

  host.dispatch("host.todo.get").then(apply)
  onEvent("plugin.todo-panel.todo", apply)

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
    if (status === 'completed') return theme().muted
    if (status === 'in_progress') return theme().accentInk
    return theme().tertiary
  }

  function stepTextColor(status) {
    if (status === 'completed') return theme().muted
    if (status === 'in_progress') return theme().fg
    return theme().tertiary
  }

  function progressColor() {
    if (state.total > 0 && state.done === state.total) return theme().successText
    for (const step of state.steps) {
      if (step.status === 'in_progress') return theme().accentInk
    }
    return theme().tertiary
  }
  return (
    /* 没有计划时整张卡不渲染。
    它现在占的是对话消息区右上角的浮动插槽 chat.overlay.top_right；宿主不再替它判断
    「当前会话有没有计划」——那条判断本来就该归组件自己:
    否则一个没有计划的会话会永远挂着一个「任务 0/0」的空胶囊。
    条件必须写在内层:编译器不允许根元素带 a-if(a-if 会替换掉整个根)。 */
    /* 停靠右侧:展开显示完整任务列表;收起只保留一枚靠右的 36×36 图标,
    图标颜色随进度/进行中状态变化。 */
    <Column class="gap-0 w-[100%] items-end">
      <Show when={state.total > 0}>
        <Column class="gap-0 w-[100%] items-end">
        <Show when={state.open}>
          <Column class="w-[100%] gap-0 rounded-md overflow-clip border border-border bg-elevated" style={{ shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
          <Row onClick={toggle} class="py-2.5 px-3 gap-1.5 items-center cursor-pointer bg-elevated hover:bg-fill-hover">
            <Icon name="list-todo" class="text-[14px] text-muted" />
            <Text class="text-[12px] font-semibold text-muted">任务</Text>
            <Show when={state.title !== ''}>
              <Text class="text-[12px] grow truncate min-w-0 text-tertiary">{state.title}</Text>
            </Show>
            <Text class="text-[12px]" style={{ color: progressColor() }}>{state.progress}</Text>
            <Icon name="chevron-down" class="text-[12px] text-tertiary" />
          </Row>
          <Divider class="text-divider" />
          <Show when={state.open}>
            <ScrollView class="max-h-[200px]">
            <Column class="gap-1.5 p-3">
              <For each={state.steps} key={(step) => step.content}>
                {(step) => (
                  <Row class="gap-2 items-start">
                <Show when={step.status !== 'in_progress'}>
                  <Icon name={stepIcon(step.status)} class="text-[13px]" style={{ color: stepColor(step.status) }} />
                </Show>
                <Show when={step.status === 'in_progress'}>
                  <Icon name="circle-dot" class="text-[13px]" style={{ color: stepColor(step.status) }} />
                </Show>
                <Text class="text-[12px] grow leading-[1.45]" style={{ color: stepTextColor(step.status) }}>{step.content}</Text>
                <Show when={step.priority === 'high'}>
                  <Text class="text-[12px] text-warning-text">高</Text>
                </Show>
              </Row>
                )}
              </For>
              <Spacer class="h-[10px]" />
            </Column>
          </ScrollView>
          </Show>
        </Column>
        </Show>
        <Show when={!state.open}>
          <Row onClick={toggle} class="w-[36px] h-[36px] rounded-md items-center justify-center cursor-pointer border border-border bg-elevated hover:bg-fill-hover"><Icon name="list-todo" class="text-[16px] text-muted" /></Row>
        </Show>
      </Column>
      </Show>
    </Column>
  )
}

