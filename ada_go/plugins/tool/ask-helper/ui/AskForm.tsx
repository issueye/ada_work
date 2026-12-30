import { Button, Column, For, Icon, Modal, PrimaryButton, Row, ScrollView, Show, Text, TextInput, onMount, reactive, toast, watch } from "mygo/ui"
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
    busy: false,
    // 批2:超时倒数(remainSec 每 250ms 刷新,到 0 明示已超时);
    // 已答时 Esc/遮罩/取消先内联确认放弃,不一击取消整单。
    remainSec: -1,
    confirmAbandon: false,
  })
  let deadlineAt = 0
  let tickTimer = null
  function stopCountdown() {
    if (tickTimer !== null) { clearTimeout(tickTimer); tickTimer = null }
    deadlineAt = 0
    state.remainSec = -1
  }
  function tickCountdown() {
    if (deadlineAt === 0) return
    const left = Math.max(0, Math.ceil((deadlineAt - Date.now()) / 1000))
    state.remainSec = left
    state.hint = left > 0
      ? '还剩 ' + left + ' 秒，超时未回答会按取消处理。'
      : '已超时，宿主可能已按取消处理；提交失败时答案仍保留可重试。'
    if (left > 0) tickTimer = setTimeout(tickCountdown, 250)
  }
  function startCountdown(timeoutMs) {
    stopCountdown()
    if (!(timeoutMs > 0)) { state.hint = ''; return }
    // timeoutMs 是宿主下发时的剩余量;弹窗排队期间倒数照走,与宿主超时同口径。
    deadlineAt = Date.now() + timeoutMs
    tickCountdown()
  }
  function hasAnswers() {
    for (const picks of state.picks) if (picks && picks.length > 0) return true
    for (const d of state.drafts) if (String(d || '').trim() !== '') return true
    return String(state.draft || '').trim() !== ''
  }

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
    state.busy = false
    state.error = ''
    state.confirmAbandon = false
    sync()
    startCountdown(p.timeoutMs)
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

  // optKey 选项行键盘:Enter/Space 由框架激活 onClick(选中);
  // 上下/左右/Home/End 经容器 focusGroup 移焦点,单选同步
  // 选中目标项(radio 自动激活),多选只移焦点不勾选。
  // 返回 false 放行给 focusGroup 移焦点。
  function optKey(opt, ev) {
    if (state.multi) return false
    const opts = state.opts
    let at = -1
    for (let i = 0; i < opts.length; i++) {
      if (opts[i].id === opt.id) at = i
    }
    if (at < 0 || opts.length < 2) return false
    let to = -1
    if (ev.key === 'ArrowDown' || ev.key === 'ArrowRight') to = (at + 1) % opts.length
    else if (ev.key === 'ArrowUp' || ev.key === 'ArrowLeft') to = (at - 1 + opts.length) % opts.length
    else if (ev.key === 'Home') to = 0
    else if (ev.key === 'End') to = opts.length - 1
    if (to >= 0) pick(opts[to].id)
    return false
  }

  function optLabel(opt) {
    let label = opt.label
    if (opt.description) label += '，' + opt.description
    return label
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

  // 提交/取消都等 dispatch 成功才关弹窗:失败保留弹窗与已填答案,
  // 就地报错可重试,不能先关再发把回答丢掉(宿主只在队首变化时
  // 推新提问,关掉后表单不会自己回来)。
  async function submit() {
    if (state.busy || state.id === '') return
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
    state.busy = true
    state.error = ''
    try {
      await host.dispatch("host.ask.answer", id, answers)
      state.id = ''
      stopCountdown()
      state.open = false
      toast('回答已提交')
    } catch (e) {
      state.open = true
      state.error = '回答没有送达:' + e + '。答案还保留着,请重试提交。'
    } finally {
      state.busy = false
    }
  }

  async function cancel() {
    if (state.busy || state.id === '') return
    const id = state.id
    state.busy = true
    state.error = ''
    try {
      await host.dispatch("host.ask.cancel", id)
      state.id = ''
      state.confirmAbandon = false
      stopCountdown()
      state.open = false
      toast('已取消提问')
    } catch (e) {
      // Esc/遮罩已把 open 写回 false 时重新打开,让用户能重试取消
      // 或改答;id 与答案都还在。
      state.open = true
      state.error = '取消没有送达:' + e + '。请重试取消,或继续回答。'
    } finally {
      state.busy = false
    }
  }

  // 关闭语义统一:未答时 Esc/遮罩/×/取消直接取消;已答时先内联
  // 确认放弃(重开弹窗保留答案),确认后才真取消,不一击丢整单。
  function requestClose() {
    if (state.busy || state.id === '') return
    if (hasAnswers() && !state.confirmAbandon) {
      state.confirmAbandon = true
      state.open = true
      return
    }
    cancel()
  }
  watch(
    () => state.open,
    (open) => {
      if (!open && state.id !== '' && !state.busy) requestClose()
    },
  )

  onMount(async () => {
    onEvent("plugin.ask-helper.ask", load)
    onEvent("plugin.ask-helper.ask.clear", () => {
      state.open = false
      state.id = ''
      state.busy = false
      state.confirmAbandon = false
      stopCountdown()
    })
    // 托盘点 dialog-only 插件由宿主发 open:有待答提问就打开表单,
    // 没有就明示,不让点击石沉大海。
    onEvent("plugin.ask-helper.open", async () => {
      if (state.id !== '') { state.open = true; return }
      try {
        const p = await host.dispatch("host.ask.pending")
        if (p && p.id) load(p)
        else toast('当前没有待回答的提问;机器人提问时会自动弹出')
      } catch (e) {
        toast('提问通道未就绪:' + e)
      }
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
    <Modal open={state.open} onChange={(v) => { state.open = v }} class="w-[520px] max-w-[94%] max-h-[88%] p-0 rounded-md bg-elevated">
      <Column class="gap-0">
        <Row class="h-[48px] py-0 px-4 justify-between items-center">
          <Row class="gap-2 items-center min-w-0">
            <Text class="text-[15px] font-semibold text-fg">提问</Text>
            <Show when={state.progress !== ''}>
              <Text tooltip={state.progress} class="text-[12px] truncate text-tertiary">{state.progress}</Text>
            </Show>
          </Row>
          <Row role="button" focusable disabled={state.busy} label="取消提问" onClick={requestClose} class="w-[32px] h-[32px] items-center justify-center rounded-md cursor-pointer hover:bg-fill-hover"><Text class="text-[18px] text-tertiary">×</Text></Row>
        </Row>
        <Column class="pt-0 px-4 pb-4 gap-3">
          <Text class="text-[13px] leading-[1.5] text-fg">{state.question}</Text>
          <Show when={state.multi}>
            <Text class="text-[12px] text-tertiary">可多选:勾选多项后提交</Text>
          </Show>
          <Show when={state.opts.length > 0}>
            <ScrollView class="max-h-[320px] min-h-0">
            <Column role={state.multi ? 'listbox' : 'radiogroup'} focusGroup="vertical" label="选项" class="gap-1.5">
            <For each={state.opts} key={(opt) => opt.id}>
              {(opt) => (
                <Row role={state.multi ? 'checkbox' : 'radio'} focusable disabled={state.busy} autoFocus={state.opts.length > 0 && opt.id === state.opts[0].id} label={optLabel(opt)} selected={picked(opt.id)} onClick={() => { pick(opt.id) }} onKey={(ev) => optKey(opt, ev)} class={() => "gap-2.5 items-center py-2 px-2.5 rounded-md border cursor-pointer" + ((picked(opt.id)) ? " border-accent" : " border-border") + ((picked(opt.id)) ? " bg-fill-selected" : " bg-elevated") + ((picked(opt.id)) ? " hover:bg-fill-selected" : " hover:bg-fill-hover")}>
              <Icon name={iconFor(opt.id)} class={() => "text-[14px]" + ((picked(opt.id)) ? " text-accent" : " text-tertiary")} />
              <Column class="gap-0.5 grow min-w-0">
                <Text class="text-[13px] text-fg">{opt.label}</Text>
                <Show when={opt.description !== ''}>
                  <Text class="text-[12px] leading-[1.4] text-tertiary">{opt.description}</Text>
                </Show>
              </Column>
            </Row>
              )}
            </For>
            </Column>
            </ScrollView>
          </Show>
          <Show when={state.free}>
            <TextInput disabled={state.busy} autoFocus={state.opts.length === 0} label="回答" placeholder="输入回答…" value={state.draft} onChange={(v) => { state.draft = v }} onSubmit={next} />
          </Show>
          <Show when={state.hint !== ''}>
            <Text class={() => "text-[12px]" + ((state.remainSec >= 0 && state.remainSec <= 10) ? " text-error-text" : " text-tertiary")}>{state.hint}</Text>
          </Show>
          <Show when={state.confirmAbandon}>
            <Row class="gap-2 items-center flex-wrap">
              <Text class="text-[12px] grow basis-[200px] min-w-0 text-error-text">已填写回答，放弃后将按取消处理，确认放弃？</Text>
              <Button disabled={state.busy} onClick={cancel}>确认放弃</Button>
              <Button disabled={state.busy} onClick={() => { state.confirmAbandon = false }}>继续回答</Button>
            </Row>
          </Show>
          <Show when={state.error !== ''}>
            <Text class="text-[12px] text-error-text">{state.error}</Text>
          </Show>
        </Column>
        <Row class="py-3 px-4 justify-end gap-2 items-center flex-wrap">
          <Button disabled={state.busy} onClick={requestClose}>取消</Button>
          <Show when={state.step > 0}>
            <Button disabled={state.busy} onClick={prev}>上一题</Button>
          </Show>
          <PrimaryButton disabled={state.busy} onClick={next}>{state.busy ? '提交中…' : (state.last ? '提交回答' : '下一题')}</PrimaryButton>
        </Row>
      </Column>
    </Modal>
  )
}

