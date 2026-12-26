import { reactive } from 'ada:surface'

export default {
  name: 'UsageCard',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    const state = reactive({
      active: false,
      open: false,
      cachePct: 0,
      lastPct: 0,
      lastKnown: false,
      cacheWarn: false,
      lastInputText: '0',
      lastCacheText: '0',
      ctxPct: 0,
      ratio: 0,
      usedText: '0',
      windowText: '—',
      cacheText: '0',
      inputText: '0',
      outputText: '0',
      reasoningKnown: false,
      reasoningPct: 0,
      reasoningText: '0',
      remainText: '0',
      model: '',
    })

    function short(n) {
      n = Number(n) || 0
      if (n >= 1000000) {
        return String(Math.round(n / 100000) / 10).replace(/\.0$/, '') + 'M'
      }
      if (n >= 1000) {
        if (n < 10000) {
          return (n / 1000).toFixed(1).replace(/\.0$/, '') + 'K'
        }
        return String(Math.round(n / 1000)) + 'K'
      }
      return String(n)
    }

    function apply(u) {
      if (!u || !u.active) {
        state.active = false
        state.open = false
        return
      }
      const input = Number(u.inputTokens) || 0
      const output = Number(u.outputTokens) || 0
      const reasoning = Number(u.reasoningTokens) || 0
      const cache = Number(u.cacheRead) || 0
      const lastInput = Number(u.lastInputTokens) || 0
      const lastCache = Number(u.lastCacheRead) || 0
      const used = Number(u.contextUsed) || 0
      const window = Number(u.contextWindow) || 0
      state.active = true
      state.cachePct = input > 0 ? Math.round(cache * 100 / input) : 0
      state.lastKnown = lastInput > 0
      state.lastPct = lastInput > 0 ? Math.round(lastCache * 100 / lastInput) : 0
      // 单次命中骤降:大上下文只命中一小段,多半是上游缓存淘汰/路由未命中
      // 或请求前缀变化,这一次按未缓存全价计费,要明示而不是只看累计被摊平。
      state.cacheWarn = lastInput >= 20000 && state.lastPct < 50
      state.lastInputText = short(lastInput)
      state.lastCacheText = short(lastCache)
      state.ctxPct = window > 0 ? Math.min(100, Math.round(used * 100 / window)) : 0
      state.ratio = window > 0 ? Math.min(1, used / window) : 0
      state.usedText = short(used)
      state.windowText = window > 0 ? short(window) : '—'
      state.cacheText = short(cache)
      state.inputText = short(input)
      state.outputText = short(output)
      // 思考占比(批 S):供应商没报 reasoning_tokens 时整行不显示,
      // 不能把「没报」显示成「思考占 0%」。
      state.reasoningKnown = reasoning > 0 && output > 0
      state.reasoningPct = state.reasoningKnown ? Math.min(100, Math.round(reasoning * 100 / output)) : 0
      state.reasoningText = short(reasoning)
      state.remainText = window > 0 ? short(Math.max(0, window - used)) : '—'
      state.model = u.model || ''
    }

    apply(ctx.api.call('host', 'usage.get'))
    ctx.on('usage', apply)

    function onOpen(e) {
      state.open = !!(e && e.open)
    }

    return { state, theme, onOpen }
  },
}

export const template = (
<Column gap="0" align="center">
    <Column a-if={state.active} gap="0">
      <Popover a-bind:open={state.open} placement="top" a-on:change={onOpen}>
      <Row padding="4,8,0,8" gap="10" radius="6" align="center" cursor="pointer" a-bind:hover-background={theme.bg}>
        <Text font-size="12" a-bind:color={theme.muted}>本轮累计缓存命中 {state.cachePct}%</Text>
        <Text a-if={state.cacheWarn} font-size="12" a-bind:color={theme.muted}>· 最近一次仅 {state.lastPct}%(缓存骤降)</Text>
        <Text font-size="12" a-bind:color={theme.tertiary}>·</Text>
        <Text font-size="12" a-bind:color={theme.muted}>上下文 {state.ctxPct}% ({state.usedText}/{state.windowText})</Text>
        <Text a-if={state.reasoningKnown} font-size="12" a-bind:color={theme.tertiary}>·</Text>
        <Text a-if={state.reasoningKnown} font-size="12" a-bind:color={theme.muted}>思考占输出 {state.reasoningPct}%</Text>
      </Row>
      <Column width="260" gap="10">
        <Row justify="space-between" align="center">
          <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>上下文已用 {state.ctxPct}%</Text>
          <Text font-size="12" a-bind:color={theme.muted}>~{state.usedText} / {state.windowText}</Text>
        </Row>
        <Progress a-bind:value={state.ratio} width="236" />
        <Row justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>本轮累计缓存命中</Text>
          <Text font-size="12" a-bind:color={theme.fg}>{state.cachePct}%</Text>
        </Row>
        <Row a-if={state.lastKnown} justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>最近一次调用命中</Text>
          <Text font-size="12" a-bind:color={theme.fg}>{state.lastPct}% (~{state.lastCacheText}/~{state.lastInputText})</Text>
        </Row>
        <Text a-if={state.cacheWarn} font-size="12" a-bind:color={theme.tertiary}>最近一次只命中一小段:多半是上游缓存淘汰/路由未命中,或请求前缀变化,这一次接近全价计费。</Text>
        <Row justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>缓存读取</Text>
          <Text font-size="12" a-bind:color={theme.fg}>~{state.cacheText}</Text>
        </Row>
        <Divider a-bind:color={theme.border} />
        <Row justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>本轮输入</Text>
          <Text font-size="12" a-bind:color={theme.fg}>~{state.inputText}</Text>
        </Row>
        <Row justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>本轮输出</Text>
          <Text font-size="12" a-bind:color={theme.fg}>~{state.outputText}</Text>
        </Row>
        <Row a-if={state.reasoningKnown} justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>本轮思考</Text>
          <Text font-size="12" a-bind:color={theme.fg}>~{state.reasoningText}({state.reasoningPct}%)</Text>
        </Row>
        <Row justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>剩余上下文</Text>
          <Text font-size="12" a-bind:color={theme.fg}>~{state.remainText}</Text>
        </Row>
        <Row a-if={state.model !== ''} justify="space-between" align="center">
          <Text font-size="12" a-bind:color={theme.muted}>模型</Text>
          <Text font-size="12" single-line max-width="180" a-bind:color={theme.tertiary}>{state.model}</Text>
        </Row>
        <Text font-size="12" a-bind:color={theme.tertiary}>点用量行可收起</Text>
      </Column>
    </Popover>
    </Column>
  </Column>
)
