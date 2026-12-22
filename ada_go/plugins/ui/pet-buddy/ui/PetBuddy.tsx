// 宠物伙伴：对话区右上角的一只小宠。点击展开面板，可以选择宠物形象与机器人、
// 输入内容并发送到该机器人的普通会话；面板与收起态的气泡都会显示最近一句对话。
//
// 边界：组件只持有面板开关、草稿与最近消息快照；发送/读取走 host.chat.*，
// 宠物形象经 host.pet.get / host.pet.set 持久化到宿主 Prefs，两个宠物组件
// 通过宿主广播的 pet.style 事件同步换形象。
import { reactive, onUnmount } from 'ada:surface'
import { PET_ART } from './pet-art'

const POLL_INTERVAL = 700

export default {
  name: 'PetBuddy',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    // 形象素材来自 Microsoft Fluent Emoji（MIT）；图标名仍保留给宿主/旧配置语义。
    const pets = [
      { id: 'cat', name: '小猫', icon: 'cat', art: PET_ART.cat },
      { id: 'dog', name: '小狗', icon: 'dog', art: PET_ART.dog },
      { id: 'rabbit', name: '小兔', icon: 'rabbit', art: PET_ART.rabbit },
      { id: 'bird', name: '小鸟', icon: 'bird', art: PET_ART.bird },
      { id: 'fish', name: '小鱼', icon: 'fish', art: PET_ART.fish },
      { id: 'turtle', name: '小龟', icon: 'turtle', art: PET_ART.turtle },
    ]
    const state = reactive({
      open: false,
      loaded: false,
      petStyle: 'cat',
      petArt: PET_ART.cat,
      petName: '小猫',
      bots: [],
      selectedId: 0,
      selectedName: '',
      sessionCount: 0,
      messages: [],
      draft: '',
      speech: '你好呀，点我聊聊天吧',
      error: '',
    })

    let alive = true
    let timer = null
    let gen = 0

    function errorText(e) {
      if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
      return String(e)
    }

    // 小宠的气泡只说一句短话：折叠空白并截断，避免长回答撑爆浮层。
    function clipText(text, n) {
      const s = String(text || '').replace(/\s+/g, ' ').trim()
      if (s.length <= n) return s
      return s.slice(0, n) + '…'
    }

    function applyStyle(style) {
      const id = String(style || 'cat')
      let found = pets[0]
      for (let i = 0; i < pets.length; i++) {
        if (pets[i].id === id) {
          found = pets[i]
          break
        }
      }
      state.petStyle = found.id
      state.petArt = PET_ART[found.id] || PET_ART.cat
      state.petName = found.name
    }

    function loadPetStyle() {
      try {
        applyStyle(ctx.api.call('host', 'pet.get'))
      } catch (e) {
        // 读取失败保留当前形象，不打断对话面板。
      }
    }

    function choosePet(p) {
      if (!p) return
      try {
        applyStyle(ctx.api.call('host', 'pet.set', { style: p.id }))
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function petCardBg(id) {
      if (state.petStyle === id) return theme.accentBg || theme.bg || ''
      return theme.bg || ''
    }

    function petCardBorder(id) {
      if (state.petStyle === id) return theme.accent || theme.border || ''
      return theme.border || ''
    }

    function petCardText(id) {
      if (state.petStyle === id) return theme.fg || ''
      return theme.fg || ''
    }

    function petIconColor(id) {
      if (state.petStyle === id) return theme.accentText || theme.accent || ''
      return theme.tertiary || ''
    }

    function stateLabel(s) {
      if (s === 2) return '运行中'
      if (s === 1) return '启动中'
      return '未启动'
    }

    function botLabel(b) {
      return '和' + (b.name || ('机器人' + String(b.id))) + '聊天'
    }

    function isPicked(id) {
      return state.selectedId === id
    }

    function botRowBg(id) {
      if (isPicked(id)) return theme.accentBg || theme.bg || ''
      return theme.bg || ''
    }

    function botRowColor(id) {
      if (isPicked(id)) return theme.fg || ''
      return theme.fg || ''
    }

    function botRowBorder(id) {
      if (isPicked(id)) return theme.accent || theme.border || ''
      return theme.border || ''
    }

    function petCardLabel(p) {
      return p.name + (state.petStyle === p.id ? '，当前形象' : '')
    }

    function botRowLabel(b) {
      return '和' + (b.name || ('机器人' + String(b.id))) + '聊天，' + stateLabel(b.state) + (isPicked(b.id) ? '，已选中' : '')
    }

    function collapsedLabel() {
      return '小宠，' + state.petName + '：' + state.speech + '。点击展开对话面板'
    }

    function msgBg(role) {
      if (role === 'user') return theme.bg || ''
      return theme.panel || theme.bg || ''
    }

    function roleLabel(m) {
      if (m.role === 'user') return '我'
      const streaming = m.streaming ? ' · 正在输入…' : ''
      return (state.selectedName || '机器人') + streaming
    }

    function messageOrigin(m) {
      const title = String(m.sessionTitle || '').trim()
      if (title === '' || state.sessionCount <= 1) return ''
      return title
    }

    function msgText(m) {
      const t = String(m.text || '').trim()
      if (t !== '') return clipText(t, 180)
      if (m.streaming) return '…'
      return '（无内容）'
    }

    function msgSource(m) {
      const t = String(m.text || '')
      if (t.trim() !== '') return t
      if (m.streaming) return '…'
      return '（无内容）'
    }

    function plainSpeech(md) {
      return String(md || '')
        .replace(/```[\s\S]*?```/g, ' [代码] ')
        .replace(/`([^`]+)`/g, '$1')
        .replace(/!\[[^\]]*\]\([^)]*\)/g, '')
        .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
        .replace(/^#{1,6}\s+/gm, '')
        .replace(/^\s*[-*+]\s+/gm, '')
        .replace(/^\s*\d+[.)]\s+/gm, '')
        .replace(/[*_~]/g, '')
        .replace(/\s+/g, ' ')
        .trim()
    }

    // 只在最后一条是带正文的助手消息时更新气泡：发送后等待回复的阶段保留
    // “等它回你…”的提示，不会被上一轮的旧回复盖掉。
    function applySpeech() {
      if (state.messages.length === 0) return
      const last = state.messages[state.messages.length - 1]
      if (!last || last.role !== 'assistant') return
      const t = String(last.text || '').trim()
      if (t !== '') state.speech = clipText(plainSpeech(t), 26)
    }

    function refreshChat() {
      if (!state.selectedId) return
      try {
        const r = ctx.api.call('host', 'chat.read', {
          botId: state.selectedId,
          allSessions: true,
          limit: 6,
        })
        if (r) {
          state.messages = Array.isArray(r.messages) ? r.messages : []
          state.sessionCount = Number(r.sessionCount) || 0
          applySpeech()
        }
        if (state.open) state.error = ''
      } catch (e) {
        if (state.open) state.error = errorText(e)
      }
    }

    function chooseBot(b) {
      if (!b) return
      state.selectedId = b.id
      state.selectedName = b.name || ('机器人 ' + String(b.id))
      state.sessionCount = 0
      state.messages = []
      state.error = ''
      state.speech = '想和「' + state.selectedName + '」聊点什么？'
      refreshChat()
    }

    function refreshBots() {
      try {
        const list = ctx.api.call('host', 'bots.list') || []
        state.bots = Array.isArray(list) ? list : []
        state.loaded = true
      } catch (e) {
        state.error = errorText(e)
        return
      }
      // 记住已选机器人；它被删掉时自动改选第一个，列表为空则清空选择。
      let found = null
      for (let i = 0; i < state.bots.length; i++) {
        if (state.bots[i].id === state.selectedId) {
          found = state.bots[i]
          break
        }
      }
      if (found) {
        state.selectedName = found.name || state.selectedName
      } else if (state.bots.length > 0) {
        chooseBot(state.bots[0])
      } else {
        state.selectedId = 0
        state.selectedName = ''
        state.sessionCount = 0
        state.messages = []
      }
    }

    function step(my) {
      if (!alive || !state.open || my !== gen) {
        timer = null
        return
      }
      refreshChat()
      timer = setTimeout(function () {
        timer = null
        step(my)
      }, POLL_INTERVAL)
    }

    function startPolling() {
      gen++
      const my = gen
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
      step(my)
    }

    function stopPolling() {
      gen++
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
    }

    function toggle() {
      state.open = !state.open
      if (state.open) {
        state.error = ''
        loadPetStyle()
        refreshBots()
        refreshChat()
        startPolling()
      } else {
        stopPolling()
      }
    }

    function send() {
      const text = String(state.draft || '').trim()
      if (text === '') {
        state.error = '先输入想说的话'
        return
      }
      if (!state.selectedId) {
        state.error = '先在面板里选择一个机器人'
        return
      }
      try {
        const r = ctx.api.call('host', 'chat.send', {
          botId: state.selectedId,
          text: text,
        })
        state.draft = ''
        state.error = ''
        state.speech = r && r.queued
          ? '它正忙，我先把话排上队～'
          : '收到！等「' + state.selectedName + '」回你…'
        refreshChat()
        if (state.open) startPolling()
      } catch (e) {
        state.error = errorText(e)
      }
    }

    ctx.on('session', function () {
      if (state.open) refreshBots()
    })
    // 任一会话的一轮结束都由宿主推 chat.result：面板关着也能换气泡，开着就立刻刷新。
    ctx.on('chat.result', function (ev) {
      if (!ev || !ev.botId) return
      // 已选定机器人时只跟随它；还没选过时接受任意机器人的最新结果。
      if (state.selectedId !== 0 && state.selectedId !== ev.botId) return
      const t = String(ev.text || '').trim()
      if (t !== '') state.speech = clipText(plainSpeech(t), 26)
      if (state.open) refreshChat()
    })
    // 另一个宠物组件切换形象后，宿主广播 pet.style 同步当前组件。
    ctx.on('pet.style', function (p) {
      applyStyle(p && p.style)
    })
    onUnmount(function () {
      alive = false
      stopPolling()
    })

    loadPetStyle()

    return {
      state, theme, pets, toggle, choosePet, petCardBg, petCardBorder, petCardText, petIconColor,
      chooseBot, isPicked, botRowBg, botRowColor, botRowBorder,
      petCardLabel, botRowLabel, collapsedLabel, messageOrigin,
      stateLabel, botLabel, msgBg, roleLabel, msgText, msgSource, send,
    }
  },
}

export const template = (
  <Column gap="0" align="start">
    <Column a-if={!state.open} gap="0">
      <Row a-on:click={toggle} role="button" focusable a-bind:label={collapsedLabel()}
           align="center" gap="6" padding="4,10,4,8" radius="14"
           border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
           a-bind:hover-background={theme.bg} cursor="pointer"
           shadow="2" shadow-y="1" shadow2="24" shadow2-y="8">
        <Image a-bind:src={state.petArt} width="20" height="20" fit="contain" />
        <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>小宠</Text>
        <Text font-size="12" single-line max-width="200" a-bind:color={theme.tertiary}>{state.speech}</Text>
      </Row>
    </Column>
    <Column a-if={state.open} width="288" max-width="100%" gap="8" padding="12" radius="14"
            border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
            shadow="2" shadow-y="1" shadow2="32" shadow2-y="12">
      <Row gap="8" align="center">
        <Row width="30" height="30" radius="10" align="center" justify="center"
             a-bind:background={theme.accentBg}>
          <Image a-bind:src={state.petArt} width="24" height="24" fit="contain" />
        </Row>
        <Column gap="1" grow basis="0" min-width="0">
          <Row gap="6" align="center">
            <Text font-size="13" font-weight="600" a-bind:color={theme.fg}>小宠</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>{state.petName}</Text>
          </Row>
          <Text font-size="11" single-line a-bind:color={theme.tertiary}>{state.speech}</Text>
        </Column>
        <Button a-on:click={toggle}>收起</Button>
      </Row>
      <Divider a-bind:color={theme.border} />
      <Text font-size="12" a-bind:color={theme.tertiary}>选择形象</Text>
      <Row gap="3" align="center">
        <Column a-for="p in pets" a-key={p.id} a-on:click={choosePet(p)} gap="2" align="center"
                role="button" focusable a-bind:label={petCardLabel(p)} a-bind:selected={state.petStyle === p.id}
                padding="4,4" radius="8" border="1" cursor="pointer"
                a-bind:border-color={petCardBorder(p.id)} a-bind:background={petCardBg(p.id)}>
          <Image a-bind:src={p.art} width="24" height="24" fit="contain" />
          <Text font-size="11" a-bind:color={petCardText(p.id)}>{p.name}</Text>
        </Column>
      </Row>
      <Text font-size="12" a-bind:color={theme.tertiary}>选一个机器人</Text>
      <Text a-if={state.loaded && state.bots.length === 0} font-size="12" a-bind:color={theme.tertiary}>还没有机器人，先在侧栏添加一个吧。</Text>
      <Scroll a-if={state.bots.length > 0} max-height="132" scroll-key="pet-buddy-bots">
        <Column gap="4">
          <Row a-for="b in state.bots" a-key={b.id} a-on:click={chooseBot(b)} gap="6" align="center"
               role="button" focusable a-bind:label={botRowLabel(b)} a-bind:selected={isPicked(b.id)}
               padding="7,8" radius="8" border="1" cursor="pointer"
               a-bind:background={botRowBg(b.id)} a-bind:border-color={botRowBorder(b.id)}>
            <Text font-size="12" font-weight="600" single-line grow basis="0" min-width="0"
                  a-bind:color={botRowColor(b.id)}>{botLabel(b)}</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>{stateLabel(b.state)}</Text>
          </Row>
        </Column>
      </Scroll>
      <Divider a-bind:color={theme.border} />
      <Column a-if={state.messages.length > 0} gap="4">
        <Scroll max-height="120" scroll-key="pet-buddy-messages" follow-end>
          <Column gap="6">
            <Column a-for="m in state.messages" a-key={m.id} gap="2" padding="6,8" radius="8"
                    a-bind:background={msgBg(m.role)}>
              <Row gap="6" align="center">
                <Text font-size="11" a-bind:color={theme.tertiary}>{roleLabel(m)}</Text>
                <Spacer />
                <Text a-if={messageOrigin(m) !== ''} font-size="11" single-line max-width="120"
                      a-bind:color={theme.tertiary}>{messageOrigin(m)}</Text>
              </Row>
              <Markdown text={msgSource(m)} font-size="13" />
            </Column>
          </Column>
        </Scroll>
      </Column>
      <Text a-if={state.messages.length === 0 && state.selectedId > 0} font-size="12" a-bind:color={theme.tertiary}>还没有对话，和「{state.selectedName}」打个招呼吧～</Text>
      <Row gap="6" align="center">
        <TextInput a-model={state.draft} placeholder="对小宠说点什么…" grow a-on:submit={send} />
        <PrimaryButton a-on:click={send}>发送</PrimaryButton>
      </Row>
      <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B93B12'}>{state.error}</Text>
    </Column>
  </Column>
)
