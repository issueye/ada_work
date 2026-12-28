import { Button, Column, Divider, For, Image, Markdown, PrimaryButton, Row, ScrollView, Show, Spacer, Text, TextInput } from "mygo/ui"
import { onEvent, useSignal } from "mygo/go"
import { createPetCore } from './pet-shared'

export default function PetBuddy(props: any) {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const core = createPetCore(theme, {
    speech: '你好呀，点我聊聊天吧',
    speechClip: 26,
    msgClip: 180,
    chatLimit: 6,
    pollRequiresOpen: true,
  })
  const state = core.state
  const { pets, choosePet, chooseBot, isPicked, petCardBg, petCardBorder, petCardText, petCardLabel, botRowLabel, botRowBg, botRowColor, botRowBorder, collapsedLabel, messageOrigin, stateLabel, botLabel, msgBg, roleLabel, msgSource, send } = core

  function toggle() {
    state.open = !state.open
    if (state.open) {
      state.error = ''
      core.loadPetStyle()
      core.refreshBots()
      core.refreshChat()
      core.startPolling()
    } else {
      core.stopPolling()
    }
  }

  onEvent("plugin.pet-buddy.session", function () {
    if (state.open) core.refreshBots()
  })

  return (
    <Column style={{ gap: 0, alignItems: "start" }}>
      <Show when={!state.open}>
        <Column style={{ gap: 0 }}>
        <Row role="button" focusable label={collapsedLabel()} onClick={toggle} style={{ alignItems: "center", gap: 6, padding: "4,10,4,8", borderRadius: 14, borderWidth: 1, borderColor: theme().border, background: theme().elevated, cursor: "pointer", shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" }, hover: { background: theme().fillHover } }}>
          <Image src={state.petArt} fit="contain" style={{ width: 20, height: 20 }} />
          <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>小宠</Text>
          <Text style={{ fontSize: 12, singleLine: true, maxWidth: 200, color: theme().tertiary }}>{state.speech}</Text>
        </Row>
      </Column>
      </Show>
      <Show when={state.open}>
        <Column style={{ width: 288, maxWidth: "100%", gap: 8, padding: 12, borderRadius: 14, borderWidth: 1, borderColor: theme().border, background: theme().elevated, shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
        <Row style={{ gap: 8, alignItems: "center" }}>
          <Row style={{ width: 30, height: 30, borderRadius: 10, alignItems: "center", justifyContent: "center", background: theme().accentBg }}><Image src={state.petArt} fit="contain" style={{ width: 24, height: 24 }} /></Row>
          <Column style={{ gap: 1, flexGrow: 1, flexBasis: 0, minWidth: 0 }}>
            <Row style={{ gap: 6, alignItems: "center" }}>
              <Text style={{ fontSize: 13, fontWeight: 600, color: theme().fg }}>小宠</Text>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>{state.petName}</Text>
            </Row>
            <Text style={{ fontSize: 11, singleLine: true, color: theme().tertiary }}>{state.speech}</Text>
          </Column>
          <Button onClick={toggle}>收起</Button>
        </Row>
        <Divider style={{ color: theme().divider }} />
        <Text style={{ fontSize: 12, color: theme().tertiary }}>选择形象</Text>
        <Row style={{ gap: 3, alignItems: "center" }}>
          <For each={pets} key={(p) => p.id}>
            {(p) => (
              <Column role="button" focusable label={petCardLabel(p)} selected={state.petStyle === p.id} onClick={() => { choosePet(p) }} style={{ gap: 2, alignItems: "center", padding: "4,4", borderRadius: 8, borderWidth: 1, cursor: "pointer", borderColor: petCardBorder(p.id), background: petCardBg(p.id) }}>
            <Image src={p.art} fit="contain" style={{ width: 24, height: 24 }} />
            <Text style={{ fontSize: 11, color: petCardText(p.id) }}>{p.name}</Text>
          </Column>
            )}
          </For>
        </Row>
        <Text style={{ fontSize: 12, color: theme().tertiary }}>选一个机器人</Text>
        <Show when={state.loaded && state.bots.length === 0}>
          <Text style={{ fontSize: 12, color: theme().tertiary }}>还没有机器人，先在侧栏添加一个吧。</Text>
        </Show>
        <Show when={state.bots.length > 0}>
          <ScrollView scrollKey="pet-buddy-bots" style={{ maxHeight: 132 }}>
          <Column style={{ gap: 4 }}>
            <For each={state.bots} key={(b) => b.id}>
              {(b) => (
                <Row role="button" focusable label={botRowLabel(b)} selected={isPicked(b.id)} onClick={() => { chooseBot(b) }} style={{ gap: 6, alignItems: "center", padding: "7,8", borderRadius: 8, borderWidth: 1, cursor: "pointer", background: botRowBg(b.id), borderColor: botRowBorder(b.id) }}>
              <Text style={{ fontSize: 12, fontWeight: 600, singleLine: true, flexGrow: 1, flexBasis: 0, minWidth: 0, color: botRowColor(b.id) }}>{botLabel(b)}</Text>
              <Text style={{ fontSize: 11, color: theme().tertiary }}>{stateLabel(b.state)}</Text>
            </Row>
              )}
            </For>
          </Column>
        </ScrollView>
        </Show>
        <Divider style={{ color: theme().divider }} />
        <Show when={state.messages.length > 0}>
          <Column style={{ gap: 4 }}>
          <ScrollView scrollKey="pet-buddy-messages" followEnd style={{ maxHeight: 120 }}>
            <Column style={{ gap: 6 }}>
              <For each={state.messages} key={(m) => m.id}>
                {(m) => (
                  <Column style={{ gap: 2, padding: "6,8", borderRadius: 8, background: msgBg(m.role) }}>
                <Row style={{ gap: 6, alignItems: "center" }}>
                  <Text style={{ fontSize: 11, color: theme().tertiary }}>{roleLabel(m)}</Text>
                  <Spacer />
                  <Show when={messageOrigin(m) !== ''}>
                    <Text style={{ fontSize: 11, singleLine: true, maxWidth: 120, color: theme().tertiary }}>{messageOrigin(m)}</Text>
                  </Show>
                </Row>
                <Markdown text={msgSource(m)} style={{ fontSize: 13 }} />
              </Column>
                )}
              </For>
            </Column>
          </ScrollView>
        </Column>
        </Show>
        <Show when={state.messages.length === 0 && state.selectedId > 0}>
          <Text style={{ fontSize: 12, color: theme().tertiary }}>
          还没有对话，和「
          {state.selectedName}
          」打个招呼吧～
        </Text>
        </Show>
        <Row style={{ gap: 6, alignItems: "center" }}>
          <TextInput placeholder="对小宠说点什么…" value={state.draft} onChange={(v) => { state.draft = v }} onSubmit={send} style={{ flexGrow: 1 }} />
          <PrimaryButton onClick={send}>发送</PrimaryButton>
        </Row>
        <Show when={state.error !== ''}>
          <Text style={{ fontSize: 12, color: theme().errorText }}>{state.error}</Text>
        </Show>
      </Column>
      </Show>
    </Column>
  )
}

