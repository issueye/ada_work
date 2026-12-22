// 桌面宠物：应用启动后，由宿主画进独立透明置顶窗口（window.pet 槽位）。
// 收起态是一只宠物头像 + 最近一句对话气泡；点击后展开精简面板，可切换形象、
// 选择机器人、输入内容并查看最近 20 条对话，也可点「主窗」还原 A哒 主窗口。
//
// 边界：组件只持有面板开关、草稿与最近消息快照；发送/读取走 host.chat.*，
// 形象读写走 host.pet.*，窗口缩放与还原主窗走 host.window.*；窗口显示时宿主
// 发 open 才开始轮询，隐藏时发 window.close 停止轮询。
import { reactive, onUnmount } from 'ada:surface'
import { PET_ART } from './pet-art'

const POLL_INTERVAL = 700

export default {
  name: 'PetDesktop',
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
      speech: '我在桌面上陪你呀',
      error: '',
      petMenuOpen: false,
    })

    let alive = true
    let timer = null
    let gen = 0

    function errorText(e) {
      if (e && typeof e === 'object' && typeof e.message === 'string') return e.message
      return String(e)
    }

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
        // 读取失败保留当前形象，不打断对话。
      }
    }

    function choosePet(p) {
      if (!p) return
      state.petMenuOpen = false
      try {
        applyStyle(ctx.api.call('host', 'pet.set', { style: p.id }))
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function onPetMenu(e) {
      state.petMenuOpen = !!(e && e.open)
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

    function selectedBot() {
      for (let i = 0; i < state.bots.length; i++) {
        if (state.bots[i].id === state.selectedId) return state.bots[i]
      }
      return null
    }

    function selectedStateLabel() {
      const b = selectedBot()
      return b ? stateLabel(b.state) : ''
    }

    function selectedHint() {
      if (!state.selectedId) return '在左侧选择机器人开始对话'
      return '查看该机器人所有会话的最近消息'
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

    function petCardLabel(p) {
      return p.name + (state.petStyle === p.id ? '，当前形象' : '')
    }

    function botRowLabel(b) {
      return '和' + (b.name || ('机器人' + String(b.id))) + '聊天，' + stateLabel(b.state) + (isPicked(b.id) ? '，已选中' : '')
    }

    function petMenuLabel() {
      return '选择形象，当前' + state.petName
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
      if (t !== '') return clipText(t, 800)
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

    function applySpeech() {
      if (state.messages.length === 0) return
      const last = state.messages[state.messages.length - 1]
      if (!last || last.role !== 'assistant') return
      const t = String(last.text || '').trim()
      if (t !== '') state.speech = clipText(plainSpeech(t), 40)
    }

    function refreshChat() {
      if (!state.selectedId) return
      try {
        const r = ctx.api.call('host', 'chat.read', {
          botId: state.selectedId,
          allSessions: true,
          limit: 20,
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
      if (!alive || my !== gen) {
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
      if (timer !== null) return
      gen++
      step(gen)
    }

    function stopPolling() {
      gen++
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
    }

    function setPanel(open) {
      try {
        ctx.api.call('host', 'window.setPetPanel', { open: open })
      } catch (e) {
        state.error = errorText(e)
      }
    }

    function openPanel() {
      state.open = true
      state.error = ''
      setPanel(true)
      loadPetStyle()
      refreshBots()
      refreshChat()
      startPolling()
    }

    function closePanel() {
      state.open = false
      state.error = ''
      setPanel(false)
    }

    function restoreMain() {
      try {
        ctx.api.call('host', 'window.showMain')
      } catch (e) {
        state.error = errorText(e)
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
        startPolling()
      } catch (e) {
        state.error = errorText(e)
      }
    }

    // 宿主显示桌面宠物窗口时发 open：刷新形象/列表/消息并开始轮询。
    function onShow() {
      loadPetStyle()
      refreshBots()
      refreshChat()
      startPolling()
    }

    // 宠物窗口隐藏（如 window.pet 槽位停用）时宿主发 window.close：停表，避免后台空转。
    function onHide() {
      stopPolling()
    }

    ctx.on('open', onShow)
    ctx.on('window.close', onHide)
    // 任一会话的一轮结束都由宿主推 chat.result：收起态也能换气泡，开着就立刻刷新。
    ctx.on('chat.result', function (ev) {
      if (!ev || !ev.botId) return
      if (state.selectedId !== 0 && state.selectedId !== ev.botId) return
      const t = String(ev.text || '').trim()
      if (t !== '') state.speech = clipText(plainSpeech(t), 40)
      if (state.open) refreshChat()
    })
    ctx.on('pet.style', function (p) {
      applyStyle(p && p.style)
    })
    onUnmount(function () {
      alive = false
      stopPolling()
    })

    loadPetStyle()

    return {
      state, theme, pets, openPanel, closePanel, restoreMain, chooseBot, choosePet, onPetMenu,
      petCardBg, petCardBorder, petCardText, petIconColor,
      petCardLabel, botRowLabel, petMenuLabel, collapsedLabel,
      isPicked, botRowBg, botRowColor, botLabel, stateLabel,
      selectedStateLabel, selectedHint, msgBg, roleLabel, messageOrigin, msgText, msgSource, send,
    }
  },
}

export const template = (
  <Column gap="0" align="center" justify="center" drag-window>
    <Row a-if={!state.open} gap="12" align="end" padding="8,10">
      <Column align="center" gap="4">
        <Row width="88" height="88" radius="44" align="center" justify="center"
             border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
             shadow="2" shadow-y="2" shadow2="18" shadow2-y="6">
          <Image a-bind:src={state.petArt} width="72" height="72" fit="contain" />
        </Row>
        <Row a-on:click={openPanel} role="button" focusable label="点我聊天" cursor="pointer" padding="7,8">
          <Text font-size="11" a-bind:color={theme.tertiary}>点我聊天</Text>
        </Row>
        <Text font-size="10" a-bind:color={theme.tertiary}>可拖动我移动位置</Text>
      </Column>
      <Column a-on:click={openPanel} role="button" focusable a-bind:label={collapsedLabel()} cursor="pointer" gap="4" padding="10,12" radius="14" max-width="208"
              border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
              shadow="2" shadow-y="1" shadow2="24" shadow2-y="8">
        <Row gap="6" align="center">
          <Text font-size="12" font-weight="600" a-bind:color={theme.fg}>小宠</Text>
          <Text font-size="11" a-bind:color={theme.tertiary}>{state.petName}</Text>
          <Text font-size="11" a-bind:color={theme.tertiary}>桌面上陪你</Text>
        </Row>
        <Text font-size="12" line-height="1.45" max-lines="3" a-bind:color={theme.fg}>{state.speech}</Text>
        <Text font-size="11" a-bind:color={theme.accent}>点我和机器人聊天</Text>
      </Column>
    </Row>
    <Column a-if={state.open} width="636" height="456" gap="0" padding="0" radius="14"
            border="1" a-bind:border-color={theme.border} a-bind:background={theme.elevated}
            shadow="2" shadow-y="1" shadow2="32" shadow2-y="12">
      <Row gap="10" align="center" padding="12,14,10,14">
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
        <Popover a-bind:open={state.petMenuOpen} placement="bottom" a-on:change={onPetMenu}>
          <Row role="button" focusable a-bind:label={petMenuLabel()} a-bind:expanded={state.petMenuOpen}
               gap="4" align="center" padding="4,8" radius="8" border="1" cursor="pointer"
               a-bind:border-color={theme.border} a-bind:background={theme.bg}
               a-bind:hover-background={theme.elevated}>
            <Image a-bind:src={state.petArt} width="18" height="18" fit="contain" />
            <Text font-size="11" a-bind:color={theme.fg}>选择形象</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>{state.petName}</Text>
            <Icon name="chevron-down" font-size="11" a-bind:color={theme.tertiary} />
          </Row>
          <Column width="152" gap="2" padding="6">
            <Row a-for="p in pets" a-key={p.id} a-on:click={choosePet(p)} gap="6" align="center"
                 role="button" focusable a-bind:label={petCardLabel(p)} a-bind:selected={state.petStyle === p.id}
                 padding="4,6" radius="8" border="1" cursor="pointer"
                 a-bind:border-color={petCardBorder(p.id)} a-bind:background={petCardBg(p.id)}>
              <Image a-bind:src={p.art} width="22" height="22" fit="contain" />
              <Text font-size="11" a-bind:color={petCardText(p.id)}>{p.name}</Text>
            </Row>
          </Column>
        </Popover>
        <Button a-on:click={restoreMain}>主窗</Button>
        <Button a-on:click={closePanel}>收起</Button>
      </Row>
      <Divider a-bind:color={theme.border} />
      <Row grow basis="0" min-height="0" gap="0" align="stretch">
        <Column width="194" min-height="0" gap="8" padding="10,12,10,12" a-bind:background={theme.bg}>
          <Text font-size="11" font-weight="600" a-bind:color={theme.tertiary}>选一个机器人</Text>
          <Scroll grow min-height="0">
            <Column gap="4">
              <Row a-for="b in state.bots" a-key={b.id} a-on:click={chooseBot(b)} gap="6" align="center"
                   role="button" focusable a-bind:label={botRowLabel(b)} a-bind:selected={isPicked(b.id)}
                   padding="6,8" radius="8" cursor="pointer" border="1"
                   a-bind:border-color={isPicked(b.id) ? theme.accent : theme.border}
                   a-bind:background={botRowBg(b.id)}>
                <Column gap="2" grow basis="0" min-width="0">
                  <Text font-size="12" font-weight="600" single-line
                        a-bind:color={botRowColor(b.id)}>{botLabel(b)}</Text>
                  <Text font-size="11" a-bind:color={theme.tertiary}>{stateLabel(b.state)}</Text>
                </Column>
              </Row>
              <Text a-if={state.loaded && state.bots.length === 0} font-size="11"
                    a-bind:color={theme.tertiary} padding="4">还没有机器人，先回到主窗添加。</Text>
            </Column>
          </Scroll>
        </Column>
        <Column grow basis="0" min-width="0" min-height="0" gap="0">
          <Row gap="8" align="center" padding="9,12,8,12">
            <Column gap="1" grow basis="0" min-width="0">
              <Text font-size="14" font-weight="600" single-line a-bind:color={theme.fg}>{state.selectedName || '未选择机器人'}</Text>
              <Text font-size="11" single-line a-bind:color={theme.tertiary}>{selectedHint()}</Text>
            </Column>
            <Text a-if={state.selectedId > 0} font-size="11" a-bind:color={theme.accent}>{selectedStateLabel()}</Text>
          </Row>
          <Divider a-bind:color={theme.border} />
          <Scroll grow min-height="0" scroll-key="pet-chat-messages" follow-end>
            <Column padding="10,12" gap="8">
              <Column a-for="m in state.messages" a-key={m.id} gap="3" padding="8,10" radius="10"
                      border="1" a-bind:border-color={theme.border} a-bind:background={msgBg(m.role)}>
                <Row gap="6" align="center">
                  <Text font-size="11" a-bind:color={theme.tertiary}>{roleLabel(m)}</Text>
                  <Spacer />
                  <Text a-if={messageOrigin(m) !== ''} font-size="11" single-line max-width="240"
                        a-bind:color={theme.tertiary}>{messageOrigin(m)}</Text>
                </Row>
                <Markdown text={msgSource(m)} font-size="13" />
              </Column>
              <Column a-if={state.messages.length === 0 && state.selectedId > 0} gap="4" padding="18,8" align="center">
                <Text font-size="12" a-bind:color={theme.tertiary}>还没有对话</Text>
                <Text font-size="12" a-bind:color={theme.tertiary}>和「{state.selectedName}」打个招呼吧～</Text>
              </Column>
              <Text a-if={state.messages.length === 0 && state.selectedId === 0} font-size="12"
                    a-bind:color={theme.tertiary} padding="18,8">在左侧选择一个机器人开始对话。</Text>
            </Column>
          </Scroll>
          <Divider a-bind:color={theme.border} />
          <Column gap="5" padding="10,12,10,12">
            <Row gap="6" align="center">
              <TextInput a-model={state.draft} placeholder="对小宠说点什么…" grow a-on:submit={send} />
              <PrimaryButton a-on:click={send}>发送</PrimaryButton>
            </Row>
            <Text a-if={state.error !== ''} font-size="12" a-bind:color={theme.errorText || '#B93B12'}>{state.error}</Text>
            <Text font-size="11" a-bind:color={theme.tertiary}>精简对话 · 覆盖该机器人所有会话的最近消息</Text>
          </Column>
        </Column>
      </Row>
    </Column>
  </Column>
)
