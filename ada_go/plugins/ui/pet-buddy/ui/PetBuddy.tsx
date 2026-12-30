// ada-ui-exempt: pet 圆润外观单列豁免(设计稿 v2)——外层浮卡/收缩药丸
// 圆角 14 与轻阴影保留,内层行/气泡已收圆角 6;ada check 据此放行
// 本文件的 rounded-[>6px]/shadow,其余纪律(字号/语义色/role)不豁免。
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
    <Column class="gap-0 items-start">
      <Show when={!state.open}>
        <Column class="gap-0">
        <Row role="button" focusable label={collapsedLabel()} onClick={toggle} class="items-center gap-1.5 py-1 pr-2.5 pl-2 rounded-[14px] border border-border bg-elevated cursor-pointer hover:bg-fill-hover" style={{ shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
          <Image src={state.petArt} fit="contain" class="w-[20px] h-[20px]" />
          <Text class="text-[12px] font-semibold text-fg">小宠</Text>
          <Text tooltip={state.speech} class="text-[12px] truncate max-w-[200px] text-tertiary">{state.speech}</Text>
        </Row>
      </Column>
      </Show>
      <Show when={state.open}>
        <Column class="w-[288px] max-w-[100%] gap-2 p-3 rounded-[14px] border border-border bg-elevated" style={{ shadow: { y: 1, blur: 2, color: "rgba(0,0,0,0.18)" } }}>
        <Row class="gap-2 items-center">
          <Row class="w-[30px] h-[30px] rounded-md items-center justify-center bg-fill-selected"><Image src={state.petArt} fit="contain" class="w-[24px] h-[24px]" /></Row>
          <Column class="gap-px grow basis-0 min-w-0">
            <Row class="gap-1.5 items-center">
              <Text class="text-[13px] font-semibold text-fg">小宠</Text>
              <Text class="text-[12px] text-tertiary">{state.petName}</Text>
            </Row>
            <Text tooltip={state.speech} class="text-[12px] truncate text-tertiary">{state.speech}</Text>
          </Column>
          <Button onClick={toggle}>收起</Button>
        </Row>
        <Divider class="text-divider" />
        <Text class="text-[12px] text-tertiary">选择形象</Text>
        <Row class="gap-[3px] items-center">
          <For each={pets} key={(p) => p.id}>
            {(p) => (
              <Column role="button" focusable disabled={state.choosingPet} label={petCardLabel(p)} selected={state.petStyle === p.id} onClick={() => { choosePet(p) }} class="gap-0.5 items-center p-1 rounded-md border cursor-pointer" style={{ borderColor: petCardBorder(p.id), background: petCardBg(p.id) }}>
            <Image src={p.art} fit="contain" class="w-[24px] h-[24px]" />
            <Text class="text-[12px]" style={{ color: petCardText(p.id) }}>{p.name}</Text>
          </Column>
            )}
          </For>
        </Row>
        <Text class="text-[12px] text-tertiary">选一个机器人</Text>
        <Show when={!state.loaded}>
          <Text class="text-[12px] text-tertiary">正在读取机器人…</Text>
        </Show>
        <Show when={state.loaded && state.bots.length === 0}>
          <Text class="text-[12px] text-tertiary">还没有机器人，先在侧栏添加一个吧。</Text>
        </Show>
        <Show when={state.bots.length > 0}>
          <ScrollView scrollKey="pet-buddy-bots" class="max-h-[132px]">
          <Column class="gap-1">
            <For each={state.bots} key={(b) => b.id}>
              {(b) => (
                <Row role="button" focusable label={botRowLabel(b)} selected={isPicked(b.id)} onClick={() => { chooseBot(b) }} class="gap-1.5 items-center py-[7px] px-2 rounded-md border cursor-pointer" style={{ background: botRowBg(b.id), borderColor: botRowBorder(b.id) }}>
              <Text tooltip={botLabel(b)} class="text-[12px] font-semibold truncate grow basis-0 min-w-0" style={{ color: botRowColor(b.id) }}>{botLabel(b)}</Text>
              <Text class="text-[12px] text-tertiary">{stateLabel(b.state)}</Text>
            </Row>
              )}
            </For>
          </Column>
        </ScrollView>
        </Show>
        <Divider class="text-divider" />
        <Show when={state.messages.length > 0}>
          <Column class="gap-1">
          <ScrollView scrollKey="pet-buddy-messages" followEnd class="max-h-[120px]">
            <Column class="gap-1.5">
              <For each={state.messages} key={(m) => m.id}>
                {(m) => (
                  <Column class="gap-0.5 py-1.5 px-2 rounded-md" style={{ background: msgBg(m.role) }}>
                <Row class="gap-1.5 items-center">
                  <Text class="text-[12px] text-tertiary">{roleLabel(m)}</Text>
                  <Spacer />
                  <Show when={messageOrigin(m) !== ''}>
                    <Text tooltip={messageOrigin(m)} class="text-[12px] truncate max-w-[120px] text-tertiary">{messageOrigin(m)}</Text>
                  </Show>
                </Row>
                {/* Markdown 主题字号由宿主读 style.fontSize,类名通道未接此处,保留对象式 */}
                <Markdown text={msgSource(m)} style={{ fontSize: 13 }} />
              </Column>
                )}
              </For>
            </Column>
          </ScrollView>
        </Column>
        </Show>
        <Show when={state.messages.length === 0 && state.selectedId > 0}>
          <Text class="text-[12px] text-tertiary">
          还没有对话，和「
          {state.selectedName}
          」打个招呼吧～
        </Text>
        </Show>
        <Row class="gap-1.5 items-center">
          <TextInput label="对小宠说点什么" placeholder="对小宠说点什么…" disabled={state.sending || !state.loaded} value={state.draft} onChange={(v) => { state.draft = v }} onSubmit={send} class="grow" />
          <PrimaryButton disabled={state.sending || !state.loaded || state.selectedId === 0} onClick={send}>{state.sending ? '发送中…' : '发送'}</PrimaryButton>
        </Row>
        <Show when={state.error !== ''}>
          <Text class="text-[12px] text-error-text">{state.error}</Text>
        </Show>
      </Column>
      </Show>
    </Column>
  )
}

