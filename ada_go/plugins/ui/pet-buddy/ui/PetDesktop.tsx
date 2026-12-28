import { Button, Column, Divider, For, Icon, Image, Markdown, Popover, PrimaryButton, Row, ScrollView, Show, Spacer, Text, TextInput } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"
import { createPetCore } from './pet-shared'

export default function PetDesktop(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const core = createPetCore(theme, {
    speech: '我在桌面上陪你呀',
    speechClip: 40,
    msgClip: 800,
    chatLimit: 20,
    guardPolling: true,
    pollAfterSendAlways: true,
    extraState: { petMenuOpen: false },
    onChoosePet: function () { core.state.petMenuOpen = false },
  })
  const state = core.state
  const { pets, choosePet, chooseBot, isPicked, petCardBg, petCardBorder, petCardText, petCardLabel, botRowLabel, botRowBg, botRowColor, botRowBorder, collapsedLabel, messageOrigin, stateLabel, botLabel, msgBg, roleLabel, msgSource, send } = core

  function onPetMenu(e) {
    state.petMenuOpen = !!(e && e.open)
  }

  function selectedBot() {
    for (let i = 0; i < state.bots.length; i++) {
      if (state.bots[i].id === state.selectedId) return state.bots[i]
    }
    return null
  }

  function selectedStateLabel() {
    const b = selectedBot()
    return b ? core.stateLabel(b.state) : ''
  }

  function selectedHint() {
    if (!state.selectedId) return '在左侧选择机器人开始对话'
    return '查看该机器人所有会话的最近消息'
  }

  function petMenuLabel() {
    return '选择形象，当前' + state.petName
  }

  async function setPanel(open) {
    try {
      await host.dispatch("host.window.setPetPanel", { open: open })
    } catch (e) {
      state.error = core.errorText(e)
    }
  }

  function openPanel() {
    state.open = true
    state.error = ''
    setPanel(true)
    core.loadPetStyle()
    core.refreshBots()
    core.refreshChat()
    core.startPolling()
  }

  function closePanel() {
    state.open = false
    state.error = ''
    setPanel(false)
  }

  async function restoreMain() {
    try {
      await host.dispatch("host.window.showMain")
    } catch (e) {
      state.error = core.errorText(e)
    }
  }

  // 宿主显示桌面宠物窗口时发 open：刷新形象/列表/消息并开始轮询。
  function onShow() {
    core.loadPetStyle()
    core.refreshBots()
    core.refreshChat()
    core.startPolling()
  }

  // 宠物窗口隐藏（如 window.pet 槽位停用）时宿主发 window.close：停表，避免后台空转。
  function onHide() {
    core.stopPolling()
  }

  onEvent("plugin.pet-buddy.open", onShow)
  onEvent("plugin.pet-buddy.window.close", onHide)

  return (
    <Column dragWindow style={{ gap: 0, alignItems: "center", justifyContent: "center" }}>
      <Show when={!state.open}>
        <Row style={{ gap: 12, alignItems: "end", padding: "8,10" }}>
        <Column style={{ alignItems: "center", gap: 4 }}>
          <Row style={{ width: 88, height: 88, borderRadius: 44, alignItems: "center", justifyContent: "center", borderWidth: 1, borderColor: theme().border, background: theme().elevated, shadow: { y: 2, blur: 2, color: "rgba(0,0,0,0.18)" } }}><Image src={state.petArt} fit="contain" style={{ width: 72, height: 72 }} /></Row>
          <Row role="button" focusable label="点我聊天" onClick={openPanel} style={{ cursor: "pointer", padding: "7,8" }}><Text style={{ fontSize: 11, color: theme().tertiary }}>点我聊天</Text></Row>
          <Text style={{ fontSize: 10, color: theme().tertiary }}>可拖动我移动位置</Text>
        </Column>
        <Column role="button" focusable label={collapsedLabel()} onClick={openPanel} style={{ cursor: "pointer", gap: 4, padding: "10,12", borderRadius: 14, maxWidth: 208, borderWidth: 1, borderColor: theme().border, background: theme().elevated, shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
          <Row style={{ gap: 6, alignItems: "center" }}>
            <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>小宠</Text>
            <Text style={{ fontSize: 11, color: theme().tertiary }}>{state.petName}</Text>
            <Text style={{ fontSize: 11, color: theme().tertiary }}>桌面上陪你</Text>
          </Row>
          <Text style={{ fontSize: 12, lineHeight: 1.45, maxLines: 3, color: theme().fg }}>{state.speech}</Text>
          <Text style={{ fontSize: 11, color: theme().accentInk }}>点我和机器人聊天</Text>
        </Column>
      </Row>
      </Show>
      <Show when={state.open}>
        <Column style={{ width: 636, height: 456, gap: 0, padding: 0, borderRadius: 14, borderWidth: 1, borderColor: theme().border, background: theme().elevated, shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
        <Row style={{ gap: 10, alignItems: "center", padding: "12,14,10,14" }}>
          <Row style={{ width: 30, height: 30, borderRadius: 10, alignItems: "center", justifyContent: "center", background: theme().accentBg }}><Image src={state.petArt} fit="contain" style={{ width: 24, height: 24 }} /></Row>
          <Column style={{ gap: 1, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
            <Row style={{ gap: 6, alignItems: "center" }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>小宠</Text>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>{state.petName}</Text>
            </Row>
            <Text style={{ fontSize: 11, singleLine: true, color: theme().tertiary }}>{state.speech}</Text>
          </Column>
          <Popover open={state.petMenuOpen} placement="bottom" onChange={onPetMenu}>
            <Row role="button" focusable label={petMenuLabel()} expanded={state.petMenuOpen} style={{ gap: 4, alignItems: "center", padding: "4,8", borderRadius: 8, borderWidth: 1, cursor: "pointer", borderColor: theme().border, background: theme().bg, hover: { background: theme().elevated } }}>
              <Image src={state.petArt} fit="contain" style={{ width: 18, height: 18 }} />
              <Text style={{ fontSize: 11, color: theme().fg }}>选择形象</Text>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>{state.petName}</Text>
              <Icon name="chevron-down" style={{ fontSize: 11, color: theme().tertiary }} />
            </Row>
            <Column style={{ width: 152, gap: 2, padding: 6 }}>
              <For each={pets} key={(p) => p.id}>
                {(p) => (
                  <Row role="button" focusable label={petCardLabel(p)} selected={state.petStyle === p.id} onClick={() => { choosePet(p) }} style={{ gap: 6, alignItems: "center", padding: "4,6", borderRadius: 8, borderWidth: 1, cursor: "pointer", borderColor: petCardBorder(p.id), background: petCardBg(p.id) }}>
                <Image src={p.art} fit="contain" style={{ width: 22, height: 22 }} />
                <Text style={{ fontSize: 11, color: petCardText(p.id) }}>{p.name}</Text>
              </Row>
                )}
              </For>
            </Column>
          </Popover>
          <Button onClick={restoreMain}>主窗</Button>
          <Button onClick={closePanel}>收起</Button>
        </Row>
        <Divider style={{ color: theme().divider }} />
        <Row style={{ flexGrow: 1, flexBasis: 0, minHeight: 0, gap: 0, alignItems: "stretch" }}>
          <Column style={{ width: 194, minHeight: 0, gap: 8, padding: "10,12,10,12", background: theme().bg }}>
            <Text style={{ fontSize: 11, fontWeight: 600, color: theme().tertiary }}>选一个机器人</Text>
            <ScrollView style={{ flexGrow: 1, minHeight: 0 }}>
              <Column style={{ gap: 4 }}>
                <For each={state.bots} key={(b) => b.id}>
                  {(b) => (
                    <Row role="button" focusable label={botRowLabel(b)} selected={isPicked(b.id)} onClick={() => { chooseBot(b) }} style={{ gap: 6, alignItems: "center", padding: "6,8", borderRadius: 8, cursor: "pointer", borderWidth: 1, borderColor: isPicked(b.id) ? theme().accent : theme().border, background: botRowBg(b.id) }}>
                  <Column style={{ gap: 2, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
                    <Text style={{ fontSize: 12, fontWeight: 600, singleLine: true, color: botRowColor(b.id) }}>{botLabel(b)}</Text>
                    <Text style={{ fontSize: 11, color: theme().tertiary }}>{stateLabel(b.state)}</Text>
                  </Column>
                </Row>
                  )}
                </For>
                <Show when={state.loaded && state.bots.length === 0}>
                  <Text style={{ fontSize: 11, color: theme().tertiary, padding: 4 }}>还没有机器人，先回到主窗添加。</Text>
                </Show>
              </Column>
            </ScrollView>
          </Column>
          <Column style={{ flexGrow: 1, flexBasis: 0, minWidth: 0, minHeight: 0, gap: 0 }}>
            <Row style={{ gap: 8, alignItems: "center", padding: "9,12,8,12" }}>
              <Column style={{ gap: 1, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
                <Text style={{ fontSize: 14, fontWeight: 600, singleLine: true, color: theme().fg }}>{state.selectedName || '未选择机器人'}</Text>
                <Text style={{ fontSize: 11, singleLine: true, color: theme().tertiary }}>{selectedHint()}</Text>
              </Column>
              <Show when={state.selectedId > 0}>
                <Text style={{ fontSize: 11, color: theme().accentInk }}>{selectedStateLabel()}</Text>
              </Show>
            </Row>
            <Divider style={{ color: theme().divider }} />
            <ScrollView scrollKey="pet-chat-messages" followEnd style={{ flexGrow: 1, minHeight: 0 }}>
              <Column style={{ padding: "10,12", gap: 8 }}>
                <For each={state.messages} key={(m) => m.id}>
                  {(m) => (
                    <Column style={{ gap: 3, padding: "8,10", borderRadius: 10, borderWidth: 1, borderColor: theme().border, background: msgBg(m.role) }}>
                  <Row style={{ gap: 6, alignItems: "center" }}>
                    <Text style={{ fontSize: 11, color: theme().tertiary }}>{roleLabel(m)}</Text>
                    <Spacer />
                    <Show when={messageOrigin(m) !== ''}>
                      <Text style={{ fontSize: 11, singleLine: true, maxWidth: 240, color: theme().tertiary }}>{messageOrigin(m)}</Text>
                    </Show>
                  </Row>
                  <Markdown text={msgSource(m)} style={{ fontSize: 13 }} />
                </Column>
                  )}
                </For>
                <Show when={state.messages.length === 0 && state.selectedId > 0}>
                  <Column style={{ gap: 4, padding: "18,8", alignItems: "center" }}>
                  <Text style={{ fontSize: 12, color: theme().tertiary }}>还没有对话</Text>
                  <Text style={{ fontSize: 12, color: theme().tertiary }}>
                    和「
                    {state.selectedName}
                    」打个招呼吧～
                  </Text>
                </Column>
                </Show>
                <Show when={state.messages.length === 0 && state.selectedId === 0}>
                  <Text style={{ fontSize: 12, color: theme().tertiary, padding: "18,8" }}>在左侧选择一个机器人开始对话。</Text>
                </Show>
              </Column>
            </ScrollView>
            <Divider style={{ color: theme().divider }} />
            <Column style={{ gap: 5, padding: "10,12,10,12" }}>
              <Row style={{ gap: 6, alignItems: "center" }}>
                <TextInput placeholder="对小宠说点什么…" value={state.draft} onChange={(v) => { state.draft = v }} onSubmit={send} style={{ flexGrow: 1 }} />
                <PrimaryButton onClick={send}>发送</PrimaryButton>
              </Row>
              <Show when={state.error !== ''}>
                <Text style={{ fontSize: 12, color: theme().errorText }}>{state.error}</Text>
              </Show>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>精简对话 · 覆盖该机器人所有会话的最近消息</Text>
            </Column>
          </Column>
        </Row>
      </Column>
      </Show>
    </Column>
  )
}

