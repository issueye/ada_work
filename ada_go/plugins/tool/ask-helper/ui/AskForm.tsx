import { Button, Column, For, Icon, Modal, PrimaryButton, Row, Show, Text, TextInput, onMount, reactive, toast, watch } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

export default function AskForm(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({
    open: false,
    id: '',
    items: [] as any[],
    step: 0,
    // picks 按题存「选中的选项 id 列表」:单选恒为 1 项,多选可多项。
    picks: [] as string[][],
    drafts: [] as string[],
    draft: '',
    opts: [] as any[],
    question: '',
    progress: '',
    hint: '',
    error: '',
    free: false,
    multi: false,
    last: true,
  })

  // sync 把当前题的展示字段摊平到 state,模板只读这些字段。
  function sync() {
    const items = state.items
    if (items.length === 0) {
      state.open = false
      return
    }
    if (state.step < 0) state.step = 0
    if (state.step > items.length - 1) state.step = items.length - 1
    const it = items[state.step]
    state.question = it.question
    state.opts = it.options || []
    state.free = !!it.allowFreeText
    state.multi = !!it.multiple
    state.draft = state.drafts[state.step] || ''
    state.last = state.step === items.length - 1
    state.progress =
      items.length > 1 ? '第 ' + (state.step + 1) + '/' + items.length + ' 题' : ''
    state.error = ''
  }

  // load 接收一条新提问:重置向导并打开弹窗。
  function load(p) {
    if (!p || !p.id || !p.items || p.items.length === 0) return
    state.id = p.id
    state.items = p.items
    state.step = 0
    state.picks = []
    state.drafts = []
    state.open = true
    state.hint =
      p.timeoutMs > 0
        ? '超时未回答会按取消处理(' + Math.round(p.timeoutMs / 1000) + ' 秒)。'
        : ''
    sync()
  }

  function picked(id) {
    const cur = state.picks[state.step]
    return !!cur && cur.indexOf(id) >= 0
  }

  // iconFor 多选画空心圈/勾,单选画点/勾:一眼能看出这题能选几个。
  function iconFor(id) {
    if (picked(id)) return 'check-circle-2'
    return state.multi ? 'circle' : 'circle-dot'
  }

  function pick(id) {
    const cur = state.picks[state.step] || []
    // picks 是数组,reactive 不包装数组:整体重赋值才触发更新
    const nextPicks = state.picks.slice()
    if (state.multi) {
      nextPicks[state.step] = cur.indexOf(id) >= 0
        ? cur.filter((x) => x !== id)
        : cur.concat([id])
    } else {
      nextPicks[state.step] = [id]
    }
    state.picks = nextPicks
    state.error = ''
  }

  function prev() {
    if (state.step === 0) return
    const prevDrafts = state.drafts.slice()
    prevDrafts[state.step] = state.draft
    state.drafts = prevDrafts
    state.step--
    sync()
  }

  function next() {
    const it = state.items[state.step]
    if (!it) return
    const text = (state.draft || '').trim()
    const picks = state.picks[state.step] || []
    if (picks.length === 0 && text === '') {
      state.error = state.multi ? '请至少勾选一项,或填写回答' : '请选择一项或填写回答'
      return
    }
    const nextDrafts = state.drafts.slice()
    nextDrafts[state.step] = text
    state.drafts = nextDrafts
    if (state.step < state.items.length - 1) {
      state.step++
      sync()
      return
    }
    submit()
  }

  async function submit() {
    const answers = []
    for (let i = 0; i < state.items.length; i++) {
      const picks = state.picks[i] || []
      const it = state.items[i]
      // 多选只发 optionIds(以列表为准);单选仍发 optionId,老宿主照样认。
      answers.push({
        id: it.id,
        optionId: it.multiple ? '' : (picks[0] || ''),
        optionIds: it.multiple ? picks : [],
        text: (state.drafts[i] || '').trim(),
      })
    }
    const id = state.id
    state.id = ''
    state.open = false
    try {
      await host.dispatch("host.ask.answer", id, answers)
    } catch (e) {
      toast('回答没有送达:' + e)
    }
  }

  async function cancel() {
    const id = state.id
    state.id = ''
    state.open = false
    try {
      await host.dispatch("host.ask.cancel", id)
    } catch (e) {
      toast('取消失败:' + e)
    }
  }

  // 关闭按钮 / Esc / 点遮罩:弹窗把 open 写回 false,按取消处理。
  watch(
    () => state.open,
    (open) => {
      if (!open && state.id !== '') cancel()
    },
  )

  onMount(async () => {
    onEvent("plugin.ask-helper.ask", load)
    onEvent("plugin.ask-helper.ask.clear", () => {
      state.open = false
      state.id = ''
    })
    // 插件比提问晚装载时,补一次队首提问。
    try {
      const p = await host.dispatch("host.ask.pending")
      if (p && p.id) load(p)
    } catch (e) {
      console.log('提问通道未就绪:' + e)
    }
  })
  return (
    <Modal open={state.open} onChange={(v) => { state.open = v }} style={{ width: 520, padding: 0, borderRadius: 12, background: theme().elevated }}>
      <Column style={{ gap: 0 }}>
        <Row style={{ height: 48, padding: "0,16", justifyContent: "space-between", alignItems: "center" }}>
          <Row style={{ gap: 8, alignItems: "center", minWidth: 0 }}>
            <Text style={{ fontSize: 15, fontWeight: 600, color: theme().fg }}>提问</Text>
            <Show when={state.progress !== ''}>
              <Text style={{ fontSize: 12, singleLine: true, color: theme().tertiary }}>{state.progress}</Text>
            </Show>
          </Row>
          <Row role="button" focusable label="取消提问" onClick={cancel} style={{ width: 32, height: 32, alignItems: "center", justifyContent: "center", borderRadius: 6, cursor: "pointer", hover: { background: theme().fillHover } }}><Text style={{ fontSize: 18, color: theme().tertiary }}>×</Text></Row>
        </Row>
        <Column style={{ padding: "0,16,16,16", gap: 12 }}>
          <Text style={{ fontSize: 13, lineHeight: 1.5, color: theme().fg }}>{state.question}</Text>
          <Show when={state.multi}>
            <Text style={{ fontSize: 12, color: theme().tertiary }}>可多选:勾选多项后提交</Text>
          </Show>
          <Show when={state.opts.length > 0}>
            <Column style={{ gap: 6 }}>
            <For each={state.opts} key={(opt) => opt.id}>
              {(opt) => (
                <Row onClick={() => { pick(opt.id) }} style={{ gap: 10, alignItems: "center", padding: "8,10", borderRadius: 6, borderWidth: 1, cursor: "pointer", borderColor: picked(opt.id) ? theme().accent : theme().border, background: picked(opt.id) ? theme().fillSelected : theme().elevated, hover: { background: picked(opt.id) ? theme().fillSelected : theme().fillHover } }}>
              <Icon name={iconFor(opt.id)} style={{ fontSize: 14, color: picked(opt.id) ? theme().accent : theme().tertiary }} />
              <Column style={{ gap: 2, flexGrow: 1, minWidth: 0 }}>
                <Text style={{ fontSize: 13, color: theme().fg }}>{opt.label}</Text>
                <Show when={opt.description !== ''}>
                  <Text style={{ fontSize: 12, lineHeight: 1.4, color: theme().tertiary }}>{opt.description}</Text>
                </Show>
              </Column>
            </Row>
              )}
            </For>
          </Column>
          </Show>
          <Show when={state.free}>
            <TextInput placeholder="输入回答…" value={state.draft} onChange={(v) => { state.draft = v }} onSubmit={next} />
          </Show>
          <Show when={state.hint !== ''}>
            <Text style={{ fontSize: 12, color: theme().tertiary }}>{state.hint}</Text>
          </Show>
          <Show when={state.error !== ''}>
            <Text style={{ fontSize: 12, color: theme().errorText }}>{state.error}</Text>
          </Show>
        </Column>
        <Row style={{ padding: "12,16", justifyContent: "end", gap: 8, alignItems: "center" }}>
          <Button onClick={cancel}>取消</Button>
          <Show when={state.step > 0}>
            <Button onClick={prev}>上一题</Button>
          </Show>
          <PrimaryButton onClick={next}>{state.last ? '提交回答' : '下一题'}</PrimaryButton>
        </Row>
      </Column>
    </Modal>
  )
}

