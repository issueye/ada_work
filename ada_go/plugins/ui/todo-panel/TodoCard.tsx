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
    open: false,
    openBySession: {},
    // 批2:读取失败显错误条可重试,不留空白/旧数据静默;重试 busy 防重复。
    loadError: '',
    retrying: false,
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
    state.open = typeof saved === 'boolean' ? saved : false
  }

  async function load() {
    if (state.retrying) return
    state.retrying = true
    try {
      apply(await host.dispatch("host.todo.get"))
      state.loadError = ''
    } catch (e) {
      state.loadError = '任务加载失败: ' + String(e && e.message ? e.message : e)
    } finally {
      state.retrying = false
    }
  }
  load()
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
    它现在是对话区右上(窄窗左上)浮窗可收缩卡片,占 chat.overlay.top_right 槽由宿主定位;
    宿主不再替它判断「当前会话有没有计划」——那条判断本来就该归组件自己:
    否则一个没有计划的会话会永远挂着一个「任务 0/0」的空卡。
    条件必须写在内层:编译器不允许根元素带 a-if(a-if 会替换掉整个根)。 */
    /* 默认收缩为一条计数入口(设计稿 floatstrip:任务 done/total);
    展开:标题+done/total+步骤清单。收缩状态按会话记住,
    有新步骤只更新计数不自动弹开。 */
    <Column class="gap-0 w-[100%] items-end">
      <Show when={state.loadError !== ''}>
        <Row class="gap-2 items-center py-2 px-3 rounded-md border border-border bg-elevated">
          <Text class="text-[12px] text-error-text">{state.loadError}</Text>
          <Row role="button" focusable disabled={state.retrying} label="重试加载任务" onClick={load} class="py-1.5 px-2.5 min-h-[28px] items-center shrink-0 rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[12px] text-muted">{state.retrying ? '重试中…' : '重试'}</Text></Row>
        </Row>
      </Show>
      <Show when={state.total > 0}>
        <Column class={() => "gap-0 rounded-md overflow-clip border border-border bg-elevated" + (state.open ? " w-[100%]" : "")}>
          <Row role="button" focusable label={state.open ? '收缩任务卡' : '展开任务卡'} expanded={state.open} tooltip={state.open ? '收缩任务卡' : '展开任务卡'} onClick={toggle} class="py-2.5 px-3 gap-1.5 items-center cursor-pointer bg-elevated hover:bg-fill-hover">
            <Icon name="list-todo" class="text-[14px] text-muted" />
            <Text class="text-[13px] font-semibold text-fg">任务</Text>
            <Text tooltip={state.title} class="text-[12px] grow truncate basis-0 min-w-0 text-tertiary">{state.open ? state.title : ''}</Text>
            <Text class="text-[12px]" style={{ color: progressColor() }}>{state.progress}</Text>
            <Icon name={state.open ? 'chevron-down' : 'chevron-right'} class="text-[14px] text-tertiary" />
          </Row>
          <Show when={state.open}>
            <Column class="gap-0">
              <Divider class="text-divider" />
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
                        <Text class="text-[13px] grow leading-[1.45]" style={{ color: stepTextColor(step.status) }}>{step.content}</Text>
                        <Show when={step.priority === 'high'}>
                          <Text class="text-[12px] text-warning-text">高</Text>
                        </Show>
                      </Row>
                    )}
                  </For>
                  <Spacer class="h-[2px]" />
                </Column>
              </ScrollView>
            </Column>
          </Show>
        </Column>
      </Show>
    </Column>
  )
}

