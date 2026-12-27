// 提问表单:agent 侧经 RPC `_ada/ask` 发问,宿主把提问推给本组件(事件 ask),
// 回答经 host.ask.answer / host.ask.cancel 回传。组件只持有向导状态,
// 待答提问与超时仍由宿主和 agent 侧掌握,重载插件不会丢问题。
//
// 单选与多选共用一套向导:每题一项时点选即替换,多选(multiple)时点选是勾选/取消,
// 提交一个 optionIds 列表;单选仍只回一项,宿主与 seam 都按同一结构接收。
//
// 外观对齐 ada_chat 的 feedback.Modal:标题行 48、内容 0/16/16/16、页脚 12/16 右对齐。
import { reactive, watch, onMount } from 'ada:surface'

export default {
  name: 'AskForm',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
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
      if (state.multi) {
        state.picks[state.step] = cur.indexOf(id) >= 0
          ? cur.filter((x) => x !== id)
          : cur.concat([id])
      } else {
        state.picks[state.step] = [id]
      }
      state.error = ''
    }

    function prev() {
      if (state.step === 0) return
      state.drafts[state.step] = state.draft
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
      state.drafts[state.step] = text
      if (state.step < state.items.length - 1) {
        state.step++
        sync()
        return
      }
      submit()
    }

    function submit() {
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
        ctx.api.call('host', 'ask.answer', id, answers)
      } catch (e) {
        ctx.toast('回答没有送达:' + e)
      }
    }

    function cancel() {
      const id = state.id
      state.id = ''
      state.open = false
      try {
        ctx.api.call('host', 'ask.cancel', id)
      } catch (e) {
        ctx.toast('取消失败:' + e)
      }
    }

    // 关闭按钮 / Esc / 点遮罩:弹窗把 open 写回 false,按取消处理。
    watch(
      () => state.open,
      (open) => {
        if (!open && state.id !== '') cancel()
      },
    )

    onMount(() => {
      ctx.on('ask', load)
      ctx.on('ask.clear', () => {
        state.open = false
        state.id = ''
      })
      // 插件比提问晚装载时,补一次队首提问。
      try {
        const p = ctx.api.call('host', 'ask.pending')
        if (p && p.id) load(p)
      } catch (e) {
        ctx.log('提问通道未就绪:' + e)
      }
    })

    return { theme, state, pick, prev, next, cancel, picked, iconFor }
  },
}

export const template = (
<Modal a-model={state.open} width="520" padding="0" radius="12" a-bind:background={theme.elevated}>
    <Column gap="0">
      <Row height="48" padding="0,16" justify="space-between" align="center">
        <Row gap="8" align="center" min-width="0">
          <Text font-size="15" font-weight="600" a-bind:color={theme.fg}>提问</Text>
          <Text a-if={state.progress !== ''} font-size="12" single-line a-bind:color={theme.tertiary}>{state.progress}</Text>
        </Row>
        <Row a-on:click={cancel} width="32" height="32" align="center" justify="center" radius="6" cursor="pointer" role="button" focusable label="取消提问" a-bind:hover-background={theme.fillHover}>
          <Text font-size="18" a-bind:color={theme.tertiary}>×</Text>
        </Row>
      </Row>
      <Column padding="0,16,16,16" gap="12">
        <Text font-size="13" line-height="1.5" a-bind:color={theme.fg}>{state.question}</Text>
        <Text a-if={state.multi} font-size="12" a-bind:color={theme.tertiary}>可多选:勾选多项后提交</Text>
        <Column a-if={state.opts.length > 0} gap="6">
          <Row a-for="opt in state.opts" a-key={opt.id} a-on:click={pick(opt.id)} gap="10" align="center" padding="8,10"
               radius="6" border="1" cursor="pointer"
               a-bind:border-color={picked(opt.id) ? theme.accent : theme.border}
               a-bind:background={picked(opt.id) ? theme.fillSelected : theme.elevated}
               a-bind:hover-background={picked(opt.id) ? theme.fillSelected : theme.fillHover}>
            <Icon a-bind:name={iconFor(opt.id)} font-size="14"
                  a-bind:color={picked(opt.id) ? theme.accent : theme.tertiary} />
            <Column gap="2" grow min-width="0">
              <Text font-size="13" a-bind:color={theme.fg}>{opt.label}</Text>
              <Text a-if={opt.description !== ''} font-size="12" line-height="1.4" a-bind:color={theme.tertiary}>{opt.description}</Text>
            </Column>
          </Row>
        </Column>
        <TextInput a-if={state.free} a-model={state.draft} placeholder="输入回答…" a-on:submit={next} />
        <Text a-if={state.hint !== ''} font-size="12" a-bind:color={theme.tertiary}>{state.hint}</Text>
        <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText}>{state.error}</Text>
      </Column>
      <Row padding="12,16" justify="end" gap="8" align="center">
        <Button a-on:click={cancel}>取消</Button>
        <Button a-if={state.step > 0} a-on:click={prev}>上一题</Button>
        <PrimaryButton a-on:click={next}>{state.last ? '提交回答' : '下一题'}</PrimaryButton>
      </Row>
    </Column>
  </Modal>
)
