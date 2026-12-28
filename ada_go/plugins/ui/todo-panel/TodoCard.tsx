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
    <Column style={{ gap: 0, width: "100%", alignItems: "end" }}>
      <Show when={state.total > 0}>
        <Column style={{ gap: 0, width: "100%", alignItems: "end" }}>
        <Show when={state.open}>
          <Column style={{ width: "100%", gap: 0, borderRadius: 6, overflow: "clip", borderWidth: 1, borderColor: theme().border, background: theme().elevated, shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
          <Row onClick={toggle} style={{ padding: "10,12,10,12", gap: 6, alignItems: "center", cursor: "pointer", background: theme().elevated, hover: { background: theme().fillHover } }}>
            <Icon name="list-todo" style={{ fontSize: 14, color: theme().muted }} />
            <Text style={{ fontSize: 12, fontWeight: 600, color: theme().muted }}>任务</Text>
            <Show when={state.title !== ''}>
              <Text style={{ fontSize: 12, flexGrow: 1, singleLine: true, minWidth: 0, color: theme().tertiary }}>{state.title}</Text>
            </Show>
            <Text style={{ fontSize: 12, color: progressColor() }}>{state.progress}</Text>
            <Icon name="chevron-down" style={{ fontSize: 12, color: theme().tertiary }} />
          </Row>
          <Divider style={{ color: theme().divider }} />
          <Show when={state.open}>
            <ScrollView style={{ maxHeight: 200 }}>
            <Column style={{ gap: 6, padding: 12 }}>
              <For each={state.steps} key={(step) => step.content}>
                {(step) => (
                  <Row style={{ gap: 8, alignItems: "start" }}>
                <Show when={step.status !== 'in_progress'}>
                  <Icon name={stepIcon(step.status)} style={{ fontSize: 13, color: stepColor(step.status) }} />
                </Show>
                <Show when={step.status === 'in_progress'}>
                  <Icon name="circle-dot" style={{ fontSize: 13, color: stepColor(step.status) }} />
                </Show>
                <Text style={{ fontSize: 12, flexGrow: 1, lineHeight: 1.45, color: stepTextColor(step.status) }}>{step.content}</Text>
                <Show when={step.priority === 'high'}>
                  <Text style={{ fontSize: 12, color: theme().warningText }}>高</Text>
                </Show>
              </Row>
                )}
              </For>
              <Spacer style={{ height: 10 }} />
            </Column>
          </ScrollView>
          </Show>
        </Column>
        </Show>
        <Show when={!state.open}>
          <Row onClick={toggle} style={{ width: 36, height: 36, borderRadius: 6, alignItems: "center", justifyContent: "center", cursor: "pointer", borderWidth: 1, borderColor: theme().border, background: theme().elevated, hover: { background: theme().fillHover } }}><Icon name="list-todo" style={{ fontSize: 16, color: theme().muted }} /></Row>
        </Show>
      </Column>
      </Show>
    </Column>
  )
}

