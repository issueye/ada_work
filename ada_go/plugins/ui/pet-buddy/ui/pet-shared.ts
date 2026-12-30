// 宠物共享核心：对话区浮层（PetBuddy）与桌面置顶窗（PetDesktop）共用同一套
// 状态、形象/机器人/消息逻辑，只差气泡与消息截断长度、读取条数、轮询条件与
// 各自的窗口动作。发送/读取走 host.chat.*，形象经 host.pet.* 持久化，两个组件
// 通过宿主广播的 pet.style 事件同步换形象。
import { reactive, onUnmount } from "mygo/ui"
import { host, onEvent } from "mygo/go"
import { PET_ART } from './pet-art'

const POLL_INTERVAL = 700

// theme 是组件的主题令牌 getter(useSignal("theme") 解析),样式函数里读
// theme() 才能随宿主换主题更新。host 调用全是异步 dispatch。
export function createPetCore(theme, opts) {
  // 形象素材来自 Microsoft Fluent Emoji（MIT）；图标名仍保留给宿主/旧配置语义。
  const pets = [
    { id: 'cat', name: '小猫', icon: 'cat', art: PET_ART.cat },
    { id: 'dog', name: '小狗', icon: 'dog', art: PET_ART.dog },
    { id: 'rabbit', name: '小兔', icon: 'rabbit', art: PET_ART.rabbit },
    { id: 'bird', name: '小鸟', icon: 'bird', art: PET_ART.bird },
    { id: 'fish', name: '小鱼', icon: 'fish', art: PET_ART.fish },
    { id: 'turtle', name: '小龟', icon: 'turtle', art: PET_ART.turtle },
  ]
  const initial = {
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
    speech: opts.speech,
    error: '',
    // 批2:发送/换形象 busy 防重复(连点/连按 Enter 不重发),错误贴输入区。
    sending: false,
    choosingPet: false,
  }
  if (opts.extraState) {
    for (const k in opts.extraState) initial[k] = opts.extraState[k]
  }
  const state = reactive(initial)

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

  async function loadPetStyle() {
    try {
      applyStyle(await host.dispatch("host.pet.get"))
    } catch (e) {
      // 读取失败保留当前形象，不打断对话。
    }
  }

  async function choosePet(p) {
    if (!p || state.choosingPet) return
    state.choosingPet = true
    if (opts.onChoosePet) opts.onChoosePet()
    try {
      applyStyle(await host.dispatch("host.pet.set", { style: p.id }))
      state.error = ''
    } catch (e) {
      state.error = '切换形象失败: ' + errorText(e)
    } finally {
      state.choosingPet = false
    }
  }

  function petCardBg(id) {
    if (state.petStyle === id) return theme().fillSelected
    return theme().panel
  }

  function petCardBorder(id) {
    if (state.petStyle === id) return theme().accent
    return theme().border
  }

  function petCardText(id) {
    return theme().fg
  }

  function petIconColor(id) {
    if (state.petStyle === id) return theme().accentInk
    return theme().tertiary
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
    if (isPicked(id)) return theme().fillSelected
    return theme().panel
  }

  function botRowColor(id) {
    return theme().fg
  }

  function botRowBorder(id) {
    if (isPicked(id)) return theme().accent
    return theme().border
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
    if (role === 'user') return theme().fillSelected
    return theme().panel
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
    if (t !== '') return clipText(t, opts.msgClip)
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
    if (t !== '') state.speech = clipText(plainSpeech(t), opts.speechClip)
  }

  async function refreshChat() {
    if (!state.selectedId) return
    try {
      const r = await host.dispatch("host.chat.read", {
        botId: state.selectedId,
        allSessions: true,
        limit: opts.chatLimit,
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

  async function refreshBots() {
    try {
      const list = await host.dispatch("host.bots.list") || []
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
    if (!alive || my !== gen || (opts.pollRequiresOpen && !state.open)) {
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
    if (opts.guardPolling && timer !== null) return
    gen++
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
    step(gen)
  }

  function stopPolling() {
    gen++
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  async function send() {
    if (state.sending) return
    const text = String(state.draft || '').trim()
    if (text === '') {
      state.error = '先输入想说的话'
      return
    }
    if (!state.selectedId) {
      state.error = '先在面板里选择一个机器人'
      return
    }
    state.sending = true
    try {
      const r = await host.dispatch("host.chat.send", {
        botId: state.selectedId,
        text: text,
      })
      state.draft = ''
      state.error = ''
      state.speech = r && r.queued
        ? '它正忙，我先把话排上队～'
        : '收到！等「' + state.selectedName + '」回你…'
      refreshChat()
      if (opts.pollAfterSendAlways || state.open) startPolling()
    } catch (e) {
      state.error = '发送失败: ' + errorText(e) + '（草稿已保留）'
    } finally {
      state.sending = false
    }
  }

  // 任一会话的一轮结束都由宿主推 chat.result：收起态也能换气泡，开着就立刻刷新。
  onEvent("plugin.pet-buddy.chat.result", function (ev) {
    if (!ev || !ev.botId) return
    // 已选定机器人时只跟随它；还没选过时接受任意机器人的最新结果。
    if (state.selectedId !== 0 && state.selectedId !== ev.botId) return
    const t = String(ev.text || '').trim()
    if (t !== '') state.speech = clipText(plainSpeech(t), opts.speechClip)
    if (state.open) refreshChat()
  })
  // 另一个宠物组件切换形象后，宿主广播 pet.style 同步当前组件。
  onEvent("plugin.pet-buddy.pet.style", function (p) {
    applyStyle(p && p.style)
  })
  onUnmount(function () {
    alive = false
    stopPolling()
  })

  loadPetStyle()

  return {
    state, pets, errorText, loadPetStyle, choosePet, chooseBot, isPicked,
    petCardBg, petCardBorder, petCardText, petIconColor, petCardLabel, botRowLabel,
    botRowBg, botRowColor, botRowBorder, collapsedLabel, messageOrigin,
    stateLabel, botLabel, msgBg, roleLabel, msgText, msgSource, send,
    refreshBots, refreshChat, startPolling, stopPolling,
  }
}
